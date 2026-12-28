import type { ConnectionState, HostSetupStatus, LinuxSetup, VMStatus, WSLStatus } from '../../preload';
import type { MachineRun } from './firstRun';

// SetupCard is what the app shows above the page while there's no daemon on a
// Mac, on Windows or on Linux: the VM or the WSL distro to set up, when that's
// why.
export type SetupCard = { kind: 'vm'; vm: VMStatus } | { kind: 'wsl'; wsl: WSLStatus } | { kind: 'linux'; linux: LinuxSetup } | null;

// setupCard picks it. It asks only whether the daemon is connected, not
// whether the app is between two attempts at it: until the distro exists every
// attempt fails, and a card that went away for each one flickered on Windows
// for as long as the first launch waited to be set up.
//
// On Linux it is AgentBox's Cloud Hypervisor VM, before `agentbox vm init`
// made it. A machine that runs AgentBox itself, set up before AgentBox ran in
// a VM on Linux, gets none: its daemon is its own, and the move into the VM
// is offered once it answers (MovePrompt).
//
// A Mac's VM being made again with krunkit (Settings' GPU for agents) is gone
// for a while too, but there's nothing to set up: the remake makes it.
export function setupCard(connection: ConnectionState, status: HostSetupStatus | undefined): SetupCard {
  if (connection.state === 'connected' || !status || status.remaking) return null;
  if (status.vm?.problem) return { kind: 'vm', vm: status.vm };
  if (status.wsl?.problem) return { kind: 'wsl', wsl: status.wsl };
  if (status.linux?.mode === 'vm' && status.chv?.state === 'missing') return { kind: 'linux', linux: status.linux };
  return null;
}

// startsWSLSetup is whether the setup of AgentBox's WSL distro starts by
// itself now: there is no distro, or one half set up, nothing is left for
// Windows or the user to do first (step), and this launch of the app hasn't
// tried yet. A failure is the user's to retry. A distro that is there but
// stopped, or a wsl.exe that couldn't say, has no `distro`, and is left
// alone; so is one removed since the app opened, and one the user asked to
// start themselves (manual).
export function startsWSLSetup(connection: ConnectionState, status: HostSetupStatus | undefined, run: MachineRun): boolean {
  if (connection.state === 'connected' || !status || status.running || run.state !== 'idle') return false;
  const { wslLaunch: launch } = status;
  const setup = status.wsl?.setup;
  if (!setup || setup.step !== '' || setup.manual) return false;
  if (!launch || launch.attempted || launch.fixing) return false;
  return setup.distro === 'unfinished' || (setup.distro === 'missing' && !launch.seen);
}

// resumesWSLSetup is whether there may be a run of that setup to pick up, one
// this window isn't following: after a reload it shows none, though this launch
// tried one; and another window may have pressed Try again since the last one
// it showed ended.
export function resumesWSLSetup(connection: ConnectionState, status: HostSetupStatus | undefined, run: MachineRun): boolean {
  if (!status?.wslLaunch || setupCard(connection, status)?.kind !== 'wsl' || run.state === 'running') return false;
  return run.state === 'idle' ? status.wslLaunch.attempted : status.running;
}

// wslSetupPending is whether the card shows the setup as under way: this
// window's run, one of the main process's it hasn't picked up yet (running), or
// one that worked, until the status that still says there's no distro has been
// read again. After that what the status says is so, and there's a button.
export function wslSetupPending(run: MachineRun & { checked?: boolean }, running: boolean): boolean {
  return run.state === 'running' || (run.state === 'idle' && running) || (run.state === 'done' && !run.checked);
}
