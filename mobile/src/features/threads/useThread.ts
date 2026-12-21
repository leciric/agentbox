// A chat's thread as screens read it: the list peeks at each chat's latest
// turn (what it is doing, when it last answered), and a chat's screen reads
// its latest page and older ones as you scroll up. Both live in the same
// query, kept current by chat events (thread.ts). After the desktop's
// fetchThread and peekThread (renderer/lib/chat.ts).
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { catchUp, chatKey, isMessage, mergeLatest, pageSize, prependPage } from './thread.ts';

// The chats on screen, which read a whole page: the others, on the list, only
// their latest message. One query holds both, and either screen may be the
// one whose read runs, so what is read is decided here, not by the screen.
const open = new Map<string, number>();

// fetchThread reads a chat's latest page, a whole one when the chat is open
// and as much as it holds otherwise (a peeked chat, one message), puts it in
// place of that stretch of what's held (mergeLatest) and applies the events
// that came while it was read.
export async function fetchThread(queryClient: QueryClient, ref: string): Promise<T.ChatThread> {
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
  const messages = held ? held.items.filter(isMessage).length : 0;
  const limit = open.has(ref) || !held ? pageSize : Math.min(pageSize, Math.max(1, messages));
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

// useThread is a chat's thread for its screen. A chat the list only peeked
// at is read again at once for a whole page: it opened on one message before,
// and stayed so when that read was missed.
export function useThread(ref: string | undefined) {
  const queryClient = useQueryClient();
  useEffect(() => {
    if (!ref) return;
    open.set(ref, (open.get(ref) ?? 0) + 1);
    const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref));
    if (held?.older && held.items.filter(isMessage).length < pageSize) void queryClient.refetchQueries({ queryKey: chatKey(ref), exact: true }, { cancelRefetch: false });
    return () => {
      const n = (open.get(ref) ?? 1) - 1;
      if (n > 0) open.set(ref, n);
      else open.delete(ref);
    };
  }, [queryClient, ref]);
  return useQuery({ queryKey: chatKey(ref ?? ''), queryFn: () => fetchThread(queryClient, ref!), enabled: !!ref });
}

// peek reads a chat's latest message only, unless it's held already.
export function peekThread(queryClient: QueryClient, ref: string): Promise<T.ChatThread> {
  if (open.has(ref) || queryClient.getQueryData<T.ChatThread>(chatKey(ref))) return fetchThread(queryClient, ref);
  return api.chat(ref, { limit: 1 }).then((page) => catchUp(ref, page));
}
