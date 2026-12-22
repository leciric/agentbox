import { env } from 'cloudflare:test';
import { beforeEach, describe, expect, it } from 'vitest';
import { handle, type Channel } from '../src/index';

const origin = 'https://mobile-updates.test';
const runtime = 'a'.repeat(40);
const sha = 'b'.repeat(64);
const id = '0f8fad5b-d9cb-469f-a165-70867728950e';
// Spacing and an accent that parsing and printing again would not keep.
const body = `{ "id": "${id}",  "message": "atualização" }`;

const get = (path: string, headers: Record<string, string> = {}, method = 'GET') => handle(new Request(origin + path, { method, headers }), env);
const phone = (over: Record<string, string> = {}) => ({
  'expo-protocol-version': '1',
  'expo-platform': 'android',
  'expo-runtime-version': runtime,
  'expo-channel-name': 'preview',
  ...over,
});
const put = (name: string, channel: Partial<Channel>) => env.BUCKET.put(`channels/${name}.json`, JSON.stringify({ version: 1, ...channel }));

async function parts(res: Response) {
  const boundary = /boundary=(\S+)/.exec(res.headers.get('content-type') ?? '')![1]!;
  const text = new TextDecoder('utf-8').decode(await res.arrayBuffer());
  expect(text.endsWith(`\r\n--${boundary}--\r\n`)).toBe(true);
  return text
    .split(`--${boundary}`)
    .slice(1, -1)
    .map((p) => {
      const [head, ...rest] = p.slice(2).split('\r\n\r\n');
      return { head: head!, body: rest.join('\r\n\r\n').replace(/\r\n$/, '') };
    });
}

const update = { kind: 'update' as const, id, body, signature: 'sig="manifest", keyid="main", alg="rsa-v1_5-sha256"' };
const noUpdate = { body: '{"type":"noUpdateAvailable"}', signature: 'sig="none"' };

beforeEach(async () => {
  for (const o of (await env.BUCKET.list()).objects) await env.BUCKET.delete(o.key);
  await put('preview', { noUpdate, heads: { android: { [runtime]: update } } });
});

describe('/manifest', () => {
  it('gives the signed manifest byte for byte, uncached', async () => {
    const res = await get('/manifest', phone());
    expect(res.status).toBe(200);
    expect(res.headers.get('expo-protocol-version')).toBe('1');
    expect(res.headers.get('cache-control')).toContain('no-store');
    const [p, ...more] = await parts(res);
    expect(more).toEqual([]);
    expect(p!.head).toContain('name="manifest"');
    expect(p!.head).toContain(`expo-signature: ${update.signature}`);
    expect(p!.body).toBe(body);
  });

  it('never sends the unsigned header that overrules which update is newer', async () => {
    expect((await get('/manifest', phone())).headers.has('expo-manifest-filters')).toBe(false);
  });

  it('gives the signed noUpdateAvailable directive to a phone that has the update', async () => {
    const [p] = await parts(await get('/manifest', phone({ 'expo-current-update-id': id.toUpperCase() })));
    expect(p!.head).toContain('name="directive"');
    expect(p!.head).toContain('expo-signature: sig="none"');
    expect(p!.body).toBe(noUpdate.body);
  });

  it('keeps platforms, runtime versions and channels apart', async () => {
    for (const over of <Record<string, string>[]>[{ 'expo-platform': 'ios' }, { 'expo-runtime-version': 'c'.repeat(40) }, { 'expo-runtime-version': 'constructor' }]) {
      const [p] = await parts(await get('/manifest', phone(over)));
      expect(p!.body).toBe(noUpdate.body);
    }
    for (const name of ['production', 'nobody', '../preview', '']) {
      const res = await get('/manifest', phone({ 'expo-channel-name': name }));
      expect(res.status).toBe(204);
      expect(res.headers.get('expo-protocol-version')).toBe('1');
    }
  });

  it('gives the roll back directive', async () => {
    const rollback = { kind: 'rollback' as const, body: '{"type":"rollBackToEmbedded"}', signature: 'sig="back"' };
    await put('preview', { noUpdate, heads: { android: { [runtime]: rollback } } });
    const [p] = await parts(await get('/manifest', phone({ 'expo-current-update-id': id })));
    expect(p!.head).toContain('name="directive"');
    expect(p!.head).toContain('sig="back"');
    expect(p!.body).toBe(rollback.body);
  });

  it('refuses what is not the protocol it speaks', async () => {
    expect((await get('/manifest', phone({ 'expo-protocol-version': '0' }))).status).toBe(400);
    expect((await get('/manifest', phone({ 'expo-platform': 'web' }))).status).toBe(400);
    expect((await get('/manifest', phone({ 'expo-runtime-version': '' }))).status).toBe(400);
  });
});

describe('/policy', () => {
  it('is empty until one is published, by channel, and never cached', async () => {
    expect((await get('/policy')).status).toBe(204);
    await put('production', { policy: { body: '{"version":1}', signature: 'sig="p"' } });
    const res = await get('/policy');
    expect(await res.json()).toEqual({ body: '{"version":1}', signature: 'sig="p"' });
    expect(res.headers.get('cache-control')).toBe('no-store');
    expect((await get('/policy?channel=preview')).status).toBe(204);
  });
});

describe('files', () => {
  it('serves an asset as immutable, with its type', async () => {
    await env.BUCKET.put(`assets/${sha}.png`, 'picture', { httpMetadata: { contentType: 'image/png', cacheControl: 'no-store' } });
    const res = await get(`/assets/${sha}.png`);
    expect(res.headers.get('content-type')).toBe('image/png');
    expect(res.headers.get('cache-control')).toContain('immutable');
    expect(await res.text()).toBe('picture');
    expect((await get(`/assets/${sha}.png`, { 'if-none-match': res.headers.get('etag')! })).status).toBe(304);
  });

  it('sends the stable APK address to the newest APK, which downloads as a file, in parts too', async () => {
    expect((await get('/agentbox.apk')).status).toBe(404);
    await put('production', { apk: { body: JSON.stringify({ sha256: sha }), signature: 'sig="a"' } });
    const res = await get('/agentbox.apk');
    expect(res.status).toBe(302);
    expect(res.headers.get('cache-control')).toBe('no-store');
    const at = res.headers.get('location')!;
    expect(at).toBe(`/apk/${sha}.apk`);
    expect((await get(at)).status).toBe(404);

    await env.BUCKET.put(`apk/${sha}.apk`, '0123456789');
    const whole = await get(at);
    expect(whole.headers.get('content-type')).toBe('application/vnd.android.package-archive');
    expect(whole.headers.get('content-disposition')).toContain('agentbox.apk');
    expect(await whole.text()).toBe('0123456789');
    const head = await get(at, {}, 'HEAD');
    expect(head.headers.get('content-length')).toBe('10');
    for (const [range, text, says] of [['bytes=4-', '456789', 'bytes 4-9/10'], ['bytes=2-4', '234', 'bytes 2-4/10'], ['bytes=-3', '789', 'bytes 7-9/10']]) {
      const some = await get(at, { range: range! });
      expect(some.status).toBe(206);
      expect(some.headers.get('content-range')).toBe(says);
      expect(await some.text()).toBe(text);
    }
  });

  it('serves nothing else of the bucket', async () => {
    for (const path of ['/channels/preview.json', `/assets/${sha}`, '/assets/../channels/preview.json', `/apk/${sha}.png`]) {
      expect((await get(path)).status).toBe(404);
    }
  });
});

it('has no way to write', async () => {
  for (const method of ['POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS']) {
    for (const path of ['/manifest', '/policy', `/assets/${sha}.png`, '/channels/preview.json']) {
      expect((await get(path, {}, method)).status).toBe(405);
    }
  }
});
