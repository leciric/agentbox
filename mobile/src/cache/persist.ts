// persist keeps a QueryClient's lists and chats on the phone as they change
// (cache.ts), and gives them back to a new one. What was kept is as old as
// when it was read, so react-query shows it at once and reads it again.
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../shared/api.ts';
import { chatKey } from '../features/threads/thread.ts';
import type { ComputerCache } from './cache.ts';
import { isList, type KeptList } from './cacheRules.ts';

// How long after a change it is written: a chat that streams changes several
// times a second.
export const saveAfter = 2_000;

export interface Persisted {
  // flush writes now what is waiting: the app goes to the background, where
  // Android may end it.
  flush: () => void;
  stop: () => void;
}

// restore puts the lists kept into the queries. Chats are read when opened
// (useThread.ts): forty of them would hold the first screen up.
export function restore(queryClient: QueryClient, cache: ComputerCache): void {
  for (const l of cache.lists()) queryClient.setQueryData(l.key, l.data, { updatedAt: l.at });
}

export function persist(queryClient: QueryClient, cache: ComputerCache, setTimer: (fn: () => void, ms: number) => unknown = setTimeout, clearTimer: (t: unknown) => void = (t) => clearTimeout(t as ReturnType<typeof setTimeout>)): Persisted {
  const chats = new Set<string>();
  // The agents the computer said it has, once it did: a chat of another isn't
  // kept, one waiting to be written included.
  let there: Set<string> | undefined;
  let lists = false;
  let timer: unknown;
  const flush = () => {
    if (timer !== undefined) clearTimer(timer);
    timer = undefined;
    const refs = [...chats];
    chats.clear();
    for (const ref of refs) {
      const state = queryClient.getQueryState<T.ChatThread>(chatKey(ref));
      if (state?.data && !gone(ref, there)) cache.saveChat(ref, state.data, state.dataUpdatedAt);
    }
    if (!lists) return;
    lists = false;
    const entries = queryClient
      .getQueryCache()
      .getAll()
      .flatMap((q): KeptList[] => (isList(q.queryKey) && q.state.data !== undefined && q.state.data !== null ? [{ key: q.queryKey as KeptList['key'], at: q.state.dataUpdatedAt, data: q.state.data }] : []));
    cache.saveLists(entries);
  };
  const off = queryClient.getQueryCache().subscribe((ev) => {
    if (ev.type !== 'updated' || ev.action.type !== 'success') return;
    const [kind, ref] = ev.query.queryKey;
    if (kind === 'chat' && typeof ref === 'string') chats.add(ref);
    else if (isList(ev.query.queryKey)) {
      lists = true;
      // An agent that is gone takes its chat with it. A manual one is an
      // event's or the cache's own, on a list held: nothing went.
      if (kind === 'agents' && !ev.action.manual) {
        there = new Set((ev.query.state.data as T.Agent[]).map((a) => a.ref));
        for (const r of cache.refs()) if (gone(r, there)) cache.dropChat(r);
      }
    } else return;
    timer ??= setTimer(flush, saveAfter);
  });
  return {
    flush,
    stop: () => {
      off();
      flush();
    },
  };
}

// gone says a chat is of an agent the computer no longer has; a project's
// chat is no agent's.
function gone(ref: string, there: ReadonlySet<string> | undefined): boolean {
  const name = ref.split('/')[1];
  return !!there && !!name && name !== 'lead' && !name.startsWith('lead.') && !there.has(ref);
}
