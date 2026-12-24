import type * as T from '../../shared/api';

// inQueueOrder is rows in the order the review's queue has their agents;
// those it doesn't have, whose finish it hasn't read yet say, stay last as
// they were.
export function inQueueOrder<R>(rows: readonly R[], ref: (row: R) => string, queue: readonly Pick<T.ReviewItem, 'ref'>[]): R[] {
  const at = new Map(queue.map((i, n) => [i.ref, n]));
  const rank = (row: R) => at.get(ref(row)) ?? queue.length;
  return [...rows].sort((a, b) => rank(a) - rank(b));
}
