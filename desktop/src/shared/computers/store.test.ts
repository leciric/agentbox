// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { helloProof, type HelloDeps } from './hello.ts';
import { ConnectionRegistry } from './registry.ts';
import { ComputerStore, type KeyValue } from './store.ts';
import { fakeClock, nodeCrypto } from './testkit.ts';

function memory(): KeyValue & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    get: async (k) => data.get(k) ?? null,
    set: async (k, v) => {
      data.set(k, v);
    },
    remove: async (k) => {
      data.delete(k);
    },
  };
}

const cred = { token: 'tok', phone: 'p1' };

test('a pairing is saved, kept across a restart, with its reported routes learned', async () => {
  const kv = memory();
  const store = new ComputerStore(kv);
  await store.load();
  const c = await store.add({
    url: 'https://x.trycloudflare.com/#pair=abc',
    credential: cred,
    id: 'comp-1',
    name: 'studio',
    reported: [
      { kind: 'lan', url: 'http://192.168.1.20:7780' },
      { kind: 'tunnel', url: 'https://x.trycloudflare.com' },
    ],
  });
  assert.deepEqual(
    c.routes.map((r) => [r.kind, r.url, r.learned]),
    [
      ['tunnel', 'https://x.trycloudflare.com', false],
      ['lan', 'http://192.168.1.20:7780', true],
    ],
  );
  const again = new ComputerStore(kv);
  await again.load();
  assert.deepEqual(again.list(), [c]);
  assert.ok([...kv.data.keys()].every((k) => /^[A-Za-z0-9._]+$/.test(k)), 'keys the phone\'s secure storage takes');
});

test('the same computer paired again, or reached through Connect, is one computer', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const a = await store.add({ url: 'http://192.168.1.20:7780', credential: cred, id: 'comp-1' });
  const b = await store.add({ url: 'https://ab-1.useagentbox.dev', credential: { token: 't2', phone: 'p2' }, id: 'comp-1', connect: { machine: 'm1' } });
  assert.equal(store.list().length, 1);
  assert.equal(b.key, a.key);
  assert.deepEqual(b.routes.map((r) => r.kind), ['lan', 'connect']);
  assert.equal(b.routes[1].credential, 'phone:p2', 'each route keeps the credential it came with');
  assert.equal(store.byMachine('m1')?.key, a.key);
});

test('a pairing saved before IDs gets one from the first route that proves itself, merging into its twin', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const old = await store.add({ url: 'http://192.168.1.20:7780', credential: cred });
  const twin = await store.add({ url: 'https://ab-1.useagentbox.dev', credential: { token: 't2', phone: 'p2' }, id: 'comp-1' });
  assert.equal(store.list().length, 2);
  await store.proven(old.key, 'comp-1', 'studio');
  assert.equal(store.list().length, 1);
  assert.equal(store.get(old.key)?.key, twin.key, 'the old key finds the computer it became');
  assert.equal(store.get(old.key)?.routes.length, 2);
});

test('user-saved routes are never dropped by a report; removing one is the user\'s', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const c = await store.add({ url: 'http://192.168.1.20:7780', credential: cred, id: 'comp-1' });
  await store.addRoute(c.key, 'https://mine.example.com/');
  let now = await store.learn(c.key, [{ kind: 'lan', url: 'http://10.0.0.5:7780' }], 'http://192.168.1.20:7780');
  assert.deepEqual(now?.routes.map((r) => [r.url, r.learned]), [
    ['http://192.168.1.20:7780', false],
    ['https://mine.example.com', false],
    ['http://10.0.0.5:7780', true],
  ]);
  now = await store.learn(c.key, [], 'http://192.168.1.20:7780');
  assert.equal(now?.routes.length, 2);
  now = await store.removeRoute(c.key, 'https://mine.example.com');
  assert.equal(now?.routes.length, 1);
  await store.remove(c.key);
  assert.deepEqual(store.list(), []);
});

test('the registry has one supervisor per computer and learns its routes once connected', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const c = await store.add({ url: 'https://x.trycloudflare.com', credential: cred });
  const sessions: string[] = [];
  const deps: HelloDeps = {
    ...nodeCrypto,
    nonce: () => 'nonce-0123456789abcdef',
    fetch: async (url) => {
      const u = new URL(url);
      if (u.pathname === '/lan/hello') {
        const body = { id: 'comp-1', name: 'studio', proof: await helloProof(nodeCrypto, 'tok', 'comp-1', u.searchParams.get('nonce')!) };
        return { ok: true, status: 200, json: async () => body };
      }
      const body = { phone: { id: 'p1' }, computer: { id: 'comp-1', name: 'studio', routes: [{ kind: 'lan', url: 'http://192.168.1.20:7780' }, { kind: 'lan', url: 'http://100.101.102.103:7780' }] } };
      return { ok: true, status: 200, json: async () => body };
    },
  };
  const clock = fakeClock();
  const reg = new ConnectionRegistry(store, deps, {
    session: (_c, s) => sessions.push(s.phone.id),
    supervisor: { now: clock.now, setTimer: clock.setTimer, clearTimer: clock.clearTimer },
  });
  const s = reg.supervisor(c.key);
  assert.equal(reg.supervisor(c.key), s);
  s.start();
  await clock.advance(1);
  const saved = store.get(c.key);
  assert.equal(saved?.id, 'comp-1');
  assert.equal(saved?.name, 'studio');
  assert.deepEqual(saved?.routes.map((r) => r.kind), ['tunnel', 'lan', 'lan']);
  assert.deepEqual(sessions, ['p1']);
  // The tailnet address it learned is better: the next look switches to it.
  // The plain-http one isn't, for a credential paired over https: it never
  // goes there.
  await clock.advance(30_000);
  assert.equal(s.route?.url, 'http://100.101.102.103:7780');
  reg.release(c.key);
  assert.deepEqual(s.current, { phase: 'idle' });
});

test('pairing again replaces the old credential on every route that used it', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const c = await store.add({ url: 'https://ab-1.useagentbox.dev', credential: cred, id: 'comp-1', connect: { machine: 'm1' } });
  await store.learn(c.key, [{ kind: 'lan', url: 'http://192.168.1.20:7780' }], 'https://ab-1.useagentbox.dev');
  const again = await store.add({ url: 'https://ab-1.useagentbox.dev', credential: { token: 'new', phone: 'p9' }, connect: { machine: 'm1' } });
  assert.deepEqual(Object.keys(again.credentials), ['phone:p9']);
  assert.deepEqual(again.routes.map((r) => r.credential), ['phone:p9', 'phone:p9']);
});

test('a computer merged into its twin is found by its old key the moment it goes', async () => {
  const store = new ComputerStore(memory());
  await store.load();
  const old = await store.add({ url: 'https://a.trycloudflare.com', credential: cred });
  const twin = await store.add({ url: 'https://b.trycloudflare.com', credential: { token: 'tok2', phone: 'p2' }, id: 'comp-1' });
  // What is kept of a computer goes when it does: this must never look so.
  const seen: (string | undefined)[] = [];
  store.subscribe(() => seen.push(store.get(old.key)?.key));
  await store.proven(old.key, 'comp-1', 'studio');
  assert.ok(seen.length > 0);
  assert.ok(seen.every((k) => k === twin.key), `seen ${seen.join()}`);
});
