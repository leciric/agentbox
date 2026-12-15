// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { reloadOnce } from './boot.ts';

function memory() {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) };
}

test('a page whose scripts are gone is loaded again once, not in a loop', () => {
  const storage = memory();
  let reloads = 0;
  assert.equal(
    reloadOnce(storage, () => reloads++, 1_000),
    true,
  );
  assert.equal(
    reloadOnce(storage, () => reloads++, 2_000),
    false,
  );
  assert.equal(reloads, 1);
  // Long after, another upgrade is another reload.
  assert.equal(
    reloadOnce(storage, () => reloads++, 120_000),
    true,
  );
  assert.equal(reloads, 2);
});
