import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from './api.ts';
import { quotaWhen, quotaWhy } from './quotaPlan.ts';

const now = Date.parse('2026-06-04T12:00:00Z');
const todo = (over: Partial<T.QuotaTodo> = {}): T.QuotaTodo => ({ id: 'a', text: 'x', position: 1, ...over });
const plan = (over: Partial<T.QuotaPlan> = {}): T.QuotaPlan => ({
  project: 'web', settings: { on: true, beforeHours: 24, stopPercent: 90 }, why: 'ready', running: 1, maxRunning: 2, todos: [], ...over,
});

test('when a marked todo would start', () => {
  assert.equal(quotaWhen(todo({ at: '2026-06-04T11:59:00Z' }), now), 'now');
  assert.match(quotaWhen(todo({ at: '2026-06-05T18:30:00Z' }), now), /30/);
  assert.equal(quotaWhen(todo(), now), 'not known yet');
  assert.match(quotaWhen(todo({ at: '2026-06-04T11:59:00Z', waitsForAgent: true }), now), /agent finishes/);
  assert.match(quotaWhen(todo({ at: '2026-06-04T11:59:00Z', behind: 'agent-04' }), now), /agent-04/);
});

test('what the planner waits for', () => {
  assert.match(quotaWhy(plan({ why: 'fiveHour', until: '2026-06-04T15:00:00Z' })), /90%/);
  assert.match(quotaWhy(plan({ why: 'agents', running: 2 })), /2 of 2/);
  assert.match(quotaWhy(plan({ why: 'failed', detail: 'the disk is full' })), /the disk is full/);
  // One a newer daemon added still says something.
  assert.equal(quotaWhy(plan({ why: 'moon' })), 'moon');
});
