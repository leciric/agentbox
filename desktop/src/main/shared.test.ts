// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { shared } from './shared.ts';

test('calls at once, or just after, share one answer; a failure is not kept', async () => {
  let runs = 0;
  let fail = false;
  const status = shared(async (which: string) => {
    runs++;
    if (fail) throw new Error('no VM');
    return `${which}#${runs}`;
  }, 50);
  const [a, b] = await Promise.all([status('vm'), status('vm')]);
  assert.equal(a, 'vm#1');
  assert.equal(b, 'vm#1');
  assert.equal(await status('vm'), 'vm#1');
  assert.equal(await status('disk'), 'disk#2');
  await new Promise((r) => setTimeout(r, 60));
  fail = true;
  await assert.rejects(status('vm'));
  fail = false;
  assert.equal(await status('vm'), 'vm#4');
});
