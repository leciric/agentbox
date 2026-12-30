// A channel of the update server, as its publisher changes it: the signing
// key, the one R2 object that says what phones are given
// (channels/<channel>.json, whose shape is mobile-updates/src/index.ts's
// Channel), and the files it names.
import { createHash, createPrivateKey, createPublicKey, sign as rsaSign, X509Certificate } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { homedir } from 'node:os';
import path from 'node:path';
import { parsePolicy, readPolicy } from '../../src/features/updates/policy.ts';
import { alg, keyid, verified } from '../../src/features/updates/signature.ts';

export const root = path.resolve(import.meta.dirname, '../..');
export const app = JSON.parse(readFileSync(path.join(root, 'app.json'), 'utf8')).expo;

export class Refused extends Error {}
export const refuse = (why) => {
  throw new Refused(why);
};

export const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');

// loadKey reads the private key and says no to one the app wouldn't trust:
// everything signed with it would be refused by every phone.
export function loadKey(env) {
  const file = env.AGENTBOX_MOBILE_UPDATES_KEY || path.join(homedir(), '.config/agentbox-mobile/updates-signing.key');
  const cert = path.resolve(root, env.AGENTBOX_MOBILE_UPDATES_CERT || app.updates.codeSigningCertificate);
  let key;
  try {
    key = createPrivateKey(readFileSync(file));
  } catch (err) {
    refuse(`Can't read the signing key at ${file} (${err.code ?? 'not a private key'}). Set AGENTBOX_MOBILE_UPDATES_KEY to where it is.`);
  }
  const publicKey = new X509Certificate(readFileSync(cert)).publicKey.export({ format: 'jwk' }).n;
  if (createPublicKey(key).export({ format: 'jwk' }).n !== publicKey) refuse(`The key at ${file} is not the one of ${cert}, which the app trusts.`);
  return { file, publicKey, sign: (value) => signText(key, typeof value === 'string' ? value : JSON.stringify(value)) };
}

const signText = (key, body) => ({ body, signature: `sig="${rsaSign('RSA-SHA256', Buffer.from(body, 'utf8'), key).toString('base64')}", keyid="${keyid}", alg="${alg}"` });

// Where the update server is, and the Cloudflare account its bucket is on.
export function server(env) {
  const origin = new URL(env.AGENTBOX_MOBILE_UPDATES_URL || app.updates.url).origin;
  return {
    origin,
    bucket: 'agentbox-mobile-updates',
    account: '921780c2498e69b5713d09caf10566a3',
    // Another Cloudflare API, for tests.
    api: env.AGENTBOX_CLOUDFLARE_API || 'https://api.cloudflare.com/client/v4',
    token: env.CLOUDFLARE_API_TOKEN,
  };
}

// open reads a channel to change it. Whatever is in it was signed with this
// key: something that wasn't is somebody else's, and signing a change made on
// top of it would vouch for it.
export async function open(name, key, at) {
  const url = `${at.api}/accounts/${at.account}/r2/buckets/${at.bucket}/objects/`;
  if (!at.token) refuse('CLOUDFLARE_API_TOKEN is not set: it needs an API token that may edit R2 on the AgentBox account.');
  const call = async (method, objectKey, body, type) => {
    const res = await fetch(url + objectKey, { method, body, headers: { Authorization: `Bearer ${at.token}`, ...(type ? { 'Content-Type': type } : {}) } });
    if (method === 'GET' && res.status === 404) return undefined;
    if (!res.ok) refuse(`Cloudflare answered HTTP ${res.status} to ${method} ${objectKey}: ${(await res.text()).slice(0, 300)}`);
    return method === 'GET' ? await res.text() : undefined;
  };
  const objectKey = `channels/${name}.json`;
  const before = await call('GET', objectKey);
  const doc = before === undefined ? { version: 1 } : JSON.parse(before);
  const check = (signed, what) => {
    if (signed && !verified(signed, key.publicKey)) refuse(`The ${name} channel's ${what} was not signed with this key. Somebody else may have written it: find out before publishing.`);
  };
  check(doc.policy, 'policy');
  check(doc.apk, 'APK record');
  for (const [platform, heads] of Object.entries(doc.heads ?? {})) for (const [runtime, head] of Object.entries(heads)) check(head, `${platform} update for ${runtime}`);
  const policy = doc.policy ? readPolicy(doc.policy, { publicKey: key.publicKey, channel: name }) : undefined;
  const apk = doc.apk ? JSON.parse(doc.apk.body) : undefined;
  if (apk && apk.channel !== name) refuse(`The ${name} channel's APK record is the ${apk.channel} channel's.`);

  const heads = Object.values(doc.heads ?? {}).flatMap((h) => Object.values(h));
  const newest = Math.max(0, policy ? Date.parse(policy.issuedAt) : 0, ...heads.map((h) => Date.parse(headTime(h))));

  return {
    name,
    doc,
    policy,
    apk,
    // now, but later than all that was published: a clock set back would
    // make an update phones take for an old one.
    time: () => new Date(Math.max(Date.now(), newest + 1)).toISOString(),
    head: (platform, runtime) => (doc.heads?.[platform] && Object.hasOwn(doc.heads[platform], runtime) ? doc.heads[platform][runtime] : undefined),
    setHead(platform, runtime, head) {
      doc.heads = { ...doc.heads, [platform]: { ...doc.heads?.[platform], [runtime]: head } };
    },
    setPolicy(change, issuedAt) {
      const next = { version: 1, channel: name, ...policy, ...change, issuedAt };
      for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
      // The app's own reading of it: one it would refuse is not signed.
      this.policy = parsePolicy(JSON.stringify(next));
      doc.policy = key.sign(next);
    },
    setApk(record) {
      this.apk = record;
      doc.apk = key.sign(record);
    },
    // uploads an immutable file, unless the server has it, and checks that
    // it is served whole: what is published next will send phones to it.
    async put(file) {
      const there = await served(at, file);
      if (!there) await call('PUT', file.key, file.bytes, file.type);
      if (!there && !(await served(at, file))) refuse(`${file.key} was uploaded, but ${at.origin}/${file.key} doesn't serve it. Nothing was published.`);
      return !there;
    },
    // commit is the one step phones see.
    async commit() {
      doc.noUpdate ??= key.sign({ type: 'noUpdateAvailable' });
      if ((await call('GET', objectKey)) !== before) refuse(`The ${name} channel changed meanwhile. Nothing was published: run it again.`);
      await call('PUT', objectKey, JSON.stringify(doc), 'application/json');
    },
  };
}

export const headTime = (head) => {
  const body = JSON.parse(head.body);
  return head.kind === 'rollback' ? body.parameters.commitTime : body.createdAt;
};

const served = async (at, file) => (await sizeOf(`${at.origin}/${file.key}`)) === file.bytes.length;

// sizeOf is how much the server has at url: undefined when nothing. Asked for
// as it is, since Cloudflare leaves the length out of what it would compress.
export async function sizeOf(url) {
  const res = await fetch(url, { method: 'HEAD', headers: { 'Accept-Encoding': 'identity' } });
  return res.ok ? Number(res.headers.get('content-length')) : undefined;
}

// asPhone asks the server what a phone would, for checking a publish.
export async function asPhone(at, channel, platform, runtime, publicKey) {
  const res = await fetch(`${at.origin}/manifest`, {
    headers: { 'expo-protocol-version': '1', 'expo-platform': platform, 'expo-runtime-version': runtime, 'expo-channel-name': channel, accept: 'multipart/mixed' },
  });
  if (!res.ok) refuse(`${at.origin}/manifest answered HTTP ${res.status}`);
  const text = await res.text();
  const [, head, body] = /^--\S+\r\n([\s\S]*?)\r\n\r\n([\s\S]*)\r\n--\S+--\r\n$/.exec(text) ?? [];
  const signature = /expo-signature: (.*)/.exec(head ?? '')?.[1]?.trim() ?? '';
  if (!body || !verified({ body, signature }, publicKey)) refuse(`${at.origin}/manifest answered something that isn't signed with this key`);
  return JSON.parse(body);
}
