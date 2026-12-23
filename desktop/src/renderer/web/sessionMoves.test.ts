import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { moveBefore, rowSessions, tabRow } from '../lib/tabGroups.ts';
import { sessionMoves } from './sessionMoves.ts';

const s = (id: string, over: Partial<T.LeadSession> = {}) => ({ id, topic: id, ...over }) as T.LeadSession;
const groups = [{ id: 'g', name: 'G', color: 'sky', collapsed: true, position: 1, project: 'p' }] as T.LeadSessionGroup[];
const all = rowSessions(tabRow([s('p1', { pinned: true }), s('p2', { pinned: true }), s('g1', { group: 'g' }), s('g2', { group: 'g' }), s('a'), s('b'), s('c')], groups));

// go moves id the way asked, as the row does, and says the order after.
const go = (id: string, way: 'before' | 'after') => {
  const m = sessionMoves(all, id)[way];
  assert.ok(m, `${id} can't go ${way}`);
  return moveBefore(all, id, m.before, groups).map((x) => x.id).join(' ');
};

test('a session moves one place, inside its own lot', () => {
  assert.equal(go('b', 'before'), 'p1 p2 g1 g2 b a c');
  assert.equal(go('a', 'after'), 'p1 p2 g1 g2 b a c');
  assert.equal(go('b', 'after'), 'p1 p2 g1 g2 a c b');
  assert.equal(go('p1', 'after'), 'p2 p1 g1 g2 a b c');
  assert.equal(go('g2', 'before'), 'p1 p2 g2 g1 a b c');
});

test('nothing to go past at the ends of a lot, or for another computer’s session', () => {
  assert.equal(sessionMoves(all, 'a').before, undefined);
  assert.equal(sessionMoves(all, 'c').after, undefined);
  assert.equal(sessionMoves(all, 'p2').after, undefined);
  assert.equal(sessionMoves(all, 'g1').before, undefined);
  assert.deepEqual(sessionMoves([s('a'), s('x@mac', { computer: { id: 'mac', name: 'Mac', online: true } })], 'x@mac'), {});
  assert.deepEqual(sessionMoves(all, 'gone'), {});
});
