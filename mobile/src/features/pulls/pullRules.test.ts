import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { checkCounts, labelColors, runTone, shown, toggled, waitKey, whenGreen } from './pullRules.ts';

const pr = (number: number, more: Partial<T.PullRequest> = {}): T.PullRequest => ({ number, title: `#${number}`, state: 'open', checks: 'pending', url: '', ...more });
const pulls = (more: Partial<T.ProjectPullRequests> = {}): T.ProjectPullRequests => ({ project: 'web', pullRequests: [], ...more });

test('the filters keep open, closed and merged, or all, and mine', () => {
  const prs = [pr(1, { author: 'Octocat' }), pr(2, { state: 'merged', author: 'octocat' }), pr(3, { state: 'closed', author: 'hubot' })];
  const nums = (x: T.PullRequest[]) => x.map((p) => p.number);
  assert.deepEqual(nums(shown(prs, 'open', false, undefined)), [1]);
  assert.deepEqual(nums(shown(prs, 'closed', false, undefined)), [2, 3]);
  assert.deepEqual(nums(shown(prs, 'all', false, undefined)), [1, 2, 3]);
  assert.deepEqual(nums(shown(prs, 'all', true, 'octocat')), [1, 2]);
  // An account whose login isn't known keeps them all.
  assert.deepEqual(nums(shown(prs, 'all', true, undefined)), [1, 2, 3]);
});

test('a label in GitHub’s colours, grey when it sent something else', () => {
  assert.deepEqual(labelColors('0E8A16'), { bg: '#0e8a162e', border: '#0e8a1673', text: '#64ae68' });
  assert.equal(labelColors('red').bg, '#8b949e2e');
});

test('check runs: failing first, then running, passed and skipped', () => {
  const run = (name: string, status: string, conclusion?: string): T.PullCheck => ({ name, status, conclusion });
  assert.equal(runTone(run('a', 'in_progress')), 'pending');
  assert.equal(runTone(run('a', 'completed', 'success')), 'passing');
  assert.equal(runTone(run('a', 'completed', 'timed_out')), 'failing');
  assert.equal(runTone(run('a', 'completed', 'skipped')), 'skipped');
  const { sorted, counts } = checkCounts([run('lint', 'completed', 'success'), run('test', 'queued'), run('build', 'completed', 'failure'), run('docs', 'completed', 'neutral')]);
  assert.deepEqual(
    sorted.map((r) => r.name),
    ['build', 'test', 'lint', 'docs'],
  );
  assert.deepEqual(counts, { failing: 1, pending: 1, passing: 1, skipped: 1 });
});

test('putting a label on and taking it off', () => {
  const ci = { name: 'ci:full', color: '0e8a16' };
  const nightly = { name: 'nightly', color: '5319e7' };
  assert.deepEqual(toggled([ci], nightly, true), [ci, nightly]);
  assert.deepEqual(toggled([ci, nightly], ci, false), [nightly]);
  assert.deepEqual(toggled([ci], ci, true), [ci]);
});

test('merge when green is offered while checks run, and nothing else stands in the way', () => {
  assert.equal(whenGreen(pr(1), pulls(), true, true), true);
  assert.equal(whenGreen(pr(1), pulls(), false, true), false, 'the setting is off');
  assert.equal(whenGreen(pr(1), pulls(), true, false), false, 'the phone may not merge');
  assert.equal(whenGreen(pr(1, { checks: 'passing' }), pulls(), true, true), false, 'green already: merge it');
  assert.equal(whenGreen(pr(1, { checks: 'failing' }), pulls(), true, true), false);
  assert.equal(whenGreen(pr(1, { draft: true }), pulls(), true, true), false);
  assert.equal(whenGreen(pr(1, { state: 'merged' }), pulls(), true, true), false);
  assert.equal(whenGreen(pr(1), pulls({ canMergeKnown: true, canMerge: false }), true, true), false);
  assert.equal(whenGreen(pr(1, { mergeWhenGreen: { number: 1, method: 'squash', at: '' } }), pulls(), true, true), false, 'marked already');
});

test('what a merge when green waits on', () => {
  assert.equal(waitKey({ number: 1, method: 'squash', at: '', waiting: 'failing' }), 'mergeWhenGreen.wait.failing');
  assert.equal(waitKey({ number: 1, method: 'squash', at: '' }), undefined);
  assert.equal(waitKey({ number: 1, method: 'squash', at: '', waiting: 'later' }), undefined);
});
