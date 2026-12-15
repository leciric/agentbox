import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { clamp, firstToMark, proofOf, standingOf, withMark } from './claims.ts';

const shot = (id: string, meta: T.MediaMeta = {}, more: Partial<T.MediaItem> = {}) => ({ id, kind: 'screenshot', name: id, meta, createdAt: '', ...more }) as T.MediaItem;

test('a claim stands by its mark, else by how we know it', () => {
  assert.equal(standingOf({ status: 'shown', mark: 'y' }), 'yes');
  assert.equal(standingOf({ status: 'checked', mark: 'n' }), 'no');
  assert.equal(standingOf({ status: 'failed' }), 'failed');
  assert.equal(standingOf({ status: 'whatever' }), 'said');
});

test('its proof is its evidence, the after first, without what the phone cannot show', () => {
  const media = [shot('b', { side: 'before', pair: 'p' }), shot('a', { side: 'after', pair: 'p' }), shot('x'), shot('gone', {}, { removed: true }), { ...shot('j'), kind: 'file' } as T.MediaItem];
  assert.deepEqual(
    proofOf({ evidence: [{ media: 'b' }, { media: 'a' }, { media: 'gone' }, { media: 'j' }, { media: 'x' }, { media: 'missing' }] }, media).map((m) => m.id),
    ['a', 'x', 'b'],
  );
  assert.deepEqual(proofOf({}, media), []);
});

test('the cards open on the first claim to mark, and marks change only theirs', () => {
  const claims = [{ id: '1', mark: 'y' }, { id: '2' }, { id: '3' }] as T.CaseClaim[];
  assert.equal(firstToMark(claims), 1);
  assert.equal(firstToMark(withMark(withMark(claims, '2', 'n'), '3', 'y')), 0);
  assert.equal(withMark(claims, '1', '')[0].mark, undefined);
  assert.equal(clamp(5, 3), 2);
  assert.equal(clamp(-1, 3), 0);
  assert.equal(clamp(0, 0), 0);
});
