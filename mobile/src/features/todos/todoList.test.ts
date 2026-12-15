import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { inOrder, moved, openCount, withAdded, withDone, without } from './todoList.ts';

const todo = (id: string, position: number, more: Partial<T.Todo> = {}): T.Todo => ({
  id,
  project: 'web',
  text: id,
  done: false,
  position,
  createdBy: 'user',
  createdAt: '',
  updatedAt: '',
  ...more,
});
const list = [todo('a', 1), todo('b', 2), todo('c', 3)];

test('a todo moves one place up or down, never off either end', () => {
  assert.deepEqual(moved(list, 'b', -1), ['b', 'a', 'c']);
  assert.deepEqual(moved(list, 'b', 1), ['a', 'c', 'b']);
  assert.equal(moved(list, 'a', -1), undefined);
  assert.equal(moved(list, 'c', 1), undefined);
  assert.equal(moved(list, 'nope', 1), undefined);
  assert.equal(moved(list, 'a', 0), undefined);
});

test('the list in a new order is renumbered from 1', () => {
  const got = inOrder(list, ['c', 'a', 'b']);
  assert.deepEqual(
    got.map((t) => `${t.position}:${t.id}`),
    ['1:c', '2:a', '3:b'],
  );
  // One added since keeps its place at the end rather than vanishing.
  assert.deepEqual(
    inOrder([...list, todo('d', 4)], ['c', 'a', 'b']).map((t) => t.id),
    ['c', 'a', 'b', 'd'],
  );
});

test('checking off, deleting and adding', () => {
  assert.deepEqual(
    withDone(list, 'b', true).map((t) => t.done),
    [false, true, false],
  );
  assert.equal(openCount(withDone(list, 'b', true)), 2);
  assert.deepEqual(
    without(list, 'a').map((t) => `${t.position}:${t.id}`),
    ['1:b', '2:c'],
  );
  assert.equal(withAdded(list, todo('d', 4)).length, 4);
  // The event's re-read can land before the add's answer: still one d.
  assert.equal(withAdded(withAdded(list, todo('d', 4)), todo('d', 4)).length, 4);
});
