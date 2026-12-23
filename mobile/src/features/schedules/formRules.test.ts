import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { t } from '../../shared/i18n.ts';
import { initialForm, phoneScheduleRequest } from '../../shared/scheduleForm.ts';
import { dateOf, isTime, monthDays, ready, timeOf, typedTime } from './formRules.ts';

test('a time is typed on a number pad, and taken back a digit at a time', () => {
  assert.deepEqual(['0', '09', '093', '0930', '09305', '09:3', '09:'].map(typedTime), ['0', '09', '09:3', '09:30', '09:30', '09:3', '09']);
  assert.deepEqual(['09:30', '23:59', '24:00', '9:30', '12:60', ''].map(isTime), [true, true, false, false, false, false]);
});

test('a month starts under its weekday, Monday first', () => {
  const december = monthDays(2026, 11);
  // 1 December 2026 is a Tuesday.
  assert.deepEqual(december.slice(0, 2), ['', '2026-12-01']);
  assert.equal(december.at(-1), '2026-12-31');
  assert.equal(monthDays(2028, 1).at(-1), '2028-02-29');
  assert.deepEqual([dateOf('2026-12-24T09:00'), timeOf('2026-12-24T09:00')], ['2026-12-24', '09:00']);
});

test('a form is sent once what its kind of schedule needs is there', () => {
  const form = { ...initialForm(undefined, undefined, t), task: 'Run the checks' };
  assert.equal(ready(form), true);
  assert.equal(ready({ ...form, task: '  ' }), false);
  assert.equal(ready({ ...form, at: '2026-12-24T9' }), false);
  assert.equal(ready({ ...form, mode: 'weekly', days: [] }), false);
  assert.equal(ready({ ...form, mode: 'every', everyN: '0' }), false);
  assert.equal(ready({ ...form, mode: 'every', everyN: '1.5' }), false);
  assert.equal(ready({ ...form, mode: 'event', event: 'issue_labeled', label: '' }), false);
  assert.equal(ready({ ...form, mode: 'event', event: 'ci_failed' }), true);
  assert.equal(ready({ ...form, grace: '-5' }), false);
});

// lanBodies in internal/daemon/lan.go: anything else in the body is refused.
const accepted = ['title', 'task', 'at', 'every', 'cron', 'on', 'label', 'timezone', 'target', 'session', 'model', 'effort', 'graceMinutes', 'paused'];

test('a schedule is saved with only what a phone may send, its precheck never', () => {
  const kept: T.Schedule = { id: 's1', project: 'web', title: 'Audit', task: 'Audit it', kind: 'cron', cron: '0 3 * * *', timezone: 'UTC', describe: '', target: 'agent', precheck: 'test -f go.mod', paused: false, runs: 0, createdBy: 'user', createdAt: '', updatedAt: '' };
  const start = initialForm(kept, undefined, t);
  const edited = phoneScheduleRequest({ ...start, task: 'Audit it well' }, start, kept);
  assert.equal(edited.task, 'Audit it well');
  // When it runs didn't change, so it isn't sent: that would start it over.
  assert.equal('cron' in edited, false);
  for (const mode of ['once', 'weekly', 'every', 'cron', 'event'] as const)
    for (const name of Object.keys(phoneScheduleRequest({ ...start, mode, event: 'issue_labeled', label: 'bug' }, start))) assert.ok(accepted.includes(name), name);
  assert.equal('precheck' in edited, false);
});
