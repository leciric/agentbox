// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { adversarialTone, byState, ciCounts, claimProof, findingsFirst, finishTone, marksVerdict, openingStop, otherProof, proofCount, queueGroups, roundAlone, roundCounts, roundPairs, runState, standingOf, stepStop, stopsOf, testReports, testTotals, tryOutside, tryUrl, walkedClaims } from './reviewCase.ts';

const none = { media: false, diff: false, pr: false, ci: false, tests: false, finish: false, adversarial: false };

test('the rail offers the media always, then what the case has, in order', () => {
  assert.deepEqual(stopsOf(none), ['proof']);
  assert.deepEqual(stopsOf({ ...none, adversarial: true, diff: true, ci: true, pr: true }), ['proof', 'diff', 'pr', 'ci', 'adversarial']);
});

test('↑ ↓ stop at the ends, and a stop not offered goes to the first', () => {
  const stops = stopsOf({ ...none, diff: true, ci: true });
  assert.equal(stepStop(stops, 'proof', 1), 'diff');
  assert.equal(stepStop(stops, 'ci', 1), 'ci');
  assert.equal(stepStop(stops, 'proof', -1), 'proof');
  assert.equal(stepStop(stops, 'finish', 1), 'proof');
});

test('the review opens on the media, or the diff when there is none, or what was picked', () => {
  const stops = stopsOf({ ...none, diff: true, ci: true });
  assert.equal(openingStop(stops, undefined, true, true), 'proof');
  assert.equal(openingStop(stops, undefined, false, true), 'diff');
  assert.equal(openingStop(stops, undefined, false, false), 'proof');
  assert.equal(openingStop(['proof'], undefined, false, true), 'proof');
  assert.equal(openingStop(stops, 'ci', true, true), 'ci');
  assert.equal(openingStop(stops, 'finish', true, true), 'proof');
});

const item = (id: string, at: string, tests?: T.TestCounts): T.MediaItem => ({ id, agent: 'p/a', kind: tests ? 'file' : 'screenshot', name: id, size: 1, source: 'agent', meta: tests ? { tests } : {}, createdAt: at });

test('test reports are the media with counts, newest first, and add up', () => {
  const reports = testReports([item('a', '2026-01-01T00:00:00Z', { passed: 10, failed: 1, skipped: 0 }), item('shot', '2026-01-03T00:00:00Z'), item('b', '2026-01-02T00:00:00Z', { passed: 5, failed: 0, skipped: 2 })]);
  assert.deepEqual(reports.map((r) => r.media.id), ['b', 'a']);
  assert.deepEqual(testTotals(reports), { passed: 15, failed: 1, skipped: 2 });
  assert.deepEqual(testTotals([]), { passed: 0, failed: 0, skipped: 0 });
});

test('check runs are counted by state, the failed first', () => {
  const runs: T.PullCheck[] = [
    { name: 'lint', status: 'completed', conclusion: 'success' },
    { name: 'windows', status: 'completed', conclusion: 'failure' },
    { name: 'mac', status: 'in_progress' },
    { name: 'mobile', status: 'completed', conclusion: 'skipped' },
    { name: 'build', status: 'completed', conclusion: 'timed_out' },
  ];
  assert.equal(runState(runs[2]), 'running');
  assert.deepEqual(ciCounts(runs), { passed: 1, failed: 2, running: 1, skipped: 1 });
  assert.deepEqual(byState(runs).map((r) => r.name), ['build', 'windows', 'mac', 'lint', 'mobile']);
});

test('the reviews’ verdicts become tones, and the diff check’s findings come first', () => {
  assert.equal(finishTone({ verdict: 'pass', round: 1, finish: 'f' }), 'ok');
  assert.equal(finishTone({ verdict: 'problems', round: 1, finish: 'f' }), 'bad');
  assert.equal(finishTone({ verdict: 'problems', round: 1, finish: 'f', sentBack: true }), 'warn');
  assert.equal(finishTone({ verdict: 'error', round: 1, finish: 'f' }), 'none');
  const adv: T.AdversarialReview = {
    verdict: 'concerns',
    round: 1,
    route: 'user',
    finish: 'f',
    findings: [{ severity: 'low', summary: 'nit' }, { severity: 'high', summary: 'bug' }],
    checks: [{ severity: 'medium', summary: 'golden rewritten' }],
  };
  assert.equal(adversarialTone(adv), 'warn');
  assert.equal(adversarialTone({ ...adv, verdict: 'fail' }), 'bad');
  assert.deepEqual(findingsFirst(adv).map((f) => [f.finding.summary, f.check]), [['golden rewritten', true], ['bug', false], ['nit', false]]);
});

// M2: claims drive the stage.
const claimOf = (id: string, status: string, mark?: string, evidence: T.CaseEvidence[] = []): T.CaseClaim => ({ id, text: id, kind: 'visual', status, by: 'reviewer', evidence, mark });

test('the claims come first in the walk, then other evidence, the changes and the checks', () => {
  const stops = stopsOf({ media: false, diff: true, pr: true, ci: true, tests: false, finish: true, adversarial: false, claims: ['c1', 'c2'] });
  assert.deepEqual(stops, ['claim:c1', 'claim:c2', 'diff', 'pr', 'ci', 'finish']);
  // With media no claim points at, it's a stop after the claims.
  assert.equal(stopsOf({ media: true, diff: false, pr: false, ci: false, tests: false, finish: false, adversarial: false, claims: ['c1'] })[1], 'proof');
});

test('the review opens on the first claim that needs you', () => {
  const stops = ['claim:a', 'claim:b', 'claim:c', 'diff'] as const;
  const claims = [claimOf('a', 'checked'), claimOf('b', 'shown'), claimOf('c', 'said')];
  assert.equal(openingStop(stops, undefined, true, true, claims), 'claim:c');
  assert.equal(openingStop(stops, undefined, true, true, [claimOf('a', 'checked'), claimOf('b', 'failed')]), 'claim:b');
  // Marked ones are done with.
  assert.equal(openingStop(stops, undefined, true, true, [claimOf('a', 'said', 'y'), claimOf('b', 'shown')]), 'claim:b');
  // Every claim checked: the first, for a run of Y.
  assert.equal(openingStop(stops, undefined, true, true, [claimOf('a', 'checked'), claimOf('b', 'checked')]), 'claim:a');
  assert.equal(openingStop(stops, 'diff', true, true, claims), 'diff');
});

test('a claim shows the proof it points at; the rest is other evidence', () => {
  const m = (id: string, kind = 'screenshot') => ({ id, kind, name: id, meta: {}, createdAt: '2026-12-01T00:00:00Z' }) as T.MediaItem;
  const proof = {
    pairs: [{ key: 'p', name: 'p', before: m('b'), after: m('a') }],
    recordings: [{ media: m('r', 'recording'), chapters: [] }],
    screenshots: [m('s1'), m('s2')],
    pages: [],
  };
  const c = claimOf('c1', 'shown', undefined, [{ media: 'a' }, { media: 'r', at: 9.5 }]);
  const mine = claimProof(proof, c);
  assert.equal(mine.proof.pairs?.length, 1);
  assert.equal(mine.proof.recordings.length, 1);
  assert.equal(mine.proof.screenshots.length, 0);
  assert.equal(mine.at, 9.5);
  assert.deepEqual(mine.focus, {});
  // The agent's --focus (or the reviewer's region) is kept by picture.
  const box = { x: 0.1, y: 0.2, w: 0.3, h: 0.1 };
  assert.deepEqual(claimProof(proof, claimOf('tabs', 'shown', undefined, [{ media: 'a', region: box }, { media: 'b' }])).focus, { a: box });
  const rest = otherProof(proof, [c]);
  assert.deepEqual(rest.screenshots.map((s) => s.id), ['s1', 's2']);
  assert.equal(proofCount(rest), 2);
});

test('marks decide the primary: a wrong claim or a note is Send back', () => {
  assert.deepEqual(marksVerdict([claimOf('a', 'shown', 'y'), claimOf('b', 'said')], 0), { sendBack: false, unmarked: 1, wrong: 0 });
  assert.deepEqual(marksVerdict([claimOf('a', 'shown', 'n')], 0), { sendBack: true, unmarked: 0, wrong: 1 });
  assert.equal(marksVerdict([], 2).sendBack, true);
  assert.equal(standingOf({ status: 'shown', mark: 'n' }), 'no');
  assert.equal(standingOf({ status: 'weird' }), 'said');
});

test('To review puts what needs a look first, the most reasons first', () => {
  const w = (agent: string, mins: number, c?: T.CaseGlance) => ({ item: { agent, finishedAt: new Date(Date.UTC(2026, 11, 1, 12, mins)).toISOString(), case: c } });
  const { look, ready } = queueGroups([
    w('ready-old', 1, { claims: [], suggest: 'merge', source: 'inferred' }),
    w('one', 5, { claims: [], needs: ['said'], suggest: 'look', source: 'reviewer' }),
    w('ready-new', 9, { claims: [], suggest: 'merge', source: 'reviewer' }),
    w('two', 2, { claims: [], needs: ['failed', 'ci'], suggest: 'look', source: 'reviewer' }),
    w('none', 7),
  ]);
  assert.deepEqual(look.map((x) => x.item.agent), ['two', 'one', 'none']);
  assert.deepEqual(ready.map((x) => x.item.agent), ['ready-new', 'ready-old']);
});

test('round two opens first, folds carried claims and pairs round one with round two', () => {
  const none = { media: false, diff: false, pr: false, ci: false, tests: false, finish: false, adversarial: false };
  const stops = stopsOf({ ...none, diff: true, round: true, claims: ['a'] });
  assert.deepEqual(stops, ['round', 'claim:a', 'diff']);
  assert.equal(openingStop(stops, undefined, true, true, [{ id: 'a', text: '', kind: '', status: 'failed', by: '' }]), 'round');
  assert.equal(openingStop(stops, 'claim:a', true, true), 'claim:a');
  const claims = [
    { id: 'a', text: '', kind: '', status: 'shown', by: '', mark: 'y', was: 'y', carried: true },
    { id: 'b', text: '', kind: '', status: 'shown', by: '', was: 'n' },
  ];
  assert.deepEqual(walkedClaims(claims, false).map((c) => c.id), ['b']);
  assert.deepEqual(walkedClaims(claims, true).map((c) => c.id), ['a', 'b']);
  const item = (id: string) => ({ id, agent: 'p/a', kind: 'screenshot', name: id, size: 0, source: 'agent', meta: {}, createdAt: '' });
  const round = {
    round: 2,
    since: '',
    commits: [{ sha: '1', subject: 'fix' }],
    files: ['a.go'],
    insertions: 1,
    deletions: 0,
    notes: [
      { id: 1, path: '', side: '', start: 0, end: 0, code: '', body: 'x', status: 'pending', createdAt: '', answer: 'done' },
      { id: 2, path: '', side: '', start: 0, end: 0, code: '', body: 'y', status: 'pending', createdAt: '' },
    ],
    evidence: [
      { name: 'menu', kind: 'screenshot', before: item('m1'), after: item('m2') },
      { name: 'new', kind: 'screenshot', after: item('n') },
      { name: 'old', kind: 'screenshot', before: item('o') },
    ],
    same: 1,
  };
  assert.deepEqual(roundCounts(round), { commits: 1, notes: 2, answered: 1, evidence: 3 });
  assert.deepEqual(roundPairs(round).map((p) => [p.key, p.before.id, p.after.id]), [['round:menu', 'm1', 'm2']]);
  assert.deepEqual(roundAlone(round), { added: [item('n')], gone: [item('o')] });
});

test('Try it opens the page a claim was shown on, else the latest one, else none', () => {
  const media = [
    { id: 'a', meta: { url: 'http://localhost:5173/settings' }, createdAt: '2026-12-07T10:00:00Z' },
    { id: 'b', meta: { url: 'http://localhost:5173/accounts' }, createdAt: '2026-12-07T11:00:00Z' },
    { id: 'c', meta: { target: 'display' }, createdAt: '2026-12-07T12:00:00Z' },
    { id: 'd', meta: { url: 'about:blank' }, createdAt: '2026-12-07T13:00:00Z' },
  ] as T.MediaItem[];
  assert.equal(tryUrl({ evidence: [{ media: 'c' }, { media: 'a' }] }, media), 'http://localhost:5173/settings');
  assert.equal(tryUrl({ evidence: [] }, media), 'http://localhost:5173/accounts');
  assert.equal(tryUrl(undefined, media), 'http://localhost:5173/accounts');
  assert.equal(tryUrl(undefined, [media[2]]), '');
});

test('Try it in your own browser goes through the preview proxy for the machine’s own pages', () => {
  const agent = { name: 'agent-15', project: 'app' };
  assert.equal(tryOutside('http://localhost:5173/settings?tab=2#x', agent, '127.0.0.1:7777'), 'http://5173.agent-15.app.localhost:7777/settings?tab=2#x');
  assert.equal(tryOutside('http://127.0.0.1/', agent, ':7777'), 'http://80.agent-15.app.localhost:7777/');
  assert.equal(tryOutside('https://example.com/a', agent, undefined), 'https://example.com/a');
  assert.equal(tryOutside('http://localhost:3000/', agent, undefined), '');
  assert.equal(tryOutside('not a url', agent, ':7777'), '');
});
