// The review's evidence page (components/ReviewEvidence.tsx): what the agent
// says it did, in a sentence, and one tile per piece of proof it attached.
// Everything here is pure, for the tests (evidence.test.ts).
import type * as T from '../../shared/api';
import { recordedFor } from './recording.ts';
import { readableName, type Proof } from './review.ts';
import type { TestReport } from './reviewCase.ts';

// A tile is one piece of proof: a recording or a screenshot (with its
// before, when it's one half of a pair), a test run, the diff, a
// measurement (a note that opens with a number) or a Hatch page.
export type Tile =
  | { kind: 'recording'; key: string; caption: string; media: T.MediaItem; before?: T.MediaItem }
  | { kind: 'screenshot'; key: string; caption: string; media: T.MediaItem; before?: T.MediaItem }
  | { kind: 'tests'; key: string; caption: string; report: TestReport }
  | { kind: 'diff'; key: string; caption: string }
  | { kind: 'measure'; key: string; caption: string; media: T.MediaItem; value: string }
  | { kind: 'page'; key: string; caption: string; page: T.Artifact };

export type TileKind = Tile['kind'];

const ms = (iso: string) => new Date(iso).getTime();

// tilesOf lays the proof out in the order the page shows it: what moves
// first (recordings, pairs before single takes), then pictures, the tests,
// the diff and the numbers, and the pages last. A diff tile is there when
// the work changed anything.
export function tilesOf(input: { proof: Proof; media: readonly T.MediaItem[]; tests: readonly TestReport[]; diff: boolean }): Tile[] {
  const { proof } = input;
  const pairs = proof.pairs ?? [];
  const recordings: Tile[] = [
    ...pairs.filter((p) => p.after.kind === 'recording').map((p): Tile => ({ kind: 'recording', key: `pair:${p.key}`, caption: readableName(p.name), media: p.after, before: p.before })),
    ...proof.recordings.map((r): Tile => ({ kind: 'recording', key: r.media.id, caption: readableName(r.media.name), media: r.media })),
  ];
  const screenshots: Tile[] = [
    ...pairs.filter((p) => p.after.kind !== 'recording').map((p): Tile => ({ kind: 'screenshot', key: `pair:${p.key}`, caption: readableName(p.name), media: p.after, before: p.before })),
    ...proof.screenshots.map((m): Tile => ({ kind: 'screenshot', key: m.id, caption: readableName(m.name), media: m })),
  ];
  const tests = input.tests.map((r): Tile => ({ kind: 'tests', key: r.media.id, caption: readableName(r.media.name), report: r }));
  const diff: Tile[] = input.diff ? [{ kind: 'diff', key: 'diff', caption: '' }] : [];
  const measures = measurementsOf(input.media);
  const pages = proof.pages.map((p): Tile => ({ kind: 'page', key: p.id, caption: p.title, page: p }));
  return [...recordings, ...screenshots, ...tests, ...diff, ...measures, ...pages];
}

// measurementsOf is the notes, saved outside any recording (inside one,
// a note is a step of it), that open with a number: "412 ms → 96 ms cold
// start". The number is the tile; what follows it, its caption.
export function measurementsOf(media: readonly T.MediaItem[]): Tile[] {
  const spans = media.filter((m) => m.kind === 'recording').map((r) => [ms(r.createdAt), ms(r.createdAt) + recordedFor(r.meta) * 1000] as const);
  const during = (m: T.MediaItem) => spans.some(([from, to]) => ms(m.createdAt) >= from && ms(m.createdAt) <= to);
  const out: Tile[] = [];
  for (const m of media) {
    if (m.kind !== 'note' || during(m)) continue;
    const found = measureOf(m.name) ?? measureOf(m.text ?? '');
    if (found) out.push({ kind: 'measure', key: m.id, caption: found.rest || readableName(m.name), media: m, value: found.value });
  }
  return out;
}

const unit = String.raw`(?:%|ms|µs|us|ns|s|sec|min|h|x|×|[KMGT]i?B|B|fps|px|pts?|req/s|rps)`;
const num = String.raw`[~≈<>≤≥±+\-−]?\s?\d[\d.,]*\s?${unit}?`;
const measure = new RegExp(String.raw`^\s*(${num}(?:\s*(?:→|->|to)\s*${num})?)(?=$|[\s:,;—–-])\s*[:,;—–-]?\s*(.*)$`, 's');

// measureOf splits a line that opens with a number (and maybe where it went:
// "1.2 s → 300 ms") into the number and the rest, or undefined.
export function measureOf(text: string): { value: string; rest: string } | undefined {
  const m = measure.exec(text.trim());
  if (!m) return undefined;
  return { value: m[1].trim(), rest: m[2].trim() };
}

// plain is a line of Markdown as text: no emphasis, code ticks, links'
// targets, list bullets or heading marks.
function plain(line: string): string {
  return line
    .replace(/^\s*(?:#{1,6}\s+|[-*+]\s+|\d+[.)]\s+|>\s*)/, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/(\*\*|__|\*|_|`)(.+?)\1/g, '$2')
    .replace(/\s+/g, ' ')
    .trim();
}

// sentenceEnd is where a sentence ends: a full stop, ! or ? then a space,
// not one in a number ("1.2") or an abbreviation's lone capital ("e.g.").
const sentenceEnd = /(?<![A-Z]\.?[a-z]?)[.!?](?=\s+[A-Z0-9“"(`*])/;

// sayOf is what the agent says it did: its summary's first sentence, large,
// and at most the rest of that paragraph, quieter. A summary of one long
// sentence is all headline.
export function sayOf(summary: string): { head: string; detail?: string } {
  const paragraphs = summary
    .split(/\n\s*\n/)
    .map((p) => p.split('\n').map(plain).filter(Boolean).join(' '))
    .filter(Boolean);
  const first = paragraphs[0] ?? '';
  const end = first.search(sentenceEnd);
  const head = end >= 0 ? first.slice(0, end + 1) : first;
  const rest = (end >= 0 ? first.slice(end + 1).trim() : '') || paragraphs[1] || '';
  return rest ? { head, detail: rest } : { head };
}

// saidOf is what the review opens on: the headline the daemon made once
// for the work (a title, one sentence and at most a few bullets), or, until
// there is one, what the agent says it did (sayOf).
export function saidOf(headline: T.ReviewHeadline | undefined, summary: string): { head: string; detail?: string; bullets?: string[] } {
  const title = headline?.title.trim();
  if (!title) return sayOf(summary);
  const detail = headline?.description.trim();
  const bullets = (headline?.bullets ?? []).map((b) => b.trim()).filter(Boolean);
  return { head: title, ...(detail ? { detail } : {}), ...(bullets.length ? { bullets } : {}) };
}

// saidSince is what the review opens on for work that came back from a Send
// back, the user's request made at since (T.ReviewRound): a headline written
// after it (the agent's or the lead's, PUT .../headline) says what changed
// and is shown whole; an older one keeps its title, but its description and
// bullets are of the work before the request, so the agent's new summary
// stands in their place. Without since it is saidOf. updated says the words
// are from after the request.
export function saidSince(headline: T.ReviewHeadline | undefined, summary: string, since?: string): { said: ReturnType<typeof saidOf>; updated: boolean } {
  if (!since) return { said: saidOf(headline, summary), updated: false };
  if (!headline?.title.trim() || isAfter(headline.at, since)) return { said: saidOf(headline, summary), updated: true };
  const now = sayOf(summary).head;
  return { said: { head: headline.title.trim(), ...(now ? { detail: now } : {}) }, updated: true };
}

// isAfter is whether the time at is later than since, both ISO strings.
export const isAfter = (at: string | undefined, since: string | undefined) => !!at && !!since && ms(at) > ms(since);

// A diff's size and a few of its lines, for the diff's tile.
export interface DiffGlance {
  files: number;
  insertions: number;
  deletions: number;
  // path is the file the lines are from.
  path?: string;
  lines: { sign: '+' | '-' | ' '; text: string }[];
}

// diffGlance counts a git diff and takes its first few changed lines (and
// the context between them), from the first file that has any.
export function diffGlance(diff: string, max = 5): DiffGlance {
  const out: DiffGlance = { files: 0, insertions: 0, deletions: 0, lines: [] };
  let path: string | undefined;
  let taking = false;
  for (const line of diff.split('\n')) {
    if (line.startsWith('diff --git ')) {
      out.files++;
      path = /^diff --git a\/.+? b\/(.+)$/.exec(line)?.[1];
      taking = out.lines.length === 0;
      continue;
    }
    if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('index ') || line.startsWith('@@')) continue;
    const sign = line[0];
    if (sign === '+') out.insertions++;
    if (sign === '-') out.deletions++;
    if (!taking || out.lines.length >= max) continue;
    if (sign === '+' || sign === '-' || (sign === ' ' && out.lines.length > 0)) {
      if (!out.path) out.path = path;
      out.lines.push({ sign, text: line.slice(1) });
    }
  }
  return out;
}

// testExcerpt is what a test run's tile quotes from its report's text: the
// lines that failed, or else its last lines, the summary most runners end on.
export function testExcerpt(text: string | undefined, max = 3): string[] {
  const lines = (text ?? '')
    .split('\n')
    .map((l) => l.trimEnd())
    .filter((l) => l.trim());
  const failed = lines.filter((l) => /\b(?:FAIL|FAILED|failed|failing)\b|✗|✘|✕/.test(l));
  return (failed.length ? failed : lines).slice(failed.length ? 0 : -max).slice(0, max);
}
