import assert from 'node:assert/strict';
import { test } from 'node:test';
import { inQueueOrder } from './reviewQueue.ts';

test('rows follow the review queue, those it lacks staying last as they were', () => {
  const ref = (r: string) => r;
  const queue = [{ ref: 'p/c' }, { ref: 'p/gone' }, { ref: 'p/a' }];
  assert.deepEqual(inQueueOrder(['p/x', 'p/a', 'p/b', 'p/c'], ref, queue), ['p/c', 'p/a', 'p/x', 'p/b']);
  assert.deepEqual(inQueueOrder(['p/b', 'p/a'], ref, []), ['p/b', 'p/a']);
});
