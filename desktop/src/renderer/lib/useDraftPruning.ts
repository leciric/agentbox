// useDraftPruning lets go of the drafts of chats that are gone (drafts.ts's
// pruneDrafts), as the agents and each project's lead sessions are read, so
// a draft typed to an agent since retired, or in a session since closed,
// stops marking its project in the sidebar. Mounted once, with the sidebar.
import { useQueries, useQuery } from '@tanstack/react-query';
import { useEffect, useMemo } from 'react';
import { HomeProject } from '../../shared/api.ts';
import { api } from './api.ts';
import { pruneDrafts, type KnownChats } from './drafts.ts';

// A list optimistically put in the cache (a session just forked, before the
// refetch that follows) can lack its siblings for a moment: the read that
// settles it comes first.
const settleMs = 1500;

export function useDraftPruning(): void {
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // Home's lead has sessions too, though it is no project of the list.
  const names = projects.data ? [HomeProject, ...projects.data.filter((p) => !p.remote).map((p) => p.name)] : [];
  const sessions = useQueries({ queries: names.map((name) => ({ queryKey: ['leadSessions', name], queryFn: () => api.leadSessions(name) })) });
  // What was read, as keys, so it's judged again only when one changes: a
  // read that failed has no data, and none of it is then taken as gone.
  const agentsKey = agents.data?.map((a) => a.ref).join('\n');
  const namesKey = names.join('\n');
  const sessionsKey = sessions.map((q, i) => (q.data ? `${names[i]}\t${q.data.map((s) => s.ref).join(' ')}` : '')).join('\n');
  const read: KnownChats = {
    local: new Set(names),
    agents: agents.data && new Set(agents.data.map((a) => a.ref)),
    sessions: new Map(sessions.flatMap((q, i) => (q.data ? [[names[i], new Set(q.data.map((s) => s.ref))] as const] : []))),
  };
  // The same object again while none of it changed, for the effect below.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const known = useMemo(() => read, [agentsKey, namesKey, sessionsKey]);
  useEffect(() => {
    if (!known.agents && known.sessions.size === 0) return;
    const timer = setTimeout(() => void pruneDrafts(known), settleMs);
    return () => clearTimeout(timer);
  }, [known]);
}
