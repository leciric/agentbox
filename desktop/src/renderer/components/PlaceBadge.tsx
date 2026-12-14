// PlaceBadge marks an agent in a list as running on this machine or on a
// pool, the pool's name on hover: only in a project that uses pools
// (projectUsesPools), so a project without one looks as it always did.
import { useQuery } from '@tanstack/react-query';
import { Cloud, Laptop } from 'lucide-react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { poolOf, projectUsesPools } from '../lib/placement';
import { cn } from '../lib/utils';
import { Tip } from './ui/tooltip';

export function PlaceBadge({ agent, className }: { agent: T.Agent; className?: string }) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const pools = useQuery({ queryKey: ['pools'], queryFn: api.pools, staleTime: 60_000 });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  if (!projectUsesPools(agent.project, projects.data, pools.data, agents.data)) return null;
  const pool = poolOf(agent.placement);
  const label = pool ? t('agent.pool.chip', { pool }) : t('agent.pool.thisMachine');
  const Icon = pool ? Cloud : Laptop;
  return (
    <Tip label={label}>
      <span
        aria-label={label}
        className={cn('relative z-10 inline-flex shrink-0 items-center gap-0.5 rounded px-1 py-px text-micro', pool ? 'bg-sky-500/15 text-sky-300 [:root[data-appearance=light]_&]:text-sky-700' : 'bg-surface-strong text-subtle', className)}
        data-place-badge={pool ?? 'local'}
      >
        <Icon className="size-3" />
        {pool && <span className="max-w-16 truncate">{pool}</span>}
      </span>
    </Tip>
  );
}
