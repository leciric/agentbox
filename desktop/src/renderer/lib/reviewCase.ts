// The review's case (components/ReviewCase.tsx): one rail beside the stage
// with what the agent was asked, what it claims, its evidence and the
// machines' checks, and what it left open. Each row of the rail is a stop:
// picking one puts it on the stage, and ↑ ↓ walk them in the rail's order,
// one walk through the claims, the changes and the checks (M2 of the Case
// Review).
import type * as T from '../../shared/api';
import type { Pair } from '../../shared/pairs';
import type { Proof } from './review';

// A stop is what the stage shows: what changed since the user's verdict, on
// work that came back from a Send back (L3), a claim and its proof, the agent's other
// media (what no claim points at), its diff, its pull request's
// description, or one of the checks: CI, the test reports it kept, the
// finish review and the adversarial review.
export type ClaimStop = `claim:${string}`;
export type Stop = ClaimStop | 'round' | 'proof' | 'diff' | 'pr' | 'ci' | 'tests' | 'finish' | 'adversarial';

export const claimStop = (id: string): ClaimStop => `claim:${id}`;
export const isClaimStop = (s: Stop): s is ClaimStop => s.startsWith('claim:');
export const claimIdOf = (s: Stop): string | undefined => (isClaimStop(s) ? s.slice('claim:'.length) : undefined);

// What the case has, which decides the stops the rail offers.
export interface CaseParts {
  media: boolean;
  diff: boolean;
  pr: boolean;
  ci: boolean;
  tests: boolean;
  finish: boolean;
  adversarial: boolean;
  // claims are the case's claims' IDs, in its order.
  claims?: readonly string[];
  // round is the work having come back from a Send back (T.ReviewRound).
  round?: boolean;
}

// stopsOf is the stops in the rail's order: what changed since the verdict,
// on round two, then the claims, then the evidence
// no claim points at (media, then the changes and the pull request), then
// the checks. The media is a stop whenever there is any, and with no claims
// always, where the stage says there's none.
export function stopsOf(parts: CaseParts): Stop[] {
  const claims = parts.claims ?? [];
  const all: [Stop, boolean][] = [
    ['round', !!parts.round],
    ...claims.map((id): [Stop, boolean] => [claimStop(id), true]),
    ['proof', parts.media || claims.length === 0],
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

// openingStop is the stop the review opens on. Work back from a Send back
// opens on what changed since (round). With claims, the first that
// needs you: failed, then only said, then shown, unmarked; a case whose
// every claim is checked (or marked) opens on its first, ready for a run of
// Y. Without, the media when there is any, else the diff (work with nothing
// to look at still has code to read), else the media, which says there's
// none. Until the case and the media have loaded it is the media; a stop
// picked by hand always wins while it's offered.
export function openingStop(stops: readonly Stop[], picked: Stop | undefined, hasMedia: boolean, loaded: boolean, claims: readonly T.CaseClaim[] = []): Stop {
  if (picked && stops.includes(picked)) return picked;
  if (stops.includes('round')) return 'round';
  if (claims.length) {
    const open = claims.filter((c) => !c.mark);
    const first = (status: string) => open.find((c) => c.status === status);
    const c = first('failed') ?? first('said') ?? first('shown') ?? claims[0];
    return claimStop(c.id);
  }
  if (!loaded || hasMedia) return 'proof';
  return stops.includes('diff') ? 'diff' : 'proof';
}

// claimProof is the part of the proof a claim points at: the pairs either
// half of which it names, and its recordings, screenshots and pages. at is
// where in a recording it starts, the first evidence's that says, and
// atMedia that recording (the review starts it at the step at is in); focus is
// the region of each picture that shows it, by media ID, where the agent
// named one (--focus) or the reviewer did.
export function claimProof(proof: Proof, claim: Pick<T.CaseClaim, 'evidence'>): { proof: Proof; at?: number; atMedia?: string; focus: Record<string, T.CaseRect> } {
  const ids = new Set((claim.evidence ?? []).map((e) => e.media));
  const timed = (claim.evidence ?? []).find((e) => e.at !== undefined && e.at !== null);
  const at = timed?.at;
  const focus: Record<string, T.CaseRect> = {};
  for (const e of claim.evidence ?? []) if (e.region && !focus[e.media]) focus[e.media] = e.region;
  return {
    focus,
    proof: {
      pairs: (proof.pairs ?? []).filter((p: Pair) => ids.has(p.before.id) || ids.has(p.after.id)),
      recordings: proof.recordings.filter((r) => ids.has(r.media.id)),
      screenshots: proof.screenshots.filter((m) => ids.has(m.id)),
      pages: proof.pages.filter((p) => ids.has(p.id)),
    },
    at: at ?? undefined,
    atMedia: timed?.media,
  };
}

// otherProof is the proof no claim points at: "Other evidence", under the
// claims.
export function otherProof(proof: Proof, claims: readonly Pick<T.CaseClaim, 'evidence'>[]): Proof {
  const ids = new Set(claims.flatMap((c) => (c.evidence ?? []).map((e) => e.media)));
  return {
    pairs: (proof.pairs ?? []).filter((p) => !ids.has(p.before.id) && !ids.has(p.after.id)),
    recordings: proof.recordings.filter((r) => !ids.has(r.media.id)),
    screenshots: proof.screenshots.filter((m) => !ids.has(m.id)),
    pages: proof.pages.filter((p) => !ids.has(p.id)),
  };
}

export const proofCount = (p: Proof) => (p.pairs?.length ?? 0) + p.recordings.length + p.screenshots.length + p.pages.length;

// A claim's standing, as the rail shows it: the user's mark when there is
// one, else how we know.
export type Standing = 'yes' | 'no' | 'checked' | 'shown' | 'said' | 'failed';

export function standingOf(c: Pick<T.CaseClaim, 'mark' | 'status'>): Standing {
  if (c.mark === 'y') return 'yes';
  if (c.mark === 'n') return 'no';
  return c.status === 'checked' || c.status === 'shown' || c.status === 'failed' ? c.status : 'said';
}

// The verdict the marks point to (S5's one primary, worked out, M2): with a
// claim marked wrong or a note waiting to go, Send back; otherwise Merge,
// saying how many claims weren't marked, so skipping is a visible choice.
export function marksVerdict(claims: readonly Pick<T.CaseClaim, 'mark'>[], drafts: number): { sendBack: boolean; unmarked: number; wrong: number } {
  const wrong = claims.filter((c) => c.mark === 'n').length;
  return { sendBack: wrong > 0 || drafts > 0, unmarked: claims.filter((c) => !c.mark).length, wrong };
}

// withMark is the case with a claim's mark changed, as it's shown before the
// daemon answers.
export function withMark(c: T.ReviewCase, claim: string, mark: string): T.ReviewCase {
  return { ...c, claims: c.claims.map((x) => (x.id === claim ? { ...x, mark: mark || undefined } : x)) };
}

// queueOrder is the To review list sorted by what needs you (M4): what needs
// a look first (a failed check, a concern, a gap, a claim only said), then
// what looks ready, newest first in each; work with no case at a glance
// (not finished, or an older daemon) last of what needs a look, as it can't
// be said to be ready.
export function needsLook(item: Pick<T.ReviewItem, 'case'>): boolean {
  return !item.case || item.case.suggest !== 'merge';
}

export function queueGroups<W extends { item: Pick<T.ReviewItem, 'case' | 'finishedAt'> }>(items: readonly W[]): { look: W[]; ready: W[] } {
  const newest = (a: W, b: W) => new Date(b.item.finishedAt).getTime() - new Date(a.item.finishedAt).getTime();
  // Within what needs a look, the most reasons first: a failed claim and a
  // red check outweigh a claim only said.
  const weight = (w: W) => (w.item.case ? (w.item.case.needs?.length ?? 0) + 1 : 0);
  return {
    look: items.filter((w) => needsLook(w.item)).sort((a, b) => weight(b) - weight(a) || newest(a, b)),
    ready: items.filter((w) => !needsLook(w.item)).sort(newest),
  };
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

// walkedClaims is the claims the walk stops at: on round two a claim the user
// marked y that nothing since touched (carried) stays marked and is folded
// away, unless they open the fold; the rest are walked as ever.
export function walkedClaims(claims: readonly T.CaseClaim[], unfolded: boolean): T.CaseClaim[] {
  return unfolded ? [...claims] : claims.filter((c) => !c.carried);
}

// roundCounts is round two at a glance, for the rail's row: commits, notes
// answered of those sent, and proof that changed.
export function roundCounts(r: T.ReviewRound): { commits: number; notes: number; answered: number; evidence: number } {
  return { commits: r.commits.length, notes: r.notes.length, answered: r.notes.filter((n) => !!n.answer).length, evidence: r.evidence.length };
}

// roundPairs is round two's proof as pairs to compare: round one's after (as
// the before) against round two's, for each piece that changed. Proof new in
// round two, or gone from it, has nothing to compare with and is left to
// roundAlone.
export function roundPairs(r: T.ReviewRound): Pair[] {
  return r.evidence.filter((e) => e.before && e.after).map((e) => ({ key: `round:${e.name}`, name: e.name, before: e.before!, after: e.after! }));
}

export function roundAlone(r: T.ReviewRound): { added: T.MediaItem[]; gone: T.MediaItem[] } {
  return { added: r.evidence.filter((e) => !e.before && e.after).map((e) => e.after!), gone: r.evidence.filter((e) => e.before && !e.after).map((e) => e.before!) };
}

// Try it (L4 of the Case Review): the review opens the agent's own app on
// its desktop, at the page its proof was taken on, while its machine is
// kept. tryUrl is that page: the URL a browser screenshot of the claim's
// was taken at (meta.url), else the agent's latest screenshot's, for a gap
// that has no proof, else '' (the desktop as it is).
export function tryUrl(claim: Pick<T.CaseClaim, 'evidence'> | undefined, media: readonly Pick<T.MediaItem, 'id' | 'meta' | 'createdAt'>[]): string {
  const web = (m: Pick<T.MediaItem, 'meta'> | undefined) => (m?.meta?.url && /^https?:\/\//i.test(m.meta.url) ? m.meta.url : '');
  const byId = new Map(media.map((m) => [m.id, m]));
  for (const e of claim?.evidence ?? []) {
    const url = web(byId.get(e.media));
    if (url) return url;
  }
  const latest = [...media].filter((m) => web(m)).sort((a, b) => b.createdAt.localeCompare(a.createdAt))[0];
  return web(latest);
}

// tryOutside is where your own browser reaches url, a page of the agent's
// machine: through the daemon's preview proxy (addr) when it is on the
// machine itself (localhost), else url as it is. '' when the proxy is off.
export function tryOutside(url: string, agent: { name: string; project: string }, addr: string | undefined): string {
  let u: URL;
  try {
    u = new URL(url);
  } catch {
    return '';
  }
  if (!['localhost', '127.0.0.1', '0.0.0.0', '[::1]'].includes(u.hostname)) return url;
  if (!addr) return '';
  const port = u.port || (u.protocol === 'https:' ? '443' : '80');
  return `http://${port}.${agent.name}.${agent.project}.localhost:${addr.split(':').pop()}${u.pathname}${u.search}${u.hash}`;
}
