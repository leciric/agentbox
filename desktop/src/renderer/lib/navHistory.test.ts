import assert from 'node:assert/strict';
import { test } from 'node:test';
import { canBack, canForward, goBack, goForward, NAV_CAP, sameStructure, startHistory, visit } from './navHistory.ts';

const run = (...pages: string[]) => pages.slice(1).reduce((h, p) => visit(h, p), startHistory(pages[0]));

test('a page change pushes the previous page', () => {
  const h = run('a', 'b', 'c');
  assert.deepEqual(h, { back: ['a', 'b'], present: 'c', forward: [] });
});

test('going back and forward moves between the stacks without pushing', () => {
  let h = goBack(run('a', 'b', 'c'));
  assert.deepEqual(h, { back: ['a'], present: 'b', forward: ['c'] });
  h = goBack(h);
  assert.deepEqual(h, { back: [], present: 'a', forward: ['b', 'c'] });
  h = goForward(h);
  assert.deepEqual(h, { back: ['a'], present: 'b', forward: ['c'] });
});

test('a new page after going back clears forward', () => {
  const h = visit(goBack(run('a', 'b', 'c')), 'd');
  assert.deepEqual(h, { back: ['a', 'b'], present: 'd', forward: [] });
  assert.equal(canForward(h), false);
});

test('the same page is not a step', () => {
  const h = run('a', 'b');
  assert.equal(visit(h, 'b'), h);
  assert.deepEqual(run('a', 'a', 'a'), startHistory('a'));
});

test('a page the comparison calls the same replaces the present only', () => {
  const same = (x: { k: string }, y: { k: string }) => x.k === y.k;
  const h = visit(visit(startHistory({ k: 'a' }), { k: 'b' }, same), { k: 'b' }, same);
  assert.equal(h.back.length, 1);
  const tabbed = visit(h, { k: 'b', tab: 'x' } as { k: string }, same);
  assert.equal(tabbed.back.length, 1);
  assert.deepEqual(tabbed.present, { k: 'b', tab: 'x' });
});

test('back and forward at the ends do nothing', () => {
  const start = startHistory('a');
  assert.equal(goBack(start), start);
  assert.equal(goForward(start), start);
  const h = run('a', 'b');
  assert.equal(goForward(h), h);
  assert.equal(canBack(start), false);
  assert.equal(canBack(h), true);
});

test('the back stack keeps the most recent pages up to the cap', () => {
  const pages = Array.from({ length: NAV_CAP + 20 }, (_, i) => `p${i}`);
  const h = run(...pages);
  assert.equal(h.back.length, NAV_CAP);
  assert.equal(h.back[0], 'p19');
  assert.equal(h.present, pages[pages.length - 1]);
});

test('going back many times never grows forward past the cap', () => {
  let h = run(...Array.from({ length: NAV_CAP + 5 }, (_, i) => `p${i}`));
  while (canBack(h)) h = goBack(h);
  assert.ok(h.forward.length <= NAV_CAP);
});

test('sameStructure ignores key order, undefined keys and ignored keys', () => {
  assert.equal(sameStructure({ kind: 'project', project: 'p' }, { project: 'p', kind: 'project' }), true);
  assert.equal(sameStructure({ kind: 'work', filter: { a: 1, b: [1, 2] } }, { filter: { b: [1, 2], a: 1 }, kind: 'work' }), true);
  assert.equal(sameStructure({ kind: 'work', project: undefined }, { kind: 'work' }), true);
  assert.equal(sameStructure({ kind: 'agent', ref: 'a', tab: 'chat' }, { ref: 'a', kind: 'agent' }, ['tab']), true);
});

test('sameStructure tells different data apart', () => {
  assert.equal(sameStructure({ kind: 'project', project: 'p' }, { kind: 'project', project: 'q' }), false);
  assert.equal(sameStructure({ kind: 'work' }, { kind: 'work', project: 'p' }), false);
  assert.equal(sameStructure({ a: 1 }, { b: 1 }), false);
  assert.equal(sameStructure({ f: [1, 2] }, { f: [2, 1] }), false);
  assert.equal(sameStructure({ f: [1] }, { f: { 0: 1 } }), false);
  assert.equal(sameStructure({ a: null }, { a: {} }), false);
  assert.equal(sameStructure({ ref: 'a', tab: 'x' }, { ref: 'b', tab: 'x' }, ['tab']), false);
});
