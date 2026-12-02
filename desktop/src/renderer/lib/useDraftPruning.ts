// useDraftPruning lets go of the drafts of chats that are gone (drafts.ts's
// pruneDrafts), as the agents and each project's lead sessions are read, so
// a draft typed to an agent since retired, or in a session since closed,
// stops marking its project in the sidebar. Mounted once, with the sidebar.
import { useQueries, useQuery } from '@tanstack/react-query';
import { useEffect, useMemo, useRef } from 'react';
import { HomeProject } from '../../shared/api.ts';
import { api } from './api.ts';
import { pruneDrafts, type KnownChats } from './drafts.ts';

// Whatever changed last has this long to settle before its read is judged.
const settleMs = 1500;

// settled is whether a query's data is what the daemon last said: it isn't
// while a read is under way or after one failed. A list put in the cache
// ahead of the read (a session just forked or made, or an agent just created)
// can lack the others the daemon has, and is only ever followed by a read.
const settled = (q: { data: unknown; isFetching: boolean; isError: boolean }) => q.data !== undefined && !q.isFetching && !q.isError;

export function useDraftPruning(): void {
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // Home's lead has sessions too, though it is no project of the list.
  const names = projects.data ? [HomeProject, ...projects.data.filter((p) => !p.remote).map((p) => p.name)] : [];
  const sessions = useQueries({ queries: names.map((name) => ({ queryKey: ['leadSessions', name], queryFn: () => api.leadSessions(name) })) });
  // What was read, as keys, so it's judged again only when one changes.
  const agentsKey = settled(agents) ? agents.data?.map((a) => a.ref).join('\n') : undefined;
  const namesKey = names.join('\n');
  const sessionsKey = sessions.map((q, i) => (settled(q) ? `${names[i]}\t${q.data?.map((s) => s.ref).join(' ')}` : '')).join('\n');
  const read: KnownChats = {
    local: new Set(names),
    agents: settled(agents) ? new Set(agents.data?.map((a) => a.ref)) : undefined,
    sessions: new Map(sessions.flatMap((q, i) => (settled(q) ? [[names[i], new Set(q.data?.map((s) => s.ref))] as const] : []))),
  };
  // The same object again while none of it changed, for the effect below.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const known = useMemo(() => read, [agentsKey, namesKey, sessionsKey]);
  // What a pass that has fired asks for when it gets to judge (pruneDrafts).
  const latest = useRef(known);
  latest.current = known;
  useEffect(() => {
    if (!known.agents && known.sessions.size === 0) return;
    const timer = setTimeout(() => void pruneDrafts(() => latest.current), settleMs);
    return () => clearTimeout(timer);
  }, [known]);
}
