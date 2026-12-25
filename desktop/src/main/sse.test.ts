// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseEvents } from './sse.ts';

test('parseEvents is empty with an unterminated buffer', () => {
  assert.deepEqual(parseEvents('data: hello'), { events: [], rest: 'data: hello' });
});

test('parseEvents reads one complete event and keeps the rest', () => {
  assert.deepEqual(parseEvents('data: hello\n\ndata: par'), { events: [{ data: 'hello' }], rest: 'data: par' });
});

test('parseEvents reads several events from one buffer', () => {
  assert.deepEqual(parseEvents('data: one\n\ndata: two\n\n'), { events: [{ data: 'one' }, { data: 'two' }], rest: '' });
});

test('parseEvents joins a multi-line data field with newlines', () => {
  assert.deepEqual(parseEvents('data: line one\ndata: line two\n\n'), { events: [{ data: 'line one\nline two' }], rest: '' });
});

test('parseEvents ignores other lines and events with nothing', () => {
  assert.deepEqual(parseEvents('event: ping\n\n: keepalive\n\ndata: real\n\n'), { events: [{ data: 'real' }], rest: '' });
});

test('parseEvents strips only a single leading space after the colon', () => {
  assert.deepEqual(parseEvents('data:  two spaces\n\n'), { events: [{ data: ' two spaces' }], rest: '' });
});

test('parseEvents gives an event’s id, and one that is only an id', () => {
  assert.deepEqual(parseEvents('id: b.3\n\nid: b.4\nevent: todo\ndata: {}\n\nid: b.5\nda'), { events: [{ id: 'b.3' }, { data: '{}', id: 'b.4' }], rest: 'id: b.5\nda' });
});
