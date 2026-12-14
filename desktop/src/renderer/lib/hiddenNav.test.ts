import assert from 'node:assert/strict';
import { test } from 'node:test';
import { hideableNav, parseHidden } from './hiddenNav.ts';

test('parseHidden keeps known ids once, in list order', () => {
  assert.deepEqual(parseHidden('["sidebar.jobs","bogus","sidebar.media","sidebar.jobs"]'), ['sidebar.media', 'sidebar.jobs']);
});

test('parseHidden survives junk', () => {
  for (const raw of [null, '', '{', '"x"', '{"a":1}', '[1,null]']) assert.deepEqual(parseHidden(raw), []);
});

test('every id is unique', () => {
  assert.equal(new Set(hideableNav).size, hideableNav.length);
});
