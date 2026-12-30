import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { SavedComputer } from '../../shared/computers.ts';
import { opens, Registration, shownOver, tellOthers, type PushDeps, type PushState } from './pushRules.ts';

// A phone: what it was asked, and what came of registering.
function phone(over: Partial<PushDeps> = {}) {
  const did: string[] = [];
  const states: PushState[] = [];
  let device = 'apns-1';
  const deps: PushDeps = {
    channel: async () => did.push('channel'),
    granted: async (ask) => (did.push(ask ? 'ask' : 'look'), true),
    projectId: () => 'project',
    deviceToken: async () => {
      did.push('device');
      // As an iPhone does: every time it is asked, it tells it too.
      void r.rolled(device);
      return device;
    },
    expoToken: async (_, d) => `ExponentPushToken[${d}]`,
    register: async (token) => void did.push(token),
    ...over,
  };
  const r = new Registration(deps, (s) => states.push(s));
  return { r, did, states, roll: (d: string) => ((device = d), r.rolled(d)) };
}
const settled = () => new Promise((done) => setTimeout(done, 20));

test('registering makes the channel, asks, and gives the token, once', async () => {
  const p = phone();
  await p.r.run(true);
  await settled();
  assert.deepEqual(p.did, ['channel', 'ask', 'device', 'ExponentPushToken[apns-1]']);
  assert.deepEqual(p.states, [{ status: 'registered' }]);
});

test('a token that changes is registered, and one told again is not', async () => {
  const p = phone();
  await p.r.run(true);
  await p.roll('apns-1');
  assert.equal(p.did.length, 4);
  await p.roll('apns-2');
  await settled();
  assert.deepEqual(p.did.slice(4), ['channel', 'look', 'device', 'ExponentPushToken[apns-2]']);
});

test('registering is one at a time, and what is asked meanwhile is done once after', async () => {
  let at = 0;
  let most = 0;
  const p = phone({
    expoToken: async () => {
      most = Math.max(most, ++at);
      await settled();
      at--;
      return 'ExponentPushToken[x]';
    },
  });
  await Promise.all([p.r.run(false), p.r.run(true), p.r.run(false), p.r.run(false)]);
  assert.equal(most, 1);
  assert.deepEqual(p.did.filter((d) => d === 'ask' || d === 'look'), ['look', 'ask']);
});

test('refused, not set up, and failed are told apart, and it can be tried again', async () => {
  const refused = phone({ granted: async () => false });
  await refused.r.run(true);
  assert.deepEqual(refused.states, [{ status: 'denied' }]);
  assert.ok(!refused.did.includes('device'));

  const noProject = phone({ projectId: () => undefined });
  await noProject.r.run(true);
  assert.deepEqual(noProject.states, [{ status: 'unconfigured' }]);

  // An Android build made without google-services.json.
  const noFirebase = phone({ deviceToken: () => Promise.reject(new Error('Default FirebaseApp is not initialized in this process dev.useagentbox.mobile.')) });
  await noFirebase.r.run(true);
  assert.deepEqual(noFirebase.states, [{ status: 'unconfigured' }]);

  let off = true;
  const away = phone({ register: async () => { if (off) throw new Error('no answer'); } });
  await away.r.run(true);
  off = false;
  await away.r.run(false);
  assert.deepEqual(away.states, [{ status: 'failed', error: 'no answer' }, { status: 'registered' }]);
});

const computer = (key: string, extra?: Record<string, unknown>): SavedComputer => ({
  key, id: `id-${key}`, name: key, added: 1, extra,
  credentials: { qr: { token: `tok-${key}`, phone: `ph-${key}` } },
  routes: [
    { url: `https://${key}.lan`, kind: 'lan', learned: false, credential: 'qr' },
    { url: `https://${key}.tunnel`, kind: 'tunnel', learned: true, credential: 'qr' },
  ],
});
const both = [computer('work'), computer('home')];

test('a tap opens the computer the notification is from', () => {
  const data = { kind: 'finished', ref: 'web/agent-3' };
  assert.deepEqual(opens({ ...data, phone: 'ph-home' }, both, 'work'), { computer: 'home', target: '/chat/web/agent-3' });
  assert.deepEqual(opens({ ...data, phone: 'ph-home' }, both, null), { computer: 'home', target: '/chat/web/agent-3' });
  // Unpaired since: not the same project of another computer.
  assert.equal(opens({ ...data, phone: 'ph-gone' }, both, 'work'), undefined);
  // An older AgentBox names no phone.
  assert.deepEqual(opens(data, both, 'work'), { computer: 'work', target: '/chat/web/agent-3' });
  assert.equal(opens(data, both, null), undefined);
  assert.equal(opens({ kind: 'test', ref: '', phone: 'ph-work' }, both, 'work'), undefined);
});

test('only a notification about the very screen open is kept from showing', () => {
  const data = { kind: 'finished', ref: 'web/agent-3', phone: 'ph-work' };
  assert.equal(shownOver(data, both, 'work', '/chat/web/agent-3'), false);
  assert.equal(shownOver(data, both, 'work', '/'), true);
  // The same agent's name, on another computer.
  assert.equal(shownOver({ ...data, phone: 'ph-home' }, both, 'work', '/chat/web/agent-3'), true);
  assert.equal(shownOver({ ...data, outcome: '1' }, both, 'work', '/chat/web/agent-3'), true);
  assert.equal(shownOver({ kind: 'test', ref: '', phone: 'ph-work' }, both, 'work', '/settings'), true);
});

test('a new token is told to the computers that have an old one, over a route that proves itself', async () => {
  const calls: string[] = [];
  const all = [computer('old', { pushToken: 'A' }), computer('new', { pushToken: 'B' }), computer('never'), computer('off', { pushToken: 'A' })];
  const told = await tellOthers(
    all,
    'B',
    async (url, init) => {
      calls.push(`${init.method} ${url} ${init.headers.Authorization} ${init.body ?? ''}`);
      return { ok: true, status: 200, json: async () => ({ registered: true, kinds: ['finished'], quietFrom: 1, quietTo: 2 }) };
    },
    async (c, r) => c.key !== 'off' && r.kind === 'tunnel',
  );
  assert.deepEqual(told, ['old']);
  assert.deepEqual(calls, [
    'GET https://old.tunnel/lan/push Bearer tok-old ',
    'PUT https://old.tunnel/lan/push Bearer tok-old {"registered":true,"kinds":["finished"],"quietFrom":1,"quietTo":2,"token":"B"}',
  ]);
});
