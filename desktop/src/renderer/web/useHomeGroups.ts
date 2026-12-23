// The phone's projects in Home's lists (homeGroups.ts), from what the daemon
// keeps, and each project's counts, the same the desktop's sidebar shows
// (lib/useAgentCounts.ts).
import { useQueries, useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';
import { HomeProject } from '../../shared/api';
import { api } from '../lib/api';
import { useGrace } from '../lib/grace';
import { activeProjects, foldLeads } from '../lib/leadFirst';
import { useAgentCounts, type AgentCounts } from '../lib/useAgentCounts';
import { useSidebarLayout } from '../lib/useSidebarLayout';
import { homeGroups, type HomeGroup } from '../../shared/homeGroups.ts';

export type HomeData = {
  groups: HomeGroup[];
  counts: AgentCounts;
  // Each project's lead's state, whichever of its sessions waits or works.
  leads: ReadonlyMap<string, string | undefined>;
};

export function useHomeGroups(): HomeData {
  const listed = useQuery({ queryKey: ['projects'], queryFn: api.projects }).data;
  // The Home chat is above every list, in none.
  const projects = useMemo(() => (listed ?? []).filter((p) => p.name !== HomeProject), [listed]);
  const sections = useQuery({ queryKey: ['sections'], queryFn: api.sections });
  const { layout } = useSidebarLayout();
  const counts = useAgentCounts();
  const names = projects.map((p) => p.name);
  const sessions = useQueries({ queries: names.map((name) => ({ queryKey: ['leadSessions', name], queryFn: () => api.leadSessions(name) })) });
  const folded = foldLeads(counts.leads, names, sessions.map((q) => q.data));
  const leadsKey = [...folded].map(([name, chat]) => `${name}:${chat ?? ''}`).join('\n');
  // The same map again while no lead's state changed.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const leads = useMemo(() => folded, [leadsKey]);
  const now = useMemo(() => activeProjects(counts.rows, leads, counts.asking), [counts.rows, counts.asking, leads]);
  const active = useGrace(now);
  const groups = useMemo(
    () => homeGroups({ projects, sections: sections.data ?? [], hidden: layout.hidden, active }),
    [projects, sections.data, layout.hidden, active],
  );
  return { groups, counts, leads };
}
