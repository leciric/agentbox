// The computers this app reaches itself (shared/computers, the phone app's
// too): today the AgentBox Connect account's other computers, opened in a
// window of their own (connectwindow.ts). Each is saved with its routes and
// reached over the best one by its connection supervisor, which moves the
// window to a better route (the local network, once it answers) and back.
// Kept in the app's data directory, encrypted with the OS keyring when one is
// available, as hubs.json is.
import { app, safeStorage } from 'electron';
import { createHash, createHmac, randomBytes } from 'node:crypto';
import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type * as T from '../shared/api.ts';
import { ComputerStore, ConnectionRegistry, type ConnectionState, type HelloDeps, type KeyValue, type Route, type SavedComputer } from '../shared/computers/index.ts';

const file = () => join(app.getPath('userData'), 'computers.json');

interface Stored {
  encrypted: boolean;
  values: Record<string, string>;
}

let values: Record<string, string> | undefined;

function read(): Record<string, string> {
  if (values) return values;
  try {
    const stored = JSON.parse(readFileSync(file(), 'utf8')) as Stored;
    values = Object.fromEntries(
      Object.entries(stored.values ?? {}).map(([k, v]) => [k, stored.encrypted ? safeStorage.decryptString(Buffer.from(v, 'base64')) : v]),
    );
  } catch {
    values = {};
  }
  return values;
}

function write() {
  const encrypted = safeStorage.isEncryptionAvailable();
  const out: Stored = {
    encrypted,
    values: Object.fromEntries(Object.entries(read()).map(([k, v]) => [k, encrypted ? safeStorage.encryptString(v).toString('base64') : v])),
  };
  mkdirSync(dirname(file()), { recursive: true });
  writeFileSync(`${file()}.tmp`, JSON.stringify(out, null, 2), { mode: 0o600 });
  renameSync(`${file()}.tmp`, file());
}

const kv: KeyValue = {
  get: async (k) => read()[k] ?? null,
  set: async (k, v) => {
    read()[k] = v;
    write();
  },
  remove: async (k) => {
    delete read()[k];
    write();
  },
};

export const store = new ComputerStore(kv);

const deps: HelloDeps = {
  fetch: (url, init) => fetch(url, init),
  sha256Hex: (s) => createHash('sha256').update(s).digest('hex'),
  hmacSha256Hex: (k, m) => createHmac('sha256', k).update(m).digest('hex'),
  nonce: () => randomBytes(18).toString('base64url'),
};

export const registry = new ConnectionRegistry(store, deps);

let loading: Promise<void> | undefined;
export const loadComputers = () => (loading ??= store.load());

// saveConnectComputer saves a computer of the Connect account, at the
// address and with the session this machine's daemon got for it
// (internal/daemon/connectpeers.go), and answers it as saved. Its session
// says which phone the token is, and where else the computer is reached.
export async function saveConnectComputer(url: string, token: string, name: string, machine?: string): Promise<SavedComputer> {
  await loadComputers();
  const res = await fetch(`${url}/lan/session`, { headers: { Authorization: `Bearer ${token}` }, signal: AbortSignal.timeout(10_000) });
  if (!res.ok) throw new Error(`${new URL(url).host} answered ${res.status}`);
  const session = (await res.json()) as T.LANSession;
  return store.add({
    url,
    credential: { token, phone: session.phone.id },
    id: session.computer?.id,
    name: name || session.computer?.name,
    reported: session.computer?.routes,
    ...(machine ? { connect: { machine } } : {}),
  });
}

// SavedComputerState is what Settings → Computers and the computer switcher
// show of a saved computer (renderer/lib/computers.ts): which one it is, and
// the route its supervisor reaches it over, while one follows it.
export interface SavedComputerState {
  key: string;
  name: string;
  machine?: string;
  phase: ConnectionState['phase'] | 'unfollowed';
  route?: { kind: Route['kind']; url: string };
}

export async function savedComputerStates(): Promise<SavedComputerState[]> {
  await loadComputers();
  return store.list().map((c) => {
    const s = registry.following(c.key);
    const st = s?.current;
    return {
      key: c.key,
      name: c.name,
      machine: c.connect?.machine,
      phase: st ? st.phase : 'unfollowed',
      route: st?.phase === 'connected' ? { kind: st.route.kind, url: st.route.url } : undefined,
    };
  });
}
