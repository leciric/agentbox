// Chats read before they are opened (prefetchRules.ts says which, and on
// what connection): one at a time, only while the app has read nothing else
// for a moment, so nothing the user does waits for one.
import type { QueryClient } from '@tanstack/react-query';
import * as Network from 'expo-network';
import { AppState } from 'react-native';
import type * as T from '../../shared/api.ts';
import { pace, requestsIdle } from '../../connection/api.ts';
import { openCache } from '../../connection/client.ts';
import { session } from '../../connection/session.ts';
import { lastReply } from '../home/projectList.ts';
import { ahead, candidates, good, settled } from './prefetchRules.ts';
import { whole } from '../../cache/cacheRules.ts';
import { chatKey } from './thread.ts';
import { readAhead } from './useThread.ts';

const every = 1_000;

// prefetch reads ahead for as long as it isn't stopped: each chat once.
export function prefetch(queryClient: QueryClient): () => void {
  const done = new Set<string>();
  let calm = 0;
  let busy = false;
  let max = ahead.cellular;
  const kind = ({ type }: Network.NetworkState) => {
    max = type === Network.NetworkStateType.WIFI || type === Network.NetworkStateType.ETHERNET ? ahead.wifi : ahead.cellular;
  };
  void Network.getNetworkStateAsync().then(kind, () => {});
  const sub = Network.addNetworkStateListener(kind);
  const timer = setInterval(() => {
    if (busy) return;
    calm = requestsIdle() ? calm + 1 : 0;
    if (calm < 2 || done.size >= max || AppState.currentState !== 'active' || !session()?.route || !good(pace(), Date.now())) return;
    const held = (ref: string) => queryClient.getQueryData<T.ChatThread>(chatKey(ref));
    const leads = queryClient.getQueriesData<T.ProjectChat>({ queryKey: ['projectChat'] }).flatMap(([key, l]) => (key.length === 2 && l ? [l] : []));
    const agents = queryClient.getQueryData<T.Agent[]>(['agents']) ?? [];
    const next = candidates(leads, agents, (ref) => lastReply(held(ref)))
      .slice(0, max)
      .find((c) => !done.has(c.ref));
    if (!next) return;
    done.add(next.ref);
    const thread = held(next.ref);
    // Held whole already, and kept in step by its events.
    if (thread && whole(thread) && !queryClient.getQueryState(chatKey(next.ref))?.isInvalidated) return;
    if (!thread?.items.length || !whole(thread)) {
      if (settled(next) && next.at > 0 && (openCache()?.readAt(next.ref) ?? 0) > next.at + 60_000) return;
    }
    busy = true;
    void readAhead(queryClient, next.ref, openCache())
      .catch(() => {})
      .finally(() => {
        busy = false;
        calm = 1;
      });
  }, every);
  return () => {
    clearInterval(timer);
    sub.remove();
  };
}
