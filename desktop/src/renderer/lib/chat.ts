// Each agent's chat: its thread in the query cache, kept current by the daemon's
// chat events, and the rows the timeline derives from it.
import type { QueryClient } from '@tanstack/react-query';
import { diffLines } from 'diff';
import { isYours, ownWords } from '../../shared/chatWords.ts';
import type * as T from '../../shared/api';
import { formatNumber, t } from '../../shared/i18n/index.ts';
import { api, isProjectChat, sessionOfRef } from './api.ts';

export const chatKey = (ref: string) => ['chat', ref];

// chatTool is the AI tool a chat's next turn runs on: the one picked for it
// (T.ChatSession.nextTool, taken at the next turn), the one it runs on, or,
// before the daemon says, the agent's own. A lead is handed to ChatTab as an
// agent of Claude Code (leadAgentFrom), so what is checked before sending,
// such as a login, goes by this rather than by agent.ai.
export function chatTool(agent: Pick<T.Agent, 'ai'>, session?: Pick<T.ChatSession, 'tool' | 'nextTool'>): string {
  return session?.nextTool || session?.tool || agent.ai;
}

// A load that failed because the daemon couldn't be reached (the app's own
// answer, status 503 or 0) is tried again a few times, slowing down, rather
// than kept as the chat's error: it's usually a connection that was dropped
// and is back a moment later. The connection coming back reloads everything
// anyway (connectEvents).
const loadAttempts = 4;
export function retryLoad(failures: number, err: unknown): boolean {
  const status = (err as { status?: number } | undefined)?.status;
  return failures < loadAttempts && (status === 503 || status === 0);
}
export const retryLoadDelay = (failures: number) => Math.min(500 * 2 ** failures, 4000);
export const chatLoadRetry = { retry: retryLoad, retryDelay: retryLoadDelay };

// A project's chat — its sessions, and the session shown — can be asked about
// before the daemon has it ready: the app opens a project the moment adding it
// answers, while its other queries (the sidebar's, the panel's) are already on
// their way, and a project the daemon doesn't have yet is a 404. That isn't
// the chat being unavailable, only not there yet, so a not-found is waited
// for like a dropped connection, a little longer; and what still fails is
// asked again every few seconds rather than kept until the project is opened
// again, which was the only way out of "The chat is unavailable.".
const readyAttempts = 6;
export function retryChatReady(failures: number, err: unknown): boolean {
  const status = (err as { status?: number } | undefined)?.status;
  return failures < readyAttempts && (status === 404 || status === 503 || status === 0);
}
export const chatReadyRetryEvery = 5_000;
export const chatReadyRetry = {
  retry: retryChatReady,
  retryDelay: retryLoadDelay,
  refetchInterval: (query: { state: { status: string } }) => (query.state.status === 'error' ? chatReadyRetryEvery : false),
} as const;

// loadErrorMessage is what a chat that couldn't load says: a readable line for
// a daemon that couldn't be reached, instead of the errno it came with.
export function loadErrorMessage(err: unknown, fallback: string): string {
  const status = (err as { status?: number } | undefined)?.status;
  return status === 503 || status === 0 ? t('chat.connectionLost') : fallback;
}

// The latest chat events of each agent. A thread that was being fetched while
// they arrived applies the ones it doesn't include yet.
const recent = new Map<string, T.ChatEvent[]>();
const keepEvents = 4000;

// streams counts the event streams followed so far. A read that began under an
// earlier one may miss what was sent before the stream now followed opened.
let streams = 0;
// behindAt is the event each chat's last read stopped at, when that read was
// still behind the events held (settle).
const behindAt = new Map<string, number>();

// resetChatEvents forgets them, when the stream opens again: what was sent
// while it was away is in none of them.
export function resetChatEvents(): void {
  recent.clear();
  behindAt.clear();
  leadStates.clear();
  streams++;
}

// settle applies to a chat just read the events that came meanwhile. When the
// read may still miss something, because it began before the stream opened
// again (under is the stream it began under) or there is a hole between it and
// the events held, it is shown as it is and the chat is read once more: the
// turn may be over, with no event left to come and say so. A read that is no
// further than the last one that was behind isn't followed by another, so
// that never loops; the chat's next event asks again.
function settle(queryClient: QueryClient, ref: string, thread: T.ChatThread, under: number): T.ChatThread {
  const next = advance(thread, recent.get(ref) ?? []);
  const hole = next === 'gap';
  if (under !== streams || (hole && thread.seq > (behindAt.get(ref) ?? -1))) {
    // Once this read is in the cache; one that took its place is kept.
    setTimeout(() => readAgain(queryClient, ref), 0);
  }
  if (hole) behindAt.set(ref, thread.seq);
  else behindAt.delete(ref);
  return hole ? thread : next;
}

// readAgain reads a chat again, unless it is being read: that read applies the
// events that came meanwhile (settle). Starting it over at each event, as a
// chat that streams sends them, kept the text frozen until the turn ended.
function readAgain(queryClient: QueryClient, ref: string): void {
  void queryClient.invalidateQueries({ queryKey: chatKey(ref) }, { cancelRefetch: false });
}

// A chat opens on its latest messages, and older ones come a page at a time as
// you scroll up to them (loadOlder). The daemon pages by messages — yours and
// the AI tool's answers, not tool calls — and starts each page at a turn, so a
// turn, its tool calls and its subagents' work always arrive together.
export const pageSize = 20;

// isMessage is what counts towards a page, the same as isMessage in package chat.
export const isMessage = (it: T.ChatItem) => (it.kind === 'user' || it.kind === 'aside' || it.kind === 'assistant') && !it.parent && !it.hidden && !it.work;

// fetchThread reads a chat's latest page. When the chat is already held, it
// asks for everything from the oldest item it holds, so reading it again —
// after a missed event, a reconnect, or opening the chat again — never drops
// a message already on screen: one that arrived meanwhile doesn't push the
// oldest out of a page of the same size.
// from, when given, reads back to that item instead of the oldest one held.
export async function fetchThread(queryClient: QueryClient, ref: string, from?: string): Promise<T.ChatThread> {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const limit = Math.max(pageSize, held?.items.filter(isMessage).length ?? 0);
  const under = streams;
  const thread = await api.chat(ref, { limit, from: from ?? held?.items[0]?.id });
  const next = settle(queryClient, ref, thread, under);
  return keepHeld(next, queryClient.getQueryData<T.ChatThread>(chatKey(ref)));
}

// forgetThread lets go of what the app holds of ref's chat, for a session
// just made or deleted: a deleted session's id goes to the next new one, and
// its old thread, held under the same ref, would open in its place.
export function forgetThread(queryClient: QueryClient, ref: string): void {
  queryClient.removeQueries({ queryKey: chatKey(ref), exact: true });
  queryClient.removeQueries({ queryKey: chatWindowKey(ref), exact: true });
}

// peekThread reads only a chat's latest message, with its turn — what it is
// doing now, and when it last answered — for a list of chats that shows each
// one's live state without reading every conversation (the phone's,
// web/PhoneApp.tsx). It goes in the chat's own cache, kept current by its
// events like any thread; opened, the chat reads back from it a page at a
// time to fill its view (ChatTab). A chat already held is read the usual way.
export async function peekThread(queryClient: QueryClient, ref: string): Promise<T.ChatThread> {
  if (queryClient.getQueryData<T.ChatThread>(chatKey(ref))) return fetchThread(queryClient, ref);
  const under = streams;
  const thread = await api.chat(ref, { limit: 1 });
  const next = settle(queryClient, ref, thread, under);
  return keepHeld(next, queryClient.getQueryData<T.ChatThread>(chatKey(ref)));
}

// keepHeld puts back in front of a thread just read the older items the chat
// held before it, which reading it again mustn't take away: a page loaded
// while it was being read, or anything a daemon that pages without from left
// out. Only items before the read's first one, and only when the chat held
// that one too: a chat cleared meanwhile shares nothing with it, and is
// replaced whole.
export function keepHeld(thread: T.ChatThread, held: T.ChatThread | undefined): T.ChatThread {
  const first = thread.items[0];
  if (!held || !first || !thread.older) return thread;
  const k = held.items.findIndex((it) => it.id === first.id);
  if (k <= 0) return thread;
  return { ...thread, items: [...held.items.slice(0, k), ...thread.items], older: held.older };
}

// loadOlder reads the page before the oldest item a chat holds, and puts it in
// front. It answers whether it added anything. before is called right before
// it goes in, for the scroller to measure where it is.
export async function loadOlder(queryClient: QueryClient, ref: string, before?: () => void): Promise<boolean> {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const first = held?.items[0];
  if (!held?.older || !first) return false;
  const page = await api.chat(ref, { before: first.id, limit: pageSize });
  const now = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  // Read again or cleared meanwhile: the page no longer goes in front of it.
  if (!now || now.items[0]?.id !== first.id) return false;
  const next = prependPage(now, page, recent.get(ref) ?? []);
  if (next === now) return false;
  before?.();
  queryClient.setQueryData(chatKey(ref), next);
  return true;
}

// A search result in a long chat opens a window on it rather than reading the
// whole chat back to it: the result with windowSide messages on each side
// (GET …/chat?around=), read further back (loadWindowOlder) and forward
// (loadWindowNewer) as you scroll. The window is held apart from the chat's
// thread, which stays its latest page for the composer and everything else
// that reads the chat's end; the timeline shows the window while there is
// one. Reaching the chat's end joins the two (joinWindow), and "Jump to
// latest" drops the window (dropWindow).
export const windowSide = 5;
export const chatWindowKey = (ref: string) => ['chatWindow', ref];

export const holds = (thread: T.ChatThread | null | undefined, id: string) => !!thread?.items.some((it) => it.id === id);

// openWindow opens a window on the item id. A window that reaches the chat's
// thread is joined to it instead. It answers whether the chat shows the item
// now: false for one the daemon no longer has (cleared meanwhile), and when
// wanted, asked once the page is here, says it no longer is.
export async function openWindow(queryClient: QueryClient, ref: string, id: string, wanted: () => boolean = () => true): Promise<boolean> {
  const page = await api.chat(ref, { around: id, limit: windowSide });
  if (!wanted()) return false;
  if (!holds(page, id)) return false;
  const events = recent.get(ref) ?? [];
  if (events.some((ev) => ev.seq > page.seq && ev.cleared)) return false;
  setWindow(queryClient, ref, { ...page, items: catchUp(page.items, page.seq, events) });
  return true;
}

// loadWindowOlder reads the page before a window and puts it in front, as
// loadOlder does for the chat. It answers whether it added anything.
export async function loadWindowOlder(queryClient: QueryClient, ref: string, before?: () => void): Promise<boolean> {
  const held = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ref));
  const first = held?.items[0];
  if (!held?.older || !first) return false;
  const page = await api.chat(ref, { before: first.id, limit: pageSize });
  const now = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ref));
  // Dropped, or another window opened, meanwhile.
  if (!now || now.items[0]?.id !== first.id) return false;
  const next = prependPage(now, page, recent.get(ref) ?? []);
  if (next === now) return false;
  before?.();
  queryClient.setQueryData(chatWindowKey(ref), next);
  return true;
}

// loadWindowNewer reads the page after a window and puts it at its end,
// joining the window to the chat once it gets there.
export async function loadWindowNewer(queryClient: QueryClient, ref: string): Promise<boolean> {
  const held = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ref));
  const last = held?.items.at(-1);
  if (!held?.newer || !last) return false;
  const page = await api.chat(ref, { after: last.id, limit: pageSize });
  const now = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ref));
  if (!now || now.items.at(-1)?.id !== last.id) return false;
  const next = appendPage(now, page, recent.get(ref) ?? []);
  if (next === now) return false;
  setWindow(queryClient, ref, next);
  return true;
}

// dropWindow goes back to the chat's end.
export function dropWindow(queryClient: QueryClient, ref: string): void {
  if (queryClient.getQueryData(chatWindowKey(ref))) queryClient.setQueryData(chatWindowKey(ref), null);
}

// setWindow holds a window, or joins it to the chat when it reaches it.
function setWindow(queryClient: QueryClient, ref: string, win: T.ChatThread): void {
  const live = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const joined = live && joinWindow(win, live);
  if (joined) {
    queryClient.setQueryData(chatKey(ref), joined);
    queryClient.setQueryData(chatWindowKey(ref), null);
  } else queryClient.setQueryData(chatWindowKey(ref), win);
}

// joinWindow is the chat with a window put in front of it, when the window
// has reached it: it holds the chat's first item, or it runs to the end of
// the conversation as of the chat's own events, so it is the chat's latest
// part itself. Otherwise there is a gap between them, and it is undefined.
export function joinWindow(win: T.ChatThread, live: T.ChatThread): T.ChatThread | undefined {
  const first = live.items[0];
  const k = first ? win.items.findIndex((it) => it.id === first.id) : -1;
  if (k >= 0) return { ...live, items: [...win.items.slice(0, k), ...live.items], older: win.older };
  if (!win.newer && win.seq >= live.seq) return { ...live, items: win.items, older: win.older };
  return undefined;
}

// appendPage puts a newer page at the end of a window, the way prependPage
// puts an older one in front.
export function appendPage(win: T.ChatThread, page: T.ChatThread, events: T.ChatEvent[]): T.ChatThread {
  if (events.some((ev) => ev.seq > page.seq && ev.cleared)) return win;
  const held = new Set(win.items.map((it) => it.id));
  const items = catchUp(
    page.items.filter((it) => !held.has(it.id)),
    page.seq,
    events,
  );
  if (items.length === 0 && page.newer === win.newer) return win;
  return { ...win, items: [...win.items, ...items], newer: page.newer, seq: Math.max(win.seq, page.seq) };
}

// applyWindowEvent is what an event does to a window, which holds part of the
// middle of the chat: it changes the items it holds, and nothing arrives at
// its end, which isn't the chat's. A clear drops it (null), and so does a
// rollback to before it; one to an item in it makes the rest of it go, and
// leaves it at the chat's end. liveHeld says the chat's thread holds the
// rollback's item, which is then after the window, which it leaves alone.
export function applyWindowEvent(win: T.ChatThread, ev: T.ChatEvent, liveHeld: boolean): T.ChatThread | null {
  if (ev.seq <= win.seq) return win;
  if (ev.cleared) return null;
  if (ev.after) {
    const i = indexOf(win.items, ev.after);
    if (i >= 0) return { ...win, seq: ev.seq, items: win.items.slice(0, i + 1), newer: false };
    return liveHeld ? { ...win, seq: ev.seq } : null;
  }
  const id = ev.item?.id ?? ev.append?.id;
  const i = id === undefined ? -1 : indexOf(win.items, id);
  if (i < 0) return { ...win, seq: ev.seq };
  if (ev.item) return { ...win, seq: ev.seq, items: win.items.with(i, ev.item) };
  if (ev.append) return { ...win, seq: ev.seq, items: win.items.with(i, { ...win.items[i], text: (win.items[i].text ?? '') + ev.append.text }) };
  return { ...win, seq: ev.seq };
}

// catchUp applies to a page's items the events after its seq that changed
// them, which a thread that didn't hold them skipped.
function catchUp(items: T.ChatItem[], seq: number, events: T.ChatEvent[]): T.ChatItem[] {
  for (const ev of events) {
    if (ev.seq <= seq) continue;
    const id = ev.item?.id ?? ev.append?.id;
    const i = id === undefined ? -1 : items.findIndex((it) => it.id === id);
    if (i < 0) continue;
    if (ev.item) items = items.with(i, ev.item);
    else if (ev.append) items = items.with(i, { ...items[i], text: (items[i].text ?? '') + ev.append.text });
  }
  return items;
}

// prependPage puts an older page in front of a thread. The page is as of its
// own seq; events after it that changed its items, which the thread skipped
// for not having them, are applied to it here. A chat cleared after it makes
// it history nobody has any more.
export function prependPage(thread: T.ChatThread, page: T.ChatThread, events: T.ChatEvent[]): T.ChatThread {
  if (events.some((ev) => ev.seq > page.seq && ev.cleared)) return thread;
  const held = new Set(thread.items.map((it) => it.id));
  const items = page.items.filter((it) => !held.has(it.id));
  if (items.length === 0 && page.older === thread.older) return thread;
  return { ...thread, items: [...catchUp(items, page.seq, events), ...thread.items], older: page.older };
}

// projectChatPoll is how often a project's chat (GET …/lead) is read again with
// nothing said to have moved. Events carry what it shows, and a stream that
// lost any is read again whole (events.ts), so this only catches a daemon from
// before that. Each project's was read every minute: with 57 of them, 58 of
// the requests the app sent a minute, for answers it had.
export const projectChatPoll = 5 * 60_000;

// chatRank orders a chat's states by how much they say it is doing, as the
// daemon does for a project's chat across its sessions (internal/daemon/lead.go).
const chatRank: Record<string, number> = { off: 0, error: 1, ready: 2, starting: 3, waiting: 4, running: 5 };
const rankOf = (state: string | undefined) => chatRank[state ?? ''] ?? 0;

// projectChatMoved puts a lead's state on its project's chat, which is the
// busiest of its sessions'. One that got busier than the chat is the chat's
// state. One that was the busiest and calmed down leaves it to the others:
// known when this is the only one, asked otherwise.
function projectChatMoved(queryClient: QueryClient, ref: string, state: string): void {
  const project = ref.split('/')[0];
  const key = ['projectChat', project];
  const was = leadStates.get(ref);
  leadStates.set(ref, state);
  const info = queryClient.getQueryData<T.ProjectChat>(key);
  if (!info || info.chat === state) return;
  const others = queryClient.getQueryData<T.LeadSession[]>(['leadSessions', project]);
  const only = info.ref === ref && (!others || others.length <= 1);
  if (only || rankOf(state) > rankOf(info.chat)) queryClient.setQueryData<T.ProjectChat>(key, { ...info, chat: state });
  else if (was !== state) void queryClient.invalidateQueries({ queryKey: key, exact: true });
}

// The last state each lead's events gave, by ref: a chat says its state with
// every change to its session, and most don't move it.
const leadStates = new Map<string, string>();

export function applyChatEvent(queryClient: QueryClient, ev: T.ChatEvent): void {
  const list = recent.get(ev.agent) ?? [];
  list.push(ev);
  if (list.length > keepEvents) list.splice(0, list.length - keepEvents);
  recent.set(ev.agent, list);

  if (ev.session) {
    const { state, stalledSince } = ev.session;
    // What it left running between turns, which makes a ready chat awaiting.
    const background = ev.session.background?.length ? ev.session.background : undefined;
    const sameWork = (a: T.Agent) => (a.background ?? []).join('\n') === (background ?? []).join('\n');
    queryClient.setQueryData<T.Agent[]>(['agents'], (agents) =>
      agents?.some((a) => a.ref === ev.agent && (a.chat !== state || a.stalledSince !== stalledSince || !sameWork(a)))
        ? agents.map((a) => (a.ref === ev.agent ? { ...a, chat: state, stalledSince, background } : a))
        : agents,
    );
    // A lead isn't in the agents list: its state is on the project's chat.
    if (sessionOfRef(ev.agent)) projectChatMoved(queryClient, ev.agent, state);
  }
  // A lead's last message, for UI v2's sidebar row (ProjectChat.last).
  const line = lastLineOf(ev.item);
  if (line)
    queryClient.setQueryData<T.ProjectChat>(['projectChat', ev.agent.split('/')[0]], (info) => (info && info.ref === ev.agent ? { ...info, last: line } : info));
  // A turn's checkpoint was taken, or a rollback dropped the later ones.
  if (ev.checkpoint || ev.after) void queryClient.invalidateQueries({ queryKey: ['checkpoints', ev.agent] });
  const thread = queryClient.getQueryData<T.ChatThread>(chatKey(ev.agent));
  const win = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ev.agent));
  if (win) {
    const next = applyWindowEvent(win, ev, !!ev.after && holds(thread, ev.after));
    if (next === null) dropWindow(queryClient, ev.agent);
    else if (next !== win) queryClient.setQueryData(chatWindowKey(ev.agent), next);
  }
  if (!thread) return;
  const next = advance(thread, [ev]);
  if (next === 'gap') readAgain(queryClient, ev.agent);
  else if (next !== thread) queryClient.setQueryData(chatKey(ev.agent), next);
  // A rollback into the window leaves it at the chat's end: it is the chat now.
  const left = queryClient.getQueryData<T.ChatThread | null>(chatWindowKey(ev.agent));
  if (left && !left.newer && next !== 'gap') setWindow(queryClient, ev.agent, left);
}

// lastOwnMessage is the last message this app's own user sent, which ↑ in an
// empty composer brings back to send again. Never somebody else's (isYours):
// sent from here, their words would carry the user's say.
export const lastOwnMessage = (items: T.ChatItem[]): T.ChatItem | undefined =>
  items.findLast((it) => it.kind === 'user' && !it.parent && !it.hidden && isYours(it));

// lastLineOf is a chat item as a chat's last line, when it is one: a message
// the user or the AI tool wrote, finished, that the timeline shows.
export function lastLineOf(it: T.ChatItem | undefined): T.ChatLine | undefined {
  if (!it || (it.kind !== 'user' && it.kind !== 'assistant') || !isMessage(it) || it.streaming || it.woken || !ownWords(it).trim()) return undefined;
  return { kind: it.kind, text: ownWords(it).trim(), at: it.updatedAt || it.createdAt };
}

// advance applies events in order. Events the thread already includes are
// skipped; a missing one means the thread has to be fetched again.
function advance(thread: T.ChatThread, events: T.ChatEvent[]): T.ChatThread | 'gap' {
  let next = thread;
  for (const ev of events) {
    if (ev.seq <= next.seq) continue;
    if (ev.seq !== next.seq + 1) return 'gap';
    next = applyEvent(next, ev);
  }
  return next;
}

function applyEvent(thread: T.ChatThread, ev: T.ChatEvent): T.ChatThread {
  const next = { ...thread, seq: ev.seq };
  if (ev.cleared) {
    next.items = [];
  } else if (ev.session) {
    next.session = ev.session;
  } else if (ev.item) {
    const i = indexOf(thread.items, ev.item.id);
    if (i < 0 && olderThanHeld(thread, ev.item)) return next;
    next.items = i < 0 ? [...thread.items, ev.item] : thread.items.with(i, ev.item);
  } else if (ev.append) {
    const i = indexOf(thread.items, ev.append.id);
    if (i >= 0) next.items = thread.items.with(i, { ...thread.items[i], text: (thread.items[i].text ?? '') + ev.append.text });
  } else if (ev.after) {
    // A rollback: what came after the turn it went back to is gone. Not
    // holding that item means it is on a page not read yet, before
    // everything held.
    next.items = thread.items.slice(0, indexOf(thread.items, ev.after) + 1);
  }
  return next;
}

// olderThanHeld says an item the thread doesn't have belongs to a page it hasn't
// read yet, rather than being new: new items go at the end, and are never
// older than the ones already there. It comes with that page.
function olderThanHeld(thread: T.ChatThread, it: T.ChatItem): boolean {
  const first = thread.items[0];
  return !!thread.older && !!first && Date.parse(it.createdAt) < Date.parse(first.createdAt);
}

// indexOf searches from the end, where changes happen.
function indexOf(items: T.ChatItem[], id: string): number {
  for (let i = items.length - 1; i >= 0; i--) if (items[i].id === id) return i;
  return -1;
}

// The timeline, after t3code's: settled turns fold behind "Worked for …",
// consecutive tool calls become one summary row, and the running turn shows
// what's happening now.
export type Row =
  | { type: 'user'; key: string; item: T.ChatItem }
  | { type: 'woken'; key: string; item: T.ChatItem }
  | { type: 'background'; key: string; tasks: string[]; items: T.ChatBackgroundTask[]; waiting: boolean }
  // work is a quiet lead's own text, shown with the rest of its work.
  | { type: 'assistant'; key: string; item: T.ChatItem; final: boolean; work?: boolean }
  | { type: 'work'; key: string; items: T.ChatItem[]; live: boolean }
  // quiet is a quiet lead's turn (ChatItem.quiet): the fold says "Show work".
  | { type: 'fold'; key: string; turn: string; label: string; open: boolean; empty?: boolean; quiet?: boolean }
  // work is a running quiet turn's, once it has any: folded until opened.
  | { type: 'working'; key: string; since: string; stalledSince?: string; quietSince?: string; work?: { turn: string; open: boolean } }
  | { type: 'thinking'; key: string; quiet?: boolean }
  | { type: 'note'; key: string; item: T.ChatItem }
  | { type: 'subagent'; key: string; item: T.ChatItem; children: T.ChatItem[] }
  | { type: 'compaction'; key: string; item: T.ChatItem }
  | { type: 'status'; key: string; item: T.ChatItem }
  | { type: 'goal'; key: string; item: T.ChatItem }
  | { type: 'credential'; key: string; item: T.ChatItem }
  | { type: 'changes'; key: string; files: ChangedFile[] }
  | { type: 'turn'; key: string; checkpoint: T.Checkpoint };

interface Turn {
  id: string;
  user?: T.ChatItem;
  items: T.ChatItem[];
}

function turnsOf(items: T.ChatItem[]): Turn[] {
  const turns: Turn[] = [];
  const byId = new Map<string, Turn>();
  // Only a user message heads a turn. An aside — one sent while the turn was
  // already running — carries the turn it landed in, and joins that one.
  for (const it of items) {
    if (it.kind === 'user') {
      const turn = { id: it.id, user: it, items: [] };
      turns.push(turn);
      byId.set(it.id, turn);
      continue;
    }
    let turn = byId.get(it.turn);
    if (!turn) {
      turn = { id: it.turn || `loose:${it.id}`, items: [] };
      turns.push(turn);
      byId.set(turn.id, turn);
    }
    turn.items.push(it);
  }
  return turns;
}

// agentPermissionState is where one of its agents' permission requests a
// lead's chat shows (T.ChatAgentPermission) stands: waiting, answered one way
// or the other, or given up with the agent's turn.
export type AgentPermissionState = 'waiting' | 'approved' | 'approvedAlways' | 'denied' | 'gone';

export function agentPermissionState(p: T.ChatPermission): AgentPermissionState {
  if (!p.outcome) return 'waiting';
  const kind = p.options.find((o) => o.id === p.outcome)?.kind;
  if (!kind) return 'gone';
  if (kind.startsWith('reject')) return 'denied';
  return kind === 'allow_always' ? 'approvedAlways' : 'approved';
}

export const isWork = (it: T.ChatItem) => it.kind === 'tool' || it.kind === 'thought' || (it.kind === 'permission' && !!it.permission?.outcome);
// A compaction's card ([D73]) reads like a notice: it marks where the session
// changed, so a settled turn's fold never hides it.
// So does a goal's row (agent goals, components/GoalChip.tsx).
const isNote = (it: T.ChatItem) => it.kind === 'notice' || it.kind === 'error' || it.kind === 'compaction' || it.kind === 'goal';
const isAside = (it: T.ChatItem) => it.kind === 'aside';
// A status question and AgentBox's answer to it (the side responder): asked
// of AgentBox, not the agent, and never folded away with the work.
const isStatus = (it: T.ChatItem) => it.kind === 'status';

// isCredentialRequest is the agent calling request_credential (D95), or
// request_connector, under whatever name its tool gives an MCP call:
// mcp__memory__request_credential in Claude Code, memory.request_credential
// or the like elsewhere. Both wait on a card.
export const isCredentialRequest = (it: T.ChatItem) =>
  it.kind === 'tool' && /request_(credential|connector)/.test(`${it.tool?.name ?? ''} ${it.tool?.title ?? ''}`);

// What the timeline leaves out, whatever its kind: the prose AgentBox writes a
// project's chat when one of its agents finishes or asks. That is addressed to
// the model, and the app shows the agent's thread in the rail instead; the turn
// such a notice starts carries the same text as a user message and is marked
// the same way. The chat's own answer, an ordinary assistant message, stays.
// A finish notice that names its agents (finished) stays too, shown as their
// evidence cards rather than its prose (chat/EvidenceCard.tsx).
//
// The flag and never the kind: a notice is also how a rollover marks where the
// session changed ([D73]), and that one is meant to be read. The cost is that
// conversations written before the flag existed still show their old agent
// notices, which is history, left as it was.
export const isSilent = (it: T.ChatItem) => !!it.hidden && !it.finished?.length && !it.group;

// asleep says whether an agent's machine is stopped or paused, the states in
// which its chat is still read from the database and a message sent wakes it:
// the daemon starts or resumes the machine and delivers it (tellAgent). A
// project's chat has no machine. Anything else not running (queued,
// initializing, incomplete, missing) has nothing to wake into.
// toolsReload says whether "Reload tools" can restart a chat's AI tool now,
// and why not otherwise: the daemon refuses while the session is busy, since
// a restart would end the turn or its background work, and a session that
// isn't running reads the current tools when it starts anyway.
export function toolsReload(session: T.ChatSession | undefined): 'ready' | 'busy' | 'off' {
  if (!session || session.state === 'off' || session.state === 'error') return 'off';
  if (session.state !== 'ready' || session.turnStartedAt || (session.background ?? []).length > 0) return 'busy';
  return 'ready';
}

// sessionShown is the state the chat's header shows, or none: only what
// isn't the usual ready. A turn at work and a permission request show in the
// timeline and on the composer already, and a session not started yet starts
// as the chat opens, so they'd only flicker there. Ready with work left in the
// background is "awaiting", which nothing else says.
export function sessionShown(session: Pick<T.ChatSession, 'state' | 'background'> | undefined): string | undefined {
  const state = session?.state || 'off';
  if (state === 'ready') return (session?.background ?? []).length > 0 ? 'awaiting' : undefined;
  if (state === 'off' || state === 'running' || state === 'waiting') return undefined;
  return state;
}

export const asleep = (agent: Pick<T.Agent, 'ref' | 'state'>): 'stopped' | 'paused' | undefined =>
  isProjectChat(agent.ref) ? undefined : agent.state === 'stopped' || agent.state === 'paused' ? agent.state : undefined;

// takesMessages says whether a chat's composer sends: never blocked because
// something is still starting. A machine being made or queued has no AI tool
// yet, and the daemon holds what you send until it has (tellAgentMessage); a
// session still starting queues it the same way; a sleeping one wakes to it.
export const takesMessages = (agent: Pick<T.Agent, 'ref' | 'state'>): boolean =>
  agent.state === 'running' || agent.state === 'initializing' || agent.state === 'queued' || asleep(agent) !== undefined;

export function isActive(it: T.ChatItem | undefined): boolean {
  return (
    !!it &&
    ((it.kind === 'thought' && !!it.streaming) ||
      (it.kind === 'tool' && (it.tool?.status === 'pending' || it.tool?.status === 'in_progress')) ||
      (it.kind === 'subagent' && it.subagent?.state === 'running'))
  );
}

// nestedOf splits out what subagents did (D86): an item with a parent belongs
// under that subagent's card, not in the conversation. The rest is returned
// in order, and the nested items by the card they belong to.
function nestedOf(items: T.ChatItem[]): { top: T.ChatItem[]; children: Map<string, T.ChatItem[]> } {
  const top: T.ChatItem[] = [];
  const children = new Map<string, T.ChatItem[]>();
  for (const it of items) {
    if (!it.parent) {
      top.push(it);
      continue;
    }
    const list = children.get(it.parent);
    if (list) list.push(it);
    else children.set(it.parent, [it]);
  }
  return { top, children };
}

// checkpoints are the agent's, by the turn each ends: a settled turn that has
// one ends with a marker to roll back to it or fork from it.
export function timelineRows(thread: T.ChatThread, openTurns: ReadonlySet<string>, checkpoints?: ReadonlyMap<string, T.Checkpoint>): Row[] {
  const rows: Row[] = [];
  const { top, children } = nestedOf(thread.items);
  for (const turn of turnsOf(top)) {
    const { user } = turn;
    const running = !!user && !user.result;
    const body = turn.items.filter((it) => !isSilent(it) && (it.kind === 'assistant' || it.kind === 'subagent' || isWork(it) || isNote(it) || isAside(it) || isStatus(it)));
    const quiet = !!user?.quiet;
    const final = body.findLast((it) => it.kind === 'assistant' && !it.work);
    const settled = !!user?.result;
    // A quiet lead's work is folded from the turn's start, any other's once
    // the turn has settled.
    const tucked = quiet ? isQuietWork : folds;
    const hidden = settled || quiet ? body.filter(tucked).length : 0;
    const open = hidden === 0 || openTurns.has(turn.id);

    // A woken turn has no message at its head: the AI tool's session started
    // it, because work it left running in the background ended.
    if (user?.woken) rows.push({ type: 'woken', key: user.id, item: user });
    else if (user && !isSilent(user)) rows.push({ type: 'user', key: user.id, item: user });
    if (running) rows.push({ type: 'working', key: `working:${turn.id}`, since: thread.session?.turnStartedAt ?? user.createdAt, stalledSince: thread.session?.stalledSince, quietSince: thread.session?.quietSince, ...(quiet && hidden > 0 && { work: { turn: turn.id, open } }) });
    else if (hidden > 0) rows.push({ type: 'fold', key: `fold:${turn.id}`, turn: turn.id, label: foldLabel(user!), open, ...(quiet && { quiet }) });
    // Stopped before it did or said anything: its label alone says it was,
    // where the message would otherwise sit there as if never answered.
    else if (user?.result?.state === 'cancelled' && !final) rows.push({ type: 'fold', key: `fold:${turn.id}`, turn: turn.id, label: foldLabel(user), open: true, empty: true });

    let group: T.ChatItem[] = [];
    const endGroup = (live: boolean) => {
      if (group.length > 0) rows.push({ type: 'work', key: `work:${group[0].id}`, items: group, live });
      group = [];
    };
    for (const it of body) {
      if (!open && tucked(it)) {
        // What waits on you is never folded away with a running turn's work.
        if (isCredentialRequest(it) && isActive(it)) rows.push({ type: 'credential', key: `credential:${it.id}`, item: it });
        continue;
      }
      if (isWork(it)) {
        group.push(it);
        // A credential request the agent is still blocked on gets its card
        // right under the call, where the spinner is: it is the one thing in
        // the conversation waiting on you.
        if (isCredentialRequest(it) && isActive(it)) {
          endGroup(running);
          rows.push({ type: 'credential', key: `credential:${it.id}`, item: it });
        }
        continue;
      }
      endGroup(false);
      if (isAside(it)) {
        rows.push({ type: 'user', key: it.id, item: it });
        continue;
      }
      if (isStatus(it)) {
        rows.push({ type: 'status', key: it.id, item: it });
        continue;
      }
      if (it.kind === 'subagent') {
        rows.push({ type: 'subagent', key: it.id, item: it, children: children.get(it.id) ?? [] });
        continue;
      }
      if (it.kind === 'compaction') {
        rows.push({ type: 'compaction', key: it.id, item: it });
        continue;
      }
      if (it.kind === 'goal' && it.goal) {
        rows.push({ type: 'goal', key: it.id, item: it });
        continue;
      }
      rows.push(it.kind === 'assistant' ? { type: 'assistant', key: it.id, item: it, final: settled && it === final, ...(it.work && { work: true }) } : { type: 'note', key: it.id, item: it });
    }
    endGroup(running);

    if (running && !open) {
      // Its work is folded, so what it is doing now is that it is working:
      // but not while it waits for your answer.
      if (!turn.items.some((it) => it.kind === 'permission' && !it.permission?.outcome)) rows.push({ type: 'thinking', key: `thinking:${turn.id}`, quiet: true });
    } else if (running) {
      const last = body.at(-1);
      if (!(last?.kind === 'assistant' && last.streaming) && !isActive(last)) rows.push({ type: 'thinking', key: `thinking:${turn.id}` });
    }
    if (settled && (!quiet || open)) {
      // What a subagent edited is as much the turn's change as what the agent
      // did, so it counts too.
      const nested = turn.items.filter((it) => it.kind === 'subagent').flatMap((it) => children.get(it.id) ?? []);
      const files = changedFiles([...turn.items, ...nested]);
      if (files.length > 0) rows.push({ type: 'changes', key: `changes:${turn.id}`, files });
      const checkpoint = user && checkpoints?.get(user.id);
      if (checkpoint) rows.push({ type: 'turn', key: `turn:${turn.id}`, checkpoint });
    }
  }
  // Between turns, what the session still has running: its end wakes it.
  // Item by item when the daemon says (backgroundTasks), and then also what
  // ended, and during a turn: each can be opened.
  const background = thread.session?.background ?? [];
  const items = thread.session?.backgroundTasks ?? [];
  const waiting = background.length > 0 && !thread.session?.turnStartedAt;
  if (waiting || items.length > 0) rows.push({ type: 'background', key: 'background', tasks: background, items, waiting });
  return rows;
}

// folds says what a settled turn puts behind its "Worked for …": the work —
// tool calls, thoughts, subagents — never what was said. A message you read
// while the turn ran stays where it was when the turn ends.
const folds = (it: T.ChatItem) => it.kind !== 'assistant' && !isNote(it) && !isAside(it) && !isStatus(it);

// isQuietWork is folds for a quiet lead's turn: what the daemon marked as its
// work, and the permissions you answered, which go with the calls they were
// for. A page you published from the app is a tool call too, but yours.
const isQuietWork = (it: T.ChatItem) => !!it.work || (it.kind === 'permission' && !!it.permission?.outcome);

function foldLabel(user: T.ChatItem): string {
  const result = user.result!;
  const took = formatDuration((Date.parse(result.endedAt) - Date.parse(result.startedAt ?? user.createdAt)) / 1000);
  const key = result.state === 'cancelled' ? 'chat.fold.stopped' : result.state === 'failed' ? 'chat.fold.failed' : 'chat.fold.worked';
  return [t(key, { time: took }), ...waitLabels(result.waits)].join(' · ');
}

// The parts of a turn's time (api.Part…) worth telling: what it waited for.
const waitKeys = {
  permission: 'chat.waits.permission',
  question: 'chat.waits.question',
  credential: 'chat.waits.credential',
  silent: 'chat.waits.silent',
  subagents: 'chat.waits.subagents',
  background: 'chat.waits.background',
  compaction: 'chat.waits.compaction',
  paused: 'chat.waits.paused',
  asleep: 'chat.waits.asleep',
  away: 'chat.waits.away',
  ending: 'chat.waits.ending',
  other: 'chat.waits.other',
} as const;

// waitLabels says what a turn waited for longest, two things at most. A part
// this app doesn't know, from a newer daemon, is left out.
function waitLabels(waits: T.TimingPart[] | undefined): string[] {
  return (waits ?? []).flatMap((w) => {
    const key = waitKeys[w.part as keyof typeof waitKeys];
    return key ? [t(key, { time: formatDuration(w.ms / 1000) })] : [];
  }).slice(0, 2);
}

export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return t('chat.duration.seconds', { s: formatNumber(s) });
  if (s < 3600) return t('chat.duration.minutes', { m: formatNumber(Math.floor(s / 60)), s: formatNumber(s % 60) });
  return t('chat.duration.hours', { h: formatNumber(Math.floor(s / 3600)), m: formatNumber(Math.floor((s % 3600) / 60)) });
}

// Permission requests waiting for your answer, oldest first.
export function pendingPermissions(thread: T.ChatThread): T.ChatItem[] {
  return thread.items.filter((it) => it.kind === 'permission' && !it.permission?.outcome);
}

// The plan of the running turn, or of the last one.
export function currentPlan(thread: T.ChatThread): T.ChatPlanEntry[] | undefined {
  const plan = thread.items.findLast((it) => it.kind === 'plan');
  if (!plan?.plan?.length) return undefined;
  const lastUser = thread.items.findLast((it) => it.kind === 'user');
  return !lastUser || plan.turn === lastUser.id ? plan.plan : undefined;
}

export function toolOf(thread: T.ChatThread, callId: string): T.ChatTool | undefined {
  return thread.items.findLast((it) => it.tool?.callId === callId)?.tool;
}

// workSummary describes a group of tool calls by what they did, like "Ran 3
// commands, edited 1 file and read 2 files": what changed things first, as
// t3code's activity log does. The thoughts and answered requests among them
// show when the group is opened.
export function workSummary(items: T.ChatItem[]): string {
  let commands = 0;
  let reads = 0;
  let searches = 0;
  let fetches = 0;
  let others = 0;
  let thoughts = 0;
  let answers = 0;
  let autoApproved = 0;
  const edited = new Set<string>();
  for (const it of items) {
    if (it.kind === 'thought') thoughts++;
    else if (it.kind === 'permission') {
      if (it.permission?.autoApproved) autoApproved++;
      else answers++;
    }
    else {
      const tool = it.tool!;
      switch (tool.kind) {
        case 'execute':
          commands++;
          break;
        case 'read':
          reads++;
          break;
        case 'edit':
        case 'delete':
        case 'move':
          for (const path of tool.paths?.length ? tool.paths : [tool.title]) edited.add(path);
          break;
        case 'search':
          searches++;
          break;
        case 'fetch':
          fetches++;
          break;
        default:
          others++;
      }
    }
  }
  const actions = [
    commands && t('chat.work.ran', { count: commands }),
    edited.size && t('chat.work.edited', { count: edited.size }),
    reads && t('chat.work.read', { count: reads }),
    searches && t('chat.work.searched', { count: searches }),
    fetches && t('chat.work.fetched', { count: fetches }),
    others && t('chat.work.used', { count: others }),
    autoApproved && t('chat.work.autoApproved', { count: autoApproved }),
  ].filter((part): part is string => !!part);
  const parts =
    actions.length > 0
      ? actions
      : [thoughts && t('chat.work.thought', { count: thoughts }), answers && t('chat.work.answered', { count: answers })].filter(
          (part): part is string => !!part,
        );
  const text = parts.length <= 1 ? (parts[0] ?? '') : t('chat.work.join', { head: parts.slice(0, -1).join(t('chat.work.separator')), last: parts.at(-1)! });
  return text.charAt(0).toUpperCase() + text.slice(1);
}

const fileName = (path: string) => path.split('/').filter(Boolean).at(-1) ?? path;

// entryLabel is what a work row says about a finished item.
export function entryLabel(it: T.ChatItem): string {
  if (it.kind === 'thought') return t('chat.work.thoughtDone');
  if (it.kind === 'permission') {
    const perm = it.permission!;
    const option = perm.options.find((o) => o.id === perm.outcome);
    const outcome = perm.outcome === 'cancelled' ? 'cancelled' : option?.kind.startsWith('reject') ? 'denied' : perm.autoApproved ? 'auto' : 'allowed';
    return t('chat.work.permission', { outcome, title: perm.title });
  }
  const tool = it.tool!;
  if (tool.kind === 'execute' && tool.command) return tool.command;
  return tool.title || tool.name || t('chat.work.toolCall');
}

// liveLabel is what a work row says about an item while it happens.
export function liveLabel(it: T.ChatItem): string {
  if (it.kind === 'thought') return t('chat.work.thinking');
  const tool = it.tool;
  if (!tool || !isActive(it)) return entryLabel(it);
  const path = tool.paths?.[0];
  switch (tool.kind) {
    case 'execute':
      return t('chat.work.running', { what: tool.command || tool.title });
    case 'edit':
      return path ? t('chat.work.editing', { name: fileName(path) }) : tool.title;
    case 'read':
      return path ? t('chat.work.reading', { name: fileName(path) }) : tool.title;
    case 'search':
      return t('chat.work.searching', { what: tool.title });
    case 'fetch':
      return t('chat.work.fetching', { what: tool.title });
  }
  return tool.title || tool.name || t('chat.work.working');
}

export interface ChangedFile {
  path: string;
  added: number;
  removed: number;
  diffs: T.ChatDiff[];
}

const counted = new WeakMap<T.ChatDiff, { added: number; removed: number }>();

export function lineCounts(diff: T.ChatDiff): { added: number; removed: number } {
  let counts = counted.get(diff);
  if (!counts) {
    counts = { added: 0, removed: 0 };
    for (const part of diffLines(diff.oldText, diff.newText)) {
      if (part.added) counts.added += part.count ?? 0;
      else if (part.removed) counts.removed += part.count ?? 0;
    }
    counted.set(diff, counts);
  }
  return counts;
}

// changedFiles sums up the edits a turn's tool calls made, file by file.
export function changedFiles(items: T.ChatItem[]): ChangedFile[] {
  const byPath = new Map<string, ChangedFile>();
  for (const it of items) {
    const tool = it.tool;
    if (!tool?.diffs || tool.status !== 'completed') continue;
    for (const diff of tool.diffs) {
      const file = byPath.get(diff.path) ?? { path: diff.path, added: 0, removed: 0, diffs: [] };
      const { added, removed } = lineCounts(diff);
      file.added += added;
      file.removed += removed;
      file.diffs.push(diff);
      byPath.set(diff.path, file);
    }
  }
  return [...byPath.values()];
}

export function formatTokens(n: number): string {
  if (n >= 1_000_000) {
    const digits = n % 1_000_000 === 0 ? 0 : 1;
    return t('chat.tokens.millions', { n: formatNumber(n / 1_000_000, { minimumFractionDigits: digits, maximumFractionDigits: digits }) });
  }
  if (n >= 1000) return t('chat.tokens.thousands', { n: formatNumber(Math.round(n / 1000)) });
  return formatNumber(n);
}

// contextBadge is a context window's size as a model picker's badge reads it,
// "200K" or "1M" in every language: it names the model's variant.
export function contextBadge(n: number): string {
  if (n >= 1_000_000) return `${+(n / 1_000_000).toFixed(n % 1_000_000 === 0 ? 0 : 1)}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}K`;
  return String(n);
}

// contextHint reads a model choice's context-window size, when the tool states
// one: Claude Code's model picker names a long-context variant with a "1M
// context" phrase in the description, or a "[1m]" suffix on the value. A
// choice that says nothing gets no hint — never guessed. This is the only
// source for a choice other than the one actually running: the adapter
// doesn't advertise a per-model size, so an account whose model list states
// nothing (see modelHint in Composer.tsx for the running model's real size)
// just shows no badge for its other choices.
export function contextHint(choice: T.ChatOptionChoice): string | undefined {
  const match = choice.description?.match(/(\d+)\s*([mk])\s+context\b/i) ?? choice.value.match(/\[(\d+)([mk])\]$/i);
  return match ? `${match[1]}${match[2].toUpperCase()}` : undefined;
}
