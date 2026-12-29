import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { machineRun, resumeMachine, startAutoMachine } from './machineRun.ts';

// The main process, as preload's hostSetup.
let granted: boolean;
let last: { state: 'running' | 'failed' | 'done'; since: number; output: string } | null;
let runs: number;
let settle: { resolve: () => void; reject: (err: Error) => void };
const outputs = new Set<(text: string) => void>();
const say = (text: string) => outputs.forEach((fn) => fn(text));
const hostSetup = {
  run: async () => void runs++,
  startAuto: async () => {
    if (granted) last = { state: 'running', since: 1, output: '> agentbox wsl init\n' };
    return granted;
  },
  lastRun: async () => last,
  followRun: () => new Promise<void>((resolve, reject) => (settle = { resolve, reject })),
  onOutput: (fn: (text: string) => void) => {
    outputs.add(fn);
    return () => outputs.delete(fn);
  },
};
(globalThis as Record<string, unknown>).window = { agentbox: { hostSetup } };
const tick = () => new Promise((r) => setTimeout(r, 5));

beforeEach(() => {
  granted = true;
  last = null;
  runs = 0;
});

test('a window that was not granted the setup shows none', async () => {
  granted = false;
  await startAutoMachine();
  assert.equal(machineRun().state, 'idle');
  assert.equal(outputs.size, 0);
});

test('after a reload, a run that failed is picked up with its error and output', async () => {
  last = { state: 'failed', since: 1, output: '> agentbox wsl init\n==> Downloading\n' };
  const run = resumeMachine();
  await tick();
  settle.reject(new Error("Error invoking remote method 'hostsetup:follow-run': Error: connection reset"));
  await run;
  assert.equal(machineRun().state, 'failed');
  assert.equal(machineRun().error, 'connection reset');
  assert.deepEqual(machineRun().lines.filter(Boolean), ['> agentbox wsl init', '==> Downloading']);
  assert.equal(runs, 0);

  // Once shown, it isn't picked up again: it would go round until the status is read.
  const shown = machineRun();
  await resumeMachine();
  assert.equal(machineRun(), shown);
});

test('nothing to pick up: no run, or one that worked', async () => {
  const before = machineRun();
  await resumeMachine();
  last = { state: 'done', since: 1, output: '' };
  await resumeMachine();
  assert.equal(machineRun(), before);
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
  let read = () => {};
  const run = startAutoMachine(() => {
    said++;
    return new Promise<void>((resolve) => (read = resolve));
  });
  await tick();
  settle.resolve();
  await run;
  assert.equal(machineRun().state, 'done');
  assert.equal(said, 1);
  // Checked only once the status has been read again.
  await tick();
  assert.equal(machineRun().checked, undefined);
  read();
  await tick();
  assert.equal(machineRun().checked, true);
});
