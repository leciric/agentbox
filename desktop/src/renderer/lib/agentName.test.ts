import assert from 'node:assert/strict';
import { test } from 'node:test';
import { asRemote, awayAgents, awayRef, displayName, offline, withoutMounted } from './agentName.ts';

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

test('agents away are those of computers that are off, not of ones yet to be heard of', () => {
  const a = (name: string, reach: string) => ({ machine: 'pc', machineId: 'connect:m2', name, status: 'done', reach, updatedAt: '' });
  assert.deepEqual(awayAgents({ away: [a('agent-1', 'offline'), a('agent-2', 'unknown')] }).map((x) => x.name), ['agent-1']);
  assert.deepEqual(awayAgents(undefined), []);
});

test('an agent away opens by its mounted ref, one of the hub’s by none', () => {
  assert.equal(awayRef('shop', { name: 'agent-1', machineId: 'connect:m2' }), 'shop/agent-1@m2');
  assert.equal(awayRef('shop', { name: 'agent-1', machineId: 'env_2' }), undefined);
});

test('a mounted agent is removed by its name there', () => {
  assert.deepEqual(asRemote({ name: 'agent-7@m2', title: 'Dates', computer: laptop }), { machine: 'laptop', machineId: 'connect:m2', name: 'agent-7', title: 'Dates' });
  assert.equal(asRemote({ name: 'agent-7', title: '' }), undefined);
});
