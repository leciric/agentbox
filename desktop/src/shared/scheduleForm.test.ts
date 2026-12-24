import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from './api.ts';
import { t } from './i18n/index.ts';
import { initialForm, phoneScheduleRequest, scheduleRequest } from './scheduleForm.ts';
import { templates } from './schedules.ts';

const schedule = (over: Partial<T.Schedule>): T.Schedule => ({
  id: 's1', project: 'p', title: 'Nightly', task: 'Run the checks', kind: 'every', everyMinutes: 120, timezone: 'UTC', describe: '', target: 'agent',
  model: 'opus', precheck: 'test -f go.mod', paused: false, runs: 0, createdBy: 'user', createdAt: '', updatedAt: '', ...over,
});

test('a new schedule says when it runs, from the days and time picked', () => {
  const start = initialForm(undefined, templates.find((x) => x.id === 'audit'), t);
  const req = scheduleRequest({ ...start, days: [1, 3], time: '08:30', timezone: 'UTC' }, start);
  assert.equal(req.cron, '30 8 * * 1,3');
  assert.equal(req.timezone, 'UTC');
  assert.equal(req.target, 'agent');
});

test('an edit sends when it runs only when that changed', () => {
  const s = schedule({});
  const start = initialForm(s, undefined, t);
  assert.deepEqual([start.mode, start.everyN, start.everyUnit], ['every', '2', 'h']);
  const same = scheduleRequest({ ...start, title: 'Every other hour' }, start, s);
  assert.equal(same.title, 'Every other hour');
  assert.ok(!('every' in same) && !('timezone' in same));
  assert.equal(scheduleRequest({ ...start, everyN: '3' }, start, s).every, '3h');
});

test('a model is only for a run that creates an agent', () => {
  const s = schedule({});
  const start = initialForm(s, undefined, t);
  assert.equal(scheduleRequest(start, start, s).model, 'opus');
  assert.equal(scheduleRequest({ ...start, target: 'lead' }, start, s).model, '');
});

test('a phone never names a precheck, and says the rest as the computer does', () => {
  const s = schedule({});
  const start = initialForm(s, undefined, t);
  const { precheck, ...rest } = scheduleRequest(start, start, s);
  assert.equal(precheck, 'test -f go.mod');
  const req = phoneScheduleRequest(start, start, s);
  assert.ok(!('precheck' in req));
  assert.deepEqual(req, rest);
});

test('staying quiet is only for a run that tells the chat, and named only when it changes', () => {
  const start = initialForm(undefined, undefined, t);
  assert.equal(start.quiet, false);
  // A daemon from before the option refuses a phone a field it doesn't know.
  assert.ok(!('quietIfNothing' in scheduleRequest(start, start)));
  assert.equal(scheduleRequest({ ...start, quiet: true }, start).quietIfNothing, true);
  const s = schedule({ target: 'lead', quietIfNothing: true });
  const form = initialForm(s, undefined, t);
  assert.equal(form.quiet, true);
  assert.ok(!('quietIfNothing' in scheduleRequest(form, form, s)));
  assert.equal(phoneScheduleRequest({ ...form, quiet: false }, form, s).quietIfNothing, false);
  assert.equal(scheduleRequest({ ...form, target: 'agent' }, form, s).quietIfNothing, false);
});
