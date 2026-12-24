import { useMutation } from '@tanstack/react-query';
import { LoaderCircle } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { initialForm, scheduleModes, scheduleRequest, type ScheduleForm as Form, type Unit } from '../../shared/scheduleForm';
import { dayName, scheduleEvents, templates, type ScheduleEvent, type Template } from '../../shared/schedules';
import { cn, errorMessage } from '../lib/utils';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Field, Input, Textarea } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { Switch } from './ui/switch';

// ScheduleDialog makes a scheduled task, or edits one: a name and the task,
// when (once at a time, on days of the week at a time, every so often, or a
// cron expression, in a timezone; or on an event on the project's GitHub
// repository, with a label for issue_labeled), what a run does (tell the chat, or create
// an agent — a new one each time or the last run's — on a model of its own),
// and the two guards, a precheck and how late a missed run may still run. A
// new one can start from a template.
export function ScheduleDialog({
  project,
  schedule,
  template,
  onOpenChange,
  onSaved,
}: {
  project: string;
  schedule?: T.Schedule;
  template?: Template;
  onOpenChange: (open: boolean) => void;
  onSaved: (s: T.Schedule) => void;
}) {
  const t = useT();
  const [start] = useState(() => initialForm(schedule, template, t));
  const [form, setForm] = useState<Form>(start);
  const set = <K extends keyof Form>(key: K, value: Form[K]) => setForm((f) => ({ ...f, [key]: value }));
  const save = useMutation({
    mutationFn: () => {
      const req = scheduleRequest(form, start, schedule);
      return schedule ? api.updateSchedule(project, schedule.id, req) : api.addSchedule(project, req);
    },
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  const modeLabel = {
    once: t('schedules.mode.once'),
    weekly: t('schedules.mode.weekly'),
    every: t('schedules.mode.every'),
    cron: t('schedules.mode.cron'),
    event: t('schedules.mode.event'),
  };

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl" data-schedule-dialog>
        <DialogHeader>
          <DialogTitle>{schedule ? t('schedules.dialog.edit') : t('schedules.dialog.new')}</DialogTitle>
          <DialogDescription>{t('schedules.dialog.description')}</DialogDescription>
        </DialogHeader>
        <form className="grid gap-4" onSubmit={submit}>
          {!schedule && (
            <div className="grid gap-1.5">
              <span className="text-xs font-medium text-muted">{t('schedules.dialog.templates')}</span>
              <div className="flex flex-wrap gap-1.5">
                {templates.map((tpl) => (
                  <button
                    key={tpl.id}
                    type="button"
                    className="rounded-full px-2.5 py-1 text-caption text-secondary transition hover:bg-surface-strong bg-surface-raised"
                    onClick={() => setForm({ ...initialForm(undefined, tpl, t) })}
                    data-template={tpl.id}
                  >
                    {t(tpl.title)}
                  </button>
                ))}
              </div>
            </div>
          )}
          <Field label={t('schedules.field.title')} htmlFor="schedule-title">
            <Input id="schedule-title" value={form.title} placeholder={t('schedules.field.titlePlaceholder')} onChange={(e) => set('title', e.target.value)} />
          </Field>
          <Field label={t('schedules.field.task')} htmlFor="schedule-task" hint={t('schedules.field.taskHint')}>
            <Textarea id="schedule-task" rows={4} value={form.task} onChange={(e) => set('task', e.target.value)} required data-schedule-task />
          </Field>

          <div className="grid gap-2">
            <span className="text-xs font-medium text-muted">{t('schedules.field.when')}</span>
            <div className="flex flex-wrap gap-1 rounded-lg bg-sunken p-1" role="radiogroup">
              {scheduleModes.map((m) => (
                <button
                  key={m}
                  type="button"
                  role="radio"
                  aria-checked={form.mode === m}
                  className={cn('rounded-md px-2.5 py-1 text-ui transition', form.mode === m ? 'bg-surface-raised text-primary' : 'text-subtle hover:text-primary')}
                  onClick={() => set('mode', m)}
                  data-schedule-mode={m}
                >
                  {modeLabel[m]}
                </button>
              ))}
            </div>
            {form.mode === 'once' && (
              <Field label={t('schedules.field.at')} htmlFor="schedule-at">
                <Input id="schedule-at" type="datetime-local" value={form.at} onChange={(e) => set('at', e.target.value)} required data-schedule-at />
              </Field>
            )}
            {form.mode === 'weekly' && (
              <div className="grid gap-2 sm:grid-cols-[1fr_auto]">
                <Field label={t('schedules.field.days')}>
                  <div className="flex flex-wrap gap-1">
                    {[1, 2, 3, 4, 5, 6, 0].map((d) => {
                      const on = form.days.includes(d);
                      return (
                        <button
                          key={d}
                          type="button"
                          aria-pressed={on}
                          className={cn('h-8 min-w-10 rounded-md border px-2 text-caption transition', on ? 'border-brand-400/50 bg-brand-500/15 text-brand-200' : 'border-line text-subtle hover:text-primary')}
                          onClick={() => set('days', on ? form.days.filter((x) => x !== d) : [...form.days, d])}
                          data-schedule-day={d}
                        >
                          {dayName(d)}
                        </button>
                      );
                    })}
                  </div>
                </Field>
                <Field label={t('schedules.field.time')} htmlFor="schedule-time">
                  <Input id="schedule-time" type="time" value={form.time} onChange={(e) => set('time', e.target.value)} required data-schedule-time />
                </Field>
              </div>
            )}
            {form.mode === 'every' && (
              <Field label={t('schedules.field.every')} htmlFor="schedule-every">
                <div className="flex gap-2">
                  <Input id="schedule-every" type="number" min={1} className="w-24" value={form.everyN} onChange={(e) => set('everyN', e.target.value)} required />
                  <Select className="w-36" value={form.everyUnit} onChange={(v) => set('everyUnit', v as Unit)} aria-label={t('schedules.field.every')}>
                    <SelectOption value="m">{t('schedules.unit.minutes')}</SelectOption>
                    <SelectOption value="h">{t('schedules.unit.hours')}</SelectOption>
                    <SelectOption value="d">{t('schedules.unit.days')}</SelectOption>
                  </Select>
                </div>
              </Field>
            )}
            {form.mode === 'cron' && (
              <Field label={t('schedules.field.cron')} htmlFor="schedule-cron" hint={t('schedules.field.cronHint')}>
                <Input id="schedule-cron" className="font-mono" value={form.cron} onChange={(e) => set('cron', e.target.value)} required data-schedule-cron />
              </Field>
            )}
            {form.mode === 'event' && (
              <div className="grid gap-2">
                <div className="grid gap-2 sm:grid-cols-[1fr_auto]">
                  <Field label={t('schedules.field.event')}>
                    <Select value={form.event} onChange={(v) => set('event', v as ScheduleEvent)} aria-label={t('schedules.field.event')} data-schedule-event>
                      {scheduleEvents.map((e) => (
                        <SelectOption key={e} value={e}>
                          {t(`schedules.event.${e}`)}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                  {form.event === 'issue_labeled' && (
                    <Field label={t('schedules.field.label')} htmlFor="schedule-label">
                      <Input id="schedule-label" className="w-36" value={form.label} placeholder="bug" onChange={(e) => set('label', e.target.value)} required data-schedule-label />
                    </Field>
                  )}
                </div>
                <p className="text-caption text-subtle">{t('schedules.field.eventHint')}</p>
              </div>
            )}
            {form.mode !== 'once' && form.mode !== 'event' && (
              <Field label={t('schedules.field.timezone')} htmlFor="schedule-tz">
                <Input id="schedule-tz" value={form.timezone} onChange={(e) => set('timezone', e.target.value)} />
              </Field>
            )}
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('schedules.field.target')}>
              <Select value={form.target} onChange={(v) => set('target', v as Form['target'])} aria-label={t('schedules.field.target')} data-schedule-target>
                <SelectOption value="lead">{t('schedules.target.lead')}</SelectOption>
                <SelectOption value="agent">{t('schedules.target.agent')}</SelectOption>
              </Select>
            </Field>
            {form.target === 'agent' && (
              <Field label={t('schedules.field.session')}>
                <Select value={form.session} onChange={(v) => set('session', v as Form['session'])} aria-label={t('schedules.field.session')}>
                  <SelectOption value="fresh">{t('schedules.session.fresh')}</SelectOption>
                  <SelectOption value="reuse">{t('schedules.session.reuse')}</SelectOption>
                </Select>
              </Field>
            )}
            {form.target === 'agent' && (
              <Field label={t('schedules.field.model')} htmlFor="schedule-model">
                <Input id="schedule-model" value={form.model} placeholder={t('schedules.field.defaultPlaceholder')} onChange={(e) => set('model', e.target.value)} />
              </Field>
            )}
            {form.target === 'agent' && (
              <Field label={t('schedules.field.effort')} htmlFor="schedule-effort">
                <Input id="schedule-effort" value={form.effort} placeholder={t('schedules.field.defaultPlaceholder')} onChange={(e) => set('effort', e.target.value)} />
              </Field>
            )}
          </div>
          {form.target === 'lead' && (
            <div className="flex min-w-0 items-start justify-between gap-4">
              <div className="grid min-w-0 gap-1">
                <label htmlFor="schedule-quiet" className="text-xs font-medium text-muted">
                  {t('schedules.field.quiet')}
                </label>
                <p className="text-caption text-subtle">{t('schedules.field.quietHint')}</p>
              </div>
              <Switch id="schedule-quiet" checked={form.quiet} onCheckedChange={(on) => set('quiet', on)} data-schedule-quiet />
            </div>
          )}
          <Field label={t('schedules.field.precheck')} htmlFor="schedule-precheck" hint={t('schedules.field.precheckHint')}>
            <Input id="schedule-precheck" className="font-mono" value={form.precheck} onChange={(e) => set('precheck', e.target.value)} />
          </Field>
          {form.mode !== 'event' && (
            <Field label={t('schedules.field.grace')} htmlFor="schedule-grace" hint={t('schedules.field.graceHint')}>
              <Input id="schedule-grace" type="number" min={0} className="w-28" value={form.grace} onChange={(e) => set('grace', e.target.value)} />
            </Field>
          )}
          {save.error && <Notice>{errorMessage(save.error)}</Notice>}
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" variant="primary" disabled={save.isPending || !form.task.trim()} data-schedule-save>
              {save.isPending && <LoaderCircle className="animate-spin" />}
              {schedule ? t('schedules.save') : t('schedules.create')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
