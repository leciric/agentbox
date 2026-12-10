import assert from 'node:assert/strict';
import { test } from 'node:test';
import { wheelIntent } from './wheel.ts';

test('a vertical wheel is not sideways, even with a little deltaX noise', () => {
  assert.equal(wheelIntent({ deltaX: 0, deltaY: 40 }), 'vertical');
  assert.equal(wheelIntent({ deltaX: 3, deltaY: -40 }), 'vertical');
});

test('a deliberate horizontal gesture scrolls sideways', () => {
  assert.equal(wheelIntent({ deltaX: 30, deltaY: 2 }), 'sideways');
  assert.equal(wheelIntent({ deltaX: -30, deltaY: 0 }), 'sideways');
});

test('shift+wheel scrolls sideways', () => {
  assert.equal(wheelIntent({ deltaX: 0, deltaY: 40, shiftKey: true }), 'sideways');
});
