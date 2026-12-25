import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import * as R from './replay.ts';

const start = '2026-12-24T09:00:00.000Z';
const iso = (ms: number) => new Date(new Date(start).getTime() + ms).toISOString();
const media = (id: string, at: number, meta: T.MediaMeta = {}): T.MediaItem => ({ id, kind: meta.duration ? 'recording' : 'screenshot', name: id, createdAt: iso(at), meta }) as T.MediaItem;
const min = 60_000;

test('waiting is taken out, and a recording is not', () => {
  const run = { start, end: iso(100 * min), times: [0, 2_000, 60 * min], media: [media('rec', 70 * min, { duration: 20, recorded: 60, cuts: [{ from: 10, to: 50 }] })] };
  const shots = R.shotsOf(run);
  const track = R.trackOf(run, shots);
  // 2 s as they were, three waits of 4 s, 10 s of video, its cut as a wait, 10 s more, and the wait to the end.
  assert.equal(track.length, 2_000 + 4_000 + 4_000 + 10_000 + 4_000 + 10_000 + 4_000);
  assert.equal(R.placeOf(track, 60 * min), 6_000);
  assert.equal(R.clockAt(track, 6_000), 60 * min);
  assert.equal(R.clockAt(track, 10_000), 70 * min);
  for (const at of [0, 1_000, 30 * min, 70 * min + 5_000, 100 * min]) assert.ok(Math.abs(R.clockAt(track, R.placeOf(track, at)) - at) < 1);
  assert.equal(R.skippedBefore(track, 6_000), 60 * min - 6_000);
});

test('an empty run has a track of no length', () => {
  const track = R.trackOf({ start, end: start, times: [] }, []);
  assert.equal(track.length, 0);
  assert.equal(R.clockAt(track, 5), 0);
  assert.equal(R.placeOf(track, 5), 0);
  assert.equal(R.stepBy(track, [], 0, 1), 0);
  assert.equal(R.shotAt([], 0), undefined);
});

test('lastAt finds the moment under the playhead', () => {
  assert.deepEqual([-1, 0, 4, 5, 99].map((v) => R.lastAt([0, 5, 5, 9], v)), [-1, 0, 0, 2, 3]);
  assert.equal(R.lastAt([], 3), -1);
});

test('lately has the last thing said and done by each moment', () => {
  const l = R.lately(['task', 'read', 'message', 'run', 'edit', 'question']);
  assert.deepEqual([...l.said], [0, 0, 2, 2, 2, 5]);
  assert.deepEqual([...l.done], [-1, 1, 1, 3, 4, 4]);
});

test('files are as they were at a moment, the last one touched first', () => {
  const run = { files: ['a', 'b'], changes: [{ at: 1, file: 0, added: 2 }, { at: 2, file: 1, added: 1 }, { at: 3, file: 0, added: 5, removed: 1 }, { at: 4, file: 1, gone: true }] };
  assert.deepEqual(R.filesAt(run, -1), []);
  assert.deepEqual(R.filesAt(run, 1).map((f) => f.path), ['b', 'a']);
  assert.deepEqual(R.filesAt(run, 2), [{ path: 'a', added: 5, removed: 1 }, { path: 'b', added: 1, removed: 0 }]);
  assert.deepEqual(R.filesAt(run, 3).map((f) => f.path), ['a']);
});

test('the picture is the recording running, else the latest, else the first', () => {
  const shots = R.shotsOf({ start, media: [media('one', 1_000), media('rec', 5_000, { duration: 10 }), media('two', 8_000)] });
  assert.deepEqual([0, 2_000, 6_000, 9_000, 20_000].map((at) => {
    const s = R.shotAt(shots, at)!;
    return `${s.shot.media.id} ${s.when} ${s.offset}`;
  }), ['one later 0', 'one before 0', 'rec now 1', 'rec now 4', 'two before 0']);
});

test('a question is shown until the agent speaks again', () => {
  const marks = [{ kind: 'question', at: 10, title: 'q', text: 'q' }, { kind: 'failed', at: 11, title: 'x' }, { kind: 'answer', at: 20, title: 'a', text: 'a' }];
  assert.equal(R.spokenAt(marks, 9, 0), undefined);
  assert.equal(R.spokenAt(marks, 12, 0)?.kind, 'question');
  assert.equal(R.spokenAt(marks, 30, 0)?.kind, 'answer');
  assert.equal(R.spokenAt(marks, 30, 25), undefined);
});

test('jumping and stepping always move, moments at one time included', () => {
  const run = { start, end: iso(30_000), times: [0, 3_000, 3_000, 6_000], media: [] };
  const track = R.trackOf(run, []);
  assert.equal(R.stepBy(track, run.times, 0, 1), 3_000);
  assert.equal(R.stepBy(track, run.times, 3_000, 1), 6_000);
  assert.equal(R.stepBy(track, run.times, 6_000, -1), 3_000);
  assert.equal(R.stepBy(track, run.times, 3_000, -1), 0);
  assert.equal(R.stepBy(track, run.times, 6_000, 1), track.length);
  const marks = R.placeMarks(track, [{ kind: 'turn', at: 0, title: '' }, { kind: 'commit', at: 3_000, title: '' }]);
  assert.equal(R.nextMark(marks, 0, 1)?.mark.kind, 'commit');
  assert.equal(R.nextMark(marks, 3_100, -1)?.mark.kind, 'turn');
  assert.equal(R.nextMark(marks, 3_000, 1), undefined);
});

test('a recording slows the playhead down', () => {
  const run = { start, end: iso(60_000), times: [0], media: [media('rec', 0, { duration: 10 })] };
  const shots = R.shotsOf(run);
  const track = R.trackOf(run, shots);
  assert.equal(R.advance(track, shots, 0, 100, 60), 100 * R.maxVideoSpeed);
  assert.equal(R.advance(track, shots, 12_000, 10, 60), 12_600);
  assert.equal(R.advance(track, shots, 12_000, 100_000, 60), track.length);
});

test('a run of 7,000 moments is laid out and drawn within a frame or two', () => {
  const times = Array.from({ length: 7_000 }, (_, i) => i * 3_700);
  const kinds = times.map((_, i) => (i % 10 ? 'run' : 'message'));
  const run = { start, end: iso(7_000 * 3_700), times, kinds };
  const began = performance.now();
  const track = R.trackOf(run, []);
  const bars = R.barsOf(track, run, 240);
  assert.ok(performance.now() - began < 200);
  assert.equal(bars.reduce((n, b) => n + (b?.count ?? 0), 0), 7_000);
  assert.equal(bars[0]?.kind, 'run');
});
