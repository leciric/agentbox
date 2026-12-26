import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { stableRows, timelineRows, leadingOwn } from './timeline.ts';

const item = (id: string, kind: string, more: Partial<T.ChatItem> = {}): T.ChatItem => ({ id, turn: 'u1', kind, createdAt: '', updatedAt: '', ...more });
const tool = (id: string, status: string): T.ChatItem => item(id, 'tool', { tool: { callId: id, title: 'x', kind: 'read', status } });

test('work between messages folds into one row, live while any of it runs', () => {
  const rows = timelineRows({
    agent: 'web/a',
    seq: 1,
    session: { state: 'running', tool: 'claude', options: [], commands: [] },
    items: [
      item('u1', 'user', { text: 'fix it' }),
      tool('t1', 'completed'),
      item('th', 'thought', { text: '…' }),
      item('a1', 'assistant', { text: 'Looking.' }),
      tool('t2', 'in_progress'),
      item('p1', 'permission', { permission: { callId: 'c', title: 'Edit', options: [] } }),
      item('n1', 'note', { agentPermission: { agent: 'b', ref: 'web/b', ai: 'claude', item: 'x', permission: { callId: 'c', title: 'Run', options: [] } } }),
      item('sub', 'tool', { parent: 't2', tool: { callId: 's', title: 'y', kind: 'read', status: 'completed' } }),
      item('h', 'assistant', { text: 'hidden', hidden: true }),
      item('e1', 'error', { text: 'boom' }),
    ],
  });
  assert.deepEqual(
    rows.map((r) => r.kind),
    ['user', 'work', 'assistant', 'work', 'permission', 'agentPermission', 'error'],
  );
  const [, settled, , running] = rows;
  assert.ok(settled.kind === 'work' && settled.items.length === 2 && !settled.live);
  assert.ok(running.kind === 'work' && running.live);
});

test('a status question is a row of its own; a steered one is hidden', () => {
  const rows = timelineRows({
    agent: 'web/a',
    seq: 1,
    session: { state: 'running', tool: 'claude', options: [], commands: [] },
    items: [
      item('u1', 'user', { text: 'fix it' }),
      item('s1', 'status', { text: 'status?', status: { state: 'answered', answer: 'Running tests.' } }),
      item('s2', 'status', { text: 'why?', hidden: true, status: { state: 'steered' } }),
      item('a1', 'aside', { text: 'why?' }),
    ],
  });
  assert.deepEqual(
    rows.map((r) => r.kind),
    ['user', 'status', 'user'],
  );
});
test('a message written from the project’s chat to an agent is your bubble, tagged', () => {
  const rows = timelineRows({
    agent: 'web/lead',
    seq: 1,
    session: { state: 'ready', tool: 'claude', options: [], commands: [] },
    items: [item('n1', 'notice', { text: 'use the new table', to: 'agent-31' }), item('n2', 'notice', { text: 'Model set to haiku.' })],
  } as T.ChatThread);
  assert.deepEqual(
    rows.map((r) => [r.kind, 'item' in r ? r.item.to : undefined]),
    [
      ['user', 'agent-31'],
      ['note', undefined],
    ],
  );
});

test('an agent finishing leaves no card on the phone, merged or not: its notice is hidden', () => {
  const rows = timelineRows({
    agent: 'web/lead',
    seq: 1,
    session: { state: 'running', tool: 'claude', options: [], commands: [] },
    items: [item('n1', 'notice', { hidden: true, finished: ['web/a'], text: 'a finished.' }), item('a1', 'assistant', { text: 'a is done.' })],
  } as T.ChatThread);
  assert.deepEqual(rows.map((r) => r.id), ['a1']);
});

test('rows that did not change stay the same objects, so only changed rows draw again', () => {
  const u = item('u1', 'user', { text: 'hi' });
  const t2 = item('t2', 'tool', { tool: { callId: 'c', title: 'ls', kind: 'execute', status: 'completed' } });
  const a3 = item('a3', 'assistant', { text: 'Hel' });
  const before = timelineRows({ agent: 'web/lead', seq: 1, session: { state: 'running', tool: 'claude', options: [], commands: [] }, items: [u, t2, a3] });
  const a3more = { ...a3, text: 'Hello' };
  const after = stableRows(before, timelineRows({ agent: 'web/lead', seq: 2, session: { state: 'running', tool: 'claude', options: [], commands: [] }, items: [u, t2, a3more] }));
  assert.equal(after[0], before[0]);
  assert.equal(after[1], before[1]);
  assert.notEqual(after[2], before[2]);
});

test('the messages on their way and just answered lead the rows, until the chat has them', () => {
  const rows = [{ kind: 'sending', id: 's2' }, { kind: 'user', id: 's1' }, { kind: 'assistant', id: 'a1' }, { kind: 'user', id: 'u1' }];
  const held = (sent?: string[]) => ({ agent: 'web/lead', seq: 1, session: {}, items: [], sent }) as never;
  assert.equal(leadingOwn(rows, held(['s1'])), 2);
  assert.equal(leadingOwn(rows, held()), 1);
  assert.equal(leadingOwn(rows.slice(2), held(['s1'])), 0);
  assert.equal(leadingOwn([], undefined), 0);
});

test('a message taken back leaves a row that says so', () => {
  const rows = (delivery: string) => timelineRows({ agent: 'web/a', seq: 1, session: { state: 'running', tool: 'claude', options: [], commands: [] }, items: [item('m1', 'aside', { delivery })] });
  assert.deepEqual(rows('withdrawn').map((r) => r.id), ['m1']);
  assert.deepEqual(rows('sent'), []);
});

const quietTurn = (more: T.ChatItem[] = []): T.ChatThread => ({
  agent: 'web/lead',
  seq: 1,
  session: { state: 'running', tool: 'claude', options: [], commands: [] },
  items: [
    item('u0', 'user', { turn: 'u0', text: 'before' }),
    item('a0', 'assistant', { turn: 'u0', text: 'as it was' }),
    item('u1', 'user', { quiet: true, text: 'how is it going?' }),
    item('a1', 'assistant', { work: true, text: 'Let me look.' }),
    { ...tool('t1', 'completed'), work: true },
    item('p1', 'permission', { permission: { callId: 't1', title: 'Run', outcome: 'ok', options: [] } }),
    item('p2', 'permission', { permission: { callId: 't2', title: 'Push', options: [] } }),
    item('n1', 'note', { agentPermission: { agent: 'b', ref: 'web/b', ai: 'claude', item: 'x', permission: { callId: 'c', title: 'Run', options: [] } } }),
    item('m1', 'assistant', { toUser: true, text: 'All merged.' }),
    item('a2', 'assistant', { work: true, text: 'Told them.' }),
    item('s1', 'status', { text: 'done?', status: { state: 'answered', answer: 'nearly' } }),
    item('e1', 'error', { text: 'boom' }),
    ...more,
  ],
});

test('a quiet lead’s work is behind one row, and what waits on you never is', () => {
  const ids = (open?: ReadonlySet<string>) => timelineRows(quietTurn(), open).map((r) => r.id);
  assert.deepEqual(ids(), ['u0', 'a0', 'u1', 'fold:u1', 'p2', 'n1', 'm1', 's1', 'e1']);
  assert.deepEqual(ids(new Set(['u1'])), ['u0', 'a0', 'u1', 'fold:u1', 'a1', 't1', 'p2', 'n1', 'm1', 'a2', 's1', 'e1']);
});

test('a page you published in a quiet turn stays in view', () => {
  assert.deepEqual(timelineRows(quietTurn([tool('pg', 'completed')])).at(-1)?.id, 'pg');
});

test('opening the work draws its row again', () => {
  const closed = timelineRows(quietTurn());
  assert.equal(stableRows(closed, timelineRows(quietTurn()))[3], closed[3]);
  assert.notEqual(stableRows(closed, timelineRows(quietTurn(), new Set(['u1'])))[3], closed[3]);
});
