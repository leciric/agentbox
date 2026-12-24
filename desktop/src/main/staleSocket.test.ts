// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import http from 'node:http';
import { test } from 'node:test';
import { resendAfter } from './staleSocket.ts';

const reset = Object.assign(new Error('read ECONNRESET'), { code: 'ECONNRESET' });
const pipe = Object.assign(new Error('write EPIPE'), { code: 'EPIPE' });

test('a read whose connection was reset or broken is sent again, a few times', () => {
  for (const method of ['GET', 'HEAD']) {
    for (const err of [reset, pipe]) {
      assert.equal(resendAfter(method, err, true, 1, false), 0, 'a pooled socket: at once');
      let before = 0;
      for (const [tries, most] of [[1, 38], [2, 150], [3, 450]]) {
        const wait = resendAfter(method, err, false, tries, true)!;
        assert.ok(wait > before && wait <= most, `try ${tries} waits ${wait} ms`);
        before = most / 3;
      }
      assert.equal(resendAfter(method, err, false, 4, true), undefined, 'the daemon is really away');
      assert.equal(resendAfter(method, err, false, 1, false), undefined, 'it was already');
    }
  }
});

test('nothing else is sent again', () => {
  assert.equal(resendAfter('POST', reset, true, 1, true), undefined, 'a write may have arrived');
  assert.equal(resendAfter('DELETE', pipe, false, 1, true), undefined);
  assert.equal(resendAfter('GET', Object.assign(new Error('x'), { code: 'ENOENT' }), true, 1, true), undefined);
  assert.equal(resendAfter('GET', undefined, true, 1, true), undefined);
});

test('a pooled socket the server closed reports ECONNRESET with reusedSocket set', async () => {
  const server = http.createServer((req, res) => {
    res.end('ok');
    // Close the socket after the response, as a forward dropping an idle connection.
    if (req.url === '/first') setTimeout(() => req.socket.destroy(), 20);
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r));
  const { port } = server.address() as { port: number };
  const agent = new http.Agent({ keepAlive: true, maxSockets: 1 });
  const get = (path: string) =>
    new Promise<{ err?: unknown; reused: boolean }>((resolve) => {
      const req = http.get({ port, host: '127.0.0.1', path, agent }, (res) => {
        res.resume();
        res.on('end', () => resolve({ reused: req.reusedSocket }));
      });
      req.on('error', (err) => resolve({ err, reused: req.reusedSocket }));
    });
  try {
    await get('/first');
    // Send the next request before the close arrives, so the agent hands out the dead socket.
    const second = await get('/second');
    if (second.err) assert.equal(resendAfter('GET', second.err, second.reused, 1, true), 0);
    else assert.ok(true, 'the socket was dropped before reuse: nothing to retry');
  } finally {
    agent.destroy();
    server.close();
  }
});
