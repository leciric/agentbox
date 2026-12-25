import assert from 'node:assert/strict';
import { test } from 'node:test';
import { waitUntil } from './waituntil.ts';

const took = async (wait: Promise<void>) => {
  const from = performance.now();
  await wait;
  return performance.now() - from;
};
const never = () => false;

test('it waits its time while the daemon is away, and ends once it is up', async () => {
  let looks = 0;
  const away = await took(waitUntil(300, async () => (looks++, false), never, 50));
  assert.ok(away >= 290 && away < 450, `${away} ms`);
  assert.ok(looks >= 2, `${looks} looks`);
  let up = false;
  setTimeout(() => (up = true), 100);
  const back = await took(waitUntil(5_000, async () => up, never, 50));
  assert.ok(back >= 95 && back < 400, `${back} ms`);
});

test('a look that hangs or fails neither piles up nor holds the wait', async () => {
  let looks = 0;
  const hung = await took(waitUntil(300, () => (looks++, new Promise(() => {})), never, 30));
  assert.ok(hung < 450, `${hung} ms`);
  assert.equal(looks, 1);
  await waitUntil(120, () => Promise.reject(new Error('refused')), never, 30);
});

test('it ends when nobody waits any more', async () => {
  let over = false;
  setTimeout(() => (over = true), 50);
  assert.ok((await took(waitUntil(5_000, async () => false, () => over, 30))) < 400);
});
