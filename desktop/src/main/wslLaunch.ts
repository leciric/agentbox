// What this launch of the app knows about setting up AgentBox's WSL distro,
// apart from hostsetup.ts so that it can be tested without Electron.
import type { WSLLaunch } from './hostsetup';

export class WSLLaunchState {
  readonly launch: WSLLaunch = { attempted: false, seen: false, fixing: false };
  private auto: Promise<void> | undefined;

  // startAuto starts the distro's setup by itself, once per launch, for a
  // window that shows this computer (local) while no other setup runs (busy).
  // It says whether it did. Granting and starting are one step: a window slow
  // to hear it was granted can't start a setup later, after another has failed.
  startAuto(local: boolean, busy: boolean, start: () => Promise<void>): boolean {
    if (!local || busy || this.launch.attempted || this.launch.fixing) return false;
    this.launch.attempted = true;
    this.auto = start();
    this.auto.catch(() => {}); // the window that follows it says how it failed
    return true;
  }

  // followAuto settles as the setup startAuto started does, or did. It never
  // starts one.
  followAuto(): Promise<void> {
    return this.auto ?? Promise.reject(new Error('no setup started by itself'));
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
