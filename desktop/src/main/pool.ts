// How many of the app's reads this machine's daemon is asked at once, and the
// connections they go over. Node's own agent opened a connection for each
// request on its way, over a hundred as the app started with 30 projects, and
// dropped each after five quiet seconds, so most polls opened one again. A
// connection is dear here: with the daemon in a VM it is one through the host's
// forward and vsock, and a process in the VM, whose queue refuses what comes
// faster than it takes (hostvm/chv/vmsock.go). And dozens of slow reads at once
// kept the quick ones waiting for the CPU.
import http from 'node:http';

// agent keeps as many connections as a burst uses, past a minute's poll. It
// hands out the one used last, so those only the burst needed end after it.
export const agent = new http.Agent({ keepAlive: true, timeout: 90_000, maxFreeSockets: 16, scheduling: 'lifo' });

// A Lane lets size reads through at a time, in the order they came. One that
// waited patience goes anyway: reads that hang must not hold up the rest, only
// a burst is spread.
export class Lane {
  readonly size: number;
  readonly patience: number;
  private busy = 0;
  private readonly waiting: (() => void)[] = [];

  constructor(size: number, patience: number) {
    this.size = size;
    this.patience = patience;
  }

  // enter settles when it's the caller's turn, with what ends it.
  async enter(): Promise<() => void> {
    if (this.busy >= this.size) {
      await new Promise<void>((go) => {
        const turn = () => {
          clearTimeout(timer);
          go();
        };
        const timer = setTimeout(() => {
          this.waiting.splice(this.waiting.indexOf(turn), 1);
          go();
        }, this.patience);
        this.waiting.push(turn);
      });
    }
    this.busy++;
    let left = false;
    return () => {
      if (left) return;
      left = true;
      this.busy--;
      if (this.busy < this.size) this.waiting.shift()?.();
    };
  }
}

// Reads the daemon answers by running git over every agent's worktree, asking
// Incus or Hatch, or measuring for a while.
const slow = /^\/v1\/(?:projects\/[^/]+\/(?:fleet|review|reviewed|work|pulls|artifacts)|review|reviewed|work|processes|usage(?:\/(?:cpu|memory|disk))?)$/;

const quickReads = new Lane(12, 1_000);
const slowReads = new Lane(4, 10_000);

// laneFor is the lane a request takes. A write has none, and Node's own agent
// as before: it never waits for a turn, and can't be sent again when its
// connection turns out to be dead. Nor has the version, which is asked to know
// whether the daemon is there at all.
export function laneFor(method: string, path: string): Lane | undefined {
  if (method !== 'GET' || path === '/v1/version') return undefined;
  return slow.test(path.split('?')[0]) ? slowReads : quickReads;
}
