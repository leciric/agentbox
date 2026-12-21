// A chat's thread as the phone holds it: its latest page, read once, then
// kept current by the daemon's chat events (EventChat), each numbered (seq)
// so a missed one is noticed and the thread read again. This is the core of
// the desktop's renderer/lib/chat.ts (advance, applyEvent), without its
// search windows; the two should move to desktop/src/shared together.
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api.ts';

export const chatKey = (ref: string) => ['chat', ref];

// A chat opens on its latest messages; older ones come a page at a time.
export const pageSize = 20;

// isMessage is what counts towards a page, as in package chat.
export const isMessage = (it: T.ChatItem) => (it.kind === 'user' || it.kind === 'aside' || it.kind === 'assistant') && !it.parent && !it.hidden;

// advance applies events in order. Events the thread already includes are
// skipped; a missing one means the thread has to be read again ('gap').
export function advance(thread: T.ChatThread, events: ChatEvent[]): T.ChatThread | 'gap' {
  let next = thread;
  for (const ev of events) {
    if (ev.seq <= next.seq) continue;
    if (ev.seq !== next.seq + 1) return 'gap';
    next = applyEvent(next, ev);
  }
  return next;
}

// A chat event as the phone reads it from a slim stream (?slim=1): same says
// its session left out the options or commands, unchanged, which the thread
// keeps (P.chatEvent).
export type ChatEvent = T.ChatEvent & { same?: { options?: boolean; commands?: boolean } };

export function applyEvent(thread: T.ChatThread, ev: ChatEvent): T.ChatThread {
  const next = { ...thread, seq: ev.seq };
  if (ev.cleared) {
    next.items = [];
  } else if (ev.session) {
    next.session = { ...ev.session, options: ev.same?.options ? thread.session.options : ev.session.options, commands: ev.same?.commands ? thread.session.commands : ev.session.commands };
  } else if (ev.item) {
    const i = indexOf(thread.items, ev.item.id);
    // An item older than everything held is on a page not read yet.
    if (i < 0 && thread.older && thread.items[0] && Date.parse(ev.item.createdAt) < Date.parse(thread.items[0].createdAt)) return next;
    next.items = i < 0 ? [...thread.items, ev.item] : thread.items.with(i, ev.item);
  } else if (ev.append) {
    const i = indexOf(thread.items, ev.append.id);
    // A thought is read lean, as a line the timeline doesn't show: its text
    // streamed in isn't kept either.
    if (i >= 0 && thread.items[i].kind !== 'thought') next.items = thread.items.with(i, { ...thread.items[i], text: (thread.items[i].text ?? '') + ev.append.text });
  } else if (ev.after) {
    // A rollback: what came after the turn it went back to is gone.
    next.items = thread.items.slice(0, indexOf(thread.items, ev.after) + 1);
  }
  return next;
}

// indexOf searches from the end, where changes happen.
function indexOf(items: T.ChatItem[], id: string): number {
  for (let i = items.length - 1; i >= 0; i--) if (items[i].id === id) return i;
  return -1;
}

// prependPage puts an older page in front of what's held.
export function prependPage(thread: T.ChatThread, page: T.ChatThread): T.ChatThread {
  const held = new Set(thread.items.map((it) => it.id));
  return { ...thread, items: [...page.items.filter((it) => !held.has(it.id)), ...thread.items], older: page.older };
}

// mergeLatest puts the chat's latest page, just read, in place of the same
// stretch of the thread held, keeping the older pages held before it: what
// reading a chat again after a missed event or a reconnect costs is one page,
// however far back you had scrolled. A page that doesn't reach back to what's
// held (more happened meanwhile than a page holds) replaces it, and older
// pages are read again as you scroll up to them.
export function mergeLatest(held: T.ChatThread | undefined, page: T.ChatThread): T.ChatThread {
  if (!held || !page.older || page.items.length === 0) return page;
  const first = page.items[0].id;
  const i = held.items.findIndex((it) => it.id === first);
  if (i < 0) return page;
  return { ...page, items: [...held.items.slice(0, i), ...page.items], older: held.older };
}

// The latest events of each chat, as they came: a thread read while they
// arrived applies those it doesn't include yet (catchUp), instead of being
// read again for a gap that isn't one. After the desktop's recent.
const recent = new Map<string, ChatEvent[]>();
const keepEvents = 2000;

function remember(ev: ChatEvent) {
  const held = recent.get(ev.agent) ?? [];
  held.push(ev);
  if (held.length > keepEvents) held.splice(0, held.length - keepEvents);
  recent.set(ev.agent, held);
}

// resetChatEvents forgets them, when the phone follows another computer.
export function resetChatEvents(): void {
  recent.clear();
}

// catchUp applies to a thread just read the events that came after it was.
export function catchUp(ref: string, thread: T.ChatThread): T.ChatThread {
  const next = advance(thread, recent.get(ref) ?? []);
  return next === 'gap' ? thread : next;
}

// applyChatEvents is what chat events do to the phone's queries, all at
// once (the stream hands them over a few times a second, not each token as
// it comes): each chat's thread, when it's held, and its state on the lists
// (the agent's chat, the lead's on its project). A missed event reads the
// thread again, once: not again while that read is under way, which would
// cancel it, and a chat that streams kept a slow link reading forever.
export function applyChatEvents(queryClient: QueryClient, events: ChatEvent[]): void {
  const byRef = new Map<string, ChatEvent[]>();
  for (const ev of events) {
    remember(ev);
    byRef.set(ev.agent, [...(byRef.get(ev.agent) ?? []), ev]);
  }
  for (const [ref, evs] of byRef) {
    const last = evs.findLast((ev) => ev.session)?.session;
    if (last) {
      const { state, stalledSince } = last;
      const background = last.background?.length ? last.background : undefined;
      queryClient.setQueryData<T.Agent[]>(['agents'], (agents) =>
        agents?.some((a) => a.ref === ref && (a.chat !== state || a.stalledSince !== stalledSince))
          ? agents.map((a) => (a.ref === ref ? { ...a, chat: state, stalledSince, background } : a))
          : agents,
      );
      queryClient.setQueryData<T.ProjectChat>(['projectChat', ref.split('/')[0]], (info) => (info && info.ref === ref && info.chat !== state ? { ...info, chat: state } : info));
    }
    const thread = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
    if (!thread) continue;
    const next = advance(thread, evs);
    if (next === 'gap') void queryClient.invalidateQueries({ queryKey: chatKey(ref), exact: true }, { cancelRefetch: false });
    else if (next !== thread) queryClient.setQueryData(chatKey(ref), next);
  }
}

export const applyChatEvent = (queryClient: QueryClient, ev: ChatEvent): void => applyChatEvents(queryClient, [ev]);

// reread says which queries a stream that just opened reads again: all of
// them when it opened again, since anything may have changed while it was
// away; when it is the first since the app connected, only those not read in
// the last few seconds and the chats under way, whose events since they were
// read would be missing. Before, the first stream read again everything the
// screen had just read, the chat's page twice over a slow link.
const freshFor = 10_000;
export function reread(first: boolean, now = Date.now()) {
  return (q: { queryKey: readonly unknown[]; state: { dataUpdatedAt: number; data: unknown } }): boolean => {
    if (!first || now - q.state.dataUpdatedAt > freshFor) return true;
    const thread = q.queryKey[0] === 'chat' ? (q.state.data as T.ChatThread | undefined) : undefined;
    return !!thread && thread.session.state !== 'ready' && thread.session.state !== 'off';
  };
}

// pendingPermissions are the permission requests waiting for an answer.
export function pendingPermissions(thread: T.ChatThread): T.ChatItem[] {
  return thread.items.filter((it) => it.kind === 'permission' && !it.permission?.outcome);
}

// isActive says a work item is happening now.
export function isActive(it: T.ChatItem | undefined): boolean {
  return (
    !!it &&
    ((it.kind === 'thought' && !!it.streaming) ||
      (it.kind === 'tool' && (it.tool?.status === 'pending' || it.tool?.status === 'in_progress')) ||
      (it.kind === 'subagent' && it.subagent?.state === 'running'))
  );
}

// A query as chatLoad reads it: react-query's isLoading (fetching with
// nothing yet, never a query that is off) and its error.
interface Loading {
  isLoading: boolean;
  error: Error | null;
  data?: unknown;
}

export type ChatLoad = { kind: 'loading' } | { kind: 'error'; error: string } | { kind: 'ready' };

// chatLoad is where a chat's screen stands: loading while the queries it
// needs are read for the first time, an error when one failed with nothing
// to show, ready otherwise, the thread empty or not started included. A
// thread that's off (no chat to read yet) is never loading: it waited on it
// forever before.
export function chatLoad(thread: Loading, needs: Loading[]): ChatLoad {
  if (thread.data) return { kind: 'ready' };
  const failed = [...needs, thread].find((q) => q.error && !q.data);
  if (failed?.error) return { kind: 'error', error: failed.error.message };
  if (thread.isLoading || needs.some((q) => q.isLoading)) return { kind: 'loading' };
  return { kind: 'ready' };
}
