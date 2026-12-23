import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import type { Outgoing } from './outboxRules.ts';
import { canEdit, canEditHere, canWithdraw, deliveryOf, editState, hasEdit, waitsForFiles } from './waiting.ts';

const aside = (delivery: string, more: Partial<T.ChatItem> = {}) => ({ id: 'a1', turn: 'u1', kind: 'aside', text: 'one', delivery, ...more }) as T.ChatItem;
const msg = (more: Partial<Outgoing> = {}): Outgoing => ({ id: 'm', ref: 'web/a', text: 'one', at: 1, state: 'waiting', ...more });

test('a message can be changed until the AI tool has it, and a command only withdrawn', () => {
  for (const d of ['waiting', 'deferred', 'held', 'waking', 'starting']) assert.deepEqual([canEdit(aside(d)), canWithdraw(aside(d))], [true, true], d);
  assert.deepEqual([canEdit(aside('queued')), canWithdraw(aside('queued'))], [false, true]);
  for (const d of ['sent', 'lost', 'withdrawn', 'away', '']) assert.equal(canWithdraw(aside(d)), false, d);
  assert.equal(canWithdraw(aside('waiting', { kind: 'user' })), false);
  assert.equal(deliveryOf(aside('deferred'))?.label, 'chat.delivery.deferred');
  // Another AgentBox's word, and one every object has.
  assert.equal(deliveryOf(aside('constructor')), undefined);
});

test('a message still on the phone is edited there, not one that may have arrived', () => {
  assert.equal(canEditHere(msg()), true);
  assert.equal(canEditHere(msg({ state: 'failed', refused: true })), true);
  assert.equal(canEditHere(msg({ state: 'sending' })), false);
  assert.equal(canEditHere(msg({ tried: true })), false);
});

test('an edit is late once the tool has the message, and what was written is kept', () => {
  const e = { was: 'one', text: 'two', here: false };
  assert.deepEqual(editState({ ...e, item: aside('waiting') }), { state: 'open', kept: true });
  // Taken while it was being edited, refused by AgentBox, gone from the chat.
  assert.deepEqual(editState({ ...e, item: aside('sent') }), { state: 'late', kept: true });
  assert.deepEqual(editState({ ...e, item: aside('waiting'), failed: 409 }), { state: 'late', kept: true });
  assert.equal(editState(e).state, 'late');
  // Nothing written: nothing to keep.
  assert.deepEqual(editState({ ...e, text: ' one ', item: aside('sent') }), { state: 'late', kept: false });
  assert.deepEqual(editState({ ...e, text: ' ', item: aside('sent') }), { state: 'late', kept: false });
});

test('an edit under way or whose answer was lost is not called late', () => {
  const e = { was: 'one', text: 'two', here: false };
  assert.equal(editState({ ...e, item: aside('sent', { text: 'two' }), saving: true }).state, 'open');
  assert.equal(editState({ ...e, item: aside('sent', { text: 'two' }), failed: 0 }).state, 'done');
  assert.equal(editState({ ...e, item: aside('waiting'), failed: 0 }).state, 'open');
});

test('an edit on the phone is open while the message is there', () => {
  const e = { was: 'one', text: 'two', here: true };
  assert.equal(editState({ ...e, message: msg() }).state, 'open');
  assert.equal(editState({ ...e, message: msg({ state: 'sending' }) }).state, 'late');
  assert.equal(editState(e).state, 'late');
});

test('saving a failed message sends it again, changed or not', () => {
  assert.equal(hasEdit('one', ' one ', msg({ state: 'failed', refused: true })), true);
  assert.equal(hasEdit('one', ' one ', msg()), false);
  assert.equal(hasEdit('one', 'one'), false);
  assert.equal(hasEdit('one', 'two'), true);
});

test('a queued agent can be let past files only when it waits for them', () => {
  assert.equal(waitsForFiles({ state: 'queued', waiting: 'waits for agent-5, which is changing a.go' }), true);
  assert.equal(waitsForFiles({ state: 'queued', waiting: '2 of 2 agents running' }), false);
  assert.equal(waitsForFiles({ state: 'running', waiting: 'waits for agent-5' }), false);
  assert.equal(waitsForFiles({ state: 'queued' }), false);
});
