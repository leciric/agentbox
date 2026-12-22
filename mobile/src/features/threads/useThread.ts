// A chat's thread as screens read it: the list peeks at each chat's latest
// turn (what it is doing, when it last answered), and a chat's screen reads
// its latest page and older ones as you scroll up. Both live in the same
// query, kept current by chat events (thread.ts). After the desktop's
// fetchThread and peekThread (renderer/lib/chat.ts).
//
// A chat opened before shows what the phone kept of it (cache/) in the same
// frame, and its latest page takes its place as it comes.
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import type { ComputerCache } from '../../cache/cache.ts';
import { whole } from '../../cache/cacheRules.ts';
import type * as T from '../../shared/api.ts';
import { api, background, promote } from '../../connection/api.ts';
import { openCache } from '../../connection/client.ts';
import { behind, catchUp, chatKey, gapOf, isMessage, joinGap, mergeLatest, pageSize, prependPage } from './thread.ts';

// The chats on screen, which read a whole page: the others, on the list, only
// their latest message. One query holds both, and either screen may be the
// one whose read runs, so what is read is decided here, not by the screen.
const open = new Map<string, number>();

const tagOf = (ref: string) => `chat:${ref}`;

// fetchThread reads a chat's latest page, a whole one when the chat is open
// and as much as it holds otherwise (a peeked chat, one message), puts it in
// place of that stretch of what's held (mergeLatest) and applies the events
// that came while it was read.
export async function fetchThread(queryClient: QueryClient, ref: string): Promise<T.ChatThread> {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const messages = held ? held.items.filter(isMessage).length : 0;
  const limit = open.has(ref) || !held ? pageSize : Math.min(pageSize, Math.max(1, messages));
  return readPage(queryClient, ref, limit);
}

async function readPage(queryClient: QueryClient, ref: string, limit: number): Promise<T.ChatThread> {
  const page = await api.chat(ref, { limit });
  return catchUp(ref, mergeLatest(queryClient.getQueryData<T.ChatThread>(chatKey(ref)), page));
}

export async function loadOlder(queryClient: QueryClient, ref: string): Promise<void> {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const first = held?.items[0];
  if (!held?.older || !first) return;
  const page = await api.chat(ref, { before: first.id, limit: pageSize });
  queryClient.setQueryData<T.ChatThread>(chatKey(ref), (now) => (now ? prependPage(now, page) : now));
}

// fillGap reads the pages before a chat's gap (thread.ts), up to that many,
// until it closes.
export async function fillGap(queryClient: QueryClient, ref: string, pages = 1): Promise<void> {
  for (let i = 0; i < pages; i++) {
    const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
    const at = gapOf(held);
    const after = held?.items[at + 1];
    if (at < 0 || !after) return;
    const page = await api.chat(ref, { before: after.id, limit: pageSize });
    queryClient.setQueryData<T.ChatThread>(chatKey(ref), (now) => (now && now.items[gapOf(now) + 1]?.id === after.id ? joinGap(now, page) : now));
  }
}

// useThread is a chat's thread for its screen. A chat the list only peeked
// at is read again at once for a whole page: it opened on one message before,
// and stayed so when that read was missed.
export function useThread(ref: string | undefined) {
  const queryClient = useQueryClient();
  // Before the query below looks: what was kept is on the first frame.
  const [looked, setLooked] = useState<string>();
  if (ref && ref !== looked) {
    setLooked(ref);
    showKept(queryClient, ref, openCache());
  }
  useEffect(() => {
    if (!ref) return;
    open.set(ref, (open.get(ref) ?? 0) + 1);
    // The list's read of it, waiting its turn, is this one's now.
    promote(tagOf(ref));
    return () => {
      const n = (open.get(ref) ?? 1) - 1;
      if (n > 0) open.set(ref, n);
      else open.delete(ref);
    };
  }, [queryClient, ref]);
  const query = useQuery({ queryKey: chatKey(ref ?? ''), queryFn: () => fetchThread(queryClient, ref!), enabled: !!ref });
  // The list's peek that was under way when the chat opened answers with one
  // message: the page is read after it, once for each such answer.
  const { data, isFetching } = query;
  const asked = useRef<T.ChatThread>(undefined);
  useEffect(() => {
    if (!ref || !data || isFetching || whole(data) || asked.current === data) return;
    asked.current = data;
    void queryClient.refetchQueries({ queryKey: chatKey(ref), exact: true }, { cancelRefetch: false });
  }, [queryClient, ref, data, isFetching]);
  return query;
}

// readOpenChats reads the chats on screen again, unless they are being read.
export function readOpenChats(queryClient: QueryClient): void {
  for (const ref of open.keys()) void queryClient.refetchQueries({ queryKey: chatKey(ref), exact: true }, { cancelRefetch: false });
}

// confirmOpenChats makes sure nothing was missed between reading the chats on
// screen and the stream hearing its first event: a read of their latest
// message only says which event the chat is at, and one that is behind it is
// read again.
export async function confirmOpenChats(queryClient: QueryClient): Promise<void> {
  await Promise.all(
    [...open.keys()].map(async (ref) => {
      try {
        const { seq } = await api.chat(ref, { limit: 1 });
        await queryClient.getQueryCache().find({ queryKey: chatKey(ref), exact: true })?.promise?.catch(() => undefined);
        const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
        if (held && behind(held, seq)) await queryClient.refetchQueries({ queryKey: chatKey(ref), exact: true });
      } catch {
        // The connection went again: the next stream looks again.
      }
    }),
  );
}

// showKept puts what the phone kept of a chat under what is held of it: all
// there is after a start, or beneath the latest message the list peeked at.
// It answers whether there was any.
export function showKept(queryClient: QueryClient, ref: string, cache: ComputerCache | undefined): boolean {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  if (held && whole(held)) return false;
  const kept = cache?.chat(ref);
  if (!kept) return false;
  if (!held) queryClient.setQueryData(chatKey(ref), kept.data, { updatedAt: kept.at });
  else queryClient.setQueryData(chatKey(ref), mergeLatest(kept.data, held), { updatedAt: kept.at });
  return true;
}

// peek reads a chat's latest message only, unless it's held already.
export function peekThread(queryClient: QueryClient, ref: string): Promise<T.ChatThread> {
  return background(tagOf(ref), () => {
    if (open.has(ref) || queryClient.getQueryData<T.ChatThread>(chatKey(ref))) return fetchThread(queryClient, ref);
    return api.chat(ref, { limit: 1 }).then((page) => catchUp(ref, page));
  });
}

// readAhead reads a chat's whole page before it is opened, and keeps it.
export async function readAhead(queryClient: QueryClient, ref: string, cache: ComputerCache | undefined): Promise<void> {
  const thread = await background(tagOf(ref), () => readPage(queryClient, ref, pageSize));
  showKept(queryClient, ref, cache);
  queryClient.setQueryData(chatKey(ref), catchUp(ref, mergeLatest(queryClient.getQueryData<T.ChatThread>(chatKey(ref)), thread)));
}
