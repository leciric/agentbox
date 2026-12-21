import assert from 'node:assert/strict';
import { test } from 'node:test';
import { inSession, lineRange } from './reveal.ts';

const text = 'one\ntwo\n\nfour';

test('lineRange finds where each line starts and ends', () => {
  assert.deepEqual(lineRange(text, 1), [0, 3]);
  assert.deepEqual(lineRange(text, 2), [4, 7]);
  assert.deepEqual(lineRange(text, 3), [8, 8]); // empty line
  assert.deepEqual(lineRange(text, 4), [9, 13]); // last line has no newline
});

test('lineRange past the last line is the end of the text', () => {
  assert.deepEqual(lineRange(text, 5), [13, 13]);
  assert.deepEqual(lineRange(text, 99), [13, 13]);
  assert.deepEqual(lineRange('', 1), [0, 0]);
});

test('lineRange before the first line is the first line', () => {
  assert.deepEqual(lineRange(text, 0), [0, 3]);
});

test('inSession keeps a find for the session shown, or for any session', () => {
  const any = { item: 'i' };
  const mine = { item: 'i', session: 's1' };
  assert.equal(inSession(any, 's1'), any);
  assert.equal(inSession(mine, 's1'), mine);
  assert.equal(inSession(mine, 's2'), undefined);
  assert.equal(inSession(undefined, 's1'), undefined);
});
