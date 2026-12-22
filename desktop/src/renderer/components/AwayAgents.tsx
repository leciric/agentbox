import { useQueries, useQuery } from '@tanstack/react-query';
import { CloudOff } from 'lucide-react';
import { useState } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { awayAgents, awayRef } from '../lib/agentName';
import { useT, type MessageKey } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { cn, timeAgo } from '../lib/utils';
import { ContinueHereDialog } from './ContinueHereDialog';
import { RemoveRemoteDialog } from './RemoveRemoteDialog';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Panel } from './ui/card';

const statusText: Record<string, MessageKey> = {
  creating: 'panel.remote.creating',
  working: 'panel.remote.working',
  asking: 'panel.remote.asking',
  done: 'panel.remote.done',
  failed: 'panel.remote.failed',
};

// How many it shows before the rest are asked for.
const shownFolded = 5;

// AwayAgents is "On computers that are off": the agents of project (or of
// every one) whose computer can't be reached, which no other list has until it
// is back (the daemon's reach.go). A row opens the agent as last synced, read
// only; one that syncs can be continued here, and any of them removed. Those
// waiting for review come first, and past the first few it folds.
export function AwayAgents({ project, onOpen }: { project?: string; onOpen: (ref: string) => void }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const names = project ? [project] : (projects.data ?? []).map((p) => p.name);
  const fleets = useQueries({ queries: names.map((name) => ({ queryKey: ['fleet', name], queryFn: () => api.fleet(name), staleTime: 60_000 })) });
  const rows = names
    .flatMap((name, i) => awayAgents(fleets[i]?.data).map((agent) => ({ project: name, agent })))
    .toSorted((x, y) => Number(!!y.agent.review) - Number(!!x.agent.review) || Date.parse(y.agent.updatedAt) - Date.parse(x.agent.updatedAt));
  if (rows.length === 0) return null;
  // Another AgentBox's project: the list is its, for its people to tidy.
  const mirrored = new Set((projects.data ?? []).filter((p) => p.remote).map((p) => p.name));
  return (
    <section className="mb-4 grid min-w-0 gap-1.5" data-away-agents={rows.length}>
      <h2 className="flex min-w-0 items-center gap-1.5 text-ui font-medium text-secondary">
        <CloudOff className="size-3.5 shrink-0 text-subtle" />
        <span className="min-w-0 truncate">{t('work.away.title')}</span>
        <span className="tabular-nums text-faint">{rows.length}</span>
      </h2>
      <p className="text-caption text-subtle">{t('work.away.note')}</p>
      <Panel className="divide-y divide-line-faint overflow-hidden">
        {(all ? rows : rows.slice(0, shownFolded)).map((r) => (
          <AwayRow key={`${r.project}/${r.agent.machineId}/${r.agent.name}`} {...r} projectName={project ? undefined : projectLabel(r.project, projects.data)} removable={!mirrored.has(r.project)} onOpen={onOpen} />
        ))}
        {!all && rows.length > shownFolded && (
          <button type="button" onClick={() => setAll(true)} className="w-full px-4 py-2 text-left text-caption text-subtle hover:bg-surface-faint hover:text-primary" data-away-all>
            {t('work.away.all', { count: rows.length })}
          </button>
        )}
      </Panel>
    </section>
  );
}

function AwayRow({ project, agent: a, projectName, removable, onOpen }: { project: string; agent: T.RemoteAgent; projectName?: string; removable: boolean; onOpen: (ref: string) => void }) {
  const t = useT();
  const [continuing, setContinuing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const ref = awayRef(project, a);
  const text = (
    <>
      <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <span className={cn('min-w-0 truncate text-ui font-medium text-primary', !a.title && 'font-mono')}>{a.title || a.name}</span>
        {a.title && <span className="shrink-0 font-mono text-caption text-subtle">{a.name}</span>}
        {a.review && (
          <Badge variant="info" className="shrink-0" data-away-review>
            {t('work.toReview')}
          </Badge>
        )}
      </span>
      <span className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-subtle">
        {projectName && <span className="max-w-[40%] shrink-0 truncate">{projectName}</span>}
        <span className="min-w-0 truncate">{t('panel.remote.on', { machine: a.machine || a.machineId })}</span>
        <span className="shrink-0">{t('work.away.was', { status: statusText[a.status] ? t(statusText[a.status]) : a.status, ago: timeAgo(a.updatedAt) })}</span>
      </span>
    </>
  );
  const box = 'grid min-w-0 flex-1 basis-64 gap-1 text-left';
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2.5" data-away-agent={`${a.name}@${a.machineId}`}>
      {ref ? (
        <button type="button" className={cn(box, 'rounded-md hover:opacity-80')} onClick={() => onOpen(ref)}>
          {text}
        </button>
      ) : (
        <div className={box}>{text}</div>
      )}
      <span className="flex shrink-0 items-center gap-1.5">
        {a.synced && (
          <Button size="sm" onClick={() => setContinuing(true)} data-away-continue>
            {t('agent.continueHere.button')}
          </Button>
        )}
        {removable && (
          <Button size="sm" variant="ghost" onClick={() => setRemoving(true)} data-away-remove>
            {t('agent.removeRemote.button')}
          </Button>
        )}
      </span>
      {continuing && <ContinueHereDialog project={project} agent={a} open={continuing} onOpenChange={setContinuing} />}
      {removing && <RemoveRemoteDialog project={project} agent={a} open={removing} onOpenChange={setRemoving} />}
    </div>
  );
}
