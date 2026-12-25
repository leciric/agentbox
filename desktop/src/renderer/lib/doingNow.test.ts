// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { doingNow } from './doingNow.ts';

const agent = (over: Partial<T.Agent> = {}) => ({ ref: 'p/a', state: 'running', chat: 'running', ...over }) as T.Agent;
const tool = { kind: 'tool', tool: { command: 'npm test', title: 'npm test' } } as T.ChatItem;

test('a row says what its agent is doing, else what it last reported', () => {
  assert.deepEqual(doingNow(agent(), 'working', tool, undefined, 'Done'), { text: 'running npm test' });
  assert.deepEqual(doingNow(agent({ chat: 'ready' }), 'done', tool, undefined, 'Done'), { text: 'Done' });
});

test('a row whose pool can’t be reached says so, not what it was doing or last reported', () => {
  const away = { text: 'No connection to its pool', tone: 'away' };
  assert.deepEqual(doingNow(agent({ unreachable: true }), 'working', tool, undefined, 'Done'), away);
  assert.deepEqual(doingNow(agent({ unreachable: true, chat: 'ready' }), 'done', tool, undefined, 'Done'), away);
  assert.deepEqual(doingNow(agent({ unreachable: true, chat: 'waiting' }), 'needs', tool, undefined, undefined), away);
  // A question still waits for you: both are said.
  assert.deepEqual(doingNow(agent({ unreachable: true }), 'needs', tool, 'Which one?', undefined), { text: 'No connection to its pool · Which one?', tone: 'needs' });
});
