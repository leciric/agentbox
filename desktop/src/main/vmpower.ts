// The power of AgentBox's VM, in VM mode: the daemon, Incus and every agent
// inside one Cloud Hypervisor VM on Linux, with this app as a front end. The
// daemon can't turn off the machine it runs in, or answer while that machine
// is off or paused, so the app asks the command-line tool on the host, the
// way it asks it to set the host up (hostsetup.ts).
//
// The contract with the command-line tool, until VM mode lands:
//
//   agentbox vm power --json    prints a VMPower (preload.ts) and exits 0, or
//                               {"mode":"host"} when AgentBox isn't in VM mode
//   agentbox vm start           each returns once the VM is in its new state;
//   agentbox vm pause           start and resume only once the daemon inside
//   agentbox vm resume          answers. On failure, exit non-zero with why as
//   agentbox vm stop            the last line of stderr
//   agentbox vm disk --json     prints a VMHomeDisk (shared/api.ts): the
//                               worktrees and media in the host's home
//
// A tool without `vm power` (every one before VM mode) is host mode. The mode
// is asked once and kept, until a setup run switches the machine to a VM.
//
// On Windows the "VM" is AgentBox's WSL distro: agentbox.exe answers `vm
// power`, `vm start` and `vm stop` itself (internal/hostwsl/power.go), with
// driver "wsl", and can't pause it. Once Free resources has stopped it, the
// app leaves it stopped until the user starts it (wslStoppedByUser, daemon.ts)
// or the app next starts. An agentbox.exe from before then forwards `vm power`
// to the distro, which says {"mode":"host"}, and shows nothing.
//
// While the distro runs, its memory comes from the daemon in it, through the
// relay the app already holds (GET /v1/usage/host), rather than from
// agentbox.exe, which asks wsl.exe to run a command in the distro: under
// heavy load that takes WSL up to 30 seconds and fails now and then, and
// spawning two processes every poll adds to the load. A reading that fails
// keeps the distro running with the last numbers it had.
//
// AGENTBOX_FAKE_VM=1 stands a made-up VM in for the real one, to see the top
// bar's VM controls working in `npm start` before VM mode exists, and
// AGENTBOX_FAKE_VM=wsl a WSL distro; the daemon stays up whatever the fake
// VM's state says.
import { execFile } from 'node:child_process';
import { ipcMain } from 'electron';
import { shared } from './shared';
import type { VMPower, VMPowerAction, VMPowerState } from '../preload';
import type { HostMemory, VMDisk, VMHomeDisk } from '../shared/api';
import { t } from '../shared/i18n/index.ts';
import { agentboxBin } from './cli';
import { isLocal } from './connection';
import { request } from './daemon';
import { linuxVM } from './vmmode';

const onLinux = process.platform === 'linux';
const onWindows = process.platform === 'win32';

// mode is what the tool said about VM mode: unknown until it has answered.
// Only a VM the tool has already reported can be shown as broken; a tool that
// fails before ever answering (none installed, one from before VM mode) is
// host mode, so a normal Linux install never shows a VM it doesn't have.
let mode: 'unknown' | 'host' | 'vm' = onLinux || onWindows ? 'unknown' : 'host';
// pending is the action in flight, if any: while it runs, the state is the
// transition it makes (starting, stopping…), whatever the tool last said.
let pending: VMPowerAction | undefined;
// stoppedByUser is a WSL distro this app stopped (Free resources), until it
// starts it again.
let stoppedByUser = false;

// wslStoppedByUser reports whether the user stopped AgentBox's WSL distro from
// this app, which the app then doesn't start again on its own to reach the
// daemon (daemon.ts), as it doesn't a Linux VM.
export function wslStoppedByUser(): boolean {
  return onWindows && stoppedByUser;
}

// wslRunning is the WSL distro's last reading while it runs, undefined once
// it doesn't: its memory and CPUs, zero when they couldn't be read, which a
// reading that fails shows instead.
let wslRunning: VMPower | undefined;

const transition: Record<VMPowerAction, VMPowerState> = {
  start: 'starting',
  pause: 'pausing',
  resume: 'resuming',
  stop: 'stopping',
};

export async function vmPower(): Promise<VMPower | null> {
  if (process.env.AGENTBOX_FAKE_VM) return fake.power();
  // Setup's "Run in a VM" switches a Linux machine to VM mode while the app
  // runs: vmmode.ts learns it again after a setup run.
  if (mode === 'host' && !linuxVM()) return null;
  const fromDaemon = await wslFromDaemon();
  if (fromDaemon) return fromDaemon;
  let parsed: VMPower | { mode: 'host' };
  try {
    parsed = JSON.parse(await run(['vm', 'power', '--json'])) as VMPower | { mode: 'host' };
  } catch (err) {
    if (mode === 'unknown') {
      mode = 'host';
      return null;
    }
    return { state: 'off', memoryUsed: 0, memoryGranted: 0, memoryCap: 0, cpus: 0, error: err instanceof Error ? err.message : String(err) };
  }
  if ('mode' in parsed && parsed.mode === 'host') {
    mode = 'host';
    return null;
  }
  mode = 'vm';
  let power = parsed as VMPower;
  if (power.driver === 'wsl') {
    if (power.state !== 'running') wslRunning = undefined;
    else if (power.memoryGranted > 0 || !wslRunning) wslRunning = power;
    else power = { ...wslRunning, error: power.error };
  }
  return pending ? { ...power, state: transition[pending] } : power;
}

// wslFromDaemon is the running WSL distro's power as its daemon tells it, or
// undefined when that's not to be asked or it doesn't answer: the distro
// wasn't running at the last reading (asking would start it), an action is
// under way, the app talks to a hub, or the daemon is older than
// GET /v1/usage/host.
async function wslFromDaemon(): Promise<VMPower | undefined> {
  if (!onWindows || !wslRunning || pending || stoppedByUser || !isLocal()) return undefined;
  try {
    const res = await request('GET', '/v1/usage/host');
    if (res.status !== 200) return undefined;
    const mem = JSON.parse(res.body) as HostMemory;
    if (!(mem.total > 0)) return undefined;
    wslRunning = { state: 'running', memoryUsed: Math.max(mem.total - mem.available, 0), memoryGranted: mem.total, memoryCap: mem.total, cpus: mem.cpus, driver: 'wsl' };
    return wslRunning;
  } catch {
    return undefined;
  }
}

export async function actOnVM(action: VMPowerAction): Promise<VMPower> {
  if (process.env.AGENTBOX_FAKE_VM) return fake.act(action);
  if (pending) throw new Error(t('web.main.vmAlreadyChanging', { state: transition[pending] }));
  pending = action;
  try {
    // Set before it stops, so the daemon going away isn't taken for one to
    // start again; a stop that failed leaves it as it was.
    if (action === 'stop') stoppedByUser = true;
    await run(['vm', action]).catch((err: unknown) => {
      if (action === 'stop') stoppedByUser = false;
      throw err;
    });
    if (action === 'start') stoppedByUser = false;
  } finally {
    pending = undefined;
  }
  const power = await vmPower();
  if (!power) throw new Error(t('web.main.notVMMode'));
  return power;
}

// vmDisk is `agentbox vm disk --json`: the worktrees and media in the host's
// home, measured on the host, for the top bar's disk popover.
export async function vmDisk(): Promise<VMHomeDisk | null> {
  if (process.env.AGENTBOX_FAKE_VM) return { worktrees: 5.1 * 1024 ** 3, media: 0.5 * 1024 ** 3 };
  // WSL's worktrees and media are on the distro's disk, and asking would
  // start a stopped distro.
  if (mode !== 'vm' || onWindows) return null;
  return JSON.parse(await run(['vm', 'disk', '--json'])) as VMHomeDisk;
}

function run(args: string[]): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile(agentboxBin(), args, { timeout: 5 * 60_000 }, (err, stdout, stderr) => {
      if (err) {
        const last = stderr.trim().split('\n').pop()?.replace(/^error: /, '');
        reject(new Error(last || err.message));
        return;
      }
      resolve(stdout);
    });
  });
}

// Every window polls these: one run of the command answers them all (shared.ts).
const sharedPower = shared(vmPower);
const sharedDisk = shared(vmDisk);
ipcMain.handle('vm:power', () => sharedPower());
ipcMain.handle('vm:act', (_event, action: VMPowerAction) => actOnVM(action));
ipcMain.handle('vm:disk', () => sharedDisk());

// fake is AGENTBOX_FAKE_VM's VM: 24 GiB at most, and a few seconds for each
// transition, so every state shows long enough to see.
const fake = (() => {
  const GiB = 1024 ** 3;
  let state: VMPowerState = 'running';
  let granted = 12 * GiB;
  const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  const wsl = process.env.AGENTBOX_FAKE_VM === 'wsl';
  const power = (): VMPower => {
    const up = state !== 'off' && state !== 'starting';
    if (wsl) return { state, memoryUsed: up ? 6.5 * GiB : 0, memoryGranted: up ? 16 * GiB : 0, memoryCap: up ? 16 * GiB : 0, cpus: up ? 8 : 0, driver: 'wsl' };
    return {
      state,
      memoryUsed: up ? Math.round(granted * 0.62) : 0,
      memoryGranted: up ? granted : 0,
      memoryCap: 24 * GiB,
      cpus: 8,
      disk: fakeDisk(),
    };
  };
  const act = async (action: VMPowerAction): Promise<VMPower> => {
    state = transition[action];
    await sleep(action === 'pause' || action === 'resume' ? 800 : 2500);
    state = action === 'pause' ? 'paused' : action === 'stop' ? 'off' : 'running';
    if (action === 'start') granted = 8 * GiB;
    return power();
  };
  return { power, act };
})();

// fakeDisk is the fake VM's disk images, as measured on a real one: a 100 GiB
// pool taking 18.4 GiB of the host's disk and a 20 GiB system disk taking
// 5.8 GiB, 24.2 GiB of 120 GiB together.
export function fakeDisk(): VMDisk {
  const GiB = 1024 ** 3;
  const pool = { size: 100 * GiB, allocated: Math.round(18.4 * GiB) };
  const root = { size: 20 * GiB, allocated: Math.round(5.8 * GiB) };
  return { size: pool.size + root.size, allocated: pool.allocated + root.allocated, pool, root, hostFree: 310 * GiB };
}
