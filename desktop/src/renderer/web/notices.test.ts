import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { bellCount, isNew, noticeRoute } from './notices.ts';

const n = (at: string, seen = false) => ({ id: at, at, seen, kind: 'question', project: 'my app' }) as T.Notification;
const early = '2026-12-20T10:00:00Z';
const late = '2026-12-21T10:00:00Z';

test('a question opens the chat where it is answered', () => {
  assert.deepEqual(noticeRoute(n(late)), { kind: 'project', project: 'my app' });
});

test('new is unseen on the computer and since this phone last looked', () => {
  assert.ok(isNew(n(late), ''));
  assert.ok(isNew(n(late), early));
  assert.ok(!isNew(n(early), late));
  assert.ok(!isNew(n(late, true), ''));
});

test('the bell counts the new ones, and those beyond the page only when never looked', () => {
  assert.equal(bellCount(undefined, ''), 0);
  assert.equal(bellCount({ items: [n(late), n(early)], total: 30 }, ''), 30);
  assert.equal(bellCount({ items: [n(late), n(early)], total: 30 }, early), 1);
  assert.equal(bellCount({ items: [n(late)], total: 30 }, late), 0);
  assert.equal(bellCount({ items: [], total: 0 }, ''), 0);
});
