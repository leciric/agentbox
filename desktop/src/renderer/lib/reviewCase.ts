// The review's case (components/ReviewCase.tsx): one rail beside the stage
// with what the agent was asked, what it reported, its evidence and the
// machines' checks, and what it left open. Each row of the rail is a stop:
// picking one puts it on the stage, and ↑ ↓ walk them in the rail's order.
import type * as T from '../../shared/api';

// A stop is what the stage shows: the agent's media (the proof), its diff,
// its pull request's description, or one of the checks: CI, the test
// reports it kept, the finish review and the adversarial review.
export type Stop = 'proof' | 'diff' | 'pr' | 'ci' | 'tests' | 'finish' | 'adversarial';

// What the case has, which decides the stops the rail offers.
export interface CaseParts {
  media: boolean;
  diff: boolean;
  pr: boolean;
  ci: boolean;
  tests: boolean;
  finish: boolean;
  adversarial: boolean;
}

// stopsOf is the stops in the rail's order: the evidence (media, then the
// changes and the pull request), then the checks. The media is always a
// stop, even with none, where the stage says so.
export function stopsOf(parts: CaseParts): Stop[] {
  const all: [Stop, boolean][] = [
    ['proof', true],
    ['diff', parts.diff],
    ['pr', parts.pr],
    ['ci', parts.ci],
    ['tests', parts.tests],
    ['finish', parts.finish],
    ['adversarial', parts.adversarial],
  ];
  return all.filter(([, on]) => on).map(([s]) => s);
}

// stepStop is the stop by places from at, stopping at either end; from a
// stop that isn't offered, the first.
export function stepStop(stops: readonly Stop[], at: Stop, by: number): Stop {
  const i = stops.indexOf(at);
  if (i < 0) return stops[0] ?? 'proof';
  return stops[Math.min(stops.length - 1, Math.max(0, i + by))];
}

// openingStop is the stop the review opens on: the media when there is any,
// else the diff (work with nothing to look at still has code to read),
// else the media, which says there's none. Until the media has loaded it
// is the media; a stop picked by hand always wins while it's offered.
export function openingStop(stops: readonly Stop[], picked: Stop | undefined, hasMedia: boolean, loaded: boolean): Stop {
  if (picked && stops.includes(picked)) return picked;
  if (!loaded || hasMedia) return 'proof';
  return stops.includes('diff') ? 'diff' : 'proof';
}

// A test report is a file the agent kept with its counts (`agentbox media
// add junit.xml` reads them into meta.tests).
export interface TestReport {
  media: T.MediaItem;
  tests: T.TestCounts;
}

// testReports is an agent's test reports, the newest first.
export function testReports(media: readonly T.MediaItem[]): TestReport[] {
  return media
    .filter((m) => !!m.meta.tests)
    .map((m) => ({ media: m, tests: m.meta.tests as T.TestCounts }))
    .sort((a, b) => new Date(b.media.createdAt).getTime() - new Date(a.media.createdAt).getTime());
}

// testTotals is the counts of reports added up.
export function testTotals(reports: readonly TestReport[]): T.TestCounts {
  return reports.reduce((sum, r) => ({ passed: sum.passed + r.tests.passed, failed: sum.failed + r.tests.failed, skipped: sum.skipped + r.tests.skipped }), { passed: 0, failed: 0, skipped: 0 });
}

// A run's state, as the case shows it: passed, failed, still running, or
// skipped (skipped and neutral runs, which neither pass nor block).
export type RunState = 'passed' | 'failed' | 'running' | 'skipped';

export function runState(run: T.PullCheck): RunState {
  if (run.status !== 'completed') return 'running';
  if (run.conclusion === 'success') return 'passed';
  if (run.conclusion === 'skipped' || run.conclusion === 'neutral') return 'skipped';
  return 'failed';
}

// ciCounts is how many of a pull request's check runs are in each state.
export function ciCounts(runs: readonly T.PullCheck[]): Record<RunState, number> {
  const counts: Record<RunState, number> = { passed: 0, failed: 0, running: 0, skipped: 0 };
  for (const r of runs) counts[runState(r)]++;
  return counts;
}

// byState orders runs the way the stage lists them: what failed first, then
// what's running, then what passed, then what was skipped, by name in each.
export function byState(runs: readonly T.PullCheck[]): T.PullCheck[] {
  const rank: Record<RunState, number> = { failed: 0, running: 1, passed: 2, skipped: 3 };
  return [...runs].sort((a, b) => rank[runState(a)] - rank[runState(b)] || a.name.localeCompare(b.name));
}

// A tone is how a check's row colours its value: good, needing a look, bad,
// or nothing to say.
export type Tone = 'ok' | 'warn' | 'bad' | 'none';

// finishTone is the finish review's verdict as a tone.
export function finishTone(review: T.AgentReview): Tone {
  if (review.verdict === 'pass') return 'ok';
  if (review.verdict === 'problems') return review.sentBack ? 'warn' : 'bad';
  return 'none';
}

// adversarialTone is the adversarial review's verdict as a tone.
export function adversarialTone(review: T.AdversarialReview): Tone {
  if (review.verdict === 'ok') return 'ok';
  if (review.verdict === 'concerns') return 'warn';
  if (review.verdict === 'fail') return review.sentBack ? 'warn' : 'bad';
  return 'none';
}

// findingsFirst is an adversarial review's findings with the diff check's
// first (a test deleted, a golden file rewritten: facts, not opinions), then
// the reviewer's, each by severity.
export function findingsFirst(review: T.AdversarialReview): { finding: T.AdversarialFinding; check: boolean }[] {
  const rank = (s: string) => (s === 'high' ? 0 : s === 'medium' ? 1 : s === 'low' ? 2 : 3);
  const sorted = (list: readonly T.AdversarialFinding[] | undefined) => [...(list ?? [])].sort((a, b) => rank(a.severity) - rank(b.severity));
  return [...sorted(review.checks).map((finding) => ({ finding, check: true })), ...sorted(review.findings).map((finding) => ({ finding, check: false }))];
}
