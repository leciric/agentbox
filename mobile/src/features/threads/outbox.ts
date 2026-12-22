// The messages on their way from this phone, and what is typed and not sent
// yet, for the open computer: shown in their chats by ChatScreen, kept on the
// phone (cache/), sent when there is a connection (outboxRules.ts says what,
// when, and what a failure means). A message is given up only by the user.
import type { QueryClient } from '@tanstack/react-query';
import * as Crypto from 'expo-crypto';
import { bytesToHex } from '@noble/hashes/utils.js';
import { useSyncExternalStore } from 'react';
import type * as T from '../../shared/api.ts';
import { t } from '../../shared/i18n.ts';
import type { ComputerCache } from '../../cache/cache.ts';
import { api, ApiError, Unsent } from '../../connection/api.ts';
import { sendsOnce, session, subscribe } from '../../connection/session.ts';
import { afterFailure, arrived, decodeOutbox, encodeOutbox, nextToSend, type Outgoing } from './outboxRules.ts';
import { chatKey, withItem } from './thread.ts';

let all: readonly Outgoing[] = [];
let drafts: Record<string, string> = {};
let client: QueryClient | undefined;
let cache: ComputerCache | undefined;
let unfollow: (() => void) | undefined;
const listeners = new Set<() => void>();

let saving: ReturnType<typeof setTimeout> | undefined;
function save(now = false) {
  clearTimeout(saving);
  if (now) cache?.saveSmall('outbox', encodeOutbox(all, drafts));
  else saving = setTimeout(() => save(true), 500);
}

function set(next: readonly Outgoing[]) {
  all = next;
  // At once: the app may be gone before a message is.
  save(true);
  for (const fn of listeners) fn();
}

const change = (id: string, to: (m: Outgoing) => Outgoing) => set(all.map((m) => (m.id === id ? to(m) : m)));
const without = (ids: readonly string[]) => {
  if (ids.length > 0) set(all.filter((m) => !ids.includes(m.id)));
};

// openOutbox takes up the messages kept of a computer, as it is opened.
export function openOutbox(queryClient: QueryClient, kept: ComputerCache | undefined): void {
  if (saving) save(true);
  unfollow?.();
  client = queryClient;
  cache = kept;
  const held = decodeOutbox(kept?.small('outbox'));
  all = held.all;
  drafts = held.drafts;
  // A message whose answer was lost is found by its chat, read again.
  const off = queryClient.getQueryCache().subscribe((ev) => {
    if (all.length === 0 || ev.type !== 'updated' || ev.action.type !== 'success' || ev.query.queryKey[0] !== 'chat') return;
    const ref = ev.query.queryKey[1] as string;
    const ids = arrived(all, ref, ev.query.state.data as T.ChatThread | undefined);
    if (ids.length > 0) without(ids);
  });
  // A route that proved itself: what waits goes.
  const offSession = subscribe(sendWaiting);
  unfollow = () => {
    off();
    offSession();
  };
  for (const fn of listeners) fn();
  sendWaiting();
}

export function send(m: Omit<Outgoing, 'id' | 'at' | 'state'>): void {
  set([...all, { ...m, id: bytesToHex(Crypto.getRandomBytes(16)), at: Date.now(), state: 'waiting' }]);
  sendWaiting(true);
}

// retry sends a message that failed again, by the user's word.
export function retry(id: string): void {
  change(id, (m) => ({ ...m, state: 'waiting', error: undefined }));
  sendWaiting(true);
}

// cancel takes a message back while it waits. One being sent can't be.
export const cancel = (id: string): void => without(all.filter((m) => m.id === id && m.state !== 'sending').map((m) => m.id));

// sendWaiting sends what waits, when there is a route; now also looks for one.
function sendWaiting(now = false): void {
  if (!now && !session()?.route) return;
  for (const m of nextToSend(all)) void sendOne(m);
}

async function sendOne(m: Outgoing): Promise<void> {
  const queryClient = client;
  change(m.id, (x) => ({ ...x, state: 'sending' }));
  let left = false;
  try {
    // A lead that never ran starts with its first message.
    if (m.start) await api.startChat(m.ref);
    left = true;
    const item = await api.sendMessage(m.ref, m.text, { id: m.id, images: m.images, files: m.files, to: m.to, intent: m.intent });
    if (queryClient !== client) return;
    queryClient?.setQueryData<T.ChatThread>(chatKey(m.ref), (thread) => (thread ? withItem(thread, item) : thread));
    without([m.id]);
    if (m.start) {
      void queryClient?.invalidateQueries({ queryKey: ['projectChat', m.ref.split('/')[0]] });
      void queryClient?.invalidateQueries({ queryKey: chatKey(m.ref) });
    }
  } catch (err) {
    if (queryClient !== client) return;
    const status = err instanceof ApiError ? err.status : 0;
    const error = err instanceof Error ? err.message : String(err);
    change(m.id, (x) => afterFailure(x, { status, left: left && !(err instanceof Unsent), error }, sendsOnce(), t('mobile.chat.maybeSent')));
    // The connection went and is back already, or this one never left it.
    if (status === 0 && session()?.route) setTimeout(sendWaiting, 1_000);
    return;
  }
  sendWaiting();
}

const subscribeOutbox = (fn: () => void) => {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
};

export const useOutbox = (): readonly Outgoing[] => useSyncExternalStore(subscribeOutbox, () => all, () => all);

// What is typed in each chat and not sent, which outlives its screen and the app.
export const draftOf = (ref: string): string => drafts[ref] ?? '';
export function setDraft(ref: string, text: string): void {
  if (draftOf(ref) === text) return;
  drafts = { ...drafts, [ref]: text };
  if (!text) delete drafts[ref];
  save();
}
export const flushOutbox = (): void => {
  if (saving) save(true);
};
