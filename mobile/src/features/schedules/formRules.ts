// What the phone's schedule form checks and works out beside the form both
// apps share (desktop/src/shared/scheduleForm.ts): the times and the calendar
// a browser's own date fields do on the web, and what must be filled in.
import type { ScheduleForm } from '../../shared/scheduleForm.ts';

// typedTime is a time of day as it is typed on a number pad, which has no
// colon: "0930" reads 09:30.
export function typedTime(text: string): string {
  const digits = text.replace(/\D/g, '').slice(0, 4);
  return digits.length > 2 ? `${digits.slice(0, 2)}:${digits.slice(2)}` : digits;
}

export const isTime = (text: string): boolean => /^([01]\d|2[0-3]):[0-5]\d$/.test(text);

// The two halves of ScheduleForm.at, "2026-12-24T09:00".
export const dateOf = (at: string): string => at.split('T')[0] ?? '';
export const timeOf = (at: string): string => at.split('T')[1] ?? '';

const pad = (n: number) => String(n).padStart(2, '0');
export const dayText = (d: Date): string => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

// monthDays is a month's days as a calendar has them, Monday first, with ""
// for the places before its first day.
export function monthDays(year: number, month: number): string[] {
  const first = new Date(year, month, 1, 12);
  const days = new Date(year, month + 1, 0, 12).getDate();
  return [...Array.from({ length: (first.getDay() + 6) % 7 }, () => ''), ...Array.from({ length: days }, (_, i) => dayText(new Date(year, month, i + 1, 12)))];
}

const count = (text: string, least: number) => /^\d+$/.test(text.trim()) && Number(text) >= least;

// ready says the form can be sent. No day of the week chosen isn't "never":
// as cron it would be every day (weeklyCron).
export function ready(f: ScheduleForm): boolean {
  if (!f.task.trim()) return false;
  if (f.mode !== 'event' && f.grace.trim() && !count(f.grace, 0)) return false;
  switch (f.mode) {
    case 'once':
      return !!dateOf(f.at) && isTime(timeOf(f.at));
    case 'weekly':
      return f.days.length > 0 && isTime(f.time);
    case 'every':
      return count(f.everyN, 1);
    case 'cron':
      return !!f.cron.trim();
    case 'event':
      return f.event !== 'issue_labeled' || !!f.label.trim();
  }
}
