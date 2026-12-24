// Making a schedule on the phone, or editing one: the desktop dialog's form
// (components/ScheduleDialog.tsx, shared/scheduleForm.ts) as a bottom sheet,
// without its precheck, a shell command only the computer sets.
import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { initialForm, phoneScheduleRequest, scheduleModes, type Mode, type ScheduleForm, type Unit } from '../../shared/scheduleForm';
import { dayName, scheduleEvents, templates, type ScheduleEvent } from '../../shared/schedules';
import { cn } from '../lib/utils';
import { AreaField, SelectField, SheetForm, SwitchField, TextField } from './PhoneFields';
import { ModelField } from './PhoneNewAgent';
import { BottomSheet } from './PhoneSheet';

type Props = { project: string; schedule?: T.Schedule; onSaved: (s: T.Schedule) => void };

export function PhoneScheduleSheet({ open, onOpenChange, ...props }: Props & { open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  return (
    <BottomSheet open={open} onOpenChange={onOpenChange} title={t(props.schedule ? 'schedules.dialog.edit' : 'schedules.dialog.new')} data-phone-schedule-form>
      <Form {...props} onCancel={() => onOpenChange(false)} />
    </BottomSheet>
  );
}

function Form({ project, schedule, onSaved, onCancel }: Props & { onCancel: () => void }) {
  const t = useT();
  const [start] = useState(() => initialForm(schedule, undefined, t));
  const [form, setForm] = useState(start);
  const set = <K extends keyof ScheduleForm>(key: K, value: ScheduleForm[K]) => setForm((f) => ({ ...f, [key]: value }));
  const save = useMutation({
    mutationFn: () => {
      const req = phoneScheduleRequest(form, start, schedule);
      return schedule ? api.updateSchedule(project, schedule.id, req) : api.addSchedule(project, req);
    },
    onSuccess: onSaved,
  });
  return (
    <SheetForm action={t(schedule ? 'schedules.save' : 'schedules.create')} disabled={!form.task.trim()} pending={save.isPending} error={save.error} onSubmit={() => save.mutate()} onCancel={onCancel}>
      {!schedule && (
        <div className="grid gap-1.5">
          <span className="px-1 text-caption font-medium text-tertiary">{t('schedules.dialog.templates')}</span>
          <div className="flex flex-wrap gap-1.5">
            {templates
              // One with a precheck is the computer's to make.
              .filter((tpl) => !tpl.precheck)
              .map((tpl) => (
                <button key={tpl.id} type="button" onClick={() => setForm(initialForm(undefined, tpl, t))} className="min-h-11 rounded-full bg-surface-raised px-3.5 text-caption text-secondary active:bg-surface-strong" data-phone-schedule-template={tpl.id}>
                  {t(tpl.title)}
                </button>
              ))}
          </div>
        </div>
      )}
      <TextField label={t('schedules.field.title')} placeholder={t('schedules.field.titlePlaceholder')} value={form.title} onChange={(e) => set('title', e.target.value)} data-phone-schedule-title />
      <AreaField label={t('schedules.field.task')} hint={t('schedules.field.taskHint')} value={form.task} onChange={(e) => set('task', e.target.value)} required data-phone-schedule-task />
      <SelectField label={t('schedules.field.when')} value={form.mode} onChange={(e) => set('mode', e.target.value as Mode)} data-phone-schedule-mode>
        {scheduleModes.map((m) => (
          <option key={m} value={m}>
            {t(`schedules.mode.${m}`)}
          </option>
        ))}
      </SelectField>
      {form.mode === 'once' && <TextField label={t('schedules.field.at')} type="datetime-local" value={form.at} onChange={(e) => set('at', e.target.value)} required />}
      {form.mode === 'weekly' && (
        <>
          <div role="group" aria-label={t('schedules.field.days')} className="grid grid-cols-7 gap-0.5">
            {[1, 2, 3, 4, 5, 6, 0].map((d) => {
              const on = form.days.includes(d);
              return (
                <button
                  key={d}
                  type="button"
                  aria-pressed={on}
                  onClick={() => set('days', on ? form.days.filter((x) => x !== d) : [...form.days, d])}
                  className={cn('h-11 min-w-0 rounded-xl border text-caption', on ? 'border-brand-400/50 bg-brand-500/15 text-brand-200' : 'border-line text-subtle')}
                  data-phone-schedule-day={d}
                >
                  {dayName(d)}
                </button>
              );
            })}
          </div>
          <TextField label={t('schedules.field.time')} type="time" value={form.time} onChange={(e) => set('time', e.target.value)} required data-phone-schedule-time />
        </>
      )}
      {form.mode === 'every' && (
        <div className="grid grid-cols-2 items-end gap-2">
          <TextField label={t('schedules.field.every')} type="number" inputMode="numeric" min={1} value={form.everyN} onChange={(e) => set('everyN', e.target.value)} required />
          <select aria-label={t('schedules.field.every')} value={form.everyUnit} onChange={(e) => set('everyUnit', e.target.value as Unit)} className="h-11 w-full rounded-2xl border border-line bg-surface-faint px-3 text-primary" data-phone-field>
            <option value="m">{t('schedules.unit.minutes')}</option>
            <option value="h">{t('schedules.unit.hours')}</option>
            <option value="d">{t('schedules.unit.days')}</option>
          </select>
        </div>
      )}
      {form.mode === 'cron' && <TextField label={t('schedules.field.cron')} hint={t('schedules.field.cronHint')} className="font-mono" autoCapitalize="none" value={form.cron} onChange={(e) => set('cron', e.target.value)} required />}
      {form.mode === 'event' && (
        <>
          <SelectField label={t('schedules.field.event')} hint={t('schedules.field.eventHint')} value={form.event} onChange={(e) => set('event', e.target.value as ScheduleEvent)}>
            {scheduleEvents.map((e) => (
              <option key={e} value={e}>
                {t(`schedules.event.${e}`)}
              </option>
            ))}
          </SelectField>
          {form.event === 'issue_labeled' && <TextField label={t('schedules.field.label')} placeholder="bug" autoCapitalize="none" value={form.label} onChange={(e) => set('label', e.target.value)} required />}
        </>
      )}
      {form.mode !== 'once' && form.mode !== 'event' && <TextField label={t('schedules.field.timezone')} autoCapitalize="none" value={form.timezone} onChange={(e) => set('timezone', e.target.value)} />}
      <SelectField label={t('schedules.field.target')} value={form.target} onChange={(e) => set('target', e.target.value as ScheduleForm['target'])} data-phone-schedule-target>
        <option value="lead">{t('schedules.target.lead')}</option>
        <option value="agent">{t('schedules.target.agent')}</option>
      </SelectField>
      {form.target === 'lead' && <SwitchField label={t('schedules.field.quiet')} hint={t('schedules.field.quietHint')} checked={form.quiet} onChange={(on) => set('quiet', on)} data-phone-schedule-quiet />}
      {form.target === 'agent' && (
        <>
          <SelectField label={t('schedules.field.session')} value={form.session} onChange={(e) => set('session', e.target.value as ScheduleForm['session'])}>
            <option value="fresh">{t('schedules.session.fresh')}</option>
            <option value="reuse">{t('schedules.session.reuse')}</option>
          </SelectField>
          <ModelField project={project} value={form.model} onChange={(model) => set('model', model)} />
          <TextField label={t('schedules.field.effort')} placeholder={t('schedules.field.defaultPlaceholder')} autoCapitalize="none" value={form.effort} onChange={(e) => set('effort', e.target.value)} />
        </>
      )}
      {form.mode !== 'event' && <TextField label={t('schedules.field.grace')} hint={t('schedules.field.graceHint')} type="number" inputMode="numeric" min={0} value={form.grace} onChange={(e) => set('grace', e.target.value)} />}
      {schedule?.precheck && <p className="px-1 text-caption text-subtle">{t('web.phone.schedule.precheckKept')}</p>}
    </SheetForm>
  );
}
