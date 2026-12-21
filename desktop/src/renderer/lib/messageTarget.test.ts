import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fakeStorage, installStorage } from './localStore.testkit.ts';
import { chooseTarget, resetTargetsForTest } from './messageTarget.ts';

const key = 'agentbox.composer.target';

test('choosing a target stores it by chat ref, leaving the others', () => {
  const s = fakeStorage({ [key]: JSON.stringify({ other: 'z' }) });
  installStorage(s);
  resetTargetsForTest(s);
  chooseTarget('chat1', 'agent-a');
  assert.deepEqual(JSON.parse(s.data.get(key) as string), { other: 'z', chat1: 'agent-a' });
});

test('choosing none sends the composer back to its lead', () => {
  const s = fakeStorage({ [key]: JSON.stringify({ chat1: 'agent-a', other: 'z' }) });
  installStorage(s);
  resetTargetsForTest(s);
  chooseTarget('chat1', undefined);
  assert.deepEqual(JSON.parse(s.data.get(key) as string), { other: 'z' });
});

test('choosing what is already chosen stores nothing and tells no one', () => {
  const s = fakeStorage({ [key]: JSON.stringify({ chat1: 'agent-a' }) });
  installStorage(s);
  resetTargetsForTest(s);
  let writes = 0;
  const set = s.setItem;
  s.setItem = (k, v) => (writes++, set(k, v));
  chooseTarget('chat1', 'agent-a');
  chooseTarget('unset', undefined);
  assert.equal(writes, 0);
});

test('stored garbage reads as nothing chosen', () => {
  for (const raw of ['{bad', 'null', '"str"', '']) {
    const s = fakeStorage({ [key]: raw });
    installStorage(s);
    resetTargetsForTest(s);
    chooseTarget('c', 'a');
    assert.deepEqual(JSON.parse(s.data.get(key) as string), { c: 'a' }, raw);
  }
});

test('a store that refuses writes still lets the choice stand', () => {
  const s = fakeStorage({}, { throws: true });
  installStorage(s);
  resetTargetsForTest(s);
  assert.doesNotThrow(() => chooseTarget('c', 'a'));
});
