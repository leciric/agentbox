// The publish script against an update server in memory: Cloudflare's R2 API
// writes a map, and the real Worker (mobile-updates/) serves it. What it
// publishes is read back with the app's own rules.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { beforeEach, test } from 'node:test';
import { handle } from '../../mobile-updates/src/index.ts';
import { readPolicy } from '../src/features/updates/policy.ts';
import { binaryRequired, judge, updateRequired } from '../src/features/updates/rules.ts';
import { verified } from '../src/features/updates/signature.ts';
import { metadata } from './updates/apk.mjs';
import { loadKey } from './updates/channel.mjs';
import { main } from './updates.mjs';

const dir = mkdtempSync(path.join(tmpdir(), 'updates-test-'));
for (const name of ['test', 'other']) {
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', `${dir}/${name}.key`, '-out', `${dir}/${name}.crt`, '-days', '30', '-subj', '/CN=test'], { stdio: 'ignore' });
}
const env = { AGENTBOX_MOBILE_UPDATES_KEY: `${dir}/test.key`, AGENTBOX_MOBILE_UPDATES_CERT: `${dir}/test.crt`, AGENTBOX_MOBILE_UPDATES_URL: 'https://updates.test/manifest', AGENTBOX_CLOUDFLARE_API: 'https://api.test', CLOUDFLARE_API_TOKEN: 'token' };
const { publicKey } = loadKey(env);
const pem = execFileSync('cat', [`${dir}/test.crt`], { encoding: 'utf8' });

const runtime = 'a'.repeat(40);
let files; // what is in R2
let log; // the writes, in order
let lose; // a key whose upload is lost, as one cut off would be
let inPlay; // whether the app is public in Google Play
let checkoutNow;

const bucket = {
  head: async (key) => (files.has(key) ? object(key) : null),
  get: async (key) => (files.has(key) ? { ...object(key), body: files.get(key), json: async () => JSON.parse(files.get(key)) } : null),
};
const object = (key) => ({ size: files.get(key).length, httpEtag: '"x"', writeHttpMetadata() {} });

globalThis.fetch = async (input, init = {}) => {
  const req = new Request(input, { ...init, ...(init.body ? { duplex: 'half' } : {}) });
  const url = new URL(req.url);
  if (url.host === 'updates.test') {
    const res = await handle(req, { BUCKET: bucket });
    // As Cloudflare does with what it would compress.
    if (req.headers.get('accept-encoding') !== 'identity') res.headers.delete('content-length');
    return res;
  }
  if (url.host === 'play.google.com') return new Response('', { status: inPlay ? 200 : 404 });
  if (url.host === 'apps.apple.com') return new Response('', { status: url.pathname.includes('gone') ? 404 : 200 });
  assert.equal(url.host, 'api.test');
  assert.equal(req.headers.get('authorization'), 'Bearer token');
  const key = url.pathname.split('/objects/')[1];
  if (req.method === 'GET') return files.has(key) ? new Response(files.get(key)) : new Response('no', { status: 404 });
  assert.equal(req.method, 'PUT');
  log.push(key);
  if (key !== lose) files.set(key, Buffer.from(await req.arrayBuffer()));
  return Response.json({ success: true });
};

beforeEach(() => {
  files = new Map();
  log = [];
  lose = undefined;
  inPlay = true;
  checkoutNow = {
    git: () => ({ commit: 'c'.repeat(40), dirty: false }),
    install() {},
    runtime: () => runtime,
    config: () => ({ name: 'AgentBox', scheme: 'agentbox' }),
    bundle: () => [{ ext: 'hbc', bytes: Buffer.from('bundle') }, { key: 'md5ofpicture', ext: 'png', bytes: Buffer.from('picture') }],
    apk: () => ({ package: 'dev.useagentbox.mobile', distribution: 'sideload', versionCode: 5, versionName: '1.0.0', signer: 'ks', runtime, updates: true, url: 'https://updates.test/manifest', channel: 'preview', certificate: pem }),
  };
});

const apkFile = `${dir}/app.apk`;
writeFileSync(apkFile, 'an apk');

async function run(line, over = {}) {
  const out = [];
  await main(typeof line === 'string' ? line.split(' ') : line, { env: { ...env, ...over }, say: (s) => out.push(s), from: checkoutNow });
  return out.join('\n');
}
const refuses = (line, why, over) => assert.rejects(run(line, over), (err) => (assert.match(err.message, why), true));

const phone = { platform: 'android', distribution: 'sideload', packageName: 'dev.useagentbox.mobile', channel: 'preview', runtime, build: 5, updateId: 'embedded', createdAt: '2020-01-01T00:00:00.000Z', embedded: true };
// asks the server as the app does: what it is offered, and the policy.
async function ask(running = phone) {
  const res = await fetch('https://updates.test/manifest', { headers: { 'expo-protocol-version': '1', 'expo-platform': running.platform, 'expo-runtime-version': running.runtime, 'expo-channel-name': running.channel, 'expo-current-update-id': running.updateId } });
  let offer = { kind: 'none' };
  let manifest;
  if (res.status === 200) {
    const [, head, body] = /^--\S+\r\n([\s\S]*?)\r\n\r\n([\s\S]*)\r\n--\S+--\r\n$/.exec(await res.text());
    assert.ok(verified({ body, signature: /expo-signature: (.*)/.exec(head)[1] }, publicKey), 'the app would refuse the signature');
    manifest = JSON.parse(body);
    if (manifest.type === 'rollBackToEmbedded') offer = { kind: 'rollback', commitTime: manifest.parameters.commitTime };
    else if (manifest.id) offer = { kind: 'update', id: manifest.id, createdAt: manifest.createdAt, runtime: manifest.runtimeVersion, channel: manifest.extra.agentbox.channel };
  }
  const answer = await fetch(`https://updates.test/policy?channel=${running.channel}`);
  const policy = answer.status === 204 ? undefined : readPolicy(await answer.json(), { publicKey, channel: running.channel });
  return { manifest, offer, policy, verdict: judge(offer, running, policy), must: updateRequired(policy, running), apk: binaryRequired(policy, running) };
}
const after = ({ manifest }) => ({ ...phone, updateId: manifest.id, createdAt: manifest.createdAt, embedded: false });

test('publish: files first, then one write that phones see', async () => {
  assert.equal((await ask()).verdict, 'none');
  await run(['publish', '--channel', 'preview', '-m', 'first']);
  assert.equal(log.length, 3);
  assert.equal(log.at(-1), 'channels/preview.json');
  const got = await ask();
  assert.equal(got.verdict, 'take');
  assert.equal(got.must, undefined);
  const { manifest } = got;
  assert.deepEqual(manifest.metadata, {});
  assert.equal(manifest.runtimeVersion, runtime);
  assert.equal(manifest.extra.expoClient.scheme, 'agentbox');
  assert.equal(manifest.launchAsset.contentType, 'application/javascript');
  // The name the bundle knows the asset by, and the hash the phone checks.
  assert.equal(manifest.assets[0].key, 'md5ofpicture');
  for (const a of [manifest.launchAsset, ...manifest.assets]) {
    const res = await fetch(a.url);
    assert.equal(res.status, 200);
    assert.equal(Buffer.from(a.hash, 'base64url').toString('hex'), /assets\/([0-9a-f]+)\./.exec(a.url)[1]);
  }
  // The phone that has it is told, signed, that there is nothing newer.
  assert.equal((await ask(after(got))).manifest.type, 'noUpdateAvailable');
  // Another channel and another runtime version see nothing of it.
  assert.equal((await ask({ ...phone, channel: 'production' })).verdict, 'none');
  assert.equal((await ask({ ...phone, runtime: 'b'.repeat(40) })).verdict, 'none');

  // The same files are not sent twice.
  log = [];
  await run(['publish', '--channel', 'preview', '-m', 'second']);
  assert.deepEqual(log, ['channels/preview.json']);
  assert.equal((await ask(after(got))).verdict, 'take');
});

test('a publish cut off on the way is never seen', async () => {
  await run(['publish', '--channel', 'preview', '-m', 'first']);
  const before = files.get('channels/preview.json');
  checkoutNow.bundle = () => [{ ext: 'hbc', bytes: Buffer.from('new bundle') }];
  const { publish } = { publish: ['publish', '--channel', 'preview', '-m', 'second'] };
  await run(publish.concat('--dry-run'));
  lose = 'assets/' + (await import('./updates/channel.mjs')).sha256(Buffer.from('new bundle')) + '.hbc';
  await refuses(publish, /Nothing was published/);
  assert.equal(files.get('channels/preview.json'), before);
});

test('--dry-run writes nothing, whatever the command', async () => {
  await run(`publish --channel preview -m first`);
  await run(`apk ${apkFile} --channel preview`);
  checkoutNow.apk = () => ({ package: 'dev.useagentbox.mobile', distribution: 'sideload', versionCode: 6, versionName: '1.0.1', signer: 'ks', runtime, updates: true, url: 'https://updates.test/manifest', channel: 'preview', certificate: pem });
  log = [];
  for (const line of ['publish -m x --force', 'rollback', 'policy set --min-update', 'policy set --min-version-code 5', `apk ${apkFile}`]) {
    assert.match(await run(`${line} --channel preview --dry-run`), /Dry run/);
  }
  assert.deepEqual(log, []);
});

test('--force requires what it publishes, and a newer update meets it', async () => {
  await run(['publish', '--channel', 'preview', '-m', 'first', '--force', '--notice-en', 'Take the first']);
  const got = await ask();
  assert.equal(got.policy.message['en-US'], 'Take the first');
  assert.equal(got.must.id, got.manifest.id);
  assert.equal(updateRequired(got.policy, after(got)), undefined);
  await run(`publish --channel preview -m second`);
  const next = await ask();
  assert.notEqual(next.manifest.id, got.manifest.id);
  assert.equal(updateRequired(next.policy, after(next)), undefined);
  assert.ok(next.must, 'a phone that never updated still must');
});

test('a requirement doesn’t say what the last one said', async () => {
  await run(['publish', '--channel', 'preview', '-m', 'first', '--force', '--notice-en', 'Take the first']);
  await run('publish --channel preview -m second --force');
  assert.equal((await ask()).policy.message, undefined);
});

test('a rollback names its runtime version in the policy, and lifts the requirement', async () => {
  await refuses('rollback --channel preview', /nothing to go back from/);
  await run(`publish --channel preview -m first --force`);
  const bad = after(await ask());
  await run('rollback --channel preview');
  const got = await ask(bad);
  assert.equal(got.offer.kind, 'rollback');
  assert.equal(got.verdict, 'take');
  assert.equal(got.must, undefined);
  assert.equal((await ask()).must, undefined);
  await refuses('rollback --channel preview', /already rolled back/);
  // An update published after it is newer than the rollback.
  await run(`publish --channel preview -m fixed`);
  assert.equal((await ask({ ...phone, createdAt: got.offer.commitTime })).verdict, 'take');
});

test('what is required must be there to get', async () => {
  await refuses('policy set --channel preview --min-version-code 5', /newest APK published on preview is none/);
  await refuses('policy set --channel preview --min-update', /No update is published/);
  await refuses('policy set --channel preview --min-build 3', /--store-url/);
  await refuses('policy set --channel preview --min-build 3 --store-url https://apps.apple.com/gone', /HTTP 404/);
  await run(`apk ${apkFile} --channel preview`);
  await refuses('policy set --channel preview --min-version-code 6', /is 5/);
  const apk = [...files.keys()].find((k) => k.startsWith('apk/'));
  const bytes = files.get(apk);
  files.delete(apk);
  await refuses('policy set --channel preview --min-version-code 5', /isn't being served/);
  files.set(apk, bytes);
  await run(['policy', 'set', '--channel', 'preview', '--min-version-code', '5', '--notice-pt', 'Instale já']);
  const old = { ...phone, build: 4 };
  const got = await ask(old);
  assert.equal(got.apk.url, `https://updates.test/${apk}`);
  assert.equal(got.policy.message['pt-BR'], 'Instale já');
  assert.equal((await ask()).apk, undefined);

  // The next APK is the one held-back phones are sent to.
  writeFileSync(`${dir}/next.apk`, 'the next apk');
  const { apk: now } = checkoutNow;
  checkoutNow.apk = () => ({ ...now(), versionCode: 6 });
  await run(`apk ${dir}/next.apk --channel preview`);
  assert.notEqual((await ask(old)).apk.url, got.apk.url);
  const stable = await fetch('https://updates.test/agentbox.apk?channel=preview');
  assert.equal(new URL(stable.headers.get('location'), 'https://updates.test').href, (await ask(old)).apk.url);

  await run('policy clear --channel preview');
  assert.equal((await ask(old)).apk, undefined);
});

test('a Google Play build has a requirement of its own, once Play has the app', async () => {
  inPlay = false;
  await refuses('policy set --channel preview --min-play-version-code 41', /isn't public in Google Play/);
  inPlay = true;
  await run('policy set --channel preview --min-play-version-code 41');
  const play = { ...phone, distribution: 'store', build: 40 };
  assert.deepEqual((await ask(play)).apk, { url: 'https://play.google.com/store/apps/details?id=dev.useagentbox.mobile' });
  assert.equal((await ask({ ...play, build: 41 })).apk, undefined);
  assert.equal((await ask()).apk, undefined);
  assert.match(await run('status --channel preview'), /Google Play build 41/);
  await run('policy clear --channel preview');
  assert.equal((await ask(play)).apk, undefined);
});

test('the app of the old ID is never sent to an APK that wouldn’t install over it', async () => {
  await run(`apk ${apkFile} --channel preview`);
  await run('policy set --channel preview --min-version-code 5');
  const { policy } = await ask();
  // All that dev.agentbox.mobile reads of a required APK is "android".
  assert.equal(policy.android, undefined);
  assert.equal(policy.sideload.packageName, 'dev.useagentbox.mobile');
  checkoutNow.apk = ((was) => () => ({ ...was(), package: 'dev.agentbox.mobile', versionCode: 9 }))(checkoutNow.apk);
  await refuses(`apk ${apkFile} --channel preview`, /is dev\.agentbox\.mobile/);
});

test('an APK phones couldn’t install or update is refused', async () => {
  const good = checkoutNow.apk();
  const cases = [
    [{ channel: 'production' }, /production channel/],
    [{ updates: false }, /no updates/],
    [{ runtime: '' }, /no updates/],
    [{ url: 'https://elsewhere.test/manifest' }, /elsewhere/],
    [{ certificate: 'other' }, /another signing key/],
    [{ package: 'com.example' }, /com.example/],
  ];
  cases.push([{ distribution: 'store' }, /store build/]);
  for (const [over, why] of cases) {
    checkoutNow.apk = () => ({ ...good, ...over });
    await refuses(`apk ${apkFile} --channel preview`, why);
  }
  checkoutNow.apk = () => good;
  await run(`apk ${apkFile} --channel preview`);
  await refuses(`apk ${apkFile} --channel preview`, /already has version code 5/);
  checkoutNow.apk = () => ({ ...good, versionCode: 6, signer: 'another keystore' });
  await refuses(`apk ${apkFile} --channel preview`, /another keystore/);
});

test('an update no published APK takes is said, and can’t be forced', async () => {
  await run(`apk ${apkFile} --channel preview`);
  checkoutNow.runtime = () => 'b'.repeat(40);
  assert.match(await run(`publish --channel preview -m native --dry-run`), /native code changed/);
  await refuses(`publish --channel preview -m native --force`, /reach nobody/);
});

test('it doesn’t sign what it can’t vouch for', async () => {
  await refuses('status --channel preview', /not the one of/, { AGENTBOX_MOBILE_UPDATES_KEY: `${dir}/other.key` });
  await refuses('status --channel preview', /Can't read the signing key/, { AGENTBOX_MOBILE_UPDATES_KEY: `${dir}/none.key` });
  await refuses('publish --channel preview -m x --notice-en y', /add --force/);
  await refuses('status', /--channel/);
  await refuses('status --channel preview', /CLOUDFLARE_API_TOKEN/, { CLOUDFLARE_API_TOKEN: '' });
  checkoutNow.git = () => ({ commit: 'c'.repeat(40), dirty: true });
  await refuses('publish --channel production -m x', /uncommitted/);

  // Somebody with the bucket, but not the key, wrote the channel.
  await run(`publish --channel preview -m first --force`);
  await run(`apk ${apkFile} --channel preview`);
  const good = files.get('channels/preview.json').toString();
  const forge = (change) => {
    const doc = JSON.parse(good);
    change(doc);
    files.set('channels/preview.json', Buffer.from(JSON.stringify(doc)));
  };
  forge((d) => (d.apk.body = d.apk.body.replace(/"sha256":"\w/, '"sha256":"0')));
  await refuses('policy set --channel preview --min-version-code 5', /APK record was not signed/);
  forge((d) => (d.policy.body = d.policy.body.replace('preview', 'production')));
  await refuses('policy clear --channel preview', /policy was not signed/);
  forge((d) => (d.heads.android[runtime].body += ' '));
  await refuses('policy set --channel preview --min-update', /was not signed/);
  // Another channel's, signed with the same key.
  forge(() => {});
  files.set('channels/production.json', files.get('channels/preview.json'));
  await refuses('policy clear --channel production', /preview channel/);
});

test('each policy is later than the last, though the clock went back', async () => {
  const now = Date.now;
  await run(`publish --channel preview -m first --force`);
  const first = await ask();
  Date.now = () => now() - 86_400_000;
  try {
    await run('policy clear --channel preview');
    const cleared = await ask();
    assert.ok(Date.parse(cleared.policy.issuedAt) > Date.parse(first.policy.issuedAt));
    await run(`publish --channel preview -m second`);
    assert.ok(Date.parse((await ask()).manifest.createdAt) > Date.parse(first.manifest.createdAt));
  } finally {
    Date.now = now;
  }
});

test('a manifest the build edited has the fingerprint it had before', () => {
  const { fileHookTransform: hook } = createRequire(import.meta.url)('../fingerprint.config.js');
  const file = { type: 'file', filePath: 'node_modules/x/android/src/main/AndroidManifest.xml' };
  const before = hook(file, Buffer.from('<manifest package="org.x" xmlns:android="http://a">\n<application android:name="y"/></manifest>'), false, 'utf8');
  assert.equal(before, hook(file, Buffer.from('<manifest  xmlns:android="http://a">\n<application android:name="y"/></manifest>'), false, 'utf8'));
  assert.match(before, /android:name="y"/);
  assert.equal(hook(file, null, true, 'utf8'), null);
  const other = Buffer.from('<manifest package="org.x">');
  assert.equal(hook({ type: 'file', filePath: 'a.kt' }, other, false, 'utf8'), other);
});

test('expo-updates’ settings are read from aapt2’s tree', () => {
  const line = (name, value) => `      E: meta-data (line=1)\n        A: http://schemas.android.com/apk/res/android:name(0x01010003)="expo.modules.updates.${name}" (Raw: "expo.modules.updates.${name}")\n        A: http://schemas.android.com/apk/res/android:value(0x01010024)=${value}\n`;
  const text = (s) => `"${s}" (Raw: "${s}")`;
  const own = '        A: http://schemas.android.com/apk/res/android:name(0x01010003)="dev.agentbox.distribution" (Raw: "dev.agentbox.distribution")\n        A: http://schemas.android.com/apk/res/android:value(0x01010024)="store" (Raw: "store")\n';
  const tree = own + line('ENABLED', 'true') + line('EXPO_UPDATE_URL', text('https://u.test/manifest')) + line('CODE_SIGNING_CERTIFICATE', text('-----BEGIN\nabc\n-----END')) + line('UPDATES_CONFIGURATION_REQUEST_HEADERS_KEY', text('{"expo-channel-name":"preview"}'));
  assert.deepEqual(metadata(tree), { distribution: 'store', updates: true, url: 'https://u.test/manifest', runtimeSetting: '', channel: 'preview', certificate: '-----BEGIN\nabc\n-----END' });
});
