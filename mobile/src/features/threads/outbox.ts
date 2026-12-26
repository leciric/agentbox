// The messages on their way from this phone, and what is typed and not sent
// yet, for the open computer: shown in their chats by ChatScreen, kept on the
// phone (cache/), sent when there is a connection (outboxRules.ts says what,
// when, and what a failure means). A message is given up only by the user.
import type { QueryClient } from '@tanstack/react-query';
import * as Crypto from 'expo-crypto';
import { bytesToHex } from '@noble/hashes/utils.js';
import { useMemo, useSyncExternalStore } from 'react';
import type * as T from '../../shared/api.ts';
import { t } from '../../shared/i18n.ts';
import type { ComputerCache } from '../../cache/cache.ts';
import { api, ApiError, Unsent } from '../../connection/api.ts';
import { isOpen, sendsOnce, session, subscribe } from '../../connection/session.ts';
import { forgetOldDrafts, oldDrafts } from '../updates/kept.ts';
import { arrived, decodeOutbox, encodeOutbox, unsaved, type Outgoing } from './outboxRules.ts';
import { Sender } from './sender.ts';
import { chatKey, withItem } from './thread.ts';

const newID = () => bytesToHex(Crypto.getRandomBytes(16));

let sender: Sender | undefined;
let drafts: Record<string, string> = {};
let cache: ComputerCache | undefined;
let unfollow: (() => void) | undefined;
const none: readonly Outgoing[] = [];
const list = (): readonly Outgoing[] => sender?.list() ?? none;
const listeners = new Set<() => void>();

let saving: ReturnType<typeof setTimeout> | undefined;
// written says the last save reached the phone's storage.
let written = true;
function save(now = false) {
  clearTimeout(saving);
  saving = undefined;
  if (now) written = cache?.saveUnsent(encodeOutbox(list(), drafts)) ?? true;
  else saving = setTimeout(() => save(true), 500);
}

// openOutbox takes up the messages kept of a computer, as it is opened. They
// go to that one only, whichever is open by the time they can.
export function openOutbox(computer: string | undefined, queryClient: QueryClient, kept: ComputerCache | undefined): void {
  if (saving) save(true);
  sender?.close();
  unfollow?.();
  cache = kept;
  const held = decodeOutbox(kept?.unsent());
  written = true;
  drafts = held.drafts;
  const mine = new Sender(held.all, {
    isOpen: () => isOpen(computer),
    routed: () => !!session()?.route,
    sendOnce: sendsOnce,
    start: (ref) => api.startChat(ref),
    send: (m) => api.sendMessage(m.ref, m.text, { id: m.id, images: m.images, files: m.files, to: m.to, intent: m.intent }),
    failure: (err) => ({ status: err instanceof ApiError ? err.status : 0, left: !(err instanceof Unsent), error: err instanceof Error ? err.message : String(err) }),
    took: (m, item) => {
      if (m.start) void queryClient.invalidateQueries({ queryKey: ['projectChat', m.ref.split('/')[0]] });
      const thread = queryClient.getQueryData<T.ChatThread>(chatKey(m.ref));
      if (thread) queryClient.setQueryData<T.ChatThread>(chatKey(m.ref), withItem(thread, item));
      else void queryClient.invalidateQueries({ queryKey: chatKey(m.ref) });
      return !!thread;
    },
    changed: () => {
      if (sender !== mine) return;
      // At once: the app may be gone before a message is.
      save(true);
      for (const fn of listeners) fn();
    },
    newID,
    unsure: () => t('mobile.chat.maybeSent'),
  });
  sender = mine;
  // What an update of a version that kept drafts elsewhere left there.
  const old = kept && oldDrafts();
  if (old) {
    drafts = { ...old, ...drafts };
    save(true);
    if (written) forgetOldDrafts();
  }
  // A message whose answer was lost is found by its chat, read again.
  const off = queryClient.getQueryCache().subscribe((ev) => {
    if (mine.list().length === 0 || ev.type !== 'updated' || ev.action.type !== 'success' || ev.query.queryKey[0] !== 'chat') return;
    mine.drop(arrived(mine.list(), ev.query.queryKey[1] as string, ev.query.state.data as T.ChatThread | undefined));
  });
  // A route that proved itself: what waits goes.
  const offSession = subscribe(() => mine.sendWaiting());
  unfollow = () => {
    off();
    offSession();
  };
  for (const fn of listeners) fn();
  mine.sendWaiting();
}

export const send = (m: Omit<Outgoing, 'id' | 'at' | 'state'>): void => sender?.add({ ...m, id: newID(), at: Date.now(), state: 'waiting' });
export const retry = (id: string): void => sender?.retry(id);
export const cancel = (id: string): void => sender?.cancel(id);
// A message still on the phone, held while it is edited (sender.ts).
export const hold = (id: string): boolean => sender?.hold(id) ?? false;
export const release = (id: string): void => sender?.release(id);
export const edit = (id: string, text: string): boolean => sender?.edit(id, text) ?? false;

// joinUnsent joins what two records of the same computer had unsent
// (client.ts, when they turn out to be one).
export function joinUnsent(there: unknown, here: unknown): unknown {
  const a = decodeOutbox(there);
  const b = decodeOutbox(here);
  const held = new Set(a.all.map((m) => m.id));
  return encodeOutbox([...a.all, ...b.all.filter((m) => !held.has(m.id))].sort((x, y) => x.at - y.at), { ...a.drafts, ...b.drafts });
}

const subscribeOutbox = (fn: () => void) => {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
};

export const useOutbox = (): readonly Outgoing[] => useSyncExternalStore(subscribeOutbox, list, list);

// What is typed in each chat and not sent, which outlives its screen and the app.
export const draftOf = (ref: string): string => drafts[ref] ?? '';
export function setDraft(ref: string, text: string): void {
  if (draftOf(ref) === text) return;
  drafts = { ...drafts, [ref]: text };
  if (!text) delete drafts[ref];
  save();
}
// moveDraft gives a chat what was typed in another, unless it has its own.
export function moveDraft(from: string, to: string): void {
  const text = draftOf(from);
  if (!text || draftOf(to)) return;
  setDraft(to, text);
  setDraft(from, '');
}
// addToDraft puts text in a chat's message box, after what is typed there: an
// edit that came too late. The composer on screen hears of it (onDraft).
export function addToDraft(ref: string, text: string): void {
  const typed = draftOf(ref).trimEnd();
  setDraft(ref, typed ? `${typed}\n\n${text}` : text);
  for (const fn of draftListeners) fn(ref);
}
const draftListeners = new Set<(ref: string) => void>();
export function onDraft(fn: (ref: string) => void): () => void {
  draftListeners.add(fn);
  return () => {
    draftListeners.delete(fn);
  };
}
// flushOutbox writes them now, and says whether all of it is on the phone.
export function flushOutbox(): boolean {
  if (saving || !written) save(true);
  return written || (list().length === 0 && Object.keys(drafts).length === 0);
}

// useUnsaved are the messages that go if the app is closed: too big to keep,
// or all of them while the phone's storage takes nothing.
export function useUnsaved(): ReadonlySet<string> {
  const all = useOutbox();
  const ok = useSyncExternalStore(subscribeOutbox, wasWritten, wasWritten);
  return useMemo(() => (ok ? unsaved(all) : new Set(all.map((m) => m.id))), [all, ok]);
}
const wasWritten = () => written;
