// What this launch of the app knows about setting up AgentBox's WSL distro,
// apart from hostsetup.ts so that it can be tested without Electron.
import type { WSLLaunch } from './hostsetup';

// WSLRun is the latest run of the distro's setup, as a window that didn't
// start it, or was reloaded since, picks it up.
export interface WSLRun {
  state: 'running' | 'failed' | 'done';
  since: number; // ms, when it started
  output: string; // what it printed so far
}

// What is kept of a run's output: plenty for the log.
const keepOutput = 100_000;

export class WSLLaunchState {
  readonly launch: WSLLaunch = { attempted: false, seen: false, fixing: false };
  private latest: { run: WSLRun; ended: Promise<void> } | undefined;

  // startAuto starts the distro's setup by itself, once per launch, for a
  // window that shows this computer (local) while no other setup runs (busy).
  // It says whether it did. Granting and starting are one step: a window slow
  // to hear it was granted can't start a setup later, after another has failed.
  startAuto(local: boolean, busy: boolean, start: () => Promise<unknown>): boolean {
    if (!local || busy || this.launch.attempted || this.launch.fixing) return false;
    this.launch.attempted = true;
    void this.track(start).catch(() => {}); // the window that follows it says how it failed
    return true;
  }

  // track starts a setup, whoever asked for it, and keeps it for lastRun and
  // followRun.
  track<T>(start: () => Promise<T>): Promise<T> {
    const run: WSLRun = { state: 'running', since: Date.now(), output: '' };
    const latest = { run, ended: Promise.resolve() };
    this.latest = latest; // before it starts, which prints
    const started = start();
    latest.ended = started.then(
      () => void (run.state = 'done'),
      (err: unknown) => {
        run.state = 'failed';
        throw err;
      },
    );
    latest.ended.catch(() => {});
    return started;
  }

  // heard keeps what the latest run printed.
  heard(text: string): void {
    if (this.latest) this.latest.run.output = (this.latest.run.output + text).slice(-keepOutput);
  }

  lastRun(): WSLRun | null {
    return this.latest ? { ...this.latest.run } : null;
  }

  // followRun settles as the latest run does, or did. It never starts one.
  followRun(): Promise<void> {
    return this.latest?.ended ?? Promise.reject(new Error('no setup has run'));
  }

  // whileFixing runs `agentbox wsl fix`, with nothing starting by itself until
  // it ends, however it does: WSL starts working part-way through it.
  async whileFixing<T>(fix: () => Promise<T>): Promise<T> {
    this.launch.fixing = true;
    try {
      return await fix();
    } finally {
      this.launch.fixing = false;
    }
  }
}
