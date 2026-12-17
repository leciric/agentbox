import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { pinNumbers, pinRect } from './pins.ts';

const pic = { x: 100, y: 50, w: 800, h: 400 };

test('a drag marks its region as fractions of the picture', () => {
  assert.deepEqual(pinRect({ x0: 300, y0: 150, x1: 500, y1: 250 }, pic), { x: 0.25, y: 0.25, w: 0.25, h: 0.25 });
  // dragged up and left, the same
  assert.deepEqual(pinRect({ x0: 500, y0: 250, x1: 300, y1: 150 }, pic), { x: 0.25, y: 0.25, w: 0.25, h: 0.25 });
});

test('a drag past the picture is cut to it', () => {
  assert.deepEqual(pinRect({ x0: 0, y0: 0, x1: 300, y1: 150 }, pic), { x: 0, y: 0, w: 0.25, h: 0.25 });
  assert.equal(pinRect({ x0: 0, y0: 0, x1: 50, y1: 40 }, pic), null);
});

test('a click marks a square around its point', () => {
  const r = pinRect({ x0: 500, y0: 250, x1: 502, y1: 251 }, pic);
  assert.ok(r);
  // 12% of the short side (400) is 48px each way: 0.06 of the width, 0.12 of the height
  assert.deepEqual(r, { x: 0.47, y: 0.44, w: 0.06, h: 0.12 });
  assert.equal(pinRect({ x0: 20, y0: 20, x1: 20, y1: 20 }, pic), null);
});

test('a click at the edge stays on the picture', () => {
  const r = pinRect({ x0: 100, y0: 50, x1: 100, y1: 50 }, pic);
  assert.ok(r && r.x === 0 && r.y === 0 && r.w > 0 && r.h > 0);
});

test('pins are numbered by the drafts on media, in order', () => {
  const note = (id: number, target: string, status = 'draft') => ({ id, target, status }) as T.ReviewNote;
  const n = pinNumbers([note(1, 'media'), note(2, 'diff'), note(3, 'media', 'pending'), note(4, 'media'), note(5, 'claim')]);
  assert.deepEqual([...n.entries()], [
    [1, 1],
    [4, 2],
  ]);
});
