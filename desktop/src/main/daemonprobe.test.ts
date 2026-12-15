// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { probeOf, startDecision } from './daemonprobe.ts';
import { DaemonTimeoutError } from './requesttimeout.ts';

const errno = (code: string) => Object.assign(new Error(code), { code });

test('only a socket with nothing on it is a daemon that is not running', () => {
  assert.equal(probeOf({ status: 200 }), 'up');
  assert.equal(probeOf(undefined, errno('ENOENT')), 'down');
  assert.equal(probeOf(undefined, errno('ECONNREFUSED')), 'down');
});

test('a timeout or a dropped connection is a daemon that is there but slow', () => {
  assert.equal(probeOf(undefined, new DaemonTimeoutError('GET', '/v1/version', 30_000)), 'slow');
  assert.equal(probeOf(undefined, errno('ECONNRESET')), 'slow');
  assert.equal(probeOf(undefined, undefined), 'slow');
});

test('a slow daemon the app has had is waited for, not started', () => {
  assert.equal(startDecision('up', true), 'done');
  assert.equal(startDecision('slow', true), 'slow');
  assert.equal(startDecision('down', true), 'start');
});

test('before the app has had a daemon, anything but an answer starts one', () => {
  assert.equal(startDecision('up', false), 'done');
  assert.equal(startDecision('slow', false), 'start');
  assert.equal(startDecision('down', false), 'start');
});
