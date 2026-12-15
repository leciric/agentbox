import assert from 'node:assert/strict';
import { test } from 'node:test';
import { byDay, dayLabel, noticeRef } from './notices.ts';

test('a notification opens its agent, or else its project\'s chat', () => {
  assert.equal(noticeRef({ ref: 'web/fix-login', project: 'web' }), 'web/fix-login');
  assert.equal(noticeRef({ ref: '', project: 'web' }), 'web');
});

test('notifications group under Today and Yesterday, newest first', () => {
  const now = new Date(2026, 11, 10, 15, 0).getTime();
  const at = (d: number, h: number) => new Date(2026, 11, d, h).toISOString();
  assert.equal(dayLabel(at(10, 9), now), 'Today');
  assert.equal(dayLabel(at(9, 20), now), 'Yesterday');
  const groups = byDay([at(10, 9), at(10, 8), at(9, 20)], (v) => v, now);
  assert.deepEqual(groups.map(([label, items]) => [label, items.length]), [['Today', 2], ['Yesterday', 1]]);
});
