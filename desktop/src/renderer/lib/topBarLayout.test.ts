import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fakeStorage, installStorage } from './localStore.testkit.ts';

let n = 0;
const fresh = (stored?: string, opts?: { throws?: boolean }) => {
  const s = fakeStorage(stored === undefined ? {} : { 'agentbox.topbar.detailed': stored }, opts);
  installStorage(s);
  return import(`./topBarLayout.ts?t=${n++}`).then((m: typeof import('./topBarLayout.ts')) => ({ m, s }));
};

test('the bubble is the default', async () => {
  assert.equal((await fresh()).m.topBarDetailed(), false);
});

test('"1" means the detailed strip, anything else the bubble', async () => {
  assert.equal((await fresh('1')).m.topBarDetailed(), true);
  assert.equal((await fresh('0')).m.topBarDetailed(), false);
  assert.equal((await fresh('true')).m.topBarDetailed(), false);
});

test('a blocked store reads as the bubble', async () => {
  assert.equal((await fresh(undefined, { throws: true })).m.topBarDetailed(), false);
});

test('setTopBarDetailed stores "1" or "0" and is read back', async () => {
  const { m, s } = await fresh();
  m.setTopBarDetailed(true);
  assert.equal(m.topBarDetailed(), true);
  assert.equal(s.data.get('agentbox.topbar.detailed'), '1');
  m.setTopBarDetailed(false);
  assert.equal(s.data.get('agentbox.topbar.detailed'), '0');
});

test('setTopBarDetailed holds for the session when storing fails', async () => {
  const { m } = await fresh(undefined, { throws: true });
  m.setTopBarDetailed(true);
  assert.equal(m.topBarDetailed(), true);
});
