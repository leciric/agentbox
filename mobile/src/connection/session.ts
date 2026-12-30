// The computer this phone has open, and how requests reach it now. Pairing
// posts the QR code's secret to /lan/pair asking for the token
// (LANPairRequest.bearer), which the web page never gets (it keeps an
// HttpOnly cookie): the app saves the computer with it (computers.ts, in the
// phone's secure storage) and sends it as "Authorization: Bearer" on every
// request, the stream of events included. Its scopes are the phone's, set in
// AgentBox on the computer (#294).
//
// The route requests take is the computer's supervisor's to pick (the local
// network, a tunnel, AgentBox Connect, a hub), never the user's: the Session
// follows it, so a request made after a switch goes the new way.
import { useSyncExternalStore } from 'react';
import { Platform } from 'react-native';
import Constants from 'expo-constants';
import type * as T from '../shared/api.ts';
import { t } from '../shared/i18n.ts';
import { dropSession, type MachineSession } from './connectSession.ts';
import { preflight, usableRoutes, type Route } from '../shared/computers.ts';
import { activeKey, helloDeps, kv, loadComputers, noComputer, phoneOf, registry, setActive, store, subscribeActive, whenUnauthorized } from './computers.ts';
import { OwedUnpairs } from './owed.ts';
import { isTailnet, parsePairingLink } from './pairing.ts';

export interface Session {
  // key is the saved computer's (computers.ts), which stays the same
  // whatever route the phone reaches it over.
  key: string;
  name: string;
  // origin and token are where requests go now, and what they carry: the
  // route the computer's supervisor picked, or, before it picked one, the
  // first to try, which requests wait on (routed) rather than use.
  origin: string;
  token: string;
  phone: T.LANPhone;
  // route is the route in use, while connected: requests go only there.
  route?: Route;
  // connect is set when the phone reaches the computer through its AgentBox
  // Connect account (connectSession.ts) rather than a QR code.
  connect?: { machine: string; name: string };
}

// undefined while it is read from storage at start, null when not paired.
let current: Session | null | undefined;
const listeners = new Set<() => void>();
let unfollow: (() => void) | undefined;
let followed: string | undefined;

// derive is the open computer as a Session: the same object while nothing
// in it changed, as useSyncExternalStore wants.
function derive(): Session | null | undefined {
  const key = activeKey();
  if (key === undefined) return undefined;
  const c = key ? store.get(key) : undefined;
  if (!c) return null;
  const sup = registry.supervisor(c.key);
  // A saved computer is this phone's for as long as it is saved: with no
  // route usable right now it is one that can't be reached, never one that
  // isn't paired, which would take every screen away.
  const route = sup.route ?? usableRoutes(c)[0] ?? c.routes[0];
  const cred = route && (c.credentials[route.credential] ?? Object.values(c.credentials)[0]);
  if (!route || !cred) return null;
  const phone = phoneOf(c, route.credential) ?? Object.values((c.extra?.phones as Record<string, T.LANPhone> | undefined) ?? {})[0] ?? { id: cred.phone, name: phoneName(), paired: '', scopes: [] };
  const next: Session = {
    key: c.key,
    name: c.name,
    origin: route.url,
    token: cred.token,
    phone,
    ...(sup.route ? { route: sup.route } : {}),
    ...(c.connect ? { connect: { machine: c.connect.machine, name: c.name } } : {}),
  };
  return current && JSON.stringify(current) === JSON.stringify(next) ? current : next;
}

function update() {
  const key = activeKey();
  if (key !== followed) {
    unfollow?.();
    unfollow = undefined;
    followed = key ?? undefined;
    if (key) unfollow = registry.supervisor(key).subscribe(update);
  }
  const next = derive();
  if (next === current) return;
  current = next;
  for (const fn of listeners) fn();
}

store.subscribe(update);
subscribeActive(update);
// A computer that no longer knows this phone: unpaired there, or the phone
// signed out. The pairing is gone for good, so back to pairing rather than
// reconnecting to no end.
whenUnauthorized((c) => {
  if (c.key === activeKey()) void forget();
});

export function session(): Session | null | undefined {
  return current;
}

// supervisor is the open computer's connection owner.
export function supervisor() {
  const key = activeKey();
  return key ? registry.supervisor(key) : undefined;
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
    await loadComputers();
  } catch {
    // Secure storage that can't be read now may be at the next start: which
    // computer was open isn't forgotten for it.
    noComputer();
  }
  update();
  // Before anything is drawn: what is on the first screen is what the phone
  // kept, and the connection is on its way meanwhile.
  supervisor()?.start();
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
  const c = await store.add({
    url: parsed.origin,
    credential: { token: out.token, phone: out.phone.id },
    id: out.computer?.id,
    name: out.computer?.name,
    reported: out.computer?.routes,
    extra: { phones: { [`phone:${out.phone.id}`]: out.phone } },
  });
  await setActive(c.key);
  return current!;
}

// openMachine makes one of the Connect account's computers this phone's,
// with the session it already has there (connectSession.ts): saved with its
// Connect route, and with the computer's other routes once it says them.
export async function openMachine(machine: { id: string; name: string }, m: MachineSession): Promise<Session> {
  const had = store.byMachine(machine.id);
  const c = await store.add({
    url: m.origin,
    credential: { token: m.token, phone: m.phone.id },
    id: had?.id || undefined,
    name: machine.name,
    connect: { machine: machine.id },
    extra: { phones: { [`phone:${m.phone.id}`]: m.phone } },
  });
  await setActive(c.key);
  return current!;
}

// routeWait is how long a request made before the supervisor has proven a
// route waits for one: a preflight takes at most its hello's 2.5 seconds.
export const routeWait = 6_000;

// routed is the session once its supervisor has a route that proved itself,
// waiting for one up to routeWait: a request never sends the token to a
// route that didn't (the first saved one, say: an address on a network the
// phone left, or a pairing the computer forgot, whose every refusal counts
// against the phone's address there). It fails at once, with why, when the
// supervisor is waiting out a backoff or the network.
//
// patient waits through a backoff too, for a read whose connection dropped
// under it: the next try is a moment away.
export async function routed(wait = routeWait, patient = false): Promise<Session> {
  const sup = supervisor();
  const s = current;
  if (!s || !sup) throw new Error('not paired');
  if (s.route) return s;
  sup.start();
  return new Promise<Session>((resolve, reject) => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const done = (fn: () => void) => {
      off();
      clearTimeout(timer);
      fn();
    };
    const look = () => {
      const now = current;
      if (now?.route) return done(() => resolve(now));
      const st = sup.current;
      if (now !== undefined && !now) return done(() => reject(new Error('not paired')));
      if ((st.phase === 'backoff' && !patient) || st.phase === 'waiting') return done(() => reject(unconnected(s.origin, st.error)));
    };
    const off = subscribe(look);
    timer = setTimeout(() => done(() => reject(unconnected(s.origin, sup.current.phase === 'connecting' ? sup.current.error : undefined))), wait);
    look();
  });
}

// unconnected is why no route reached the computer.
function unconnected(origin: string, error?: string): Error {
  const err = unreachable(origin);
  return error ? new Error(`${err.message} (${error})`) : err;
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

// leave goes back to the list of the Connect account's computers, keeping
// the computer saved for coming back.
export async function leave(): Promise<void> {
  await setActive(null);
}

// forget drops the computer on this phone only: the daemon revoked it, or it
// is being unpaired. Through Connect, the next list of computers asks that
// one for a new session.
export async function forget(): Promise<void> {
  const key = activeKey();
  const c = key ? store.get(key) : undefined;
  await leave();
  if (!c) return;
  registry.release(c.key);
  await store.remove(c.key);
  if (c.connect) await dropSession(c.connect.machine);
}

// refused is a request the computer answered 401: it may have unpaired this
// phone, or something on the way answered for it. The supervisor asks the
// computer itself (its hello), and only its word forgets the pairing, and
// with it everything kept of it (whenUnauthorized above).
export function refused(token: string): void {
  // One sent with a token replaced meanwhile says nothing of the new one.
  if (current?.token === token) supervisor()?.wakeup('retry');
}

// isOpen says a computer is the one open now, also after it turned out to be
// one paired another way too (ComputerStore's aliases).
export const isOpen = (key: string | undefined): boolean => !!key && !!current && (key === current.key || store.get(key)?.key === current.key);

// sendsOnce says the open computer takes a message sent twice once
// (LANSession.sendOnce), as it said when last connected.
export function sendsOnce(): boolean {
  const key = activeKey();
  return !!key && store.get(key)?.extra?.sendOnce === true;
}

// tellUnpaired is POST /lan/unpair, which forgets the phone's token there,
// and its push notifications with it. It answers the status.
async function tellUnpaired(origin: string, token: string): Promise<number> {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 10_000);
  try {
    return (await fetch(`${origin}/lan/unpair`, { method: 'POST', headers: { Authorization: `Bearer ${token}` }, signal: abort.signal })).status;
  } finally {
    clearTimeout(timer);
  }
}

const owed = new OwedUnpairs({ kv, preflight: (c, r) => preflight(helloDeps, c, r), unpair: tellUnpaired });

// settleUnpairs tells the computers this phone left while they couldn't be
// reached.
export const settleUnpairs = (): Promise<void> => owed.settle().catch(() => {});

// unpair revokes this phone in AgentBox, then forgets it. The computer may be
// off, or have paired this phone twice (by QR code and through Connect):
// whatever it wasn't told is told later (owed.ts).
export async function unpair(): Promise<void> {
  const key = activeKey();
  const c = key ? store.get(key) : undefined;
  if (c) await owed.add(c).catch(() => {});
  await forget();
  void settleUnpairs();
}

// refreshPhone reads the phone's scopes again, which the computer may have
// changed, and the computer's routes (computers.ts keeps both).
export async function refreshPhone(): Promise<void> {
  const key = activeKey();
  if (key) await registry.refresh(key);
}

// can says whether the phone has a scope: "read", "chat", "answer", "merge",
// "agents".
export const can = (s: Session | null | undefined, scope: string) => !!s?.phone.scopes?.includes(scope);
