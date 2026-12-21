import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fakeStorage, installStorage } from './localStore.testkit.ts';

const key = 'agentbox.v2.projects';
let n = 0;
// Each test loads its own copy: the module reads storage once and keeps it.
const fresh = (stored?: unknown, opts?: { throws?: boolean }) => {
  const s = fakeStorage(stored === undefined ? {} : { [key]: typeof stored === 'string' ? stored : JSON.stringify(stored) }, opts);
  installStorage(s);
  return import(`./v2Projects.ts?t=${n++}`).then((m: typeof import('./v2Projects.ts')) => ({ m, s }));
};

test('nothing stored reads as no pins, Hidden closed and no filters', async () => {
  const { m } = await fresh();
  assert.deepEqual(m.v2Projects(), { pins: [], hiddenOpen: false, st: [], projects: [] });
});

test('stored values are read, dropping what is of the wrong type', async () => {
  const { m } = await fresh({ pins: ['a', 3, 'b'], hiddenOpen: true, st: ['needs', 'bogus', 'done'], projects: 'x' });
  assert.deepEqual(m.v2Projects(), { pins: ['a', 'b'], hiddenOpen: true, st: ['needs', 'done'], projects: [] });
});

test('hiddenOpen is only true for true', async () => {
  const { m } = await fresh({ hiddenOpen: 'yes' });
  assert.equal(m.v2Projects().hiddenOpen, false);
});

test('garbage or a blocked store reads as the empty state', async () => {
  assert.deepEqual((await fresh('{not json')).m.v2Projects().pins, []);
  assert.deepEqual((await fresh(undefined, { throws: true })).m.v2Projects(), { pins: [], hiddenOpen: false, st: [], projects: [] });
});

test('setters merge into the state, store it and keep the rest', async () => {
  const { m, s } = await fresh({ pins: ['a'] });
  m.setHiddenOpen(true);
  m.setFilterChoice(['review'], ['p']);
  m.setPins(['b', 'a']);
  const want = { pins: ['b', 'a'], hiddenOpen: true, st: ['review'], projects: ['p'] };
  assert.deepEqual(m.v2Projects(), want);
  assert.deepEqual(JSON.parse(s.data.get(key) as string), want);
});

test('a setter still works when storing fails', async () => {
  const { m } = await fresh(undefined, { throws: true });
  m.setPins(['x']);
  assert.deepEqual(m.v2Projects().pins, ['x']);
});
