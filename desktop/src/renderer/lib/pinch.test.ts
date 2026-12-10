import assert from 'node:assert/strict';
import { test } from 'node:test';
import { pinchView } from './pinch.ts';

test('the point between the fingers stays between them as they move', () => {
  const fit = { scale: 1, x: 0, y: 0 };
  // Fingers 100 px apart around (-100, 100), then 150 px apart around (-100, 200).
  assert.deepEqual(pinchView(fit, { x: -100, y: 100, dist: 100 }, { x: -100, y: 200, dist: 150 }), { scale: 1.5, x: 50, y: 50 });
});

test('a pinch that keeps its midpoint zooms about it', () => {
  const v = pinchView({ scale: 2, x: 30, y: -10 }, { x: 40, y: 20, dist: 80 }, { x: 40, y: 20, dist: 160 });
  assert.equal(v.scale, 4);
  // The picture point under (40, 20) before is under it after.
  assert.equal((40 - 30) / 2, (40 - v.x) / 4);
  assert.equal((20 + 10) / 2, (20 - v.y) / 4);
});

test('fingers that only move pan the picture', () => {
  assert.deepEqual(pinchView({ scale: 2, x: 0, y: 0 }, { x: 0, y: 0, dist: 50 }, { x: 25, y: -5, dist: 50 }), { scale: 2, x: 25, y: -5 });
});
