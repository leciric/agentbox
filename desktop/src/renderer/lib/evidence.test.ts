// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { diffGlance, isAfter, measureOf, saidOf, saidSince, sayOf, testExcerpt, tilesOf } from './evidence.ts';
import { proofOf } from './review.ts';
import { testReports } from './reviewCase.ts';

const at = (s: number) => new Date(Date.UTC(2026, 11, 8, 12, 0, s)).toISOString();
const media = (id: string, kind: string, s: number, more: Partial<T.MediaItem> = {}): T.MediaItem => ({ id, agent: 'p/a', kind, name: id, size: 1, source: 'agent', meta: {}, createdAt: at(s), ...more });

test('the headline is the summary’s first sentence, the rest of its paragraph the detail', () => {
  assert.deepEqual(sayOf('Added a **New project** button at the top. It has a `Ctrl+Shift+N` shortcut.\n\n- more'), { head: 'Added a New project button at the top.', detail: 'It has a Ctrl+Shift+N shortcut.' });
  assert.deepEqual(sayOf('Cut cold start from 1.2 s to 300 ms'), { head: 'Cut cold start from 1.2 s to 300 ms' });
  assert.deepEqual(sayOf('One line.\n\nSecond paragraph.'), { head: 'One line.', detail: 'Second paragraph.' });
  assert.deepEqual(sayOf(''), { head: '' });
});

test('the review opens on its headline when it has one, else on the summary', () => {
  const headline: T.ReviewHeadline = { title: 'Settings tabs wrap', description: 'Settings’ tabs wrap onto two rows on small windows.', bullets: ['Arrows are gone', ' '], source: 'model', at: at(0) };
  assert.deepEqual(saidOf(headline, 'Wrapped the tabs. Checked at 800x600.'), { head: 'Settings tabs wrap', detail: 'Settings’ tabs wrap onto two rows on small windows.', bullets: ['Arrows are gone'] });
  assert.deepEqual(saidOf({ ...headline, bullets: undefined }, ''), { head: 'Settings tabs wrap', detail: 'Settings’ tabs wrap onto two rows on small windows.' });
  assert.deepEqual(saidOf(undefined, 'Wrapped the tabs. Checked at 800x600.'), { head: 'Wrapped the tabs.', detail: 'Checked at 800x600.' });
  assert.deepEqual(saidOf({ ...headline, title: ' ' }, 'Wrapped the tabs.'), { head: 'Wrapped the tabs.' });
});

test('work back from a Send back opens on what changed since the request', () => {
  const headline: T.ReviewHeadline = { title: 'Settings tabs wrap', description: 'Tabs wrap on small windows.', bullets: ['Arrows are gone'], source: 'model', at: at(0) };
  const summary = 'pt-BR labels wrap too now. Checked at 800x600.';
  // Not sent back: the headline as it is.
  assert.deepEqual(saidSince(headline, summary), { said: saidOf(headline, summary), updated: false });
  // Sent back after the headline, and not rewritten: its title, the new summary.
  assert.deepEqual(saidSince(headline, summary, at(1)), { said: { head: 'Settings tabs wrap', detail: 'pt-BR labels wrap too now.' }, updated: true });
  // Rewritten since: the new headline whole.
  const fresh = { ...headline, title: 'pt-BR tabs wrap too', description: 'Longer pt-BR labels wrap instead of clipping.', bullets: undefined, source: 'agent', at: at(2) };
  assert.deepEqual(saidSince(fresh, summary, at(1)), { said: { head: 'pt-BR tabs wrap too', detail: 'Longer pt-BR labels wrap instead of clipping.' }, updated: true });
  // No headline: the new summary.
  assert.deepEqual(saidSince(undefined, summary, at(1)), { said: sayOf(summary), updated: true });
  assert.equal(isAfter(at(2), at(1)), true);
  assert.equal(isAfter(at(1), at(1)), false);
  assert.equal(isAfter(at(2), undefined), false);
});

test('a note that opens with a number is a measurement', () => {
  assert.deepEqual(measureOf('412 ms → 96 ms cold start'), { value: '412 ms → 96 ms', rest: 'cold start' });
  assert.deepEqual(measureOf('-38% bundle size'), { value: '-38%', rest: 'bundle size' });
  assert.deepEqual(measureOf('1.2s: first paint'), { value: '1.2s', rest: 'first paint' });
  assert.equal(measureOf('Open Settings'), undefined);
  assert.equal(measureOf('2fa works'), undefined);
});

test('tiles: recordings, screenshots, tests, the diff, numbers, in that order; a note in a recording is a step, not a number', () => {
  const items = [
    media('shot', 'screenshot', 0),
    media('rec', 'recording', 10, { meta: { duration: 20 } }),
    media('step', 'note', 15, { name: '3 rows appear' }),
    media('perf', 'note', 60, { name: '412 ms → 96 ms cold start' }),
    media('junit', 'file', 61, { meta: { tests: { passed: 9, failed: 1, skipped: 0 } } }),
    media('menu-before', 'screenshot', 62),
    media('menu-after', 'screenshot', 63),
  ];
  const tiles = tilesOf({ proof: proofOf(items, []), media: items, tests: testReports(items), diff: true });
  assert.deepEqual(
    tiles.map((t) => `${t.kind}:${t.key}`),
    ['recording:rec', 'screenshot:pair:screenshot:menu', 'screenshot:shot', 'tests:junit', 'diff:diff', 'measure:perf'],
  );
  const pair = tiles[1];
  assert.equal(pair.kind === 'screenshot' && pair.before?.id, 'menu-before');
  const perf = tiles.at(-1);
  assert.equal(perf?.kind === 'measure' && perf.value, '412 ms → 96 ms');
  assert.equal(perf?.caption, 'cold start');
});

test('the diff’s glance counts every file and quotes the first changed lines', () => {
  const diff = ['diff --git a/x.ts b/x.ts', 'index 1..2', '--- a/x.ts', '+++ b/x.ts', '@@ -1,3 +1,3 @@', ' keep', '-old', '+new', ' tail', 'diff --git a/y.ts b/y.ts', '@@ -0,0 +1 @@', '+added'].join('\n');
  const g = diffGlance(diff, 3);
  assert.equal(g.files, 2);
  assert.equal(g.insertions, 2);
  assert.equal(g.deletions, 1);
  assert.equal(g.path, 'x.ts');
  assert.deepEqual(g.lines, [
    { sign: '-', text: 'old' },
    { sign: '+', text: 'new' },
    { sign: ' ', text: 'tail' },
  ]);
});

test('a test run’s excerpt is its failures, or its last lines', () => {
  assert.deepEqual(testExcerpt('ok a\nFAIL b\nok c\n✗ d'), ['FAIL b', '✗ d']);
  assert.deepEqual(testExcerpt('a\nb\nc\nd\n', 2), ['c', 'd']);
  assert.deepEqual(testExcerpt(undefined), []);
});
