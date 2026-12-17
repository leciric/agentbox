import assert from 'node:assert/strict';
import { test } from 'node:test';
import { displayName, offline, withoutMounted } from './agentName.ts';

const laptop = { id: 'm2', name: 'laptop', online: true };

test('a mounted agent shows its name without its computer', () => {
  assert.equal(displayName({ name: 'agent-7@m2', computer: laptop }), 'agent-7');
  assert.equal(displayName({ name: 'agent-7@m2' }), 'agent-7@m2');
  assert.equal(displayName({ name: 'agent-7', computer: laptop }), 'agent-7');
});

test('offline only when its computer says so', () => {
  assert.equal(offline({ computer: { ...laptop, online: false } }), true);
  assert.equal(offline({ computer: laptop }), false);
  assert.equal(offline({}), false);
});

test('remote agents that are mounted rows are not listed twice', () => {
  const remote = [
    { name: 'agent-7', machineId: 'connect:m2' },
    { name: 'agent-8', machineId: 'connect:m2' },
    { name: 'agent-7', machineId: 'hub:e1' },
  ];
  assert.deepEqual(
    withoutMounted(remote, [{ ref: 'shop/agent-7@m2' }], 'shop').map((a) => `${a.name} ${a.machineId}`),
    ['agent-8 connect:m2', 'agent-7 hub:e1'],
  );
});
