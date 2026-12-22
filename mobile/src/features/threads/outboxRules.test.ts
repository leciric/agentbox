import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { afterFailure, arrived, decodeOutbox, encodeOutbox, mayGo, nextToSend, savedLimit, sendingNow, unsaved, type Outgoing } from './outboxRules.ts';

const msg = (id: string, more: Partial<Outgoing> = {}): Outgoing => ({ id, ref: 'web/lead', text: id, at: 1, state: 'waiting', ...more });
const ids = (all: Outgoing[]) => all.map((m) => m.id);

test('each chat sends one message at a time, in the order written', () => {
  assert.deepEqual(ids(nextToSend([msg('a'), msg('b'), msg('c', { ref: 'web/x' })])), ['a', 'c']);
  assert.deepEqual(ids(nextToSend([msg('a', { state: 'sending' }), msg('b')])), []);
  assert.deepEqual(ids(nextToSend([msg('a', { state: 'failed' }), msg('b')])), ['b']);
});

test('a message nothing answered is sent again only when that cannot send it twice', () => {
  const lost = { status: 0, left: true, error: 'unreachable' };
  assert.equal(afterFailure(msg('a'), lost, true, 'unsure').state, 'waiting');
  const old = afterFailure(msg('a'), lost, false, 'unsure');
  assert.equal(old.state, 'failed');
  assert.equal(old.error, 'unsure');
  // It never left the phone: any AgentBox can be sent it again.
  assert.equal(afterFailure(msg('a'), { ...lost, left: false }, false, 'unsure').state, 'waiting');
  // A tunnel with nobody behind it is no answer.
  for (const status of [502, 503, 504, 530]) assert.equal(afterFailure(msg('a'), { ...lost, status }, true, 'unsure').state, 'waiting');
});

test('one AgentBox refused says why, and waits for the user', () => {
  const m = afterFailure(msg('a'), { status: 400, left: true, error: 'the message is empty' }, true, 'unsure');
  assert.deepEqual([m.state, m.error], ['failed', 'the message is empty']);
});

test('a message is on its way until its chat has it', () => {
  const thread = { agent: 'web/lead', seq: 1, session: {}, items: [{ id: 'a' }] } as unknown as T.ChatThread;
  assert.deepEqual(arrived([msg('a'), msg('b'), msg('a', { ref: 'web/x' })], 'web/lead', thread), ['a']);
  assert.deepEqual(arrived([msg('a')], 'web/lead', undefined), []);
  // An older AgentBox gave it an ID of its own.
  assert.deepEqual(arrived([msg('x', { state: 'sent', as: 'a' })], 'web/lead', thread), ['x']);
});

test('messages and drafts come back after the app is ended', () => {
  const saved = JSON.parse(JSON.stringify(encodeOutbox([msg('a', { state: 'sending' }), msg('b', { state: 'failed', error: 'no' })], { 'web/x': 'half a thought', 'web/y': '' })));
  const back = decodeOutbox(saved);
  assert.deepEqual(back.all.map((m) => [m.id, m.state, !!m.tried]), [['a', 'waiting', true], ['b', 'failed', false]]);
  assert.deepEqual(back.drafts, { 'web/x': 'half a thought' });
  for (const bad of [undefined, null, 3, { all: 'x', drafts: 4 }, { all: [null, { id: 1 }], drafts: { a: 1 } }]) assert.deepEqual(decodeOutbox(bad), { all: [], drafts: {} });
});

test('pictures too big to keep leave the other messages kept', () => {
  const big = msg('big', { images: [{ mimeType: 'image/png', data: 'x'.repeat(savedLimit + 1) }] });
  assert.deepEqual(ids(encodeOutbox([big, msg('b')], {}).all), ['b']);
  assert.deepEqual([...unsaved([big, msg('b')])], ['big'], 'and its row can say so');
});

test('one that was going when the app ended goes again only to an AgentBox that takes it once', () => {
  const [m] = decodeOutbox(encodeOutbox([msg('a', { state: 'sending' })], {})).all;
  assert.equal(mayGo(m, true), true);
  assert.equal(mayGo(m, false), false);
  assert.equal(mayGo(msg('b'), false), true, 'never sent: any AgentBox');
});

test('one sent and not seen in its chat yet is not sent again, nor kept', () => {
  assert.deepEqual(nextToSend([msg('a', { state: 'sent' }), msg('b')]).map((m) => m.id), ['b']);
  assert.deepEqual(encodeOutbox([msg('a', { state: 'sent' })], {}).all, []);
});

test('attachments kept with nonsense in them neither come back nor stop the chat', () => {
  const [m] = decodeOutbox({ all: [{ ...msg('a'), files: [{}, null, { data: 'x', name: 'f' }], images: 3 }] }).all;
  assert.deepEqual([m.files, m.images], [[{ data: 'x', name: 'f' }], undefined]);
  assert.equal(unsaved([m]).size, 0);
});

test('only a message going out this moment holds a restart back', () => {
  assert.equal(sendingNow([msg('a', { state: 'failed' }), msg('b', { state: 'sending' })]), true);
  // Kept on the phone, or already with AgentBox.
  assert.equal(sendingNow([msg('a'), msg('b', { state: 'failed', tried: true }), msg('c', { state: 'sent' })]), false);
  assert.equal(sendingNow([]), false);
});
