// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { adversarialTone, byState, ciCounts, findingsFirst, finishTone, openingStop, runState, stepStop, stopsOf, testReports, testTotals } from './reviewCase.ts';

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
