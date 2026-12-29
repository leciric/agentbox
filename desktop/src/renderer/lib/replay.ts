// An agent's run played back (components/replay): the index the daemon reads
// out of what it already keeps (internal/timeline/replay.go), laid along a
// track the playhead moves over, and what there is to show at each point.
//
// The track is the clock with the waiting taken out. An agent waits for a
// long command, for its user, overnight for a review; nothing is seen to
// happen meanwhile, so any stretch with nothing in it takes at most idleCap
// of the track. A recording is the exception: something does happen all
// through it, except where its own screen stood still (its cuts).
//
// Every time here is in milliseconds: at is on the run's clock, from its
// start, and x is on the track.
import { useSyncExternalStore } from 'react';
import type * as T from '../../shared/api';
import { recordedFor, videoAt } from './recording.ts';

export const idleCap = 4_000;

// How fast it plays, in times the track's own pace. A recording plays no
// faster than maxVideoSpeed whatever the speed: past it nobody can follow it.
export const speeds = [1, 2, 5, 10, 30, 60] as const;
export type Speed = (typeof speeds)[number];
export const defaultSpeed: Speed = 10;
export const maxVideoSpeed = 4;

export type Shot = { media: T.MediaItem; from: number; to: number; video: boolean };
export type Track = { stops: number[]; places: number[]; length: number };

// shotsOf is the run's pictures by its own clock: from is when each was
// taken or started, to when a recording ended.
export function shotsOf(run: Pick<T.Replay, 'start' | 'media'>): Shot[] {
  const start = new Date(run.start).getTime();
  return run.media.map((media) => {
    const from = Math.max(0, new Date(media.createdAt).getTime() - start);
    const video = media.kind === 'recording';
    return { media, from, to: from + (video ? recordedFor(media.meta) * 1000 : 0), video };
  });
}

// trackOf lays a run along its track.
export function trackOf(run: Pick<T.Replay, 'start' | 'end' | 'times'>, shots: Shot[]): Track {
  const videos = shots.filter((s) => s.video && s.to > s.from);
  const still: { from: number; to: number }[] = [];
  const points = new Set<number>([0, new Date(run.end).getTime() - new Date(run.start).getTime(), ...run.times]);
  for (const s of shots) points.add(s.from);
  for (const v of videos) {
    points.add(v.to);
    for (const c of v.media.meta?.cuts ?? []) {
      const cut = { from: v.from + c.from * 1000, to: Math.min(v.to, v.from + c.to * 1000) };
      still.push(cut);
      points.add(cut.from).add(cut.to);
    }
  }
  const stops = [...points].filter((p) => p >= 0).sort((a, b) => a - b);
  const within = (list: { from: number; to: number }[], a: number, b: number) => list.some((s) => s.from <= a && b <= s.to);
  const places = [0];
  for (let i = 1; i < stops.length; i++) {
    const a = stops[i - 1]!;
    const b = stops[i]!;
    const moving = within(videos, a, b) && !within(still, a, b);
    places.push(places[i - 1]! + (moving ? b - a : Math.min(idleCap, b - a)));
  }
  return { stops, places, length: places[places.length - 1]! };
}

// lastAt is the last index of list, which is in order, whose value is at
// most v; -1 before the first.
export function lastAt(list: readonly number[], v: number): number {
  let lo = -1;
  let hi = list.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (list[mid]! <= v) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

function between(from: readonly number[], to: readonly number[], v: number): number {
  const i = Math.max(0, lastAt(from, v));
  if (i >= from.length - 1) return to[to.length - 1] ?? 0;
  const span = from[i + 1]! - from[i]!;
  return to[i]! + ((to[i + 1]! - to[i]!) * Math.max(0, v - from[i]!)) / span;
}

// clockAt is the time at point x of the track, and placeOf where a time is.
export const clockAt = (track: Track, x: number) => between(track.places, track.stops, x);
export const placeOf = (track: Track, at: number) => between(track.stops, track.places, at);

// skippedBefore is how much waiting was taken out ahead of point x.
export const skippedBefore = (track: Track, x: number) => Math.max(0, clockAt(track, x) - x);

const said = new Set(['message', 'task', 'question', 'lifecycle']);

// lately has, for each moment, the last thing said and the last thing done by
// then, itself included; -1 for none yet. A message can be thousands of
// moments back, on a page nothing else needs, so it is known without looking.
export function lately(kinds: readonly string[]): { said: Int32Array; done: Int32Array } {
  const out = { said: new Int32Array(kinds.length), done: new Int32Array(kinds.length) };
  let s = -1;
  let d = -1;
  kinds.forEach((kind, i) => {
    if (said.has(kind)) s = i;
    else d = i;
    out.said[i] = s;
    out.done[i] = d;
  });
  return out;
}

// spokenAt is the question or answer that is the last thing said by at, when
// it came after the chat's own last message, said at since.
export function spokenAt(marks: readonly T.ReplayMark[], at: number, since: number): T.ReplayMark | undefined {
  let found: T.ReplayMark | undefined;
  for (const m of marks) {
    if (m.at > at) break;
    if (m.text && (m.kind === 'question' || m.kind === 'answer') && m.at >= since) found = m;
  }
  return found;
}

export type FileSoFar = { path: string; added: number; removed: number };

// filesAt is the files changed by the first upTo+1 changes, the last one
// touched first.
export function filesAt(run: Pick<T.Replay, 'files' | 'changes'>, upTo: number): FileSoFar[] {
  const now = new Map<number, T.ReplayChange>();
  for (let i = 0; i <= upTo && i < run.changes.length; i++) {
    const c = run.changes[i]!;
    now.delete(c.file); // so that the last one touched is the last one in
    if (!c.gone) now.set(c.file, c);
  }
  return [...now.values()].reverse().map((c) => ({ path: run.files[c.file] ?? '', added: c.added ?? 0, removed: c.removed ?? 0 }));
}

// shotAt is the picture to show at a time: a recording running then, the
// latest one taken by then, or, before any was, the first.
export function shotAt(shots: readonly Shot[], at: number): { shot: Shot; offset: number; when: 'now' | 'before' | 'later' } | undefined {
  let latest: Shot | undefined;
  for (const s of shots) {
    if (s.from > at) break;
    if (s.video && at <= s.to) return { shot: s, offset: videoAt(s.media.meta, (at - s.from) / 1000), when: 'now' };
    latest = s;
  }
  // One that ended is shown as it ended.
  if (latest) return { shot: latest, offset: latest.video ? (latest.media.meta?.duration ?? 0) : 0, when: 'before' };
  return shots[0] && { shot: shots[0], offset: 0, when: 'later' };
}

export type Bar = { kind: string; count: number };

// barsOf is how much happened in each of n equal slices of the track, and
// what most of it was: what the scrubber draws, however long the run is.
export function barsOf(track: Track, run: Pick<T.Replay, 'times' | 'kinds'>, n: number): (Bar | undefined)[] {
  const slices: Map<string, number>[] = Array.from({ length: n }, () => new Map());
  run.times.forEach((at, i) => {
    const slice = slices[Math.min(n - 1, Math.floor((placeOf(track, at) / (track.length || 1)) * n))]!;
    const kind = run.kinds[i]!;
    slice.set(kind, (slice.get(kind) ?? 0) + 1);
  });
  return slices.map((slice) => {
    let most: Bar | undefined;
    let count = 0;
    for (const [kind, c] of slice) {
      count += c;
      if (!most || c > most.count) most = { kind, count: c };
    }
    return most && { kind: most.kind, count };
  });
}

export const markKinds = ['turn', 'commit', 'failed', 'question', 'answer', 'pr'] as const;
export type MarkKind = (typeof markKinds)[number];

export type PlacedMark = { mark: T.ReplayMark; x: number };

export const placeMarks = (track: Track, marks: readonly T.ReplayMark[]): PlacedMark[] => marks.map((mark) => ({ mark, x: placeOf(track, mark.at) }));

// nextMark is the mark after point x, or before it; a little before, so that
// going back while it plays doesn't land on the mark just passed.
export function nextMark(marks: readonly PlacedMark[], x: number, by: 1 | -1): PlacedMark | undefined {
  return by > 0 ? marks.find((m) => m.x > x + 1) : marks.findLast((m) => m.x < x - 500);
}

// stepBy is where the moment before or after point x is.
export function stepBy(track: Track, times: readonly number[], x: number, by: 1 | -1): number {
  const at = clockAt(track, x);
  let i = lastAt(times, at + 0.5);
  if (by > 0) {
    for (i++; i < times.length; i++) if (placeOf(track, times[i]!) > x + 0.5) return placeOf(track, times[i]!);
    return track.length;
  }
  for (; i >= 0; i--) if (placeOf(track, times[i]!) < x - 0.5) return placeOf(track, times[i]!);
  return 0;
}

// advance is the playhead dt milliseconds on: at speed, or slower while a
// recording is what there is to watch.
export function advance(track: Track, shots: readonly Shot[], x: number, dt: number, speed: number): number {
  const now = shotAt(shots, clockAt(track, x));
  const pace = now?.when === 'now' ? Math.min(speed, maxVideoSpeed) : speed;
  return Math.min(track.length, x + dt * pace);
}

// Opening a replay: an agent's menu, a past agent's page and the Timeline
// panel all ask for it, and App's ReplayHost shows it.
// onLeave closes what it was opened over, when it goes to the agent's chat.
export type ReplayOf = { ref: string; title: string; past: boolean; onLeave?: () => void };
let opened: ReplayOf | null = null;
const listeners = new Set<() => void>();

export function openReplay(of: ReplayOf | null): void {
  opened = of;
  for (const fn of listeners) fn();
}

export function useOpenedReplay(): ReplayOf | null {
  return useSyncExternalStore(
    (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    () => opened,
  );
}
