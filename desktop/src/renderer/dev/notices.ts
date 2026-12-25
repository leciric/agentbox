// What can show above a chat's composer, put together for ?notices=
// (preview.tsx). The composer shows one of signed-out, asleep (&sleep=),
// permission, cache, cache-expired, limited, error, starting and tools at a
// time; tasks, imagewait (an agent's) and the review count or card stack with
// any of them.

import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { leadChat, seedCacheCard, seedSignedIn, seedSignedOut } from './fixtures';

export function seedNotices(queryClient: QueryClient, ref: string, notices: string[], agents: T.Agent[]): void {
  const has = (name: string) => notices.includes(name);
  const at = new Date().toISOString();
  const soon = new Date(Date.now() + 3 * 3600_000).toISOString();
  if (has('signed-out')) seedSignedOut(queryClient);
  else seedSignedIn(queryClient);
  if (has('cache') || has('cache-expired')) {
    seedCacheCard(queryClient);
    if (has('cache-expired')) queryClient.setQueryData<T.ChatCache>(['chatCache', ref], (c) => c && { ...c, idleSince: new Date(Date.now() - 64 * 60_000).toISOString(), expiresAt: new Date(Date.now() - 4 * 60_000).toISOString() });
  }
  const base = queryClient.getQueryData<T.ChatThread>(['chat', ref]) ?? { ...leadChat(), agent: ref };
  const last = base.items.findLast((it) => it.kind === 'user')?.id ?? '';
  const items: T.ChatItem[] = base.items.filter((it) => it.kind !== 'permission' && it.kind !== 'plan');
  items.push({ id: 'notices-end', turn: last, kind: 'assistant', text: 'The last message of the chat: nothing above the composer may cover it.', createdAt: at, updatedAt: at });
  if (has('tasks')) {
    const plan = [
      { content: 'Reproduce the bug in the preview', status: 'completed' },
      { content: 'Make every notice above the composer stack with the same width and spacing', status: 'in_progress' },
      { content: 'Check them in pairs', status: 'pending' },
    ];
    items.push({ id: 'notices-plan', turn: last, kind: 'plan', plan, createdAt: at, updatedAt: at });
  }
  if (has('permission')) {
    const permission = { callId: 'n1', title: 'Run the tests', options: [{ id: 'allow', name: 'Yes', kind: 'allow_once' }, { id: 'reject', name: 'No', kind: 'reject_once' }] };
    items.push({ id: 'notices-permission', turn: last, kind: 'permission', permission, createdAt: at, updatedAt: at });
  }
  const session: T.ChatSession = {
    ...base.session,
    state: has('error') ? 'error' : has('starting') ? 'starting' : 'ready',
    turnStartedAt: undefined,
    error: has('error') ? 'Claude Code exited: API Error 529, the service is overloaded. Try again in a moment.' : undefined,
    detail: has('starting') ? 'Starting Claude Code…' : undefined,
    limited: has('limited'),
    limitedUntil: has('limited') ? soon : undefined,
    resumeAt: has('limited') ? soon : undefined,
    toolsChanged: has('tools'),
  };
  queryClient.setQueryData<T.ChatThread>(['chat', ref], { ...base, items, session });
  if (has('imagewait')) queryClient.setQueryData<T.Agent[]>(['agents'], (list) => (list ?? agents).map((a) => (a.ref === ref ? { ...a, waitingForImage: true } : a)));
}
