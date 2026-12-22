// The phone app's update server: it hands out what the publish script
// (mobile/scripts/updates.mjs) put in R2, and nothing else. It has no write
// endpoint and no key: everything a phone acts on was signed on the
// publisher's computer, and the phone checks it. Whoever took over this
// Worker or its bucket could withhold updates, but not make one.
//
//   GET /manifest      the Expo Updates protocol, version 1
//   GET /policy        what the phone must have to be used (?channel=)
//   GET /agentbox.apk  the channel's newest APK (?channel=)
//   GET /assets/<sha256>.<ext>, /apk/<sha256>.apk   files, by their content
//
// Everything that changes about a channel is one R2 object,
// channels/<channel>.json, written after the files it names: a publish is
// seen whole or not at all.

export interface Env {
  BUCKET: R2Bucket;
}

// Signed is a text and its signature, an expo-signature header's value. The
// text is served byte for byte: parsing and printing it again would break
// the signature.
export interface Signed {
  body: string;
  signature: string;
}

// Head is what a runtime version's phones are given: an update's manifest,
// or the directive to go back to what came in their APK.
export interface Head extends Signed {
  kind: 'update' | 'rollback';
  // the update's id, so a phone that has it isn't sent it again.
  id?: string;
}

// Channel is channels/<channel>.json. The script that writes it is
// mobile/scripts/updates/channel.mjs.
export interface Channel {
  version: 1;
  policy?: Signed;
  // The noUpdateAvailable directive: signed ahead, since the Worker can't.
  noUpdate?: Signed;
  // by platform, then runtime version.
  heads?: Partial<Record<string, Record<string, Head>>>;
  // The newest APK, as a signed ApkRecord.
  apk?: Signed;
}

const channelName = /^[a-z][a-z0-9-]{0,31}$/;
const immutable = 'public, max-age=31536000, immutable';

export default {
  fetch: (req: Request, env: Env): Promise<Response> => handle(req, env),
};

export async function handle(req: Request, env: Env): Promise<Response> {
  if (req.method !== 'GET' && req.method !== 'HEAD') return say(405, 'This server only serves files.', { Allow: 'GET, HEAD' });
  const { pathname, searchParams } = new URL(req.url);
  if (pathname === '/manifest') return manifest(req, env);
  if (pathname === '/policy') return policy(searchParams.get('channel') ?? 'production', env);
  if (pathname === '/agentbox.apk') return latestApk(searchParams.get('channel') ?? 'production', env);
  if (/^\/(assets\/[0-9a-f]{64}\.[a-z0-9]{1,8}|apk\/[0-9a-f]{64}\.apk)$/.test(pathname)) return file(req, pathname.slice(1), env);
  if (pathname === '/') return say(200, "AgentBox's phone app takes its updates from here.");
  return say(404, 'Not found.');
}

const say = (status: number, text: string, headers: Record<string, string> = {}) =>
  new Response(`${text}\n`, { status, headers: { 'Content-Type': 'text/plain; charset=utf-8', 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff', ...headers } });

async function channelOf(name: string, env: Env): Promise<Channel | null> {
  if (!channelName.test(name)) return null;
  const object = await env.BUCKET.get(`channels/${name}.json`);
  return object ? await object.json<Channel>() : null;
}

// Own properties only: a header may say "constructor".
const own = <T>(of: Partial<Record<string, T>> | undefined, key: string): T | undefined => (of && Object.hasOwn(of, key) ? of[key] : undefined);

// https://docs.expo.dev/technical-specs/expo-updates-1/
// It never sends expo-manifest-filters: that header isn't signed, and the
// app lets it overrule which of two updates is newer.
async function manifest(req: Request, env: Env): Promise<Response> {
  const header = (name: string) => req.headers.get(name) ?? '';
  if (header('expo-protocol-version') !== '1') return say(400, 'This server speaks version 1 of the Expo Updates protocol.');
  const platform = header('expo-platform');
  const runtime = header('expo-runtime-version');
  if (platform !== 'android' && platform !== 'ios') return say(400, 'expo-platform must be android or ios.');
  if (!runtime) return say(400, 'expo-runtime-version is missing.');

  const channel = await channelOf(header('expo-channel-name'), env);
  const head = own(own(channel?.heads, platform), runtime);
  if (head?.kind === 'rollback') return part('directive', head);
  if (head && head.id !== header('expo-current-update-id').toLowerCase()) return part('manifest', head);
  if (channel?.noUpdate) return part('directive', channel.noUpdate);
  // Nothing was ever published here, so there is no signed answer to give:
  // an empty one is the protocol's way to say there is no update.
  return new Response(null, { status: 204, headers: protocol });
}

const protocol = { 'expo-protocol-version': '1', 'expo-sfv-version': '0', 'Cache-Control': 'private, no-store' };

function part(name: 'manifest' | 'directive', signed: Signed): Response {
  const boundary = `agentbox-${crypto.randomUUID()}`;
  const body = [
    `--${boundary}`,
    `Content-Disposition: form-data; name="${name}"`,
    'Content-Type: application/json; charset=utf-8',
    `expo-signature: ${signed.signature}`,
    '',
    signed.body,
    `--${boundary}--`,
    '',
  ].join('\r\n');
  return new Response(body, { headers: { ...protocol, 'Content-Type': `multipart/mixed; boundary=${boundary}` } });
}

async function policy(name: string, env: Env): Promise<Response> {
  const signed = (await channelOf(name, env))?.policy;
  if (!signed) return new Response(null, { status: 204, headers: { 'Cache-Control': 'no-store' } });
  return Response.json({ body: signed.body, signature: signed.signature }, { headers: { 'Cache-Control': 'no-store' } });
}

// The one address to give people; the file behind it is immutable.
async function latestApk(name: string, env: Env): Promise<Response> {
  const signed = (await channelOf(name, env))?.apk;
  if (!signed) return say(404, 'No APK is published yet.');
  const { sha256 } = JSON.parse(signed.body) as { sha256: string };
  return new Response(null, { status: 302, headers: { Location: `/apk/${sha256}.apk`, 'Cache-Control': 'no-store' } });
}

async function file(req: Request, key: string, env: Env): Promise<Response> {
  const headers = new Headers({ 'Cache-Control': immutable, 'Accept-Ranges': 'bytes', 'X-Content-Type-Options': 'nosniff' });
  const describe = (object: R2Object) => {
    object.writeHttpMetadata(headers);
    headers.set('ETag', object.httpEtag);
    // R2 may have been told otherwise by whoever uploaded it.
    headers.set('Cache-Control', immutable);
    if (!key.startsWith('apk/')) return;
    headers.set('Content-Type', 'application/vnd.android.package-archive');
    headers.set('Content-Disposition', 'attachment; filename="agentbox.apk"');
  };
  if (req.method === 'HEAD') {
    const object = await env.BUCKET.head(key);
    if (!object) return say(404, 'Not found.');
    describe(object);
    headers.set('Content-Length', String(object.size));
    return new Response(null, { headers });
  }
  // A range lets a phone go on with an APK whose download was cut off.
  const ranged = req.headers.has('range');
  let object: R2ObjectBody | R2Object | null;
  try {
    object = await env.BUCKET.get(key, { onlyIf: req.headers, ...(ranged ? { range: req.headers } : {}) });
  } catch {
    return say(416, 'That part of the file is not there.');
  }
  if (!object) return say(404, 'Not found.');
  describe(object);
  if (!('body' in object)) return new Response(null, { status: 304, headers });
  if (!ranged || !object.range) return new Response(object.body, { headers });
  const range = object.range as { offset?: number; length?: number; suffix?: number };
  const start = range.suffix === undefined ? (range.offset ?? 0) : object.size - range.suffix;
  const length = range.suffix ?? range.length ?? object.size - start;
  headers.set('Content-Range', `bytes ${start}-${start + length - 1}/${object.size}`);
  return new Response(object.body, { status: 206, headers });
}
