import assert from 'node:assert/strict';
import { test } from 'node:test';
import { backFor, calm, grace, heard, nextLook, noticeOf, woke } from './noticeRules.ts';

test('a drop that heals within the grace period is never shown, nor is getting back', () => {
  let s = heard(calm, false, 1000);
  assert.equal(noticeOf(s, 1000), 'none');
  assert.equal(nextLook(s, 1500), grace - 500);
  s = heard(s, true, 1000 + grace - 1);
  assert.equal(noticeOf(s, 1000 + grace), 'none');
  assert.equal(nextLook(s, 1000 + grace), undefined);
});

test('one that lasts is shown, and so is getting back, for a moment', () => {
  let s = heard(calm, false, 0);
  s = heard(s, false, 3000); // still trying: the grace period isn't started over
  assert.equal(noticeOf(s, grace), 'lost');
  assert.equal(nextLook(s, grace), undefined);
  s = heard(s, true, 9000);
  assert.equal(noticeOf(s, 9000), 'back');
  assert.equal(nextLook(s, 9000), backFor);
  assert.equal(noticeOf(s, 9000 + backFor), 'none');
  assert.equal(heard(s, true, 9500), s);
});

test('back in the foreground, the grace period starts when somebody can see it', () => {
  const s = woke(heard(calm, false, 0), 600_000);
  assert.equal(noticeOf(s, 600_000), 'none');
  assert.equal(noticeOf(s, 600_000 + grace), 'lost');
  assert.equal(woke(calm, 5), calm);
});
