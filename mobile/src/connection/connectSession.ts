// The AgentBox Connect account this phone signed in to (connect.ts), and a
// session of its own with each of the account's computers, kept in secure
// storage. Signing in lists the computers and connects to each by itself:
// a one-time credential from the service, redeemed with the computer for the
// same session a QR code pairing gives. Opening one then makes it the phone's
// computer (session.ts) with nothing more to ask; switching to another is
// instant. A computer that asks for new devices to be approved shows a code
// here until someone approves it there.
import { useSyncExternalStore } from 'react';
import { Platform } from 'react-native';
import * as Crypto from 'expo-crypto';
import * as Linking from 'expo-linking';
import * as SecureStore from 'expo-secure-store';
import * as WebBrowser from 'expo-web-browser';
import type * as T from '../shared/api.ts';
import { t } from '../shared/i18n.ts';
import {
  authorizeURL,
  base64url,
  Client,
  ConnectError,
  defaultService,
  deletionPage,
  deletionURL,
  discoverService,
  exchangeCode,
  newDeviceKey,
  normalizeService,
  originOf,
  parseRedirect,
  pkceChallenge,
  redeem,
  saysDeleted,
  waiting,
  type Account,
  type DeviceKey,
  type Machine,
} from './connect.ts';
import { dropConnect } from './computers.ts';

export interface ConnectAccount {
  service: string;
  token: string;
  account: Account;
  device: { id: string; name: string };
}

// MachineSession is what this phone has with one computer: its session once
// redeemed (origin, token, phone), or why not yet.
export interface MachineSession {
  origin: string;
  token: string;
  phone: T.LANPhone;
}

export type MachineState =
  | { state: 'connecting' }
  | { state: 'connected'; session: MachineSession }
  | { state: 'approval'; code: string; expiresAt: number }
  | { state: 'offline'; message: string }
  // retryAt (ms): the computer asked to wait until then (Retry-After), and
  // the refresh leaves it alone till then; a tap still tries at once.
  | { state: 'error'; message: string; retryAt?: number };

export interface ConnectView {
  account: ConnectAccount | null;
  machines: Machine[] | undefined;
  states: Record<string, MachineState>;
  error?: string;
  // The account was deleted, until the next sign-in.
  deleted?: boolean;
}

const accountKey = 'agentbox.connect';
const deviceKeyKey = 'agentbox.connect.key';
const sessionsKey = 'agentbox.connect.sessions';

const storage = {
  get: async (k: string) => (Platform.OS === 'web' ? globalThis.localStorage?.getItem(k) ?? null : SecureStore.getItemAsync(k)),
  set: async (k: string, v: string) => (Platform.OS === 'web' ? globalThis.localStorage?.setItem(k, v) : SecureStore.setItemAsync(k, v)),
  remove: async (k: string) => (Platform.OS === 'web' ? globalThis.localStorage?.removeItem(k) : SecureStore.deleteItemAsync(k)),
};

// The service: connect.useagentbox.dev, or another for development
// (EXPO_PUBLIC_AGENTBOX_CONNECT_URL, e.g. a local `wrangler dev`).
export const service = normalizeService(process.env.EXPO_PUBLIC_AGENTBOX_CONNECT_URL ?? '') ?? defaultService;

let view: ConnectView = { account: null, machines: undefined, states: {} };
let key: DeviceKey | null = null;
let sessions: Record<string, MachineSession> = {};
const listeners = new Set<() => void>();

function emit(next: Partial<ConnectView>) {
  view = { ...view, ...next };
  for (const fn of listeners) fn();
}

function setState(id: string, s: MachineState | undefined) {
  const states = { ...view.states };
  if (s) states[id] = s;
  else delete states[id];
  emit({ states });
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

export const connectView = () => view;
export const useConnect = () => useSyncExternalStore(subscribe, connectView, connectView);

const jti = () => base64url(Crypto.getRandomBytes(16));
const client = () => (view.account && key ? new Client(view.account.service, key, view.account.token, jti) : null);

async function saveSessions() {
  await storage.set(sessionsKey, JSON.stringify(sessions));
}

export async function loadConnect(): Promise<void> {
  try {
    const [a, k, s] = await Promise.all([storage.get(accountKey), storage.get(deviceKeyKey), storage.get(sessionsKey)]);
    key = k ? (JSON.parse(k) as DeviceKey) : null;
    sessions = s ? (JSON.parse(s) as Record<string, MachineSession>) : {};
    const account = a && key ? (JSON.parse(a) as ConnectAccount) : null;
    const states: Record<string, MachineState> = {};
    for (const [id, session] of Object.entries(sessions)) states[id] = { state: 'connected', session };
    emit({ account, states });
  } catch {
    emit({ account: null, states: {} });
  }
}

// On the web, the browser's window comes back to /connect, which hands its
// address to the window that opened it (app/connect.tsx).
WebBrowser.maybeCompleteAuthSession();

async function deviceKey(): Promise<DeviceKey> {
  if (key) return key;
  key = newDeviceKey(Crypto.getRandomBytes(48));
  await storage.set(deviceKeyKey, JSON.stringify(key));
  return key;
}

const servicesKey = 'agentbox.connect.services';

// knownServices are the services this phone offers to sign in to:
// AgentBox Connect (or the one EXPO_PUBLIC_AGENTBOX_CONNECT_URL names) first,
// then the hubs signed in to before, most recent first.
export async function knownServices(): Promise<string[]> {
  let saved: string[] = [];
  try {
    saved = JSON.parse((await storage.get(servicesKey)) ?? '[]') as string[];
  } catch {
    // none
  }
  return [service, ...saved.filter((s) => s !== service)];
}

async function rememberService(s: string) {
  if (s === service) return;
  const list = (await knownServices()).filter((x) => x !== service && x !== s);
  await storage.set(servicesKey, JSON.stringify([s, ...list].slice(0, 10)));
}

// signIn signs in to AgentBox Connect in the in-app browser, with GitHub or
// Google there, or to a hub at the address typed (at), with the hub's own
// sign-ins: a hub speaks Connect's API. It answers false when the user
// closed the browser or said no.
export async function signIn(deviceName: string, at?: string): Promise<boolean> {
  let svc = service;
  if (at) {
    const typed = normalizeService(at);
    if (!typed) throw new Error(t('mobile.connect.notAHub', { address: at }));
    svc = await discoverService(typed);
  }
  const k = await deviceKey();
  const verifier = base64url(Crypto.getRandomBytes(48));
  const state = base64url(Crypto.getRandomBytes(16));
  const redirect = Linking.createURL('connect');
  const result = await WebBrowser.openAuthSessionAsync(authorizeURL(svc, { redirect, state, challenge: pkceChallenge(verifier), deviceName }), redirect);
  if (result.type !== 'success') return false;
  const back = parseRedirect(result.url, state);
  if ('error' in back) {
    if (back.error === 'access_denied') return false;
    throw new Error(t('mobile.connect.signInFailed', { error: back.error }));
  }
  const tok = await exchangeCode(svc, k, { code: back.code, verifier, redirect, jti: jti() }).catch((err: unknown) => {
    throw err instanceof ConnectError ? err : new Error(t('mobile.unreachable', { host: new URL(svc).host }));
  });
  const account: ConnectAccount = { service: svc, token: tok.access_token, account: tok.account, device: tok.device };
  await storage.set(accountKey, JSON.stringify(account));
  await rememberService(svc);
  emit({ account, machines: undefined, error: undefined, deleted: undefined });
  void refresh();
  return true;
}

let refreshing: Promise<void> | null = null;

// refresh lists the account's computers and connects to every one this phone
// has no session with yet. A 401 means the service signed this device out
// (on the account page, or another device did): the phone signs out too.
export function refresh(): Promise<void> {
  refreshing ??= (async () => {
    const c = client();
    if (!c) return;
    try {
      const list = await c.machines();
      emit({ machines: list, error: undefined });
      let dropped = false;
      for (const id of Object.keys(sessions)) {
        if (!list.some((m) => m.id === id)) {
          delete sessions[id];
          await dropConnect(id);
          setState(id, undefined);
          dropped = true;
        }
      }
      if (dropped) await saveSessions();
      await Promise.all(list.filter((m) => !sessions[m.id] && !busy.has(m.id) && !waiting(view.states[m.id])).map((m) => connectTo(m)));
    } catch (err) {
      if (err instanceof ConnectError && err.status === 401) {
        await clearConnect();
        emit({ error: t('mobile.connect.signedOut') });
        return;
      }
      emit({ error: err instanceof ConnectError ? err.message : t('mobile.unreachable', { host: new URL(c.service).host }) });
    }
  })().finally(() => {
    refreshing = null;
  });
  return refreshing;
}

const busy = new Set<string>();


// connectTo gets this phone a session with one computer: a credential from
// the service, redeemed with the computer. When the computer asks for new
// devices to be approved, it shows the code and tries again every few
// seconds while the credential lasts.
export async function connectTo(m: Machine): Promise<void> {
  const c = client();
  if (!c || busy.has(m.id)) return;
  busy.add(m.id);
  setState(m.id, { state: 'connecting' });
  try {
    const b = await c.bootstrap(m.id);
    for (;;) {
      try {
        const out = await redeem(c.key, b.redeemUrl, b.credential, jti()).catch((err: unknown) => {
          throw err instanceof ConnectError ? err : new ConnectError(0, 'unreachable', t('mobile.unreachable', { host: new URL(b.redeemUrl).host }));
        });
        const session: MachineSession = { origin: originOf(b.redeemUrl), token: out.token, phone: out.phone as unknown as T.LANPhone };
        if (!view.account) return; // signed out meanwhile
        sessions[m.id] = session;
        await saveSessions();
        setState(m.id, { state: 'connected', session });
        return;
      } catch (err) {
        const code = err instanceof ConnectError && err.body.approvalRequired ? String(err.body.approvalCode ?? b.approvalCode ?? '') : '';
        if (!code) throw err;
        if (Date.now() / 1000 > b.expiresAt) throw new ConnectError(403, 'expired', t('mobile.connect.approvalExpired'));
        setState(m.id, { state: 'approval', code, expiresAt: b.expiresAt });
        await new Promise((r) => setTimeout(r, 3000));
        if (!view.account) return;
      }
    }
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    const retryAt = err instanceof ConnectError && err.retryAfter > 0 ? Date.now() + err.retryAfter * 1000 : undefined;
    setState(m.id, err instanceof ConnectError && err.code === 'machine_offline' ? { state: 'offline', message } : { state: 'error', message, retryAt });
  } finally {
    busy.delete(m.id);
  }
}

// dropSession forgets this phone's session with a computer that refused it
// (removed on the computer, or the device signed out): the next refresh asks
// for a new one.
export async function dropSession(id: string): Promise<void> {
  if (!sessions[id]) return;
  delete sessions[id];
  await saveSessions();
  setState(id, undefined);
}

async function clearConnect(): Promise<void> {
  sessions = {};
  await dropConnect();
  await Promise.all([storage.remove(accountKey), storage.remove(sessionsKey)]);
  emit({ account: null, machines: undefined, states: {}, error: undefined });
}

// deleteAccount deletes the whole account, on the service's page in the in-app
// browser, where the person signs in anew and confirms. Every computer on it
// then ends this phone's session there itself. 'kept' is their closing the
// page without deleting.
export async function deleteAccount(): Promise<'deleted' | 'kept' | 'unsupported'> {
  const c = client();
  const account = view.account;
  if (!c || !account) return 'kept';
  const unreachable = (err: unknown) => (err instanceof ConnectError ? err : new Error(t('mobile.unreachable', { host: new URL(c.service).host })));
  const page = await deletionPage(c.service).catch((err: unknown) => {
    throw unreachable(err);
  });
  if (!page) return 'unsupported';
  const state = base64url(Crypto.getRandomBytes(16));
  const redirect = Linking.createURL('connect');
  const result = await WebBrowser.openAuthSessionAsync(deletionURL(page, { account: account.account.id, redirect, state }), redirect);
  let deleted = result.type === 'success' && saysDeleted(result.url, state);
  if (!deleted) {
    // Closed, perhaps after deleting: the service no longer knows this phone.
    await c.me().catch((err: unknown) => {
      deleted = err instanceof ConnectError && err.status === 401;
      if (!deleted) throw unreachable(err);
    });
  }
  if (!deleted) return 'kept';
  await clearConnect();
  emit({ deleted: true });
  return 'deleted';
}

// signOut removes this phone from every computer and signs it out of the
// service, which ends its sessions on every computer too, including one off
// right now. The device key stays: it is no one's without a token.
export async function signOut(): Promise<void> {
  const c = client();
  const all = Object.values(sessions);
  await Promise.all(all.map((s) => fetch(`${s.origin}/lan/unpair`, { method: 'POST', headers: { Authorization: `Bearer ${s.token}` } }).catch(() => {})));
  if (c && view.account) await c.signOutDevice(view.account.device.id).catch(() => {});
  await clearConnect();
}

