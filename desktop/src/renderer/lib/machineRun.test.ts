import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { machineRun, startAutoMachine } from './machineRun.ts';

// The main process, as preload's hostSetup.
let granted: boolean;
let runs: number;
let settle: { resolve: () => void; reject: (err: Error) => void };
const outputs = new Set<(text: string) => void>();
const say = (text: string) => outputs.forEach((fn) => fn(text));
const hostSetup = {
  run: async () => void runs++,
  startAuto: async () => {
    if (granted) say('> agentbox wsl init\n');
    return granted;
  },
  followAuto: () => new Promise<void>((resolve, reject) => (settle = { resolve, reject })),
  onOutput: (fn: (text: string) => void) => {
    outputs.add(fn);
    return () => outputs.delete(fn);
  },
};
(globalThis as Record<string, unknown>).window = { agentbox: { hostSetup } };
const tick = () => new Promise((r) => setTimeout(r, 5));

beforeEach(() => {
  granted = true;
  runs = 0;
});

test('a window that was not granted the setup shows none', async () => {
  granted = false;
  await startAutoMachine();
  assert.equal(machineRun().state, 'idle');
  assert.equal(outputs.size, 0);
});

test('a granted one follows it from its first line, and never starts one', async () => {
  const run = startAutoMachine();
  await tick();
  say('==> WSL 2.4.13.0\n');
  assert.equal(machineRun().state, 'running');
  assert.deepEqual(machineRun().lines.filter(Boolean), ['> agentbox wsl init', '==> WSL 2.4.13.0']);
  settle.reject(new Error('no network'));
  await run;
  assert.equal(machineRun().state, 'failed');
  assert.equal(machineRun().error, 'no network');
  assert.equal(runs, 0);
  assert.equal(outputs.size, 0);
});

test('one that works says so', async () => {
  let said = 0;
  const run = startAutoMachine(() => said++);
  await tick();
  settle.resolve();
  await run;
  assert.equal(machineRun().state, 'done');
  assert.equal(said, 1);
});
