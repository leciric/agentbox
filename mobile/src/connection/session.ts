// The daemon this phone is paired with, and its token. Pairing posts the QR
// code's secret to /lan/pair asking for the token (LANPairRequest.bearer),
// which the web page never gets (it keeps an HttpOnly cookie): the app keeps it
// in the phone's secure storage (Keychain, Keystore) and sends it as
// "Authorization: Bearer" on every request, the stream of events included.
// Its scopes are the phone's, set in AgentBox on the computer (#294).
// After t3code's apps/mobile/src/persistence/mobile-secure-storage.ts.
import { useSyncExternalStore } from 'react';
import { Platform } from 'react-native';
import * as SecureStore from 'expo-secure-store';
import Constants from 'expo-constants';
import type * as T from '../shared/api.ts';
import { t } from '../shared/i18n.ts';
import { machineOrigin } from './hub.ts';
import { signOut } from './hubSession.ts';
import { isTailnet, parsePairingLink } from './pairing.ts';

export interface Session {
  origin: string;
  token: string;
  phone: T.LANPhone;
  // hub is set when the phone reaches the machine through its hub account
  // (hub.ts) rather than a pairing: origin is then the machine below the hub,
  // and token the hub's session.
  hub?: { url: string; environment: string; name: string };
}

const key = 'agentbox.session';

// Secure storage on a phone; the browser's storage for Expo's web build, which
// is for development (scripts/lan-forward.mjs).
const storage = {
  get: async () => (Platform.OS === 'web' ? globalThis.localStorage?.getItem(key) ?? null : SecureStore.getItemAsync(key)),
  set: async (value: string) => (Platform.OS === 'web' ? globalThis.localStorage?.setItem(key, value) : SecureStore.setItemAsync(key, value)),
  remove: async () => (Platform.OS === 'web' ? globalThis.localStorage?.removeItem(key) : SecureStore.deleteItemAsync(key)),
};

// undefined while it is read from storage at start, null when not paired.
let current: Session | null | undefined;
const listeners = new Set<() => void>();

function set(next: Session | null) {
  current = next;
  for (const fn of listeners) fn();
}

export function session(): Session | null | undefined {
  return current;
}

export function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

export function useSession(): Session | null | undefined {
  return useSyncExternalStore(subscribe, session, session);
}

export async function loadSession(): Promise<void> {
  try {
    const raw = await storage.get();
    set(raw ? (JSON.parse(raw) as Session) : null);
  } catch {
    set(null);
  }
}

// phoneName is what AgentBox on the computer lists this phone as.
export function phoneName(): string {
  return Constants.deviceName || (Platform.OS === 'ios' ? 'iPhone' : Platform.OS === 'android' ? 'Android phone' : 'Phone app');
}

async function errorOf(res: Response): Promise<string> {
  const text = await res.text().catch(() => '');
  try {
    return (JSON.parse(text) as T.Error).error || `HTTP ${res.status}`;
  } catch {
    return text.trim() || `HTTP ${res.status}`;
  }
}

// pair pairs with the daemon a QR code or pasted link points at.
export async function pair(link: string): Promise<Session> {
  const parsed = parsePairingLink(link);
  if (!parsed) throw new Error('not a pairing link');
  const res = await fetch(`${parsed.origin}/lan/pair`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ secret: parsed.secret, name: phoneName(), bearer: true } satisfies T.LANPairRequest),
  }).catch(() => {
    throw unreachable(parsed.origin);
  });
  if (!res.ok) throw new Error(await errorOf(res));
  const out = (await res.json()) as T.LANSession;
  if (!out.token) throw new Error('this AgentBox is too old for the phone app: update it on your computer');
  const next = { origin: parsed.origin, token: out.token, phone: out.phone };
  await storage.set(JSON.stringify(next));
  set(next);
  return next;
}

// connectThroughHub reaches one of the hub account's machines (hub.ts): the
// machine adds this phone, with the scopes a new pairing gets, the first time
// it asks.
export async function connectThroughHub(hub: { url: string; token: string }, machine: { id: string; name: string }): Promise<Session> {
  const origin = machineOrigin(hub.url, machine.id);
  const res = await fetch(`${origin}/lan/session`, { headers: { Authorization: `Bearer ${hub.token}` } }).catch(() => {
    throw unreachable(hub.url);
  });
  if (res.status === 404) throw new Error(t('mobile.hub.tooOld', { name: machine.name }));
  if (!res.ok) throw new Error(await errorOf(res));
  const { phone } = (await res.json()) as T.LANSession;
  const next: Session = { origin, token: hub.token, phone, hub: { url: hub.url, environment: machine.id, name: machine.name } };
  await storage.set(JSON.stringify(next));
  set(next);
  return next;
}

// unreachable is why fetching from origin failed, in the user's words: on an
// address in a tailnet, that this phone isn't on it.
export function unreachable(origin: string): Error {
  const host = new URL(origin).hostname;
  if (isTailnet(origin)) return new Error(t('mobile.notOnTailnet', { host }));
  // fetch fails only when nothing answered: its own words are the platform's
  // ("java.net.ConnectException: …"), which say nothing to the user.
  return new Error(t('mobile.unreachable', { host }));
}

// forget drops the pairing on this phone only: the daemon revoked it, or it
// is being unpaired.
export async function forget(): Promise<void> {
  await storage.remove();
  set(null);
}

// unpair revokes this phone in AgentBox, then forgets it. Through a hub, it
// signs out of the hub too: the machine keeps that session out for good.
export async function unpair(): Promise<void> {
  const s = current;
  if (s) await fetch(`${s.origin}/lan/unpair`, { method: 'POST', headers: { Authorization: `Bearer ${s.token}` } }).catch(() => {});
  if (s?.hub) await signOut();
  await forget();
}

// refreshPhone reads the phone's scopes again, which the computer may have
// changed, and notices a pairing revoked meanwhile.
export async function refreshPhone(): Promise<void> {
  const s = current;
  if (!s) return;
  // Unreachable (offline, the computer asleep): read again on the next start.
  const res = await fetch(`${s.origin}/lan/session`, { headers: { Authorization: `Bearer ${s.token}` } }).catch(() => null);
  if (!res) return;
  if (res.status === 401) return forget();
  if (!res.ok) return;
  const { phone } = (await res.json()) as T.LANSession;
  if (JSON.stringify(phone.scopes) === JSON.stringify(s.phone.scopes) && phone.name === s.phone.name) return;
  const next = { ...s, phone };
  await storage.set(JSON.stringify(next));
  set(next);
}

// can says whether the phone has a scope: "read", "chat", "answer", "merge".
export const can = (s: Session | null | undefined, scope: string) => !!s?.phone.scopes?.includes(scope);
