// RunsOn is the line atop an agent's right-hand panel that says where its
// machine runs: this machine, or a pool, with the runner pod and node it got
// and how far it is (queued, waiting for a machine, running). A pool agent
// otherwise looks like any other in the panel, and its pod and node are what
// the pool's admin asks for.
import { Box, Cloud, Laptop, Server } from 'lucide-react';
import type * as T from '../../../shared/api';
import { useT } from '../../lib/i18n';
import { runsOn } from '../../lib/placement';
import { cn } from '../../lib/utils';

export function RunsOn({ agent }: { agent: T.Agent }) {
  const t = useT();
  const where = runsOn(agent);
  const Icon = where.kind === 'pool' ? Cloud : Laptop;
  const dot = { running: 'bg-emerald-400', queued: 'bg-amber-400 animate-pulse', waiting: 'bg-amber-400 animate-pulse', starting: 'bg-amber-400 animate-pulse', stopped: 'bg-faint', other: 'bg-rose-400', local: '' }[where.state];
  return (
    <div className="flex min-w-0 shrink-0 flex-col gap-0.5 border-b border-line-faint px-3 py-1.5 text-caption" aria-label={t('agent.runsOn.title')} data-panel-runs-on={where.kind} data-runs-on-state={where.state}>
      <div className="flex min-w-0 items-center gap-1.5">
        <Icon className="size-3.5 shrink-0 text-subtle" />
        <span className="shrink-0 font-medium text-secondary">{where.pool ? t('agent.runsOn.pool', { pool: where.pool }) : t('agent.runsOn.local')}</span>
        <span className="min-w-0 truncate text-subtle" title={where.kind === 'local' ? t('agent.runsOn.localDetail') : where.label}>
          {where.kind === 'local' ? `· ${t('agent.runsOn.localDetail')}` : (
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', dot)} />
              <span className="truncate">{where.label}</span>
            </span>
          )}
        </span>
      </div>
      {where.pod && (
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 pl-5 font-mono text-micro text-subtle">
          <span className="inline-flex min-w-0 items-center gap-1" title={t('agent.runsOn.pod')} data-runs-on-pod={where.pod}>
            <Box className="size-3 shrink-0" />
            <span className="truncate">{where.pod}</span>
          </span>
          <span className="inline-flex min-w-0 items-center gap-1" title={t('agent.runsOn.node')} data-runs-on-node={where.node ?? ''}>
            <Server className="size-3 shrink-0" />
            <span className="truncate">{where.node ?? t('agent.runsOn.nodeUnknown')}</span>
          </span>
        </div>
      )}
    </div>
  );
}
