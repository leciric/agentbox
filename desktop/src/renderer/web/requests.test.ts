import assert from 'node:assert/strict';
import { test, type TestContext } from 'node:test';
import { quietFor, webRequests } from './requests.ts';

// hanging answers as fetch does over a dead connection: never, until given up.
const hanging = (t: TestContext) =>
  t.mock.method(globalThis, 'fetch', (_url: string, init?: RequestInit) => new Promise((_, reject) => init?.signal?.addEventListener('abort', () => reject(init.signal!.reason))));

test('a read on a dead connection is given up, and a change is not', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  hanging(t);
  const { send } = webRequests(() => 'unreachable');
  const read = assert.rejects(send('GET', '/x'), /unreachable/);
  let changed = false;
  void send('POST', '/x', {}).then(
    () => (changed = true),
    () => (changed = true),
  );
  t.mock.timers.tick(quietFor);
  await read;
  assert.equal(changed, false);
});

test('abandon gives up the reads under way at once', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  hanging(t);
  const { send, abandon } = webRequests(() => 'unreachable');
  const reads = [send('GET', '/a'), send('GET', '/b')].map((r) => assert.rejects(r, /unreachable/));
  abandon();
  await Promise.all(reads);
});

test('an answer that keeps arriving is read whole however long it takes, and one that stops is given up', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  let body!: ReadableStreamDefaultController<Uint8Array>;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    const stream = new ReadableStream<Uint8Array>({ start: (c) => void (body = c) });
    init.signal!.addEventListener('abort', () => body.error(init.signal!.reason));
    return new Response(stream, { status: 200, headers: { 'content-type': 'text/plain' } });
  });
  const settle = () => new Promise((resolve) => setImmediate(resolve));
  const { send } = webRequests(() => 'unreachable');
  const slow = send('GET', '/slow');
  await settle();
  // é, split between two chunks.
  for (const chunk of [[0x61, 0xc3], [0xa9], [0x62]]) {
    t.mock.timers.tick(quietFor - 1);
    body.enqueue(new Uint8Array(chunk));
    await settle();
  }
  body.close();
  assert.deepEqual(await slow, { status: 200, body: 'aéb', contentType: 'text/plain' });

  const cut = assert.rejects(send('GET', '/cut'), /unreachable/);
  await settle();
  body.enqueue(new Uint8Array([0x61]));
  await settle();
  t.mock.timers.tick(quietFor);
  await cut;
});
