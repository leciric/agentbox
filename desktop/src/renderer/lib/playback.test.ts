// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nextSpeed, parseSpeed, speedLabel } from './playback.ts';

test('a remembered speed reads back, and anything else is 1×', () => {
  assert.equal(parseSpeed('1.5'), 1.5);
  assert.equal(parseSpeed('2'), 2);
  assert.equal(parseSpeed('3'), 1);
  assert.equal(parseSpeed(null), 1);
  assert.equal(parseSpeed('fast'), 1);
});

test('the speed button goes round 1×, 1.5×, 2×', () => {
  assert.equal(nextSpeed(1), 1.5);
  assert.equal(nextSpeed(1.5), 2);
  assert.equal(nextSpeed(2), 1);
  assert.equal(speedLabel(1.5), '1.5×');
});
