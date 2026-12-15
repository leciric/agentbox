// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { helloProof, preflight, type HelloDeps } from './hello.ts';
import { computer, nodeCrypto, route } from './testkit.ts';

type Answer = { status: number; body?: unknown } | 'down';

// deps answers each URL path as told, and records what was sent.
function deps(answers: Record<string, Answer | ((url: URL) => Answer)>) {
  const sent: { url: string; headers?: Record<string, string> }[] = [];
  const d: HelloDeps = {
    ...nodeCrypto,
    nonce: () => 'nonce-0123456789abcdef',
    fetch: async (url, init) => {
      sent.push({ url, headers: init?.headers });
      const u = new URL(url);
      const a = answers[u.pathname];
      const answer = typeof a === 'function' ? a(u) : a;
      if (!answer || answer === 'down') throw new Error('connection refused');
      return { ok: answer.status < 300, status: answer.status, json: async () => answer.body };
    },
  };
  return { d, sent };
}

const proof = (id: string, nonce: string) => helloProof(nodeCrypto, 'tok', id, nonce);

test('a route that proves it is the computer that paired us is ready, and was never sent the token', async () => {
  const { d, sent } = deps({});
  d.fetch = (async (url: string, init?: { headers?: Record<string, string> }) => {
    sent.push({ url, headers: init?.headers });
    const u = new URL(url);
    assert.equal(u.searchParams.get('phone'), 'p1');
    return { ok: true, status: 200, json: async () => ({ id: 'comp-1', name: 'studio', proof: await proof('comp-1', u.searchParams.get('nonce')!) }) };
  }) as HelloDeps['fetch'];
  const p = await preflight(d, computer([route('http://192.168.1.20:7780', 'lan', true)]), route('http://192.168.1.20:7780', 'lan', true));
  assert.deepEqual(p, { result: 'ready', id: 'comp-1', name: 'studio' });
  assert.ok(sent.every((s) => !JSON.stringify(s).includes('tok')), 'the token went nowhere');
});

test('another computer at a route is refused, with no credential sent', async () => {
  const r = route('http://192.168.1.20:7780', 'lan', true);
  const { d, sent } = deps({ '/lan/hello': { status: 200, body: { id: 'someone-else', name: 'x', proof: 'abc' } } });
  assert.equal((await preflight(d, computer([r]), r)).result, 'refused');
  assert.equal(sent.length, 1);
  assert.equal(sent[0].headers, undefined);
});

test('a wrong proof is refused: it answers with our ID but did not pair us', async () => {
  const r = route('http://192.168.1.20:7780', 'lan', true);
  const { d } = deps({ '/lan/hello': { status: 200, body: { id: 'comp-1', name: 'x', proof: 'forged' } } });
  assert.equal((await preflight(d, computer([r]), r)).result, 'refused');
});

test('our computer with no proof no longer knows us', async () => {
  const r = route('http://192.168.1.20:7780', 'lan');
  const { d } = deps({ '/lan/hello': { status: 200, body: { id: 'comp-1', name: 'x' } } });
  assert.equal((await preflight(d, computer([r]), r)).result, 'unauthorized');
  // A pairing saved before IDs: a learned route with no proof is someone else.
  const learned = route('http://10.0.0.9:7780', 'lan', true);
  assert.equal((await preflight(d, computer([learned], ''), learned)).result, 'refused');
});

test('nothing answering, or an error, is silent', async () => {
  const r = route('http://192.168.1.20:7780', 'lan');
  assert.equal((await preflight(deps({ '/lan/hello': 'down' }).d, computer([r]), r)).result, 'silent');
  assert.equal((await preflight(deps({ '/lan/hello': { status: 503 } }).d, computer([r]), r)).result, 'silent');
});

test('a computer too old to say hello is checked with its session on the route paired over only', async () => {
  const saved = route('http://192.168.1.20:7780', 'lan');
  const learned = route('http://10.0.0.9:7780', 'lan', true);
  const c = computer([saved, learned], '');
  const ok = deps({ '/lan/hello': { status: 404 }, '/lan/session': { status: 200, body: {} } });
  assert.deepEqual(await preflight(ok.d, c, saved), { result: 'ready', id: '', name: 'studio' });
  assert.equal(ok.sent[1].headers?.Authorization, 'Bearer tok');
  assert.equal((await preflight(ok.d, c, learned)).result, 'refused');
  const gone = deps({ '/lan/hello': { status: 404 }, '/lan/session': { status: 401 } });
  assert.equal((await preflight(gone.d, c, saved)).result, 'unauthorized');
});

test('the proof is what the daemon makes (api.HelloProof)', async () => {
  // internal/daemon/computer_test.go checks the Go side against the same formula.
  const p = await helloProof(nodeCrypto, 'tok', 'comp-1', 'n');
  const { createHash, createHmac } = await import('node:crypto');
  const key = createHash('sha256').update('tok').digest('hex');
  assert.equal(p, createHmac('sha256', key).update('agentbox-hello\ncomp-1\nn').digest('hex'));
  assert.equal(p, 'a7c0ad5315747f2c3d9e03cd369e811aa1999c8671f30c5b12535ef24638b569', 'internal/daemon/computer_test.go, TestHelloProofVector');
});
