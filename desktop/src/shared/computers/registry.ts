// One connection owner per saved computer (T3 Code's connection/registry.ts):
// the client asks the registry for a computer's supervisor rather than making
// its own, so two screens following the same computer never race two
// reconnect loops. It also keeps the store in step with what each computer
// says: its ID and name from every route that proves itself, and its routes
// from its session, learned with the credential they were reported over.
import type * as T from '../api.ts';
import { preflight, type HelloDeps } from './hello.ts';
import type { Route, SavedComputer } from './model.ts';
import type { ComputerStore } from './store.ts';
import { ConnectionSupervisor, type ConnectionState, type SupervisorOptions, type Wakeup } from './supervisor.ts';

export interface RegistryOptions {
  // session hears every session read from a computer (GET /lan/session), as
  // the phone app keeps its scopes.
  session?: (c: SavedComputer, session: T.LANSession) => void;
  // unauthorized hears a computer that no longer knows this client.
  unauthorized?: (c: SavedComputer) => void;
  supervisor?: Omit<SupervisorOptions, 'computer' | 'check' | 'proven'>;
}

export class ConnectionRegistry {
  private readonly supervisors = new Map<string, { s: ConnectionSupervisor; off: () => void }>();

  private readonly store: ComputerStore;
  private readonly deps: HelloDeps;
  private readonly opts: RegistryOptions;

  constructor(store: ComputerStore, deps: HelloDeps, opts: RegistryOptions = {}) {
    this.store = store;
    this.deps = deps;
    this.opts = opts;
  }

  // supervisor is the computer's one connection owner, made the first time.
  supervisor(key: string): ConnectionSupervisor {
    const c = this.store.get(key);
    const k = c?.key ?? key;
    const had = this.supervisors.get(k);
    if (had) return had.s;
    const s = new ConnectionSupervisor({
      ...this.opts.supervisor,
      computer: () => this.store.get(k),
      check: (c, r) => preflight(this.deps, c, r),
      proven: (c, _r, ready) => void this.store.proven(c.key, ready.id, ready.name),
    });
    let route: string | undefined;
    const off = s.subscribe((st: ConnectionState) => {
      if (st.phase === 'connected' && st.route.url !== route) void this.learn(k, st.route);
      route = st.phase === 'connected' ? st.route.url : undefined;
      if (st.phase === 'waiting' && st.reason === 'unauthorized') {
        const c = this.store.get(k);
        if (c) this.opts.unauthorized?.(c);
      }
    });
    this.supervisors.set(k, { s, off });
    return s;
  }

  // following is the supervisor of a computer this registry follows, without
  // starting one: what a list shows of a computer nothing has opened.
  following(key: string): ConnectionSupervisor | undefined {
    return this.supervisors.get(this.store.get(key)?.key ?? key)?.s;
  }

  // release stops following a computer.
  release(key: string): void {
    const k = this.store.get(key)?.key ?? key;
    const had = this.supervisors.get(k);
    if (!had) return;
    had.off();
    had.s.stop();
    this.supervisors.delete(k);
  }

  // wakeup wakes every computer followed: the app came back, the network
  // changed.
  wakeup(reason: Wakeup): void {
    for (const { s } of this.supervisors.values()) s.wakeup(reason);
  }

  offline(): void {
    for (const { s } of this.supervisors.values()) s.offline();
  }

  // refresh reads the computer's session again over the route in use, as
  // when it says its addresses changed (api.EventLAN).
  refresh(key: string): Promise<void> {
    const r = this.supervisors.get(this.store.get(key)?.key ?? key)?.s.route;
    return r ? this.learn(key, r) : Promise.resolve();
  }

  private async learn(key: string, route: Route): Promise<void> {
    const c = this.store.get(key);
    const cred = c?.credentials[route.credential];
    if (!c || !cred) return;
    let session: T.LANSession;
    try {
      const res = await this.deps.fetch(`${route.url}/lan/session`, { headers: { Authorization: `Bearer ${cred.token}` } });
      if (!res.ok) return;
      session = (await res.json()) as T.LANSession;
    } catch {
      return;
    }
    if (session.computer) {
      if (c.id && session.computer.id !== c.id) return;
      await this.store.proven(c.key, session.computer.id, session.computer.name);
      await this.store.learn(c.key, session.computer.routes ?? [], route.url);
    }
    const now = this.store.get(c.key);
    if (now) this.opts.session?.(now, session);
  }
}
