// The hub account this phone signed in to (hub.ts), kept in secure storage
// beside the machine it reaches (session.ts): the hub's session outlives the
// machine, so the phone can switch to another of the account's machines, or
// come back to the list when one removes it, without signing in again.
import { useSyncExternalStore } from 'react';
import { Platform } from 'react-native';
import * as Crypto from 'expo-crypto';
import * as Linking from 'expo-linking';
import * as SecureStore from 'expo-secure-store';
import * as WebBrowser from 'expo-web-browser';
import type * as T from '../shared/api.ts';
import { t } from '../shared/i18n.ts';
import { authorizeURL, base64url, environmentsPath, logoutPath, normalizeHubURL, parseRedirect, phoneTokenPath, sortMachines, type Machine } from './hub.ts';
import { phoneName } from './session.ts';

export interface HubSignIn {
  url: string;
  token: string;
  user: T.HubUser;
}

const key = 'agentbox.hub';
// The address last signed in to, kept after signing out to fill the field in.
const lastKey = 'agentbox.hub.last';

const storage = {
  get: async (k: string) => (Platform.OS === 'web' ? globalThis.localStorage?.getItem(k) ?? null : SecureStore.getItemAsync(k)),
  set: async (k: string, v: string) => (Platform.OS === 'web' ? globalThis.localStorage?.setItem(k, v) : SecureStore.setItemAsync(k, v)),
  remove: async (k: string) => (Platform.OS === 'web' ? globalThis.localStorage?.removeItem(k) : SecureStore.deleteItemAsync(k)),
};

let current: HubSignIn | null = null;
let last = '';
const listeners = new Set<() => void>();

function set(next: HubSignIn | null) {
  current = next;
  for (const fn of listeners) fn();
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

export const hubSignIn = () => current;
export const lastHub = () => last;
export const useHub = () => useSyncExternalStore(subscribe, hubSignIn, hubSignIn);

export async function loadHub(): Promise<void> {
  try {
    last = (await storage.get(lastKey)) ?? '';
    const raw = await storage.get(key);
    set(raw ? (JSON.parse(raw) as HubSignIn) : null);
  } catch {
    set(null);
  }
}

// On the web, the browser's window comes back to /hub-connect, which hands
// its address to the window that opened it (app/hub-connect.tsx).
WebBrowser.maybeCompleteAuthSession();

async function errorOf(res: Response): Promise<string> {
  const text = await res.text().catch(() => '');
  try {
    return (JSON.parse(text) as T.Error).error || `HTTP ${res.status}`;
  } catch {
    return text.trim() || `HTTP ${res.status}`;
  }
}

// signIn signs in to the hub at raw in the in-app browser. It answers null
// when the user closed the browser or said no.
export async function signIn(raw: string): Promise<HubSignIn | null> {
  const hub = normalizeHubURL(raw);
  if (!hub) throw new Error(t('mobile.hub.notAnAddress'));
  const info = await fetch(`${hub}/v1/hub`).catch(() => null);
  if (!info) throw new Error(t('mobile.unreachable', { host: new URL(hub).host }));
  if (!info.ok) throw new Error(t('mobile.hub.notAHub', { host: new URL(hub).host }));
  const verifier = base64url(Crypto.getRandomBytes(48));
  const challenge = base64url(new Uint8Array(await Crypto.digest(Crypto.CryptoDigestAlgorithm.SHA256, new TextEncoder().encode(verifier))));
  const state = base64url(Crypto.getRandomBytes(16));
  const redirect = Linking.createURL('hub-connect');
  const result = await WebBrowser.openAuthSessionAsync(authorizeURL(hub, { redirect, state, challenge, label: phoneName() }), redirect);
  if (result.type !== 'success') return null;
  const back = parseRedirect(result.url, state);
  if ('error' in back) {
    if (back.error === 'access_denied') return null;
    throw new Error(t('mobile.hub.signInFailed', { error: back.error }));
  }
  const res = await fetch(`${hub}${phoneTokenPath}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: back.code, verifier, redirectURI: redirect }),
  });
  if (!res.ok) throw new Error(await errorOf(res));
  const session = (await res.json()) as T.HubSession;
  const next = { url: hub, token: session.token, user: session.user };
  last = hub;
  await storage.set(key, JSON.stringify(next));
  await storage.set(lastKey, hub);
  set(next);
  return next;
}

// machines lists the account's machines. A 401 means the hub ended the
// session (revoked under Devices, or the account's password changed): the
// phone signs out.
export async function machines(): Promise<Machine[]> {
  const h = current;
  if (!h) return [];
  const res = await fetch(`${h.url}${environmentsPath}`, { headers: { Authorization: `Bearer ${h.token}` } }).catch(() => null);
  if (!res) throw new Error(t('mobile.unreachable', { host: new URL(h.url).host }));
  if (res.status === 401) {
    await forgetHub();
    throw new Error(t('mobile.hub.signedOut'));
  }
  if (!res.ok) throw new Error(await errorOf(res));
  return sortMachines((await res.json()) as Machine[]);
}

export async function forgetHub(): Promise<void> {
  await storage.remove(key);
  set(null);
}

// signOut ends the phone's session on the hub, and forgets it.
export async function signOut(): Promise<void> {
  const h = current;
  if (h) await fetch(`${h.url}${logoutPath}`, { method: 'POST', headers: { Authorization: `Bearer ${h.token}` } }).catch(() => {});
  await forgetHub();
}
