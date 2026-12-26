// What the schedule editors do with a schedule (components/ScheduleDialog.tsx,
// the paired phone's web/PhoneScheduleSheet.tsx, and the phone app's
// features/schedules/ScheduleForm.tsx): the form a schedule or a
// template starts it on, and the request its answers make. Pure, so it is
// tested without a page.
import type * as T from './api.ts';
import type { MessageKey } from './i18n/en-US.ts';
import { fromLocalInput, isScheduleEvent, localInput, parseWeekly, userTimezone, weeklyCron, type ScheduleEvent, type Template } from './schedules.ts';

type Translate = (key: MessageKey) => string;

export type Mode = 'once' | 'weekly' | 'every' | 'cron' | 'event';
export type Unit = 'm' | 'h' | 'd';

export const scheduleModes: Mode[] = ['once', 'weekly', 'every', 'cron', 'event'];

export type ScheduleForm = {
  title: string;
  task: string;
  mode: Mode;
  at: string;
  days: number[];
  time: string;
  everyN: string;
  everyUnit: Unit;
  cron: string;
  event: ScheduleEvent;
  label: string;
  timezone: string;
  target: 'lead' | 'agent';
  session: 'fresh' | 'reuse';
  model: string;
  effort: string;
  precheck: string;
  grace: string;
  // Only of a run that tells the chat (T.Schedule.quietIfNothing).
  quiet: boolean;
};

const pad = (n: number) => String(n).padStart(2, '0');

function inAnHour(): string {
  const d = new Date(Date.now() + 60 * 60 * 1000);
  d.setMinutes(0, 0, 0);
  return localInput(d);
}

function everyParts(minutes: number): { everyN: string; everyUnit: Unit } {
  if (minutes > 0 && minutes % 1440 === 0) return { everyN: String(minutes / 1440), everyUnit: 'd' };
  if (minutes > 0 && minutes % 60 === 0) return { everyN: String(minutes / 60), everyUnit: 'h' };
  return { everyN: String(minutes || 30), everyUnit: 'm' };
}

function cronTiming(cron: string): Pick<ScheduleForm, 'mode' | 'days' | 'time' | 'cron'> {
  const w = parseWeekly(cron);
  if (w) return { mode: 'weekly', days: w.days, time: `${pad(w.hour)}:${pad(w.minute)}`, cron };
  return { mode: 'cron', days: [1, 2, 3, 4, 5], time: '09:00', cron };
}

// initialForm is what the form starts on: a schedule to edit, a template, or
// neither.
export function initialForm(schedule: T.Schedule | undefined, template: Template | undefined, t: Translate): ScheduleForm {
  const base: ScheduleForm = {
    title: '', task: '', mode: 'once', at: inAnHour(), days: [1, 2, 3, 4, 5], time: '09:00', everyN: '1', everyUnit: 'h', cron: '0 9 * * 1-5',
    event: 'ci_failed', label: '', timezone: userTimezone(), target: 'lead', session: 'fresh', model: '', effort: '', precheck: '', grace: '', quiet: false,
  };
  if (template) {
    const timing = template.event
      ? { mode: 'event' as const, event: template.event, label: template.label ?? '' }
      : template.cron
        ? cronTiming(template.cron)
        : { mode: 'every' as const, ...everyParts(template.every ?? 60) };
    return { ...base, ...timing, title: t(template.title), task: t(template.task), target: template.target, precheck: template.precheck ?? '' };
  }
  if (!schedule) return base;
  const form: ScheduleForm = {
    ...base,
    title: schedule.title,
    task: schedule.task,
    timezone: schedule.timezone || base.timezone,
    target: schedule.target === 'agent' ? 'agent' : 'lead',
    session: schedule.session === 'reuse' ? 'reuse' : 'fresh',
    model: schedule.model ?? '',
    effort: schedule.effort ?? '',
    precheck: schedule.precheck ?? '',
    grace: schedule.graceMinutes ? String(schedule.graceMinutes) : '',
    quiet: !!schedule.quietIfNothing,
  };
  if (schedule.kind === 'once') return { ...form, mode: 'once', at: schedule.at ? localInput(new Date(schedule.at)) : base.at };
  if (schedule.kind === 'every') return { ...form, mode: 'every', ...everyParts(schedule.everyMinutes ?? 0) };
  if (schedule.kind === 'event')
    return { ...form, mode: 'event', event: isScheduleEvent(schedule.event) ? schedule.event : base.event, label: schedule.eventLabel ?? '' };
  return { ...form, ...cronTiming(schedule.cron ?? '') };
}

function timingOf(f: ScheduleForm): Pick<T.ScheduleRequest, 'at' | 'every' | 'cron' | 'on' | 'label'> {
  switch (f.mode) {
    case 'once':
      return { at: f.at ? fromLocalInput(f.at) : '' };
    case 'every':
      return { every: `${f.everyN}${f.everyUnit}` };
    case 'weekly': {
      const [hour, minute] = f.time.split(':').map(Number);
      return { cron: weeklyCron({ days: f.days, hour: hour || 0, minute: minute || 0 }) };
    }
    case 'cron':
      return { cron: f.cron.trim() };
    case 'event':
      return { on: f.event, ...(f.event === 'issue_labeled' ? { label: f.label.trim() } : {}) };
  }
}

// scheduleRequest is what form, which started as start, asks for: a new
// schedule, or changes to schedule. When it runs is sent only when it changed:
// sending an interval again restarts its count from now.
export function scheduleRequest(form: ScheduleForm, start: ScheduleForm, schedule?: T.Schedule): T.ScheduleRequest {
  const timing = timingOf(form);
  const changed = !schedule || JSON.stringify(timing) !== JSON.stringify(timingOf(start)) || form.timezone !== start.timezone;
  const quiet = form.target === 'lead' && form.quiet;
  return {
    title: form.title.trim(),
    task: form.task,
    target: form.target,
    session: form.session,
    model: form.target === 'agent' ? form.model.trim() : '',
    effort: form.target === 'agent' ? form.effort.trim() : '',
    precheck: form.precheck.trim(),
    graceMinutes: form.grace.trim() === '' ? 0 : Math.max(0, Math.round(Number(form.grace))),
    // Named only when it changes: an older daemon refuses a phone a field it
    // doesn't know.
    ...(quiet !== !!schedule?.quietIfNothing ? { quietIfNothing: quiet } : {}),
    ...(changed ? { ...timing, timezone: form.timezone.trim() } : {}),
  };
}

// phoneScheduleRequest is the same from a paired phone, which may not set a
// precheck: it is a shell command (lanBodies in internal/daemon/lan.go), and
// an edit that doesn't name it keeps the one the schedule has.
export function phoneScheduleRequest(form: ScheduleForm, start: ScheduleForm, schedule?: T.Schedule): T.ScheduleRequest {
  const { precheck: _, ...req } = scheduleRequest(form, start, schedule);
  return req;
}
