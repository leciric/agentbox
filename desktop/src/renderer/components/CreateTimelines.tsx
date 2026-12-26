import { useQuery } from '@tanstack/react-query';
import { ChevronRight } from 'lucide-react';
import { useState } from 'react';
import * as T from '../../shared/api';
import { api } from '../lib/api';
import { formatMs, stepBar, type Period } from '../lib/diagnostics';
import { useT } from '../lib/i18n';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { Notice, Panel } from './ui/card';

// Settings → Diagnostics → Making agents: for each agent made in the period,
// the steps of making it on one time line, so that what ran side by side, and
// what nothing accounts for, shows. The newest is open.

// Rows shown until "Show all".
const folded = 5;

export function CreateTimelines({ period }: { period: Period }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const creates = useQuery({
    queryKey: ['diagnostics', 'creates', period],
    queryFn: () => api.diagnosticCreates(period),
    refetchInterval: 30_000,
  });
  const list = creates.data?.creates ?? [];
  return (
    <section className="grid min-w-0 gap-2" data-diagnostics-creates>
      <header className="min-w-0">
        <h3 className="text-ui font-semibold text-title">{t('diagnostics.creates.title')}</h3>
        <p className="text-caption text-muted">{t('diagnostics.creates.description')}</p>
      </header>
      {creates.error && <Notice>{errorMessage(creates.error)}</Notice>}
      <Panel className="min-w-0 divide-y divide-line-faint overflow-hidden">
        {list.length === 0 && (
          <p className="px-4 py-3 text-caption text-subtle">{creates.isPending ? t('common.loading') : t('diagnostics.creates.empty')}</p>
        )}
        {(all ? list : list.slice(0, folded)).map((c, i) => (
          <Create key={c.start} create={c} newest={i === 0} />
        ))}
        {list.length > folded && (
          <button
            type="button"
            onClick={() => setAll(!all)}
            className="w-full px-4 py-2 text-left text-caption text-muted hover:bg-surface-raised hover:text-primary"
          >
            {all ? t('diagnostics.showFewer') : t('diagnostics.showAll', { count: list.length })}
          </button>
        )}
      </Panel>
    </section>
  );
}

function Create({ create, newest }: { create: T.AgentCreate; newest: boolean }) {
  const t = useT();
  const [open, setOpen] = useState(newest);
  const before = create.steps.filter((s) => !s.after);
  const after = create.steps.filter((s) => s.after);
  return (
    <div className="min-w-0" data-diagnostics-create={create.agent ?? create.project ?? ''}>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full min-w-0 items-center gap-2 px-4 py-2 text-left hover:bg-surface-raised">
        <ChevronRight className={cn('size-3.5 shrink-0 text-subtle transition-transform', open && 'rotate-90')} />
        <span className="min-w-0 truncate font-mono text-caption text-primary">{create.agent ?? create.project}</span>
        {create.error && <span className="shrink-0 text-caption text-rose-400">{t('diagnostics.creates.failed')}</span>}
        <span className="ml-auto shrink-0 text-caption text-subtle">{timeAgo(create.start)}</span>
        <span className="w-16 shrink-0 text-right font-mono text-caption tabular-nums text-title">{formatMs(create.durationMs)}</span>
      </button>
      {open && (
        <div className="grid min-w-0 gap-1 px-4 pb-3">
          {create.error && <p className="break-words text-caption text-rose-300/90">{create.error}</p>}
          {before.map((s, i) => (
            <Step key={i} step={s} total={create.durationMs} />
          ))}
          <div className="flex min-w-0 items-center gap-2 text-caption text-subtle">
            <span className="min-w-0 flex-1 truncate">{t('diagnostics.creates.untraced')}</span>
            <span className="w-16 shrink-0 text-right font-mono tabular-nums">{formatMs(create.untracedMs)}</span>
          </div>
          {after.length > 0 && (
            <>
              <p className="mt-2 text-caption font-medium text-subtle">{t('diagnostics.creates.after')}</p>
              {after.map((s, i) => (
                <Step key={i} step={s} />
              ))}
            </>
          )}
        </div>
      )}
    </div>
  );
}

// Step is one step's row: its name, where in the create's time it ran, how
// long it took, and under it the calls it waited on longest. Without total,
// it ran once the agent had begun, on no line.
function Step({ step, total, call }: { step: T.CreateStep; total?: number; call?: boolean }) {
  const bar = total === undefined ? undefined : stepBar(step, total);
  return (
    <>
      <div className="flex min-w-0 items-center gap-2 text-caption" data-create-step={step.name}>
        <span className={cn('w-2/5 min-w-0 shrink-0 truncate', call ? 'pl-3 font-mono text-subtle' : 'text-primary', step.error && 'text-rose-400')} title={step.error || step.name}>
          {step.name}
        </span>
        <span className="relative h-2 min-w-0 flex-1">
          {bar && (
            <span className={cn('absolute inset-y-0 rounded-sm', step.error ? 'bg-rose-400' : call ? 'bg-surface-strong' : 'bg-brand-400')} style={{ left: `${bar.left}%`, width: `${bar.width}%` }} />
          )}
        </span>
        <span className="w-16 shrink-0 text-right font-mono tabular-nums text-muted">{formatMs(step.durationMs)}</span>
      </div>
      {step.calls?.map((c, i) => <Step key={i} step={c} total={total} call />)}
    </>
  );
}
