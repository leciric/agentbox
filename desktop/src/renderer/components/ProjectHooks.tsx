import { useQuery } from '@tanstack/react-query';
import { CircleAlert, CircleCheck } from 'lucide-react';
import type { ReactNode } from 'react';
import type * as T from '../../shared/api';
import { HookBeforeCreate } from '../../shared/api';
import { api } from '../lib/api';
import { formatDateTime, useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { SettingNote, SettingRow } from './ui/settings';

// ProjectHooks shows a project's agent lifecycle hooks (internal/daemon/hooks.go)
// as they are, with each one's last run. Read-only: the project's chat makes
// and changes them with its hooks tool, which can test one first.
export function ProjectHooks({ project }: { project: T.Project }) {
  const t = useT();
  const hooks = useQuery({ queryKey: ['hooks', project.name], queryFn: () => api.hooks(project.name) });
  const list = hooks.data ?? [];
  return (
    <SettingRow label={t('defaults.project.hooksLabel')} data-project-hooks>
      {hooks.isError && <SettingNote tone="error">{t('defaults.project.hooksLoadFailed', { error: errorMessage(hooks.error) })}</SettingNote>}
      {hooks.isSuccess && list.length === 0 && <SettingNote>{t('defaults.project.hooksEmpty')}</SettingNote>}
      {list.length > 0 && (
        <ul className="grid min-w-0 gap-2.5">
          {list.map((hook) => (
            <HookCard key={hook.id} hook={hook} />
          ))}
        </ul>
      )}
    </SettingRow>
  );
}

function HookCard({ hook }: { hook: T.Hook }) {
  const t = useT();
  const run = hook.lastRun;
  return (
    <li data-hook={hook.name} className="min-w-0 rounded-lg border border-line bg-surface-faint px-3.5 py-3 text-[12px]">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <span className="min-w-0 truncate font-mono text-[13px] font-medium text-primary">{hook.name}</span>
        <Badge>{hook.event === HookBeforeCreate ? t('defaults.project.hookBeforeCreate') : t('defaults.project.hookAfterRetire')}</Badge>
        {hook.required && <Badge tone="warning">{t('defaults.project.hookRequired')}</Badge>}
      </div>
      <p className="mt-1 min-w-0 break-words text-subtle">
        {t('defaults.project.hookCalls', { tool: hook.tool, connector: hook.connector, seconds: hook.timeoutSeconds })}
      </p>
      <Labelled label={t('defaults.project.hookArguments')}>{hook.arguments}</Labelled>
      {hook.when && <Labelled label={t('defaults.project.hookWhen')}>{hook.when}</Labelled>}
      <div className="mt-2 grid min-w-0 gap-1">
        {run ? (
          <>
            <p className={cn('flex min-w-0 items-start gap-1.5', run.ok ? 'text-subtle' : 'text-rose-300')} data-hook-last={run.ok ? 'ok' : 'failed'}>
              {run.ok ? <CircleCheck className="mt-px size-3.5 shrink-0 text-emerald-400" /> : <CircleAlert className="mt-px size-3.5 shrink-0" />}
              <span className="min-w-0 break-words">
                {t(run.ok ? 'defaults.project.hookLastOK' : 'defaults.project.hookLastFailed', { when: formatDateTime(run.at), agent: run.agent ?? '—' })}
                {run.test && <> {t('defaults.project.hookLastTest')}</>}
                {!run.ok && run.error && <>: {run.error}</>}
              </span>
            </p>
            {run.result && <Labelled label={t('defaults.project.hookResult')}>{run.result}</Labelled>}
          </>
        ) : (
          <p className="text-tertiary">{t('defaults.project.hookNeverRan')}</p>
        )}
        {hook.runs > 0 && <p className="text-tertiary">{t('defaults.project.hookRuns', { runs: hook.runs, failed: hook.failed })}</p>}
      </div>
    </li>
  );
}

function Badge({ tone, children }: { tone?: 'warning'; children: ReactNode }) {
  return (
    <span
      className={cn(
        'shrink-0 rounded-full border px-1.5 py-px text-[11px] leading-4',
        tone === 'warning' ? 'border-amber-500/40 text-amber-300' : 'border-line-strong text-tertiary',
      )}
    >
      {children}
    </span>
  );
}

// Labelled is a block of JSON or text: wrapped, never wider than the card,
// and cut to a few lines so a long result doesn't take the page.
function Labelled({ label, children }: { label: string; children: string }) {
  return (
    <div className="mt-2 min-w-0">
      <div className="text-[11px] uppercase tracking-wide text-tertiary">{label}</div>
      <pre className="mt-0.5 max-h-24 min-w-0 overflow-y-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded bg-surface px-2 py-1.5 font-mono text-[11.5px] text-secondary">
        {children}
      </pre>
    </div>
  );
}
