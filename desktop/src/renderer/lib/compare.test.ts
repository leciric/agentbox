// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nextMode, parseComparePrefs, pixelDiff, startMode } from './compare.ts';

test('highlight is on until it is turned off, and a mode once remembered is let go', () => {
  assert.deepEqual(parseComparePrefs('{"mode":"flip","highlight":false}'), { highlight: false });
  assert.deepEqual(parseComparePrefs('{"mode":"side","highlight":true}'), { highlight: true });
  assert.deepEqual(parseComparePrefs(null), { highlight: true });
  assert.deepEqual(parseComparePrefs('not json'), { highlight: true });
});

test('a pair opens on Change, or side by side when its halves differ in size', () => {
  assert.equal(startMode({ w: 1920, h: 1080 }, { w: 1920, h: 1080 }), 'change');
  assert.equal(startMode({ w: 1280, h: 800 }, { w: 1440, h: 900 }), 'side');
  assert.equal(startMode(undefined, { w: 1, h: 1 }), 'change');
});

test('Q goes round the modes', () => {
  assert.equal(nextMode('change'), 'side');
  assert.equal(nextMode('side'), 'slider');
  assert.equal(nextMode('slider'), 'change');
});

test('pixelDiff marks the pixels that changed, tints their cell, and leaves noise alone', () => {
  const w = 20;
  const h = 20;
  const a = new Uint8ClampedArray(w * h * 4).fill(200);
  const b = a.slice();
  // Noise under the threshold, and one pixel that really changed.
  b[0] = 210;
  const p = (3 * w + 17) * 4;
  b[p] = 0;
  const d = pixelDiff(a, b, w, h);
  assert.equal(d.changed, 1);
  assert.equal(d.total, 400);
  assert.equal(d.overlay[p + 3], 230);
  // Its 16px cell (x 16–19, y 0–15) is tinted; the cell left of it isn't.
  assert.equal(d.overlay[16 * 4 + 3], 60);
  assert.equal(d.overlay[3], 0);
  // Where it changed: its cell, cut at the picture's edge.
  assert.deepEqual(d.regions, [{ x: 16, y: 0, w: 4, h: 16 }]);
  assert.equal(pixelDiff(a, a.slice(), w, h).changed, 0);
  assert.deepEqual(pixelDiff(a, a.slice(), w, h).regions, []);
});
