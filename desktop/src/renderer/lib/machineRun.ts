import { useSyncExternalStore } from 'react';
import type { MachineRun } from './firstRun';
import { appendOutput, errorMessage } from './utils.ts';

// The run of `agentbox vm init` (`agentbox wsl init` on Windows) that makes
// AgentBox's machine, kept here rather than in the card that started it: the
// first run moves on as soon as it starts, so the card is gone while it runs,
// and its progress and failure are the indicators' (FirstRun's rail, the top
// bar's MachineChip) to show and retry, wherever the app is.

export type MachineOptions = Parameters<typeof window.agentbox.hostSetup.run>[0];

export type MachineRunSnapshot = MachineRun & {
  // options are what it was started with: a retry runs the same.
  options?: MachineOptions;
  // Done, and the host's status read again since: what it says is news.
  checked?: boolean;
};

// OnDone runs after a run succeeds. What it returns settles once the host's
// status has been read again.
type OnDone = () => void | Promise<unknown>;

// What a run keeps of its output: plenty for the log, never the whole of a
// long download's.
const keepLines = 2_000;

let run: MachineRunSnapshot = { state: 'idle', lines: [] };
let done: OnDone | undefined;
const listeners = new Set<() => void>();

function set(next: MachineRunSnapshot) {
  run = next;
  for (const fn of listeners) fn();
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

// startMachine starts the run, unless one is under way, and resolves when it
// ends either way: how it ended is in the snapshot. onDone runs after it
// succeeds, whatever is on screen by then.
export function startMachine(options?: MachineOptions, onDone?: OnDone): Promise<void> {
  return follow(() => window.agentbox.hostSetup.run(options), options, onDone);
}

// startAutoMachine has the main process start AgentBox's WSL distro's setup by
// itself, and follows it as startMachine does its own, unless it wasn't this
// window's to start.
export async function startAutoMachine(onDone?: OnDone): Promise<void> {
  if (await window.agentbox.hostSetup.startAuto()) await pickUp(true, onDone);
}

// resumeMachine picks up a run this window isn't following: one it started
// before it was reloaded, with its output and its error if it failed since, or
// another window's.
export function resumeMachine(onDone?: OnDone): Promise<void> {
  return pickUp(false, onDone);
}

async function pickUp(ours: boolean, onDone?: OnDone): Promise<void> {
  const last = await window.agentbox.hostSetup.lastRun();
  if (!last) return;
  // One that ended is news only to a window that has shown none, and one that
  // worked only to the window that has just started it.
  if (!ours && (last.state === 'done' || (last.state === 'failed' && run.state !== 'idle'))) return;
  await follow(() => window.agentbox.hostSetup.followRun(), undefined, onDone, last);
}

function follow(start: () => Promise<unknown>, options?: MachineOptions, onDone?: OnDone, before?: { since: number; output: string }): Promise<void> {
  if (run.state === 'running') return Promise.resolve();
  done = onDone;
  set({ state: 'running', lines: before?.output ? appendOutput([], before.output).slice(-keepLines) : [], since: before?.since ?? Date.now(), options });
  const stop = window.agentbox.hostSetup.onOutput((text) => {
    if (run.state === 'running') set({ ...run, lines: appendOutput(run.lines, text).slice(-keepLines) });
  });
  return start()
    .then(
      () => {
        set({ ...run, state: 'done' });
        const ended = run;
        void Promise.resolve(done?.())
          .catch(() => {})
          .then(() => {
            if (run === ended) set({ ...run, checked: true });
          });
      },
      (err: unknown) => set({ ...run, state: 'failed', error: errorMessage(err) }),
    )
    .finally(stop);
}

// retryMachine runs it again as it was last started (vm init is safe to run
// again, and picks up a VM half made).
export function retryMachine(): Promise<void> {
  return startMachine(run.options, done);
}

export function machineRun(): MachineRunSnapshot {
  return run;
}

export function useMachineRun(): MachineRunSnapshot {
  return useSyncExternalStore(subscribe, machineRun);
}
