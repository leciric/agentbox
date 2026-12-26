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
export const isMessage = (it: T.ChatItem) => (it.kind === 'user' || it.kind === 'aside' || it.kind === 'assistant') && !it.parent && !it.hidden && !it.work;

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

export function applyEvent(thread: Held, ev: ChatEvent): Held {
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
    // Events come without a hole: one just sent is now known to follow what is held.
    const { id } = ev.item;
    if (thread.sent?.includes(id)) next.sent = thread.sent.filter((s) => s !== id);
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

// Held is a thread as the phone holds it: sent are the messages put at its
// end by their answers, before a page or an event had them.
export type Held = T.ChatThread & { sent?: string[] };

// gapKind is the phone's own item between two stretches of a chat it holds
// with messages missing between them: more happened while it was away than a
// page holds. The timeline shows it as a row that reads them (fillGap).
export const gapKind = 'gap';

export const gapOf = (thread: T.ChatThread | undefined): number => (thread ? thread.items.findIndex((it) => it.kind === gapKind) : -1);

const gapBefore = (it: T.ChatItem): T.ChatItem => ({ id: `${gapKind}:${it.id}`, turn: '', kind: gapKind, createdAt: it.createdAt, updatedAt: it.createdAt });

// mergeLatest puts the chat's latest page, just read, in place of the same
// stretch of the thread held, keeping the older pages held before it: what
// reading a chat again after a missed event or a reconnect costs is one page,
// however far back you had scrolled. A page that doesn't reach back to what's
// held (more happened meanwhile than a page holds) goes after it, with a gap
// between them: what you were reading stays where it was. Only one gap is
// kept: what is before an older one goes, and is read again as you scroll up.
//
// What is held may end with a message just sent (withItem), newer than all
// that was missed: it says nothing of how far back the page reaches.
export function mergeLatest(held: Held | undefined, page: T.ChatThread): T.ChatThread {
  if (!held || page.items.length === 0) return page;
  const first = page.items[0];
  const inPage = new Set(page.items.map((it) => it.id));
  // One the page was read just before: it stays, this once. The next page
  // has it, unless the chat went back past it.
  const end = Date.parse(page.items.at(-1)!.createdAt);
  const sent = held.items.filter((it) => held.sent?.includes(it.id) && !inPage.has(it.id) && Date.parse(it.createdAt) >= end);
  const items = sent.length > 0 ? [...page.items, ...sent] : page.items;
  // The whole chat.
  if (!page.older) return sent.length > 0 ? { ...page, items } : page;
  // One just sent at the page's start doesn't say what is before it was read.
  const i = held.sent?.includes(first.id) ? -1 : held.items.findIndex((it) => it.id === first.id);
  if (i >= 0) return { ...page, items: [...held.items.slice(0, i), ...items], older: held.older };
  // What was held before the page, back to the last gap or, when the page
  // covers all that is after it, before that one. Nothing, when the chat went
  // back to an earlier message.
  const before = (list: T.ChatItem[]) => list.filter((it) => it.kind !== gapKind && !inPage.has(it.id) && Date.parse(it.createdAt) < Date.parse(first.createdAt));
  const gap = gapOf(held);
  const near = before(held.items.slice(gap + 1));
  if (near.length > 0) return { ...page, items: [...near, gapBefore(first), ...items], older: gap >= 0 ? true : held.older };
  const far = gap >= 0 ? before(held.items.slice(0, gap)) : [];
  if (far.length > 0) return { ...page, items: [...far, gapBefore(first), ...items], older: held.older };
  return { ...page, items };
}

// joinGap puts the page read before a gap in it: the gap closes when the page
// reaches what was held before it, or when the chat has nothing older, and
// moves up to the page's start otherwise.
export function joinGap(thread: T.ChatThread, page: T.ChatThread): T.ChatThread {
  const gap = gapOf(thread);
  if (gap < 0) return thread;
  const before = thread.items.slice(0, gap);
  const after = thread.items.slice(gap + 1);
  const held = new Set(after.map((it) => it.id));
  const found = page.items.filter((it) => !held.has(it.id));
  const first = found[0];
  if (!first) return { ...thread, items: [...before, ...after] };
  const i = before.findIndex((it) => it.id === first.id);
  if (i >= 0) return { ...thread, items: [...before.slice(0, i), ...found, ...after] };
  // Nothing older than the page: what was held before it is gone from the chat.
  if (!page.older) return { ...thread, items: [...found, ...after], older: false };
  const reached = before.findIndex((it) => found.some((f) => f.id === it.id));
  if (reached >= 0) return { ...thread, items: [...before.slice(0, reached), ...found, ...after] };
  return { ...thread, items: [...before, gapBefore(first), ...found, ...after] };
}

// behind says a chat went on after the thread held was read: its latest
// number, read once the stream was open, is past the thread's, which the
// events since have not brought there.
export const behind = (held: T.ChatThread, latest: number): boolean => latest > held.seq;

// withItem is the thread with an item AgentBox just answered a message sent
// with, which its event may bring first: the message shows at once, and the
// chat needn't be read again for it.
// One older than the thread's end is a message sent again that had arrived
// long ago: it has its place further up, not at the end.
export function withItem(thread: Held, item: T.ChatItem): Held {
  const last = thread.items.at(-1);
  if (thread.items.some((it) => it.id === item.id) || (last && Date.parse(item.createdAt) < Date.parse(last.createdAt))) return thread;
  return { ...thread, items: [...thread.items, item], sent: [...(thread.sent ?? []), item.id] };
}

// withChanged is the thread with an item AgentBox answered a change to it
// with, unless what is held is newer: an event can come before the answer.
export function withChanged(thread: Held, item: T.ChatItem): Held {
  const i = indexOf(thread.items, item.id);
  if (i < 0 || Date.parse(thread.items[i].updatedAt) > Date.parse(item.updatedAt)) return thread;
  return { ...thread, items: thread.items.with(i, item) };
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
// read would be missing. One being read right now is as new as the stream:
// reading it again would only start it over, twice the bytes over a slow
// link. Before, that read everything the screen had just asked for twice.
// since is when the stream was asked for: the chat on screen was read then,
// beside it, and is looked at on its own (confirmOpenChats).
const freshFor = 10_000;
export function reread(first: boolean, now = Date.now(), since = Infinity) {
  return (q: { queryKey: readonly unknown[]; state: { dataUpdatedAt: number; data: unknown; fetchStatus?: string } }): boolean => {
    // After a drop, a list on its way may have been asked before the stream
    // heard anything: it is asked again.
    if (q.state.fetchStatus === 'fetching') return !first && q.queryKey[0] !== 'chat';
    if (q.queryKey[0] === 'chat' && q.state.dataUpdatedAt >= since) return false;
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
