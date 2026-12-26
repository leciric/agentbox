import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { memoryGoes } from '../../shared/machine.ts';
import { barWidth, loadTone, machineAgents } from './machine.ts';

const agent = (ref: string, memory: number, more: Partial<T.MemoryUsageAgent> = {}) => ({ ref, memory, state: 'running', swap: 0, ...more }) as T.MemoryUsageAgent;

test('the agents holding the most memory come first, each with its CPU once measured', () => {
  const memory = { agents: [agent('web/a', 1), agent('web/b', 5, { title: 'Big', state: 'paused' }), agent('web/off', 0)] } as T.MemoryUsage;
  const cpu = { agents: [{ ref: 'web/a', cpu: 12 }] } as T.CPUUsage;
  assert.deepEqual(machineAgents(memory, cpu), [
    { ref: 'web/b', title: 'Big', paused: true, memory: 5, cpu: undefined },
    { ref: 'web/a', title: 'a', paused: false, memory: 1, cpu: 12 },
  ]);
  assert.equal(machineAgents(memory, undefined)[1].cpu, undefined);
});

test('a meter warns as it fills, and stays in its bar', () => {
  assert.deepEqual([0.5, 0.75, 0.95].map(loadTone), ['ok', 'warn', 'high']);
  assert.deepEqual([barWidth(0), barWidth(0.5), barWidth(3), barWidth(Number.NaN)], ['2%', '50%', '100%', '2%']);
});

test('where the memory goes adds up to what is used, and says nothing unmeasured', () => {
  const usage = { used: 15, agentsUsed: 5, leads: 4, agentbox: 3, kernel: 1, zram: { realBytes: 2, swapBytes: 9 } } as T.MemoryUsage;
  assert.equal(memoryGoes(usage).reduce((n, r) => n + r.bytes, 0), 15);
  assert.deepEqual(memoryGoes({ ...usage, zram: undefined }).map((r) => r.key), ['agents', 'leads', 'agentbox', 'kernel']);
  assert.deepEqual(memoryGoes({ ...usage, used: 0 }), []);
});
