// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { LeadName, type Agent } from '../../shared/api.ts';
import { runningRefs } from './projectStop.ts';

const agent = (project: string, name: string, state: string) => ({ ref: `${project}/${name}`, project, name, state }) as Agent;

test('runningRefs: only the project\'s running agents, never its lead', () => {
  const agents = [
    agent('a', 'one', 'running'),
    agent('a', 'two', 'paused'),
    agent('a', 'three', 'stopped'),
    agent('a', LeadName, 'running'),
    agent('b', 'four', 'running'),
  ];
  assert.deepEqual(runningRefs(agents, 'a'), ['a/one']);
  assert.deepEqual(runningRefs(agents, 'b'), ['b/four']);
  assert.deepEqual(runningRefs(agents, 'c'), []);
});
