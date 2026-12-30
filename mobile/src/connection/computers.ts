// The computers this phone reaches (desktop/src/shared/computers, shared with
// the desktop app), kept in the phone's secure storage, and which one is open.
// Each saved computer has its routes (the local network, a tunnel, AgentBox
// Connect, a hub) and one connection supervisor, which picks the route: the
// app never asks which. After t3code's apps/mobile/src/connection.
import { Platform } from 'react-native';
import * as Crypto from 'expo-crypto';
import * as SecureStore from 'expo-secure-store';
import { hmac } from '@noble/hashes/hmac.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex, utf8ToBytes } from '@noble/hashes/utils.js';
import { useSyncExternalStore } from 'react';
import type * as T from '../shared/api.ts';
import { ComputerStore, ConnectionRegistry, type HelloDeps, type KeyValue, type SavedComputer } from '../shared/computers.ts';
import { base64url } from './connect.ts';
import { migrate, type OldMachineSession, type OldSession } from './migrate.ts';

export const kv: KeyValue = {
  get: async (k) => (Platform.OS === 'web' ? globalThis.localStorage?.getItem(k) ?? null : SecureStore.getItemAsync(k)),
  set: async (k, v) => (Platform.OS === 'web' ? globalThis.localStorage?.setItem(k, v) : SecureStore.setItemAsync(k, v)),
  remove: async (k) => (Platform.OS === 'web' ? globalThis.localStorage?.removeItem(k) : SecureStore.deleteItemAsync(k)),
};

const activeKeyName = 'agentbox.computers.active';
const oldSessionKey = 'agentbox.session';
const oldMachinesKey = 'agentbox.connect.sessions';

export const store = new ComputerStore(kv);

// helloDeps is how a route is checked before a credential goes to it.
export const helloDeps: HelloDeps = {
  fetch: (url, init) => fetch(url, init),
  sha256Hex: (s) => bytesToHex(sha256(utf8ToBytes(s))),
  hmacSha256Hex: (k, m) => bytesToHex(hmac(sha256, utf8ToBytes(k), utf8ToBytes(m))),
  nonce: () => base64url(Crypto.getRandomBytes(18)),
};

// phoneOf is what the computer says this phone may do over a credential:
// kept with the computer per credential, since a QR code's pairing and a
// Connect session are two phones there.
export function phoneOf(c: SavedComputer, credential: string): T.LANPhone | undefined {
  return (c.extra?.phones as Record<string, T.LANPhone> | undefined)?.[credential];
}

let onUnauthorized: (c: SavedComputer) => void = () => {};
export const whenUnauthorized = (fn: (c: SavedComputer) => void) => {
  onUnauthorized = fn;
};

export const registry = new ConnectionRegistry(store, helloDeps, {
  session: (c, s) => {
    const credential = `phone:${s.phone.id}`;
    const had = phoneOf(c, credential);
    const sendOnce = s.sendOnce === true;
    if (had && JSON.stringify(had) === JSON.stringify(s.phone) && c.extra?.sendOnce === sendOnce) return;
    void store.update(c.key, (now) => ({ ...now, extra: { ...now.extra, sendOnce, phones: { ...(now.extra?.phones as object | undefined), [credential]: s.phone } } }));
  },
  unauthorized: (c) => onUnauthorized(c),
  // Somebody is looking at a phone's screen: a drop is tried again almost at
  // once, and a computer that comes back is found within seconds. Android
  // stops the timers of an app in the background, so this costs nothing there.
  supervisor: { baseBackoff: 250, maxBackoff: 5_000 },
});

// undefined until loaded, null when no computer is open.
let active: string | null | undefined;
const listeners = new Set<() => void>();
const emit = () => {
  for (const fn of listeners) fn();
};

export const activeKey = () => active;
export const subscribeActive = (fn: () => void) => {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
};

export const useComputers = () => useSyncExternalStore(store.subscribe, store.list, store.list);

export async function setActive(key: string | null): Promise<void> {
  if (active && active !== key) registry.release(active);
  active = key;
  if (key) await kv.set(activeKeyName, key);
  else await kv.remove(activeKeyName);
  emit();
}

// whenLoaded runs fn once the saved computers are read: before that an empty
// list says nothing.
let loaded = false;
const onLoaded: (() => void)[] = [];
export function whenLoaded(fn: () => void): void {
  if (loaded) fn();
  else onLoaded.push(fn);
}

// noComputer opens none for now, without forgetting which was.
export function noComputer(): void {
  active = null;
  emit();
}

const parse = <V>(raw: string | null): V | null => {
  try {
    return raw ? (JSON.parse(raw) as V) : null;
  } catch {
    return null;
  }
};

// loadComputers reads the saved computers, making them from what an older
// version kept the first time.
export async function loadComputers(): Promise<void> {
  await store.load();
  const stored = await kv.get(activeKeyName);
  let key = stored;
  const old = parse<OldSession>(await kv.get(oldSessionKey));
  if (old || (store.list().length === 0 && (await kv.get(oldMachinesKey)))) {
    const m = migrate(old, parse<Record<string, OldMachineSession>>(await kv.get(oldMachinesKey)) ?? {});
    const saved: SavedComputer[] = [];
    for (const n of m.computers) {
      try {
        saved.push(await store.add(n));
      } catch {
        // an address that can't be read: left behind
      }
    }
    if (m.active !== undefined && saved[m.active]) key = saved[m.active].key;
    // The Connect sessions stay where connectSession.ts keeps them.
    await kv.remove(oldSessionKey);
  }
  active = key && store.get(key) ? store.get(key)!.key : null;
  if (active && active !== stored) await kv.set(activeKeyName, active);
  loaded = true;
  for (const fn of onLoaded.splice(0)) fn();
  emit();
}

// dropConnect forgets what this phone reached through AgentBox Connect: on
// one machine, or on every one (signed out). A computer also paired by QR
// code keeps that pairing and its routes; one reached only through Connect is
// removed.
export async function dropConnect(machine?: string): Promise<void> {
  for (const c of store.list()) {
    if (!c.connect || (machine && c.connect.machine !== machine)) continue;
    const gone = new Set(c.routes.filter((r) => r.kind === 'connect').map((r) => r.credential));
    const routes = c.routes.filter((r) => !gone.has(r.credential));
    if (routes.length === 0) {
      if (active === c.key) await setActive(null);
      registry.release(c.key);
      await store.remove(c.key);
      continue;
    }
    const credentials = Object.fromEntries(Object.entries(c.credentials).filter(([k]) => !gone.has(k)));
    await store.update(c.key, (now) => {
      const { connect: _, ...rest } = now;
      return { ...rest, routes, credentials };
    });
  }
}
