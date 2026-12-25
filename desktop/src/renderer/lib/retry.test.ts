import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError } from './api.ts';
import { retryRead } from './retry.ts';

test('a read that failed is sent once more, but not one that timed out', () => {
  for (const err of [new ApiError('gone', 503, 'daemon_unreachable'), new ApiError('boom', 500), new Error('x'), null]) {
    assert.equal(retryRead(0, err), true);
    assert.equal(retryRead(1, err), false);
  }
  assert.equal(retryRead(0, new ApiError("the daemon didn't answer", 504, 'daemon_timeout')), false);
});
