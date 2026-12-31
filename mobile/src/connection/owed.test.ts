import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { SavedComputer } from '../shared/computers.ts';
import { OwedUnpairs } from './owed.ts';

const computer = (key: string): SavedComputer => ({
  key, id: key, name: key, added: 1, extra: { phones: {} },
  credentials: { qr: { token: `qr-${key}`, phone: 'p1' }, cx: { token: `cx-${key}`, phone: 'p2' } },
  routes: [
    { url: `https://${key}.lan`, kind: 'lan', learned: false, credential: 'qr' },
    { url: `https://${key}.connect`, kind: 'connect', learned: false, credential: 'cx' },
  ],
});

function setup() {
  const kept = new Map<string, string>();
  const kv = { get: async (k: string) => kept.get(k) ?? null, set: async (k: string, v: string) => void kept.set(k, v), remove: async (k: string) => void kept.delete(k) };
  const answers: Record<string, 'ready' | 'silent' | 'unauthorized' | 'refused'> = {};
  const told: string[] = [];
  const s = { now: 0, status: 204 };
  const owed = new OwedUnpairs({ kv, now: () => s.now, preflight: async (_, r) => ({ result: answers[r.url] ?? 'silent' }), unpair: async (origin, token) => (told.push(`${origin} ${token}`), s.status) });
  return { kept, answers, told, s, owed };
}

test('a computer that was off is told it lost this phone once it answers, by each pairing', async () => {
  const { owed, answers, told, kept } = setup();
  await owed.add(computer('home'));
  await owed.settle();
  assert.deepEqual(told, []);
  assert.equal(kept.size, 1);
  answers['https://home.lan'] = 'ready';
  answers['https://home.connect'] = 'ready';
  await owed.settle();
  assert.deepEqual(told.sort(), ['https://home.connect cx-home', 'https://home.lan qr-home']);
  assert.equal(kept.size, 0);
  await owed.settle();
  assert.equal(told.length, 2);
});

test('it is done once the computer no longer knows the phone, and never sends the token to another', async () => {
  const { owed, answers, told, kept } = setup();
  await owed.add(computer('home'));
  answers['https://home.lan'] = 'refused';
  answers['https://home.connect'] = 'unauthorized';
  await owed.settle();
  assert.equal(kept.size, 1);
  answers['https://home.lan'] = 'unauthorized';
  await owed.settle();
  assert.equal(kept.size, 0);
  assert.deepEqual(told, []);
});

test('one that failed is tried again, one gone for months is not, and none is lost', async () => {
  const { owed, answers, s, kept } = setup();
  await Promise.all([owed.add(computer('a')), owed.add(computer('b')), owed.settle()]);
  assert.equal(JSON.parse([...kept.values()][0]).length, 2);
  for (const r of ['lan', 'connect']) answers[`https://a.${r}`] = 'ready';
  s.status = 500;
  await owed.settle();
  assert.equal(JSON.parse([...kept.values()][0]).length, 2);
  s.status = 204;
  await owed.settle();
  assert.deepEqual(JSON.parse([...kept.values()][0]).map((o: { computer: SavedComputer }) => o.computer.key), ['b']);
  s.now = 91 * 86_400_000;
  await owed.settle();
  assert.equal(kept.size, 0);
});
