import assert from 'node:assert/strict';
import { test } from 'node:test';

const store = new Map<string, string>([['agentbox.chat.backgroundCollapsed', '1']]);
(globalThis as { localStorage?: unknown }).localStorage = {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => void store.set(k, v),
};
const { backgroundCollapsed, setBackgroundCollapsed, fitsOneLine, naturalWidth, hiddenEdges } = await import('./backgroundRow.ts');

test('the choice is read from storage and saved there', () => {
  assert.equal(backgroundCollapsed(), true);
  setBackgroundCollapsed(false);
  assert.equal(backgroundCollapsed(), false);
  assert.equal(store.get('agentbox.chat.backgroundCollapsed'), '0');
});

test('items fit a line with the gaps between them counted', () => {
  assert.equal(fitsOneLine(212, [100, 100], 12), true);
  assert.equal(fitsOneLine(210, [100, 100], 12), false);
  assert.equal(fitsOneLine(100, [100.6], 6), true);
  assert.equal(fitsOneLine(0, [], 6), true);
});

test('a chip cut short counts as wide as its whole title', () => {
  assert.equal(naturalWidth(224, 180, 400), 444);
  assert.equal(naturalWidth(100, 56, 56), 100);
});

test('an edge is hidden only where there is more to scroll to', () => {
  assert.deepEqual(hiddenEdges(0, 300, 300), { start: false, end: false });
  assert.deepEqual(hiddenEdges(0, 300, 900), { start: false, end: true });
  assert.deepEqual(hiddenEdges(200, 300, 900), { start: true, end: true });
  assert.deepEqual(hiddenEdges(599.5, 300, 900), { start: true, end: false });
});
