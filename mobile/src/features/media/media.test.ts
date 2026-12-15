import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { aspectOf, clock, elsewhere, indexOf, mediaRoute, pageAt, viewable } from './media.ts';

const item = (id: string, kind: string, createdAt: string, more: Partial<T.MediaItem> = {}) => ({ id, kind, name: id, meta: {}, createdAt, size: 0, source: 'agent', agent: 'web/a', ...more }) as T.MediaItem;

test('the Media screen lists screenshots and recordings, newest first', () => {
  const items = [
    item('old', 'screenshot', '2026-12-01T10:00:00Z'),
    item('note', 'note', '2026-12-03T10:00:00Z'),
    item('rec', 'recording', '2026-12-02T10:00:00Z'),
    item('gone', 'screenshot', '2026-12-04T10:00:00Z', { removed: true }),
    item('log', 'log', '2026-12-04T10:00:00Z'),
    item('tie', 'screenshot', '2026-12-02T10:00:00Z'),
  ];
  assert.deepEqual(
    viewable(items).map((m) => m.id),
    ['rec', 'tie', 'old'],
  );
  // The note and the log are the computer's to open; the removed one is gone.
  assert.equal(elsewhere(items), 2);
});

test('a recording reads its length as the desktop does', () => {
  assert.equal(clock(7.4), '0:07');
  assert.equal(clock(65), '1:05');
  assert.equal(clock(3909), '1:05:09');
  assert.equal(clock(undefined), '');
  assert.equal(clock(Number.NaN), '');
});

test('an item without its size is 16:10', () => {
  assert.equal(aspectOf({ meta: { width: 1080, height: 2400 } }), 0.45);
  assert.equal(aspectOf({ meta: {} }), 1.6);
  assert.equal(aspectOf({ meta: undefined as unknown as T.MediaMeta }), 1.6);
});

test('a swipe rests on a page in range', () => {
  assert.equal(pageAt(0, 400, 3), 0);
  assert.equal(pageAt(590, 400, 3), 1);
  assert.equal(pageAt(5000, 400, 3), 2);
  assert.equal(pageAt(-30, 400, 3), 0);
  assert.equal(pageAt(100, 0, 3), 0);
});

test('the viewer opens on the item asked for, else the first', () => {
  const items = [{ id: 'a' }, { id: 'b' }];
  assert.equal(indexOf(items, 'b'), 1);
  assert.equal(indexOf(items, 'z'), 0);
  assert.equal(indexOf(items, undefined), 0);
});

test('the Media screen of an agent is its own route', () => {
  assert.equal(mediaRoute('web/agent-7'), '/media/web/agent-7');
  assert.equal(mediaRoute('my app/a', 'rec 1'), '/media/my%20app/a?open=rec%201');
});
