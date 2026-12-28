import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Hourglass } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { agentRows, hasData, humanTime, isPoolReason, parts, percentText, ranges, sinceFor, stallRows, waited, waitedOn, type Range, type Resource, type SplitKey } from '../lib/resourceTime';
import { cn, errorMessage } from '../lib/utils';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Tabs, TabsList, TabsTrigger } from './ui/tabs';

// Where agents' time went, and what of it waited for CPU, disk and memory
// (internal/api/resources.go defines every number): for one agent, a project
// or the whole machine. It reads when it opens and when the range changes,
// and never polls.

export type TimeScope = { kind: 'agent'; ref: string } | { kind: 'project'; project: string } | { kind: 'vm' };

const rangeLabel: Record<Range, MessageKey> = { '24h': 'time.range.24h', '7d': 'time.range.7d', '30d': 'time.range.30d' };

// Each part has a pattern beside its colour, so the bar reads without it.
const stripes = (angle: number) => `repeating-linear-gradient(${angle}deg, var(--ab-scrim) 0 2px, transparent 2px 5px)`;
const partLook: Record<SplitKey, { label: MessageKey; hint: MessageKey; className: string; pattern?: string }> = {
  model: { label: 'time.part.model', hint: 'time.part.modelHint', className: 'bg-brand-400' },
  compute: { label: 'time.part.compute', hint: 'time.part.computeHint', className: 'bg-emerald-400', pattern: stripes(45) },
  resourceWait: { label: 'time.part.resourceWait', hint: 'time.part.resourceWaitHint', className: 'bg-rose-400', pattern: stripes(-45) },
  waiting: { label: 'time.part.waiting', hint: 'time.part.waitingHint', className: 'bg-amber-400', pattern: stripes(90) },
  idle: { label: 'time.part.idle', hint: 'time.part.idleHint', className: 'bg-line-vivid', pattern: stripes(0) },
};

const resourceLabel: Record<Resource, MessageKey> = { cpu: 'resources.cpu', disk: 'resources.disk', memory: 'resources.memory' };

// The resource's name inside a sentence.
const resourceInline: Record<Resource, MessageKey> = { cpu: 'time.resourceInline.cpu', disk: 'time.resourceInline.disk', memory: 'time.resourceInline.memory' };

type Report = {
  split: T.ResourceSplit;
  stalls: T.ResourceStalls;
  commands: T.ResourceCall[];
  notMeasured?: string;
  agents?: T.AgentResourceTime[];
  stealMs?: number;
  stealMeasuredMs?: number;
};

async function read(scope: TimeScope, range: Range): Promise<Report> {
  const q = { since: sinceFor(range) };
  if (scope.kind === 'agent') return api.agentResourceTime(scope.ref, q);
  if (scope.kind === 'project') return api.projectResourceTime(scope.project, q);
  const vm = await api.vmResourceTime(q);
  return { split: vm.agents, stalls: vm.stalls, commands: vm.commands, stealMs: vm.stealMs, stealMeasuredMs: vm.stealMeasuredMs };
}

export function ResourceTime({ scope, onOpenAgent, className }: { scope: TimeScope; onOpenAgent?: (ref: string) => void; className?: string }) {
  const t = useT();
  const [range, setRange] = useState<Range>('24h');
  const id = scope.kind === 'agent' ? scope.ref : scope.kind === 'project' ? scope.project : '';
  const report = useQuery({
    queryKey: ['resourceTime', scope.kind, id, range],
    queryFn: () => read(scope, range),
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnReconnect: false,
    // The last range stays, dimmed, until the new one arrives.
    placeholderData: keepPreviousData,
  });
  const data = report.data;
  const empty = data && !hasData(data.split, data.stalls, data.commands, data.stealMs);

  return (
    <section className={cn('grid min-w-0 grid-cols-1 gap-3', className)} data-resource-time={scope.kind}>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-semibold text-primary">{t('time.title')}</h3>
        <Tabs value={range} onValueChange={(value) => setRange(value as Range)} className="max-w-full overflow-x-auto [scrollbar-width:none]">
          <TabsList aria-label={t('time.range.label')}>
            {ranges.map((r) => (
              <TabsTrigger key={r.id} value={r.id} data-range={r.id}>
                {t(rangeLabel[r.id])}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>

      {report.isError && (
        <Notice>
          <span data-time-error>{t('time.error', { error: errorMessage(report.error) })}</span>{' '}
          <Button size="sm" variant="outline" onClick={() => void report.refetch()}>
            {t('time.retry')}
          </Button>
        </Notice>
      )}
      {report.isPending && (
        <p role="status" className="text-ui text-subtle">
          {t('common.loading')}
        </p>
      )}

      {data && (
        <div className={cn('grid min-w-0 grid-cols-1 gap-3 transition-opacity', report.isPlaceholderData && 'opacity-60')} aria-busy={report.isFetching}>
          {data.notMeasured && (
            <Notice tone="info">
              <span data-time-not-measured>{t('time.notMeasured', { reason: isPoolReason(data.notMeasured) ? t('time.reason.pool') : data.notMeasured })}</span>
            </Notice>
          )}
          {empty && !data.notMeasured && (
            <div className="rounded-xl border border-line bg-surface-faint p-5 text-center" data-time-empty>
              <Hourglass className="mx-auto size-5 text-faint" />
              <p className="mt-2 text-ui font-medium text-secondary">{t('time.empty.title')}</p>
              <p className="mx-auto mt-1 max-w-md text-caption leading-relaxed text-subtle">{t('time.empty.body')}</p>
            </div>
          )}
          {!empty && (
            <>
              <Split split={data.split} note={scope.kind === 'agent' ? undefined : t(scope.kind === 'vm' ? 'time.split.vmNote' : 'time.split.projectNote')} />
              <Stalls report={data} vm={scope.kind === 'vm'} />
              <Commands calls={waited(data.commands)} scope={scope} />
            </>
          )}
          {data.agents && data.agents.length > 0 && <Agents agents={data.agents} onOpenAgent={onOpenAgent} />}
        </div>
      )}
    </section>
  );
}

function Block({ title, note, children, data }: { title: string; note?: string; children: ReactNode; data: string }) {
  return (
    <div className="min-w-0 rounded-xl border border-line bg-surface-faint px-3 py-2.5" data-time-block={data}>
      <h4 className="text-ui font-medium text-title">{title}</h4>
      {note && <p className="text-caption leading-relaxed text-subtle">{note}</p>}
      <div className="mt-2 min-w-0">{children}</div>
    </div>
  );
}

function Swatch({ part }: { part: SplitKey }) {
  return <span aria-hidden className={cn('inline-block size-3 shrink-0 rounded-sm', partLook[part].className)} style={{ backgroundImage: partLook[part].pattern }} />;
}

function Split({ split, note }: { split: T.ResourceSplit; note?: string }) {
  const t = useT();
  const shown = parts(split);
  return (
    <Block title={t('time.split.title')} note={note} data="split">
      {shown.length === 0 ? (
        <p className="text-caption text-subtle">{t('time.split.none')}</p>
      ) : (
        <>
          {/* The list below says everything the bar shows. */}
          <div className="flex h-4 w-full gap-px overflow-hidden rounded-full" aria-hidden data-time-bar>
            {shown
              .filter((p) => p.ms > 0)
              .map((p) => (
                <span key={p.key} className={cn('min-w-0.5 basis-0', partLook[p.key].className)} style={{ flexGrow: p.ms, backgroundImage: partLook[p.key].pattern }} />
              ))}
          </div>
          <ul className="mt-2 grid gap-1.5">
            {shown.map((p) => (
              <li key={p.key} className="flex min-w-0 items-start gap-2" data-time-part={p.key}>
                <span className="mt-0.5 flex">
                  <Swatch part={p.key} />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="text-ui text-secondary">{t(partLook[p.key].label)}</div>
                  <div className="text-caption leading-snug text-subtle">{t(partLook[p.key].hint)}</div>
                </div>
                <span className="shrink-0 whitespace-nowrap text-right text-ui tabular-nums text-secondary">
                  {humanTime(p.ms)} <span className="inline-block w-10 text-subtle">{percentText(p.ms, p.percent)}</span>
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {split.unmeasuredMs > 0 && (
        <p className="mt-2 border-t border-line-faint pt-2 text-caption leading-relaxed text-subtle" data-time-unmeasured>
          {t('time.split.unmeasured', { time: humanTime(split.unmeasuredMs) })}
        </p>
      )}
    </Block>
  );
}

function Stalls({ report, vm }: { report: Report; vm: boolean }) {
  const t = useT();
  const unknown = t('time.unknown');
  return (
    <Block title={t('time.stalls.title')} note={t(vm ? 'time.stalls.vmNote' : 'time.stalls.note')} data="stalls">
      <ul className="grid gap-2">
        {stallRows(report.stalls, vm).map((row) => (
          <li key={row.resource} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3" data-time-stall={row.resource}>
            <span className="text-ui text-secondary">{t(resourceLabel[row.resource])}</span>
            {!row.full && !row.some ? (
              <span className="text-ui text-subtle">{unknown}</span>
            ) : (
              <span className="text-right tabular-nums">
                <span className="text-ui font-medium text-title">{t('time.stalls.full', { value: row.full ? `${humanTime(row.full.ms)} (${row.full.percent})` : unknown })}</span>
                <span className="ml-2 text-caption text-subtle">{t('time.stalls.some', { value: row.some ? `${humanTime(row.some.ms)} (${row.some.percent})` : unknown })}</span>
              </span>
            )}
          </li>
        ))}
        {vm && (
          <li className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 border-t border-line-faint pt-2" data-time-stall="steal">
            <div className="min-w-0">
              <div className="text-ui text-secondary">{t('time.steal.title')}</div>
              <div className="text-caption leading-snug text-subtle">{t('time.steal.hint')}</div>
            </div>
            <span className="ml-auto text-right text-ui tabular-nums text-title">
              {report.stealMs === undefined ? unknown : t('time.steal.value', { time: humanTime(report.stealMs), measured: humanTime(report.stealMeasuredMs ?? 0) })}
            </span>
          </li>
        )}
      </ul>
    </Block>
  );
}

function Commands({ calls, scope }: { calls: T.ResourceCall[]; scope: TimeScope }) {
  const t = useT();
  return (
    <Block title={t('time.commands.title')} data="commands">
      {calls.length === 0 ? (
        <p className="text-caption text-subtle">{t('time.commands.none')}</p>
      ) : (
        <ul className="grid gap-2">
          {calls.map((call, i) => {
            const on = waitedOn(call);
            const agent = scope.kind === 'vm' ? `${call.project}/${call.agent}` : call.agent;
            return (
              <li key={i} className="min-w-0 border-t border-line-faint pt-2 first:border-t-0 first:pt-0" data-time-command>
                <div className="truncate font-mono text-caption text-secondary" title={call.command || call.tool}>
                  {call.command || call.tool}
                </div>
                <div className="flex min-w-0 flex-wrap gap-x-3 text-caption tabular-nums text-subtle">
                  <span className="truncate">{agent}</span>
                  <span>{t('time.commands.took', { time: humanTime(call.ms) })}</span>
                  <span className="text-secondary">{t('time.commands.waited', { time: humanTime(call.waitMs), resource: on ? t(resourceInline[on]) : t('time.unknown') })}</span>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </Block>
  );
}

function Agents({ agents, onOpenAgent }: { agents: T.AgentResourceTime[]; onOpenAgent?: (ref: string) => void }) {
  const t = useT();
  const live = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  return (
    <Block title={t('time.agents.title')} note={t('time.agents.note')} data="agents">
      <ul className="grid gap-2">
        {agentRows(agents, live.data ?? []).map(({ key, name, open, time: a }) => {
          return (
            <li key={key} className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 border-t border-line-faint pt-2 first:border-t-0 first:pt-0" data-time-agent={a.agent}>
              <span className="flex min-w-0 max-w-full items-baseline gap-2">
                {open && onOpenAgent ? (
                  <button type="button" className="min-w-0 truncate rounded-sm text-left text-ui font-medium text-primary underline decoration-line-heavy/30 underline-offset-2 hover:decoration-current" title={name} onClick={() => onOpenAgent(open)}>
                    {name}
                  </button>
                ) : (
                  <span className="min-w-0 truncate text-ui text-secondary" title={name}>
                    {name}
                  </span>
                )}
                {a.removed && <Badge>{t('time.agents.removed')}</Badge>}
              </span>
              <span className="ml-auto text-right text-caption tabular-nums text-subtle">
                {a.notMeasured && a.split.measuredMs === 0
                  ? t('time.notMeasured', { reason: isPoolReason(a.notMeasured) ? t('time.reason.pool') : a.notMeasured })
                  : a.split.measuredMs === 0
                    ? t('time.agents.noData')
                    : t('time.agents.wait', { wait: humanTime(a.split.resourceWaitMs), measured: humanTime(a.split.measuredMs) })}
              </span>
            </li>
          );
        })}
      </ul>
    </Block>
  );
}
