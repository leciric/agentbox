import assert from 'node:assert/strict';
import { test } from 'node:test';
import { appCommandDirection, swipeDirection } from './navcommand.ts';

test('app-command browser keys', () => {
  assert.equal(appCommandDirection('browser-backward'), 'back');
  assert.equal(appCommandDirection('browser-forward'), 'forward');
  assert.equal(appCommandDirection('media-play'), undefined);
});

test('swipes left and right; up and down are ignored', () => {
  assert.equal(swipeDirection('left'), 'back');
  assert.equal(swipeDirection('right'), 'forward');
  assert.equal(swipeDirection('up'), undefined);
  assert.equal(swipeDirection('down'), undefined);
});
