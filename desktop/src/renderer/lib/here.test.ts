import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { inSession, onAgent, others } from './here.ts';

const p = (id: string, extra: Partial<T.PersonHere> = {}): T.PersonHere => ({ id, name: id, project: 'proj', since: '2026-01-01T00:00:00Z', ...extra });

test('others leaves out this app\'s own user (id "")', () => {
  assert.deepEqual(others([p(''), p('a'), p('b')]).map((x) => x.id), ['a', 'b']);
  assert.deepEqual(others(undefined), []);
  assert.deepEqual(others([]), []);
});

test('onAgent picks the people on one agent', () => {
  const people = [p('a', { agent: 'x' }), p('b', { agent: 'y' }), p('c')];
  assert.deepEqual(onAgent(people, 'x').map((x) => x.id), ['a']);
  assert.deepEqual(onAgent(people, 'none'), []);
});

test('inSession picks people in a session with no agent open', () => {
  const people = [p('a', { session: 's1' }), p('b', { session: 's2' }), p('c'), p('d', { session: 's1', agent: 'x' })];
  assert.deepEqual(inSession(people, 's1').map((x) => x.id), ['a']);
  assert.deepEqual(inSession(people, undefined).map((x) => x.id), ['c']);
  assert.deepEqual(inSession(people, '').map((x) => x.id), ['c']);
});
