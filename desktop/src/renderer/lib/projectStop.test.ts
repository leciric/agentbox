// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { LeadName, type Agent } from '../../shared/api.ts';
import { runningRefs, stopFailures } from './projectStop.ts';

const agent = (project: string, name: string, state: string) => ({ ref: `${project}/${name}`, project, name, state }) as Agent;

test('runningRefs: only the project\'s running and paused agents, never its lead', () => {
  const agents = [
    agent('a', 'one', 'running'),
    agent('a', 'two', 'paused'),
    agent('a', 'three', 'stopped'),
    agent('a', LeadName, 'running'),
    agent('b', 'four', 'running'),
  ];
  assert.deepEqual(runningRefs(agents, 'a'), ['a/one', 'a/two']);
  assert.deepEqual(runningRefs(agents, 'b'), ['b/four']);
  assert.deepEqual(runningRefs(agents, 'c'), []);
});

const job = (status: string, error = '', result?: unknown) => ({ status, error, result }) as Parameters<typeof stopFailures>[0];

test('stopFailures: a partial stop lists each agent that did not stop', () => {
  const failed = [{ ref: 'a/one', error: 'busy' }, { ref: 'a/two', title: 'Two', error: 'timeout' }];
  assert.deepEqual(stopFailures(job('succeeded', '', { stopped: [], failed }), ['a/one', 'a/two', 'a/three'], 'x'), failed);
  assert.deepEqual(stopFailures(job('failed', 'boom', { stopped: [], failed }), ['a/one', 'a/two'], 'x'), failed);
});

test('stopFailures: a clean stop has none; a job that failed whole fails every agent', () => {
  assert.deepEqual(stopFailures(job('succeeded', '', { stopped: [] }), ['a/one'], 'x'), []);
  assert.deepEqual(stopFailures(job('failed', 'boom'), ['a/one', 'a/two'], 'x'), [{ ref: 'a/one', error: 'boom' }, { ref: 'a/two', error: 'boom' }]);
  assert.deepEqual(stopFailures(job('failed', ''), ['a/one'], 'fallback'), [{ ref: 'a/one', error: 'fallback' }]);
});
