// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { frameOn, regionsOf, union } from './regions.ts';

test('changed cells close together are one region, far apart two, largest first', () => {
  const cols = 20;
  const rows = 10;
  const cells = new Uint8Array(cols * rows);
  // A word: cells 2, 4 and 5 of row 1 (gaps of one cell join them).
  for (const x of [2, 4, 5]) cells[cols + x] = 1;
  // A block far off: 3×2 cells at (14, 6).
  for (let y = 6; y < 8; y++) for (let x = 14; x < 17; x++) cells[y * cols + x] = 1;
  const boxes = regionsOf(cells, cols, rows, 16, 310, 160);
  assert.equal(boxes.length, 2);
  assert.deepEqual(boxes[0], { x: 224, y: 96, w: 48, h: 32 });
  assert.deepEqual(boxes[1], { x: 32, y: 16, w: 64, h: 16 });
  // A box at the picture's edge stops there.
  const edge = new Uint8Array(cols * rows);
  edge[cols - 1] = 1;
  assert.deepEqual(regionsOf(edge, cols, rows, 16, 310, 160)[0], { x: 304, y: 0, w: 6, h: 16 });
  assert.deepEqual(regionsOf(new Uint8Array(cols * rows), cols, rows, 16, 310, 160), []);
});

test('union holds every box', () => {
  assert.deepEqual(union([{ x: 10, y: 20, w: 5, h: 5 }, { x: 0, y: 30, w: 40, h: 2 }]), { x: 0, y: 20, w: 40, h: 12 });
  assert.equal(union([]), undefined);
});

test('frameOn zooms on a small change, up to twice its pixels, and leaves a large one fitted', () => {
  const port = { w: 960, h: 540 };
  const pic = { w: 1920, h: 1080 };
  const small = frameOn(port, pic, { x: 1500, y: 100, w: 40, h: 20 });
  assert.notEqual(small, 'fit');
  if (small === 'fit') return;
  assert.equal(small.scale, 2);
  // Kept on the picture: centred on the change as far as its edges allow.
  assert.ok(small.cx <= 1920 - 960 / 2 / 2 + 1e-9);
  const medium = frameOn(port, pic, { x: 800, y: 400, w: 300, h: 100 });
  assert.notEqual(medium, 'fit');
  if (medium !== 'fit') {
    assert.ok(medium.scale > 0.5 && medium.scale < 2);
    assert.equal(medium.cx, 950);
    assert.equal(medium.cy, 450);
  }
  assert.equal(frameOn(port, pic, { x: 0, y: 0, w: 1500, h: 800 }), 'fit');
  assert.equal(frameOn({ w: 0, h: 0 }, pic, { x: 0, y: 0, w: 10, h: 10 }), 'fit');
  // A tall page whose fit shows its top: a change far down is brought into view.
  const tall = frameOn({ w: 960, h: 540 }, { w: 960, h: 10000 }, { x: 0, y: 8000, w: 960, h: 16 });
  assert.notEqual(tall, 'fit');
  if (tall !== 'fit') assert.equal(tall.cy, 8008);
  assert.equal(frameOn({ w: 960, h: 540 }, { w: 960, h: 10000 }, { x: 0, y: 100, w: 960, h: 16 }), 'fit');
});
