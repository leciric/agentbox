import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { quotaWhen, quotaWhy } from '../../shared/quotaPlan';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { LimitBars } from './TokensPanel';
import { Input } from './ui/input';
import { Switch } from './ui/switch';

// QuotaPlanner is a project's quota plan, at the top of its Todos tab
// (internal/daemon/quota.go): the allowance of the Claude account it goes by,
// when marked todos may start by themselves, and what would start and when,
// which it shows while it is off too.
export function QuotaPlanner({ project }: { project: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const clock = useNow(60_000);
  const key = ['quotaPlan', project];
  const query = useQuery({ queryKey: key, queryFn: () => api.quotaPlan(project), refetchInterval: 30_000 });
  const save = useMutation({
    mutationFn: (req: T.QuotaPlanRequest) => api.setQuotaPlan(project, req),
    onSuccess: (next) => queryClient.setQueryData(key, next),
    onError: (err) => {
      toast.error(errorMessage(err));
      void queryClient.invalidateQueries({ queryKey: key });
    },
  });
  const plan = query.data;
  if (!plan) return query.error ? <p className="text-ui text-subtle">{errorMessage(query.error)}</p> : null;
  const { on, beforeHours, stopPercent, quietFrom = '', quietTo = '' } = plan.settings;
  return (
    <section className="grid min-w-0 gap-3 rounded-xl border border-line bg-surface px-3.5 py-3" data-quota-plan={on ? 'on' : 'off'}>
      <div className="flex min-w-0 items-start gap-3">
        <div className="min-w-0 flex-1">
          <h3 className="text-body font-medium text-primary">{t('quota.title')}</h3>
          <p className="mt-0.5 text-ui leading-relaxed text-subtle">{t('quota.description')}</p>
        </div>
        <Switch checked={on} disabled={save.isPending} onCheckedChange={(next) => save.mutate({ on: next })} aria-label={t('quota.title')} data-quota-toggle />
      </div>

      {plan.limit ? (
        <div className="grid min-w-0 gap-2">
          <LimitBars reading={plan.limit} clock={clock} />
          <p className="text-caption text-faint">{t('quota.account', { account: plan.account ?? '', ago: timeAgo(plan.limit.at) })}</p>
        </div>
      ) : (
        plan.account && <p className="text-caption text-faint">{t('quota.noFigure', { account: plan.account })}</p>
      )}

      <div className="flex min-w-0 flex-wrap items-end gap-x-4 gap-y-2 border-t border-line-faint pt-3">
        <NumberField label={t('quota.before')} unit={t('quota.before.unit')} value={beforeHours} min={1} max={168} onSave={(n) => save.mutate({ beforeHours: n })} data-quota-before />
        <NumberField label={t('quota.stop')} unit="%" value={stopPercent} min={1} max={100} onSave={(n) => save.mutate({ stopPercent: n })} data-quota-stop />
        <div className="grid gap-1">
          <span className="flex h-5 items-center gap-2 text-caption text-muted">
            {t('quota.quiet')}
            <Switch
              checked={!!quietFrom}
              onCheckedChange={(next) => save.mutate(next ? { quietFrom: '09:00', quietTo: '18:00' } : { quietFrom: '', quietTo: '' })}
              aria-label={t('quota.quiet')}
              data-quota-quiet
            />
          </span>
          {quietFrom ? (
            <span className="flex items-center gap-1.5 text-ui text-subtle">
              <TimeField label={t('quota.quiet.from')} value={quietFrom} onSave={(v) => save.mutate({ quietFrom: v })} />
              –
              <TimeField label={t('quota.quiet.to')} value={quietTo} onSave={(v) => save.mutate({ quietTo: v })} />
            </span>
          ) : (
            <span className="flex h-8 items-center text-ui text-subtle">{t('quota.quiet.none')}</span>
          )}
        </div>
      </div>

      <div className="grid min-w-0 gap-1.5 border-t border-line-faint pt-3" data-quota-preview={plan.why}>
        <h4 className="text-caption font-medium text-faint">{t(on ? 'quota.preview.on' : 'quota.preview.off')}</h4>
        <p className="break-words text-ui text-secondary">{quotaWhy(plan)}</p>
        {plan.todos.length > 0 && (
          <ol className="grid min-w-0 gap-1">
            {plan.todos.map((x) => (
              <li key={x.id} className="flex min-w-0 items-baseline gap-2 rounded-lg bg-sunken px-2.5 py-1.5 text-caption" data-quota-todo={x.id}>
                <span className="min-w-0 flex-1 truncate text-secondary">{x.text}</span>
                <span className={cn('max-w-[55%] shrink-0 text-right', x.at ? 'text-tertiary' : 'text-faint')}>{quotaWhen(x, clock)}</span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </section>
  );
}

// NumberField saves when it is left or Enter is pressed, and goes back to
// what was there when that isn't a number it takes.
function NumberField({ label, unit, value, min, max, onSave, ...props }: { label: string; unit: string; value: number; min: number; max: number; onSave: (n: number) => void }) {
  const [text, setText] = useState(String(value));
  useEffect(() => setText(String(value)), [value]);
  const done = () => {
    const n = Number(text);
    if (!Number.isInteger(n) || n < min || n > max) setText(String(value));
    else if (n !== value) onSave(n);
  };
  return (
    <label className="grid gap-1 text-caption text-muted">
      <span className="flex h-5 items-center">{label}</span>
      <span className="flex items-center gap-1.5 text-ui text-subtle">
        <Input type="number" min={min} max={max} value={text} onChange={(e) => setText(e.target.value)} onBlur={done} onKeyDown={(e) => e.key === 'Enter' && done()} className="h-8 w-20" {...props} />
        {unit}
      </span>
    </label>
  );
}

function TimeField({ label, value, onSave }: { label: string; value: string; onSave: (v: string) => void }) {
  const [text, setText] = useState(value);
  useEffect(() => setText(value), [value]);
  const done = () => (text ? text !== value && onSave(text) : setText(value));
  return <Input type="time" aria-label={label} value={text} onChange={(e) => setText(e.target.value)} onBlur={done} onKeyDown={(e) => e.key === 'Enter' && done()} className="h-8 w-36" />;
}
