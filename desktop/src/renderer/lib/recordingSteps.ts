// Recordings that cut themselves (L2 of the Case Review): the daemon cuts
// each recording into steps and finds where its screen stands still, once
// (internal/daemon/media_steps.go, GET /v1/media/{id}/steps). These put its
// answer to use: the steps as the review's chapters, the idle stretches the
// player skips, the step a claim starts at, and two recordings lined up
// step by step to compare.
import type * as T from '../../shared/api';
import type { Chapter, Take } from './review';

// chaptersOfSteps is a take's chapters from the daemon's steps, each with
// the screenshots taken during it; without any (not loaded yet, or an older
// daemon), the take's own, from its notes and screenshots.
export function chaptersOfSteps(take: Take, steps: T.MediaSteps | undefined): Chapter[] {
  if (!steps?.steps.length) return take.chapters;
  const chapters: Chapter[] = steps.steps.map((s) => ({
    at: s.at,
    title: s.title,
    detail: s.detail || undefined,
    shots: [],
  }));
  // Each screenshot belongs to the step it was taken in; one taken before
  // the first, to the first.
  for (const shot of take.shots ?? []) {
    const i = chapters.findLastIndex((x) => x.at <= shot.at + 0.05);
    chapters[Math.max(0, i)].shots.push(shot.media);
  }
  return chapters;
}

// An idle stretch plays its first idleLead seconds, so the stillness reads
// as a pause, and its last idleTail, so what comes next doesn't start
// mid-move; what's between is skipped. One shorter than idleSkipMin isn't
// worth the jump.
export const idleLead = 0.5;
export const idleTail = 0.2;
export const idleSkipMin = 1.5;

// skippable is the part of each idle stretch the player skips.
export function skippable(idle: readonly T.MediaSpan[] | undefined): T.MediaSpan[] {
  return (idle ?? []).filter((s) => s.to - s.from >= idleSkipMin).map((s) => ({ from: s.from + idleLead, to: s.to - idleTail }));
}

// skipTo is where a player at t jumps to, past the idle stretch it is in,
// or undefined when it isn't in one.
export function skipTo(skips: readonly T.MediaSpan[], t: number): number | undefined {
  const s = skips.find((x) => t >= x.from && t < x.to - 0.05);
  return s?.to;
}

// stepStart is where a recording starts for a claim that points at its
// second at: the start of the step it is in, so the step plays whole.
export function stepStart(chapters: readonly Pick<Chapter, 'at'>[], at: number): number {
  const i = chapters.findLastIndex((c) => c.at <= at + 0.05);
  return i < 0 ? at : chapters[i].at;
}

// A row of a comparison by step: the before's step and the after's that
// line up, either missing where one recording has a step the other hasn't.
export interface StepRow {
  before?: number;
  after?: number;
}

const key = (title: string) =>
  title
    .toLowerCase()
    .replace(/[“”"'‘’]/g, '')
    .replace(/\s+/g, ' ')
    .trim();

// alignSteps lines two recordings' steps up: the longest run of steps
// titled alike, in order, share rows, and the steps between them have
// rows of their own. Two walkthroughs of the same thing are mostly titled
// alike (the same clicks, the same notes); when none are, they are paired
// in order.
export function alignSteps(before: readonly { title: string }[], after: readonly { title: string }[]): StepRow[] {
  const n = before.length;
  const m = after.length;
  if (!n && !m) return [];
  // lcs[i][j] is the longest common run of before[i:] and after[j:].
  const lcs = Array.from({ length: n + 1 }, () => Array.from({ length: m + 1 }, () => 0));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i][j] = key(before[i].title) === key(after[j].title) ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }
  if (lcs[0][0] === 0) {
    return Array.from({ length: Math.max(n, m) }, (_, i) => ({
      before: i < n ? i : undefined,
      after: i < m ? i : undefined,
    }));
  }
  const rows: StepRow[] = [];
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && key(before[i].title) === key(after[j].title)) {
      rows.push({ before: i++, after: j++ });
    } else if (j >= m || (i < n && lcs[i + 1][j] >= lcs[i][j + 1])) {
      rows.push({ before: i++ });
    } else {
      rows.push({ after: j++ });
    }
  }
  return rows;
}

// shownStep is the step a side shows on a row: its own, or, on a row it
// has no step on, the last it had before (the first, before any).
export function shownStep(rows: readonly StepRow[], row: number, side: 'before' | 'after'): number | undefined {
  for (let r = Math.min(row, rows.length - 1); r >= 0; r--) {
    const s = rows[r][side];
    if (s !== undefined) return s;
  }
  return rows.find((r) => r[side] !== undefined)?.[side];
}

// rowOf is the row a side's step is on.
export function rowOf(rows: readonly StepRow[], side: 'before' | 'after', step: number): number {
  return Math.max(
    0,
    rows.findIndex((r) => r[side] === step),
  );
}

// stillAt is the moment of a step a side that isn't playing shows: the end
// of the step, where what it did has happened, just before the next starts.
export function stillAt(chapters: readonly Pick<Chapter, 'at'>[], step: number, length: number): number {
  const start = chapters[step]?.at ?? 0;
  const end = chapters[step + 1]?.at ?? length;
  if (!(end > start)) return start;
  return Math.max(start, end - Math.min(0.4, (end - start) / 2));
}
