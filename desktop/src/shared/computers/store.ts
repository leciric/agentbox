// The saved computers: what a client keeps of every computer it reaches, and
// the API the rest of the client (and Settings → Computers) uses to list,
// add, change and remove them. Every change is saved at once through the
// client's own storage, which keeps it secret (the phone's secure storage,
// the desktop's OS keyring): records hold credentials.
//
// Each computer is kept under its own key (prefix.<key>), as the phone's
// secure storage wants small values, with an index of the keys (prefix).
import type { Credential, Route, SavedComputer } from './model.ts';
import { newKey } from './model.ts';
import { applyReported, kindOf, origin, type Reported } from './routes.ts';

export interface KeyValue {
  get: (key: string) => Promise<string | null>;
  set: (key: string, value: string) => Promise<void>;
  remove: (key: string) => Promise<void>;
}

// NewComputer is a computer just paired with, over one route.
export interface NewComputer {
  url: string;
  credential: Credential;
  id?: string;
  name?: string;
  // reported are the routes the pairing's answer listed (api.LANComputer).
  reported?: Reported[];
  connect?: { machine: string };
  extra?: Record<string, unknown>;
}

const credentialKey = (c: Credential) => `phone:${c.phone}`;

// mergeComputers makes one computer of two saved for the same one (paired
// with a QR code and reached through Connect too): every route and
// credential of both, b's winning where both have one, and a user-saved
// route never becoming learned. It keeps a's key.
export function mergeComputers(a: SavedComputer, b: SavedComputer): SavedComputer {
  const routes = new Map<string, Route>(a.routes.map((r) => [r.url, r]));
  for (const r of b.routes) {
    const had = routes.get(r.url);
    routes.set(r.url, had && !had.learned && r.learned ? had : r);
  }
  return {
    ...a,
    ...b,
    key: a.key,
    id: b.id || a.id,
    name: b.name || a.name,
    routes: [...routes.values()],
    credentials: { ...a.credentials, ...b.credentials },
    ...(b.connect || a.connect ? { connect: b.connect ?? a.connect } : {}),
    ...(b.extra || a.extra ? { extra: { ...a.extra, ...b.extra } } : {}),
    added: Math.min(a.added, b.added),
  };
}

// supersede gives every route of c that used the credential of its route at
// url the new one: a computer paired again, or a Connect session asked for
// again, replaces the credential it had there, and the routes learned with it.
function supersede(c: SavedComputer, url: string, credential: string): SavedComputer {
  const old = c.routes.find((r) => r.url === url)?.credential;
  if (!old || old === credential) return c;
  const { [old]: _, ...credentials } = c.credentials;
  return { ...c, credentials, routes: c.routes.map((r) => (r.credential === old ? { ...r, credential } : r)) };
}

export class ComputerStore {
  private computers: SavedComputer[] = [];
  // Keys of computers merged into another: the other's key.
  private readonly aliases = new Map<string, string>();
  private readonly listeners = new Set<() => void>();
  private loaded = false;
  private queue: Promise<unknown> = Promise.resolve();

  private readonly kv: KeyValue;
  private readonly prefix: string;
  private readonly now: () => number;

  constructor(kv: KeyValue, prefix = 'agentbox.computers', now: () => number = Date.now) {
    this.kv = kv;
    this.prefix = prefix;
    this.now = now;
  }

  // list is every saved computer, the oldest first. The same array until
  // something changes, for React's useSyncExternalStore.
  list = (): readonly SavedComputer[] => this.computers;

  // get is the computer with that key, or the one it was merged into.
  get(key: string): SavedComputer | undefined {
    const k = this.aliases.get(key) ?? key;
    return this.computers.find((c) => c.key === k);
  }

  // byMachine is the computer saved from an AgentBox Connect account's
  // machine with that ID.
  byMachine(machine: string): SavedComputer | undefined {
    return this.computers.find((c) => c.connect?.machine === machine);
  }

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  };

  get ready(): boolean {
    return this.loaded;
  }

  async load(): Promise<void> {
    const index = await this.readIndex();
    const out: SavedComputer[] = [];
    for (const key of index) {
      try {
        const raw = await this.kv.get(`${this.prefix}.${key}`);
        if (!raw) continue;
        const c = JSON.parse(raw) as SavedComputer;
        if (c.key !== key || !Array.isArray(c.routes) || typeof c.credentials !== 'object') continue;
        out.push(c);
      } catch {
        // one that can't be read is skipped, not the rest
      }
    }
    this.computers = out.sort((a, b) => a.added - b.added);
    this.loaded = true;
    this.emit();
  }

  // add saves a computer just paired with, or adds the route and credential
  // to the one saved already: the same ID, or the same route. It answers the
  // computer as saved.
  add(n: NewComputer): Promise<SavedComputer> {
    return this.serial(async () => {
      const url = origin(n.url);
      if (!url) throw new Error(`${n.url} isn't a computer's address`);
      const credential = credentialKey(n.credential);
      let c: SavedComputer = {
        key: newKey(),
        id: n.id ?? '',
        name: n.name ?? new URL(url).hostname,
        routes: [{ url, kind: kindOf(url), learned: false, credential }],
        credentials: { [credential]: n.credential },
        added: this.now(),
        ...(n.connect ? { connect: n.connect } : {}),
        ...(n.extra ? { extra: n.extra } : {}),
      };
      if (n.reported) c = applyReported(c, n.reported, url);
      const same = this.computers.find((o) => (c.id && o.id === c.id) || (!o.id && o.routes.some((r) => !r.learned && r.url === url)) || (c.connect && o.connect?.machine === c.connect.machine));
      if (same) c = mergeComputers(supersede(same, url, credential), c);
      await this.put(c);
      return c;
    });
  }

  // update changes a saved computer; fn answers it as it should be, or
  // itself for no change.
  update(key: string, fn: (c: SavedComputer) => SavedComputer): Promise<SavedComputer | undefined> {
    return this.serial(async () => {
      const was = this.get(key);
      if (!was) return undefined;
      const next = fn(was);
      if (next === was) return was;
      // Given an ID another saved computer has: they are one.
      const twin = next.id && next.id !== was.id ? this.computers.find((o) => o !== was && o.id === next.id) : undefined;
      if (twin) {
        const merged = mergeComputers(twin, next);
        // Before it goes, which its listeners hear: they find the computer it
        // became rather than none, as if it had been removed.
        this.aliases.set(was.key, twin.key);
        await this.drop(was);
        await this.put(merged);
        return merged;
      }
      const saved = { ...next, key: was.key };
      await this.put(saved);
      return saved;
    });
  }

  // proven keeps what a route that proved itself said: the computer's ID
  // (once, for a pairing saved before computers had one) and its name.
  proven(key: string, id: string, name: string): Promise<SavedComputer | undefined> {
    return this.update(key, (c) => {
      if ((c.id && c.id !== id) || (c.id === id && (!name || c.name === name))) return c;
      return { ...c, id, name: name || c.name };
    });
  }

  // learn keeps the computer's learned routes in step with what it reported
  // over the route at `over` (routes.ts, applyReported).
  learn(key: string, reported: readonly Reported[], over: string): Promise<SavedComputer | undefined> {
    return this.update(key, (c) => applyReported(c, reported, over));
  }

  // addRoute saves a route the user gave, with the credential of the
  // computer's first route: it is never dropped but by removeRoute.
  addRoute(key: string, url: string): Promise<SavedComputer | undefined> {
    const u = origin(url);
    if (!u) return Promise.reject(new Error(`${url} isn't a computer's address`));
    return this.update(key, (c) => {
      const credential = c.routes.find((r) => !r.learned)?.credential ?? c.routes[0]?.credential ?? Object.keys(c.credentials)[0];
      if (!credential) return c;
      const rest = c.routes.filter((r) => r.url !== u);
      return { ...c, routes: [...rest, { url: u, kind: kindOf(u), learned: false, credential }] };
    });
  }

  removeRoute(key: string, url: string): Promise<SavedComputer | undefined> {
    return this.update(key, (c) => (c.routes.some((r) => r.url === url) ? { ...c, routes: c.routes.filter((r) => r.url !== url) } : c));
  }

  remove(key: string): Promise<void> {
    return this.serial(async () => {
      const c = this.get(key);
      if (c) await this.drop(c);
    });
  }

  private serial<T>(fn: () => Promise<T>): Promise<T> {
    const run = this.queue.then(fn, fn);
    this.queue = run.catch(() => {});
    return run;
  }

  private emit() {
    for (const fn of this.listeners) fn();
  }

  private async readIndex(): Promise<string[]> {
    try {
      const raw = await this.kv.get(this.prefix);
      const index = raw ? (JSON.parse(raw) as unknown) : [];
      return Array.isArray(index) ? index.filter((s): s is string => typeof s === 'string') : [];
    } catch {
      return [];
    }
  }

  private async writeIndex() {
    await this.kv.set(this.prefix, JSON.stringify(this.computers.map((c) => c.key)));
  }

  // put saves c in place of the computer with its key, if any.
  private async put(c: SavedComputer) {
    await this.kv.set(`${this.prefix}.${c.key}`, JSON.stringify(c));
    this.computers = [...this.computers.filter((o) => o.key !== c.key), c].sort((a, b) => a.added - b.added);
    await this.writeIndex();
    this.emit();
  }

  private async drop(c: SavedComputer) {
    this.computers = this.computers.filter((o) => o.key !== c.key);
    await this.writeIndex();
    await this.kv.remove(`${this.prefix}.${c.key}`);
    this.emit();
  }
}
