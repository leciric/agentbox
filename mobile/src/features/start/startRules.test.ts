import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { failureOf, starts, wayOf, type Heard } from './startRules.ts';

test('a second tap on the same sheet sends nothing, even once the first was answered', () => {
  const s = starts();
  assert.equal(s.take('sheet1', 'web: fix it'), 'go');
  assert.equal(s.take('sheet1', 'web: fix it'), 'spent');
  s.ended('sheet1', true);
  assert.equal(s.take('sheet1', 'web: fix it'), 'spent');
  // Editing its text in between doesn't make it another one.
  assert.equal(s.take('sheet1', 'web: fix it now'), 'spent');
});

test('the same thing from another sheet waits for the first to be answered', () => {
  const s = starts();
  assert.equal(s.take('sheet1', 'web: fix it'), 'go');
  assert.equal(s.take('sheet2', 'web: fix it'), 'going');
  assert.equal(s.take('sheet3', 'api: fix it'), 'go');
  s.ended('sheet1', true);
  // Asked for again on purpose, from a sheet of its own.
  assert.equal(s.take('sheet2', 'web: fix it'), 'go');
});

test('only a start that certainly made nothing can be tried again', () => {
  const s = starts();
  s.take('refused', 'a');
  s.ended('refused', false);
  assert.equal(s.take('refused', 'a'), 'go');
  s.take('dropped', 'b');
  s.ended('dropped', true);
  assert.equal(s.take('dropped', 'b'), 'spent');
});

test('a request that never left is offline; one without an answer may have arrived', () => {
  assert.equal(failureOf({ status: 0, left: false, error: 'not connected' }), 'offline');
  assert.equal(failureOf({ status: 0, left: true, error: 'nothing there' }), 'unsure');
  // A tunnel's answers, not AgentBox's.
  for (const status of [502, 503, 504, 524]) assert.equal(failureOf({ status, left: true, error: '' }), 'unsure');
});

test('what the computer refuses says whether it is old, or doesn’t let this phone', () => {
  const said = (error: string, status = 403) => failureOf({ status, left: true, error });
  // Before #1153.
  assert.equal(said("a phone can't reach creating or removing projects and agents, whatever it may do: POST /v1/agents works in the app on your computer"), 'old');
  assert.equal(said('POST /v1/projects/web/todos/t1/start works in the app on your computer, not from a phone'), 'old');
  assert.equal(said('PATCH /v1/projects/web/schedules/s1 works in the app on your computer, not from a phone'), 'old');
  // Since.
  assert.equal(said("this phone may not create agents or change schedules: allow it under Phone in AgentBox's settings on your computer"), 'scope');
  assert.equal(said('a phone can\'t set "ai" on a new agent: that works in the app on your computer'), 'refused');
  assert.equal(said("todo t1 is agent-3's already: already exists", 409), 'refused');
});

test('an agent whose end was missed while the stream was down is not made for ever', () => {
  const job: T.Job = { id: 'j1', kind: 'create', target: 'web', status: 'running', createdAt: '' };
  const agent = (createJob?: string) => ({ ref: 'web/agent-7', name: 'agent-7', createJob }) as T.Agent;
  const heard: Heard = { job, at: 100, opened: 50, agents: [], read: 60, reading: false };
  // The stream told of it since it opened: it will tell of its end.
  assert.equal(wayOf(heard), 'making');
  // It came back since. Until the agents are read again nothing is known.
  const back = { ...heard, opened: 200 };
  assert.equal(wayOf(back), 'making');
  assert.equal(wayOf({ ...back, read: 210, reading: true }), 'making');
  assert.equal(wayOf({ ...back, read: 210, agents: [agent('j1')] }), 'making');
  assert.equal(wayOf({ ...back, read: 210, agents: [agent()] }), 'lost');
  assert.equal(wayOf({ ...back, job: { ...job, status: 'failed' } }), 'ended');
});
