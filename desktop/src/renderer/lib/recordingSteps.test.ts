import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { alignSteps, chaptersOfSteps, rowOf, shownStep, skippable, skipTo, stepStart, stillAt } from './recordingSteps.ts';
import type { Take } from './review.ts';

const item = (id: string) =>
  ({
    id,
    kind: 'screenshot',
    name: id,
    createdAt: '2026-12-07T10:00:00Z',
    meta: {},
  }) as unknown as T.MediaItem;

test("the daemon's steps are the chapters, each with the screenshots taken in it", () => {
  const take: Take = {
    media: item('r'),
    chapters: [{ at: 0, title: 'Old', shots: [] }],
    shots: [
      { at: 1, media: item('a') },
      { at: 7, media: item('b') },
    ],
  };
  const steps: T.MediaSteps = {
    steps: [
      { at: 0.5, title: 'Click Settings' },
      { at: 6, title: 'Click Save', detail: 'Press Enter' },
    ],
    idle: [],
  };
  const got = chaptersOfSteps(take, steps);
  assert.deepEqual(
    got.map((c) => [c.title, c.detail, c.shots.map((s) => s.id)]),
    [
      ['Click Settings', undefined, ['a']],
      ['Click Save', 'Press Enter', ['b']],
    ],
  );
  // Until they come, or with none, the take's own.
  assert.equal(chaptersOfSteps(take, undefined), take.chapters);
  assert.equal(chaptersOfSteps(take, { steps: [], idle: [] }), take.chapters);
});

test('idle stretches are skipped but for a moment at each end; short ones play', () => {
  const skips = skippable([
    { from: 2, to: 6 },
    { from: 8, to: 9 },
  ]);
  assert.deepEqual(skips, [{ from: 2.5, to: 5.8 }]);
  assert.equal(skipTo(skips, 2.2), undefined);
  assert.equal(skipTo(skips, 3), 5.8);
  assert.equal(skipTo(skips, 5.8), undefined);
  assert.equal(skipTo(skips, 8.5), undefined);
});

test("a claim's recording starts at the start of the step it points into", () => {
  const steps = [{ at: 0 }, { at: 4 }, { at: 9 }];
  assert.equal(stepStart(steps, 6.5), 4);
  assert.equal(stepStart(steps, 9), 9);
  assert.equal(stepStart([], 3), 3);
});

test('two recordings line up by the steps titled alike', () => {
  const before = [{ title: 'Open settings' }, { title: 'Click Tabs' }, { title: 'Resize to 800×600' }];
  const after = [{ title: 'Open settings' }, { title: 'Click “Tabs”' }, { title: 'Scroll down' }, { title: 'Resize to 800×600' }];
  const rows = alignSteps(before, after);
  assert.deepEqual(rows, [{ before: 0, after: 0 }, { before: 1, after: 1 }, { after: 2 }, { before: 2, after: 3 }]);
  // On the after's extra step, the before stays on its last.
  assert.equal(shownStep(rows, 2, 'before'), 1);
  assert.equal(rowOf(rows, 'after', 3), 3);
  // Nothing alike: in order.
  assert.deepEqual(alignSteps([{ title: 'A' }, { title: 'B' }], [{ title: 'C' }]), [
    { before: 0, after: 0 },
    { before: 1, after: undefined },
  ]);
  assert.deepEqual(alignSteps([], []), []);
});

test("a side that isn't playing shows the end of its step", () => {
  const steps = [{ at: 0 }, { at: 4 }];
  assert.equal(stillAt(steps, 0, 10), 3.6);
  assert.equal(stillAt(steps, 1, 10), 9.6);
  assert.equal(stillAt(steps, 1, 0), 4);
});
