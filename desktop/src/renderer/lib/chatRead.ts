// How far you have read a chat (T.ChatRead, Settings.chatReadMarker), worked
// out over the items the app holds: what is unread, where it starts, and how
// far what was on screen takes it. The daemon counts the same way over the
// whole conversation (internal/chat/read.go), tested on the same cases.
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { isYours } from '../../shared/chatWords.ts';

export const chatReadKey = (ref: string) => ['chatRead', ref];
export const chatsUnreadKey = ['chatsUnread'];

// readable says whether an item is something a person reads as a new message:
// a reply, a question, a notice, or a message somebody else wrote.
export function readable(it: T.ChatItem): boolean {
  if (it.parent || it.work || (it.hidden && !it.finished?.length && !it.group)) return false;
  switch (it.kind) {
    case 'assistant':
      return !!it.streaming || !!it.text?.trim();
    case 'user':
    case 'aside':
      return !it.woken && !isYours(it);
    case 'status':
    case 'error':
      return true;
    case 'notice':
      return !it.cacheExpired && (!it.to || !!it.author?.id);
  }
  return false;
}

// unfinished says more of an item is coming, so having seen it isn't having
// read it: a reply streaming in, a progress question being answered.
export const unfinished = (it: T.ChatItem): boolean => !!it.streaming || it.status?.state === 'answering';

type Read = Pick<T.ChatRead, 'known' | 'item' | 'marked' | 'first'>;

// unreadFrom is where in items what is unread may start: right after the last
// item read, or at the first unread one when that is on a page not held. It
// is undefined when items hold neither.
export function unreadFrom(items: readonly T.ChatItem[], read: Read, older = false): number | undefined {
  if (!read.known) return items.length;
  if (read.item) {
    const i = items.findIndex((it) => it.id === read.item);
    if (i >= 0) return i + 1;
  } else if (!older) return 0;
  const first = read.first ? items.findIndex((it) => it.id === read.first) : -1;
  return first >= 0 ? first : undefined;
}

// unreadIn is the unread items from index from on: the readable ones, and the
// one marked unread, whatever it is. Of a group's notices the timeline shows
// only the last (latestGroupNotes), and none once the group has left the list
// (GroupCard): listed is the ones on it, undefined while that isn't known.
export function unreadIn(items: readonly T.ChatItem[], from: number, marked?: string, listed?: ReadonlySet<string>): T.ChatItem[] {
  const out: T.ChatItem[] = [];
  const groups = new Set<string>();
  for (let i = items.length - 1; i >= from; i--) {
    const it = items[i];
    if (it.id !== marked && (!readable(it) || (it.group && (groups.has(it.group) || (listed && !listed.has(it.group)))))) continue;
    if (it.group) groups.add(it.group);
    out.push(it);
  }
  return out.reverse();
}

// readThrough is the item that having seen what seen says takes the position
// to, undefined for no further: from the first unread one on, up to one that
// wasn't on screen or isn't finished. One the timeline draws nothing for, like
// a quiet lead's work marked unread and folded away, can't be on screen and is
// passed over.
export function readThrough(items: readonly T.ChatItem[], from: number, marked: string | undefined, seen: (id: string) => boolean, drawn: (it: T.ChatItem) => boolean = () => true, listed?: ReadonlySet<string>): string | undefined {
  let last: string | undefined;
  for (const it of unreadIn(items, from, marked, listed)) {
    if (unfinished(it) || (drawn(it) && !seen(it.id))) break;
    last = it.id;
  }
  return last;
}

// readToEnd is the last item of a chat read to its end, "" for none: the one
// before a reply still streaming in.
export function readToEnd(items: readonly T.ChatItem[]): string {
  const i = items.findIndex(unfinished);
  return (i < 0 ? items.at(-1) : items[i - 1])?.id ?? '';
}

// newBelow is how many unread messages are below the lowest one in view
// (bottom, undefined for none), or undefined when it can't be told. win is
// the part of the chat shown when it isn't its end (chat.ts's openWindow):
// what is between it and the end only the daemon has counted.
export function newBelow(live: T.ChatThread, win: T.ChatThread | null, read: Pick<T.ChatRead, 'known' | 'item' | 'marked' | 'first' | 'unread' | 'end'>, bottom: string | undefined, listed?: ReadonlySet<string>): number | undefined {
  if (!read.known) return 0;
  const shown = win ?? live;
  const from = unreadFrom(shown.items, read, shown.older);
  if (from === undefined) return undefined;
  const at = bottom === undefined ? -1 : shown.items.findIndex((it) => it.id === bottom);
  if (!win) return unreadIn(live.items, Math.max(from, at + 1), read.marked, listed).length;
  // Of a group's notices only the last is one, whether it is further down the
  // window or past it.
  const held = new Set(win.items.map((it) => it.id));
  const all = [...win.items, ...live.items.filter((it) => !held.has(it.id))];
  const above = new Set(win.items.slice(0, at + 1).map((it) => it.id));
  const passed = unreadIn(all, from, read.marked, listed).filter((it) => above.has(it.id)).length;
  const end = read.end ? live.items.findIndex((it) => it.id === read.end) : -1;
  const since = end < 0 ? 0 : unreadIn(live.items, end + 1, undefined, listed).length;
  return Math.max(0, read.unread - passed + since);
}

// laterRead is the later of two of a chat's positions: the higher epoch,
// which goes up each time it goes back, or in one epoch the further.
export function laterRead(a: T.ChatRead | undefined, b: T.ChatRead): T.ChatRead {
  if (!a || a.on !== b.on || b.epoch > a.epoch) return b;
  return b.epoch === a.epoch && b.position >= a.position ? b : a;
}

// applyChatRead puts a position the daemon said in the cache, with the chat's
// unread dot.
export function applyChatRead(queryClient: QueryClient, read: T.ChatRead): void {
  const key = chatReadKey(read.agent);
  const next = laterRead(queryClient.getQueryData<T.ChatRead>(key), read);
  if (next !== read) return;
  queryClient.setQueryData(key, read);
  queryClient.setQueryData<T.ChatsUnread>(chatsUnreadKey, (was) => {
    if (!was || was.marked.includes(read.agent) === !!read.marked) return was;
    return { marked: read.marked ? [...was.marked, read.agent] : was.marked.filter((ref) => ref !== read.agent) };
  });
}

// chatWentBack is a chat cleared or rolled back, which takes how far it was
// read with it, and the message it was marked unread from.
export function chatWentBack(queryClient: QueryClient, ref: string): void {
  void queryClient.invalidateQueries({ queryKey: chatReadKey(ref) });
  void queryClient.invalidateQueries({ queryKey: chatsUnreadKey });
}

// readChatRead reads a chat's position with load. What was said of it while
// that was on its way (applyChatRead) stands when it is the later one.
export async function readChatRead(queryClient: QueryClient, ref: string, load: () => Promise<T.ChatRead>): Promise<T.ChatRead> {
  const held = () => queryClient.getQueryData<T.ChatRead>(chatReadKey(ref));
  const before = held();
  const next = await load();
  const now = held();
  return now === before ? next : laterRead(now, next);
}

// readChatsUnread reads the chats marked unread with load, and puts right the
// ones whose position was said while that was on its way.
export async function readChatsUnread(queryClient: QueryClient, load: () => Promise<T.ChatsUnread>): Promise<T.ChatsUnread> {
  const held = () => queryClient.getQueriesData<T.ChatRead>({ queryKey: ['chatRead'] }).flatMap(([, read]) => (read ? [read] : []));
  const before = new Set(held());
  const marked = new Set((await load()).marked);
  for (const read of held()) {
    if (before.has(read)) continue;
    if (read.marked) marked.add(read.agent);
    else marked.delete(read.agent);
  }
  return { marked: [...marked] };
}
