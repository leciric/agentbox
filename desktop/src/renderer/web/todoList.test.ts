import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { movedAmongOpen, openTodos } from './todoList.ts';

const todo = (id: string, done = false): T.Todo => ({ id, project: 'p', text: id, done, position: 0, createdBy: 'user', createdAt: '', updatedAt: '' });
const list = [todo('a'), todo('b', true), todo('c'), todo('d')];

test('a to-do moves past the next open one, over the done ones between them', () => {
  assert.deepEqual(movedAmongOpen(list, 'c', -1)?.map((x) => [x.id, x.position]), [['c', 1], ['b', 2], ['a', 3], ['d', 4]]);
  assert.deepEqual(movedAmongOpen(list, 'c', 1)?.map((x) => x.id), ['a', 'b', 'd', 'c']);
});

test('the first open one has nowhere up to go, the last nowhere down, and a done one none', () => {
  assert.equal(movedAmongOpen(list, 'a', -1), undefined);
  assert.equal(movedAmongOpen(list, 'd', 1), undefined);
  assert.equal(movedAmongOpen(list, 'b', 1), undefined);
  assert.equal(movedAmongOpen(list, 'gone', 1), undefined);
  assert.deepEqual(openTodos(list).map((x) => x.id), ['a', 'c', 'd']);
});
