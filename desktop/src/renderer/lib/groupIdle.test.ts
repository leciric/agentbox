import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fakeStorage, installStorage } from './localStore.testkit.ts';

let n = 0;
const fresh = (stored?: string, opts?: { throws?: boolean }) => {
  const s = fakeStorage(stored === undefined ? {} : { 'agentbox.v2.groupIdle': stored }, opts);
  installStorage(s);
  return import(`./groupIdle.ts?t=${n++}`).then((m: typeof import('./groupIdle.ts')) => ({ m, s }));
};

test('off by default, and for anything but "true"', async () => {
  assert.equal((await fresh()).m.groupIdle(), false);
  assert.equal((await fresh('1')).m.groupIdle(), false);
  assert.equal((await fresh('true')).m.groupIdle(), true);
});

test('a blocked store reads as off', async () => {
  assert.equal((await fresh(undefined, { throws: true })).m.groupIdle(), false);
});

test('setGroupIdle stores the choice and holds when storing fails', async () => {
  const { m, s } = await fresh();
  m.setGroupIdle(true);
  assert.equal(m.groupIdle(), true);
  assert.equal(s.data.get('agentbox.v2.groupIdle'), 'true');
  const blocked = (await fresh(undefined, { throws: true })).m;
  blocked.setGroupIdle(true);
  assert.equal(blocked.groupIdle(), true);
});
