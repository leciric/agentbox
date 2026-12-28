// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { ConnectionState, HostSetupStatus } from '../../preload';
import { resumesWSLSetup, setupCard, startsWSLSetup, wslSetupPending } from './setup.ts';

const windowsBeforeSetup: HostSetupStatus = {
  pkexec: null,
  user: 'leandro',
  running: false,
  resizing: false,
  vm: null,
  wsl: { wsl: '2.4.13.0', name: 'AgentBox', user: '', exists: false, problem: "AgentBox's WSL distro isn't set up: run agentbox wsl init" },
};

test('the WSL card stays up through every retry before the distro exists', () => {
  const error = "the AgentBox daemon isn't running";
  // What the app sees until the distro is set up: every attempt fails. The
  // main process used to report "connecting" before each one, too.
  const states: ConnectionState[] = [
    { state: 'connecting' },
    { state: 'disconnected', error },
    { state: 'connecting', error },
    { state: 'disconnected', error },
    { state: 'connecting', error },
  ];
  for (const connection of states) {
    assert.deepEqual(setupCard(connection, windowsBeforeSetup), { kind: 'wsl', wsl: windowsBeforeSetup.wsl }, connection.state);
  }
});

test('no card once the daemon answers, or before the status does', () => {
  assert.equal(setupCard({ state: 'connected' }, windowsBeforeSetup), null);
  assert.equal(setupCard({ state: 'disconnected', error: 'x' }, undefined), null);
  assert.equal(setupCard({ state: 'disconnected', error: 'x' }, { ...windowsBeforeSetup, wsl: { ...windowsBeforeSetup.wsl!, problem: undefined } }), null);
});

test("a Mac's VM comes first", () => {
  const vm = { lima: '/opt/homebrew/bin/limactl', name: 'agentbox', exists: false, problem: "AgentBox's Linux VM isn't set up" };
  assert.deepEqual(setupCard({ state: 'connecting' }, { ...windowsBeforeSetup, vm, wsl: null }), { kind: 'vm', vm });
});

test("a Mac's VM being remade with krunkit is no VM to set up", () => {
  const vm = { lima: '/opt/homebrew/bin/limactl', name: 'agentbox', exists: false, problem: "AgentBox's Linux VM isn't set up" };
  assert.equal(setupCard({ state: 'disconnected', error: 'x' }, { ...windowsBeforeSetup, vm, wsl: null, remaking: true }), null);
});

const linux = { mode: 'vm' as const, kvm: true, cores: 16, memory: 32 * 1024 ** 3, defaultCpus: 8, defaultMemoryCap: 24 * 1024 ** 3 };
const linuxBeforeSetup: HostSetupStatus = {
  pkexec: '/usr/bin/pkexec',
  user: 'leandro',
  running: false,
  resizing: false,
  vm: null,
  wsl: null,
  linux,
  chv: { mode: 'vm', driver: 'cloud-hypervisor', name: 'agentbox', state: 'missing', since: '0001-01-01T00:00:00Z', problem: "AgentBox's Linux VM isn't set up: run agentbox vm init", memory: { min: 0, cap: 0, granted: 0, used: 0 }, disk: { size: 0, used: 0 } } as unknown as HostSetupStatus['chv'],
};

test('a Linux machine before vm init gets the VM to set up, and nothing else to choose', () => {
  for (const connection of [{ state: 'connecting' }, { state: 'disconnected', error: "AgentBox's Linux VM isn't set up" }] as ConnectionState[]) {
    assert.deepEqual(setupCard(connection, linuxBeforeSetup), { kind: 'linux', linux }, connection.state);
  }
  // Without /dev/kvm it is the same card, which says what's missing.
  const nokvm = { ...linux, kvm: false };
  assert.deepEqual(setupCard({ state: 'connecting' }, { ...linuxBeforeSetup, linux: nokvm }), { kind: 'linux', linux: nokvm });
});

test("no Linux card once the VM is made, or on a machine that runs AgentBox itself", () => {
  assert.equal(setupCard({ state: 'connected' }, linuxBeforeSetup), null);
  // A VM that's made but off is started by the app, not set up again.
  assert.equal(setupCard({ state: 'disconnected', error: 'x' }, { ...linuxBeforeSetup, chv: { ...linuxBeforeSetup.chv!, state: 'off' } }), null);
  // A host-mode installation's daemon is its own: the move is offered once it answers.
  assert.equal(setupCard({ state: 'disconnected', error: 'x' }, { ...linuxBeforeSetup, linux: { ...linux, mode: 'host' }, chv: null }), null);
});

test("the distro's setup starts by itself, once, only when it's known to be missing or half made", () => {
  const down: ConnectionState = { state: 'disconnected', error: 'x' };
  const idle = { state: 'idle' as const, lines: [] };
  const fresh = { attempted: false, seen: false, fixing: false };
  type Setup = NonNullable<NonNullable<HostSetupStatus['wsl']>['setup']>;
  const at = (setup: Partial<Setup> | undefined, more: Partial<HostSetupStatus> = {}): HostSetupStatus => ({
    ...windowsBeforeSetup,
    wsl: { ...windowsBeforeSetup.wsl!, setup: setup && { step: '', ...setup } },
    wslLaunch: fresh,
    ...more,
  });
  const starts = (status: HostSetupStatus | undefined, connection = down, run: Parameters<typeof startsWSLSetup>[2] = idle) => startsWSLSetup(connection, status, run);

  assert.equal(starts(at({ distro: 'missing' })), true, 'missing');
  assert.equal(starts(at({ distro: 'missing' }), { state: 'connecting' }), true, 'missing, between two attempts at the daemon');
  assert.equal(starts(at({ distro: 'unfinished' })), true, 'half made');
  assert.equal(starts(at({ distro: 'unfinished' }, { wslLaunch: { ...fresh, seen: true } })), true, 'half made, so seen');
  assert.equal(starts(at({ distro: 'missing', resume: true })), true, 'after the restart');

  // Something else first.
  for (const step of ['windows-old', 'wsl-missing', 'wsl-old', 'features-off', 'firmware-off', 'nested-off', 'restart', 'wsl2-unavailable'] as const)
    assert.equal(starts(at({ step, distro: 'missing' })), false, step);
  assert.equal(starts(at({ distro: 'missing' }, { wslLaunch: { ...fresh, fixing: true } })), false, 'wsl fix running');

  // A distro that's there, stopped or its daemon unreachable, or not known.
  assert.equal(starts(at(undefined)), false, 'complete');
  assert.equal(starts(at({})), false, "wsl.exe didn't say");
  assert.equal(starts(at({ distro: 'missing' }), { state: 'connected' }), false, 'connected');

  // Once per launch, and never after a failure.
  assert.equal(starts(at({ distro: 'missing' }, { wslLaunch: { ...fresh, attempted: true } })), false, 'attempted');
  assert.equal(starts(at({ distro: 'missing' }, { running: true })), false, 'running elsewhere');
  for (const state of ['running', 'failed', 'done'] as const) assert.equal(starts(at({ distro: 'missing' }), down, { state, lines: [] }), false, state);

  // Not when the user removed it, or asked to start it themselves.
  assert.equal(starts(at({ distro: 'missing' }, { wslLaunch: { ...fresh, seen: true } })), false, 'removed');
  assert.equal(starts(at({ distro: 'missing', manual: true })), false, 'install.ps1 -NoSetup');

  // Other systems, and before the status is read.
  assert.equal(starts({ ...windowsBeforeSetup, wsl: null }), false);
  assert.equal(starts(undefined), false);
});

test("a run this window isn't following is picked up, only while there's a distro to set up", () => {
  const launch = { attempted: true, seen: false, fixing: false };
  const status: HostSetupStatus = { ...windowsBeforeSetup, wslLaunch: launch };
  const down: ConnectionState = { state: 'disconnected', error: 'x' };
  const resumes = (o: Partial<HostSetupStatus>, state: 'idle' | 'running' | 'failed' | 'done' = 'idle', connection = down) =>
    resumesWSLSetup(connection, { ...status, ...o }, { state, lines: [] });
  assert.equal(resumes({}), true, 'reloaded, whether it runs or failed');
  assert.equal(resumes({ wslLaunch: { ...launch, attempted: false } }), false, 'none this launch');
  assert.equal(resumes({}, 'failed'), false, 'shown already');
  assert.equal(resumes({ running: true }, 'failed'), true, 'another window tries again');
  assert.equal(resumes({ running: true }, 'running'), false, 'its own');
  assert.equal(resumes({}, 'idle', { state: 'connected' }), false, 'connected');
  assert.equal(resumes({ wsl: null }), false, 'not Windows');
  assert.equal(resumesWSLSetup(down, undefined, { state: 'idle', lines: [] }), false);
});

test('a run that worked is still pending until the status is read again', () => {
  const pending = (state: 'idle' | 'running' | 'failed' | 'done', running = false, checked?: boolean) => wslSetupPending({ state, lines: [], checked }, running);
  assert.equal(pending('done'), true);
  assert.equal(pending('done', false, true), false, 'the distro is gone again: a button');
  assert.equal(pending('running'), true);
  assert.equal(pending('idle'), false);
  assert.equal(pending('idle', true), true);
  assert.equal(pending('failed'), false);
  assert.equal(pending('failed', true), false);
});
