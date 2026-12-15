import assert from 'node:assert/strict';
import { test } from 'node:test';
import { humanTokens, limitTone, share, usd, windowNow } from './format.ts';

test('token counts, cost and shares read as the desktop says them', () => {
  assert.equal(humanTokens(950), '950');
  assert.equal(humanTokens(12_400), '12.4K');
  assert.equal(humanTokens(12_400_000), '12.4M');
  assert.equal(humanTokens(1_300_000_000), '1.30B');
  assert.equal(usd(0), '—');
  assert.equal(usd(0.004), '<$0.01');
  assert.equal(usd(12.5), '$12.50');
  assert.equal(share(0, 10), '0%');
  assert.equal(share(1, 1000), '<1%');
  assert.equal(share(996, 1000), '99.6%');
  assert.equal(share(1, 2), '50%');
});

test('a limit window that has reset says nothing, and tones follow the top bar', () => {
  const now = Date.parse('2026-12-10T12:00:00Z');
  assert.equal(windowNow({ utilization: 0.4, resetsAt: '2026-12-10T13:00:00Z' }, now), 0.4);
  assert.equal(windowNow({ utilization: 0.9, resetsAt: '2026-12-10T11:00:00Z' }, now), null);
  assert.equal(limitTone(null), 'ok');
  assert.equal(limitTone(0.7), 'warn');
  assert.equal(limitTone(0.9), 'high');
});
