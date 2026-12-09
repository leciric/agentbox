import assert from 'node:assert/strict';
import { test } from 'node:test';
import { canConfirmRetire, retireCheck } from './retireCheck.ts';

const res = (over: object) => ({ how: 'stop', retired: [], skipped: [], ...over });
const who = { name: 'a1' };

test('a phone confirms a retire only once its check came back clear or with a warning', () => {
  const cases = [
    [{ status: 'pending' }, 'checking', false],
    [{ status: 'error' }, 'failed', false],
    [{ status: 'success', data: res({ skipped: [{ ...who, reason: 'it has uncommitted work' }] }) }, 'refused', false],
    [{ status: 'success', data: res({}) }, 'failed', false],
    [{ status: 'success', data: res({ retired: [{ ...who, unpushed: true }] }) }, 'unpushed', true],
    [{ status: 'success', data: res({ retired: [{ ...who, unpushedUnknown: true }] }) }, 'unknown', true],
    [{ status: 'success', data: res({ retired: [who] }) }, 'ok', true],
  ] as const;
  for (const [q, want, ok] of cases) {
    const got = retireCheck(q as Parameters<typeof retireCheck>[0]);
    assert.equal(got, want);
    assert.equal(canConfirmRetire(got), ok, want);
  }
});
