// Unpairings the computer wasn't told of: it was off, or away from this phone.
// It would go on sending this phone notifications of its projects, so it is
// kept here, with its routes and token, until it answers. Apart from the
// phone's storage and modules, so Node's test runner can read it.
import { usableRoutes, type KeyValue, type Preflight, type Route, type SavedComputer } from '../shared/computers.ts';

const key = 'agentbox.unpair.owed';
// After this long the computer is taken for gone.
const patience = 90 * 24 * 60 * 60_000;

interface Owed {
  computer: SavedComputer;
  since: number;
}

export interface OwedDeps {
  kv: KeyValue;
  preflight(c: SavedComputer, r: Route): Promise<Pick<Preflight, 'result'>>;
  // unpair is POST /lan/unpair, and answers its status.
  unpair(origin: string, token: string): Promise<number>;
  now?: () => number;
}

export class OwedUnpairs {
  private readonly deps: OwedDeps;
  private queue: Promise<unknown> = Promise.resolve();

  constructor(deps: OwedDeps) {
    this.deps = deps;
  }

  // add keeps a computer to be told later.
  add(computer: SavedComputer): Promise<void> {
    const { extra: _, ...c } = computer;
    return this.next(async () => this.write([...(await this.read()), { computer: c, since: this.now() }]));
  }

  // settle tells those that can be reached now.
  settle(): Promise<void> {
    return this.next(async () => {
      const owed = await this.read();
      if (!owed.length) return;
      const left = await Promise.all(owed.map(async (o) => (this.now() - o.since < patience && !(await this.tell(o.computer)) ? [o] : [])));
      await this.write(left.flat());
    });
  }

  // tell unpairs each of the phone's pairings with c, and says whether none is
  // left there.
  private async tell(c: SavedComputer): Promise<boolean> {
    const left = new Set(Object.keys(c.credentials));
    for (const r of usableRoutes(c)) {
      if (!left.has(r.credential)) continue;
      try {
        const { result } = await this.deps.preflight(c, r);
        // It says it no longer knows this phone: removed there meanwhile.
        if (result === 'unauthorized') left.delete(r.credential);
        if (result !== 'ready') continue;
        const status = await this.deps.unpair(r.url, c.credentials[r.credential].token);
        if ((status >= 200 && status < 300) || status === 401) left.delete(r.credential);
      } catch {
        // the next route, or the next time
      }
    }
    return left.size === 0;
  }

  private now(): number {
    return (this.deps.now ?? Date.now)();
  }

  private async read(): Promise<Owed[]> {
    try {
      const v: unknown = JSON.parse((await this.deps.kv.get(key)) ?? '[]');
      return Array.isArray(v) ? (v as Owed[]) : [];
    } catch {
      return [];
    }
  }

  private async write(owed: Owed[]): Promise<void> {
    if (owed.length) await this.deps.kv.set(key, JSON.stringify(owed));
    else await this.deps.kv.remove(key);
  }

  // One at a time: two would each write over what the other did.
  private next(fn: () => Promise<void>): Promise<void> {
    const run = this.queue.then(fn);
    this.queue = run.catch(() => {});
    return run;
  }
}
