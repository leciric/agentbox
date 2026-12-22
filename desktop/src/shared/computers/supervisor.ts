// The one owner of a computer's connection (T3 Code's
// connection/supervisor.ts): it alone decides when to try again, over which
// route, and when to move to a better one. What talks to the computer (the
// event stream, requests) only reports what happened to it.
//
//   - Connecting preflights every route at once (driver.ts) and takes the
//     first in order that is ready.
//   - Nothing ready: try again after a jittered exponential backoff, from 1 s
//     up to 5 min, which starts over only once a connection has stayed up.
//     A computer that no longer knows this client, or a device offline,
//     waits for a wakeup instead.
//   - Connected over a later route: every so often, and at every wakeup, the
//     earlier routes are preflighted (with this client's credential), and the
//     first ready one is switched to. A route that fails soon after it was
//     switched to, or first connected over, cools down before it is tried
//     first again, longer each time.
//   - Wakeups (back in the foreground, the network changed, the computer
//     woke, "Retry now") probe the route in use rather than dropping it:
//     only a failed probe reconnects.
import { connectOverRoutes, type Attempt } from './driver.ts';
import type { Preflight } from './hello.ts';
import type { Route, SavedComputer } from './model.ts';
import { usableRoutes } from './routes.ts';

export type ConnectionState =
  | { phase: 'idle' }
  | { phase: 'connecting'; error?: string }
  | { phase: 'connected'; route: Route; since: number }
  | { phase: 'backoff'; retryAt: number; error: string }
  | { phase: 'waiting'; reason: 'offline' | 'unauthorized' | 'no-routes'; error: string };

export type Wakeup = 'foreground' | 'network' | 'online' | 'resume' | 'retry';

export interface SupervisorOptions {
  computer: () => SavedComputer | undefined;
  check: (c: SavedComputer, route: Route) => Promise<Preflight>;
  // proven says what a route that was ready said about the computer (its ID
  // and name), for the store to keep.
  proven?: (c: SavedComputer, route: Route, ready: Extract<Preflight, { result: 'ready' }>) => void;
  now?: () => number;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (t: unknown) => void;
  random?: () => number;
  headStart?: number;
  upgradeEvery?: number;
  stableAfter?: number;
  baseBackoff?: number;
  maxBackoff?: number;
  flakyWithin?: number;
  cooldown?: number;
  maxCooldown?: number;
}

export const defaults = {
  upgradeEvery: 30_000,
  stableAfter: 30_000,
  baseBackoff: 1_000,
  maxBackoff: 5 * 60_000,
  flakyWithin: 60_000,
  cooldown: 60_000,
  maxCooldown: 30 * 60_000,
};

// backoffDelay is the wait before attempt n (0 first): 2^n s, at most max,
// jittered to between half and all of it so that clients don't retry in step.
export function backoffDelay(n: number, random: number, base = defaults.baseBackoff, max = defaults.maxBackoff): number {
  const full = Math.min(base * 2 ** Math.min(n, 30), max);
  return Math.round(full / 2 + (full / 2) * random);
}

export class ConnectionSupervisor {
  private state: ConnectionState = { phase: 'idle' };
  private readonly listeners = new Set<(s: ConnectionState) => void>();
  private readonly o: Required<Omit<SupervisorOptions, 'proven'>> & Pick<SupervisorOptions, 'proven'>;
  // generation ends what an earlier attempt or timer would do.
  private generation = 0;
  private failures = 0;
  private timers: unknown[] = [];
  private upgrading = false;
  // Routes that failed soon after being switched to: when they may be
  // switched to again, and how many times in a row.
  private readonly cooling = new Map<string, { until: number; strikes: number }>();
  // The route switched up to last, and when, which a quick failure blames.
  private switched?: { url: string; at: number };

  constructor(opts: SupervisorOptions) {
    this.o = {
      now: Date.now,
      setTimer: (fn, ms) => setTimeout(fn, ms),
      clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
      random: Math.random,
      headStart: 500,
      ...defaults,
      ...opts,
    };
  }

  get current(): ConnectionState {
    return this.state;
  }

  // route is the route in use, while connected.
  get route(): Route | undefined {
    return this.state.phase === 'connected' ? this.state.route : undefined;
  }

  subscribe(fn: (s: ConnectionState) => void): () => void {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  // start connects, unless it already does.
  start(): void {
    if (this.state.phase === 'idle') this.connect();
  }

  // stop drops the connection and everything scheduled: no longer followed.
  stop(): void {
    this.reset();
    this.set({ phase: 'idle' });
  }

  // wakeup is a reason to look again: probe the route in use, or try at once.
  wakeup(reason: Wakeup): void {
    const s = this.state;
    switch (s.phase) {
      case 'idle':
      case 'connecting':
        return;
      case 'connected':
        void this.probe(reason);
        return;
      case 'waiting':
        // Offline waits for the network, not for the app to come back.
        if (s.reason === 'offline' && reason === 'foreground') return;
        this.failures = 0;
        this.connect();
        return;
      case 'backoff':
        this.failures = 0;
        this.connect();
    }
  }

  // offline says the device has no network: wait for it rather than retry.
  offline(): void {
    if (this.state.phase === 'idle') return;
    this.reset();
    this.set({ phase: 'waiting', reason: 'offline', error: 'offline' });
  }

  // transportFailed says what used the route in use failed (the event stream
  // dropped, a request found nothing there): connect again.
  transportFailed(error = 'the connection dropped'): void {
    if (this.state.phase !== 'connected') return;
    const { route, since } = this.state;
    // A route that answered its hello and then failed soon after (switched
    // up to, or connected over at first) cools down, so the next attempt
    // takes the next route rather than landing on it again: a LAN address
    // whose hello answers while what follows it doesn't, never a dead end.
    const at = this.switched?.url === route.url ? this.switched.at : since;
    if (this.o.now() - at < this.o.flakyWithin) this.strike(route.url);
    this.switched = undefined;
    this.reset();
    this.retryLater(error);
  }

  // coolingDown says whether a route is waiting out a cooldown.
  coolingDown(url: string): boolean {
    const c = this.cooling.get(url);
    return !!c && c.until > this.o.now();
  }

  private set(next: ConnectionState) {
    this.state = next;
    for (const fn of this.listeners) fn(next);
  }

  private reset() {
    this.generation++;
    for (const t of this.timers) this.o.clearTimer(t);
    this.timers = [];
    this.upgrading = false;
  }

  private later(fn: () => void, ms: number) {
    const gen = this.generation;
    const t = this.o.setTimer(() => {
      this.timers = this.timers.filter((x) => x !== t);
      if (gen === this.generation) fn();
    }, ms);
    this.timers.push(t);
  }

  private strike(url: string) {
    const strikes = (this.cooling.get(url)?.strikes ?? 0) + 1;
    this.cooling.set(url, { strikes, until: this.o.now() + Math.min(this.o.cooldown * 2 ** (strikes - 1), this.o.maxCooldown) });
  }

  // routes are the computer's usable routes in order, those cooling down
  // last: still tried, after every other.
  private routes(c: SavedComputer): Route[] {
    const all = usableRoutes(c);
    return [...all.filter((r) => !this.coolingDown(r.url)), ...all.filter((r) => this.coolingDown(r.url))];
  }

  private check(c: SavedComputer, r: Route): Promise<Preflight> {
    return this.o.check(c, r).catch((err: unknown): Preflight => ({ result: 'silent', error: err instanceof Error ? err.message : String(err) }));
  }

  private connect() {
    this.reset();
    const gen = this.generation;
    const c = this.o.computer();
    const routes = c ? this.routes(c) : [];
    if (!c || routes.length === 0) {
      this.set({ phase: 'waiting', reason: 'no-routes', error: 'no route to this computer' });
      return;
    }
    const prev = this.state;
    this.set({ phase: 'connecting', error: prev.phase === 'backoff' || prev.phase === 'waiting' ? prev.error : undefined });
    void connectOverRoutes(routes, (r) => this.check(c, r), { headStart: this.o.headStart, setTimer: this.o.setTimer, clearTimer: this.o.clearTimer }).then((a) => {
      if (gen !== this.generation) return;
      this.attempted(c, a);
    });
  }

  private attempted(c: SavedComputer, a: Attempt) {
    if (a.route && a.ready) {
      this.connected(c, a.route, a.ready);
      return;
    }
    // Unauthorized is final (the client forgets the computer), so every
    // credential must have been refused: one the computer dropped, a phone's
    // QR pairing say, while the route of the other is silent for a moment
    // says nothing of the other.
    const unauthorized = a.results.find((r) => r.preflight.result === 'unauthorized');
    const refused = new Set(a.results.filter((r) => r.preflight.result === 'unauthorized').map((r) => r.route.credential));
    if (unauthorized && usableRoutes(c).every((r) => refused.has(r.credential))) {
      this.set({ phase: 'waiting', reason: 'unauthorized', error: preflightError(unauthorized.preflight) });
      return;
    }
    const first = a.results.find((r) => r.preflight.result !== 'unauthorized') ?? a.results[0];
    this.retryLater(first ? preflightError(first.preflight) : 'no route answered');
  }

  private connected(c: SavedComputer, route: Route, ready: Extract<Preflight, { result: 'ready' }>) {
    this.o.proven?.(c, route, ready);
    const since = this.o.now();
    this.set({ phase: 'connected', route, since });
    // Up long enough: the backoff starts over, and the route is forgiven.
    this.later(() => {
      this.failures = 0;
      if (this.route?.url === route.url) this.cooling.delete(route.url);
    }, this.o.stableAfter);
    this.scheduleUpgrade();
  }

  private retryLater(error: string) {
    const delay = backoffDelay(this.failures, this.o.random(), this.o.baseBackoff, this.o.maxBackoff);
    this.failures++;
    this.set({ phase: 'backoff', retryAt: this.o.now() + delay, error });
    this.later(() => this.connect(), delay);
  }

  private scheduleUpgrade() {
    this.later(() => {
      void this.upgrade().then(() => {
        if (this.state.phase === 'connected') this.scheduleUpgrade();
      });
    }, this.o.upgradeEvery);
  }

  // upgrade preflights the routes before the one in use, and switches to the
  // first that is ready. It answers whether it switched.
  private async upgrade(): Promise<boolean> {
    const s = this.state;
    const c = this.o.computer();
    if (s.phase !== 'connected' || !c || this.upgrading) return false;
    const all = usableRoutes(c);
    const at = all.findIndex((r) => r.url === s.route.url);
    const better = (at < 0 ? all : all.slice(0, at)).filter((r) => !this.coolingDown(r.url));
    if (better.length === 0) return false;
    this.upgrading = true;
    const gen = this.generation;
    const a = await connectOverRoutes(better, (r) => this.check(c, r), { headStart: this.o.headStart, setTimer: this.o.setTimer, clearTimer: this.o.clearTimer });
    if (gen !== this.generation) return false;
    this.upgrading = false;
    if (!a.route || !a.ready) return false;
    this.o.proven?.(c, a.route, a.ready);
    this.switched = { url: a.route.url, at: this.o.now() };
    this.reset();
    this.connected(c, a.route, a.ready);
    return true;
  }

  // probe checks the route in use after a wakeup: kept when it answers (and
  // a better one looked for), replaced when it doesn't.
  private async probe(reason: Wakeup) {
    const s = this.state;
    const c = this.o.computer();
    if (s.phase !== 'connected' || !c) return;
    const gen = this.generation;
    const p = await this.check(c, s.route);
    if (gen !== this.generation) return;
    if (p.result === 'ready') {
      if (reason !== 'retry' || usableRoutes(c)[0]?.url !== s.route.url) void this.upgrade();
      return;
    }
    if (p.result === 'unauthorized' && usableRoutes(c).every((r) => r.credential === s.route.credential)) {
      this.reset();
      this.set({ phase: 'waiting', reason: 'unauthorized', error: p.error });
      return;
    }
    // The route is gone: try every route at once, without waiting.
    this.failures = 0;
    this.switched = undefined;
    this.connect();
  }
}

export const preflightError = (p: Preflight) => (p.result === 'ready' ? '' : p.error);
