import assert from 'node:assert/strict';
import { test } from 'node:test';
import { describeError, frames, maxErrorReportsPerRun, stackFrames, stripUrl } from './errors.ts';

test('stripUrl drops credentials, query and fragment', () => {
  assert.equal(stripUrl('https://u:p@host.test:8443/a/b?token=x#frag'), 'https://host.test:8443/a/b');
  assert.equal(stripUrl('file:///app/main.js?v=1'), 'file:///app/main.js');
});

test('stripUrl returns what is not a URL as it is', () => {
  assert.equal(stripUrl('not a url'), 'not a url');
  assert.equal(stripUrl(''), '');
});

test('frames keeps V8 and Firefox frame lines only', () => {
  const stack = ['Error: boom', '    at fn (https://h.test/a.js?k=secret:10:5)', 'noise line', 'g@https://h.test/b.js#x:3:4', '  at <anonymous>'].join('\n');
  assert.equal(frames(stack), ['at fn (https://h.test/a.js:10:5)', 'g@https://h.test/b.js:3:4', 'at <anonymous>'].join('\n'));
});

test('frames handles CRLF, and has none for no frames', () => {
  assert.equal(frames('Error\r\n  at a (file:///x.js:1:2)'), 'at a (file:///x.js:1:2)');
  assert.equal(frames('Error: only a message'), undefined);
  assert.equal(frames(undefined), undefined);
});

test('frames cuts the stack to stackFrames lines', () => {
  const stack = Array.from({ length: stackFrames + 10 }, (_, i) => `  at f${i} (file:///x.js:${i}:1)`).join('\n');
  assert.equal(frames(stack)?.split('\n').length, stackFrames);
});

test('describeError reads an Error', () => {
  const e = new TypeError('bad');
  e.stack = 'TypeError: bad\n    at x (https://a.test/p?q=1:1:1)';
  assert.deepEqual(describeError(e), { name: 'TypeError', message: 'bad', stack: 'at x (https://a.test/p:1:1)' });
});

test('describeError names an Error with no name "Error"', () => {
  const e = new Error('m');
  e.name = '';
  assert.equal(describeError(e).name, 'Error');
});

test('describeError shows thrown values that are not Errors', () => {
  assert.deepEqual(describeError('text'), { name: 'Error', message: 'text' });
  assert.deepEqual(describeError({ a: 1 }), { name: 'Error', message: '{"a":1}' });
  assert.deepEqual(describeError(undefined), { name: 'Error', message: 'undefined' });
  assert.deepEqual(describeError(null), { name: 'Error', message: 'null' });
});

test('describeError survives a value JSON cannot show', () => {
  const cycle: Record<string, unknown> = {};
  cycle.self = cycle;
  assert.equal(describeError(cycle).message, '[object Object]');
  assert.equal(describeError(10n).message, '10');
});

test('the report limit is positive', () => {
  assert.ok(maxErrorReportsPerRun > 0);
});
