// What the phone's Pull requests screen decides, as the desktop's tab does
// (desktop/src/renderer/lib/pulls.ts, PullRequestsPanel.tsx, MergeWhenGreen.tsx):
// which show, a label's colours, how a pull request's checks went, and
// whether it may be merged when green.
import type * as T from '../../shared/api.ts';
import { mergeBlock } from '../review/mergeRules.ts';

export type PullsState = 'open' | 'closed' | 'all';

// shown is the pull requests a filter keeps: open ones, closed and merged
// ones, or all; with mine, only those login opened (all when login isn't
// known), as GitHub compares logins, without case.
export function shown(prs: readonly T.PullRequest[], state: PullsState, mine: boolean, login: string | undefined): T.PullRequest[] {
  const me = mine && login ? login.toLowerCase() : undefined;
  return prs.filter((pr) => (state === 'all' || (state === 'open') === (pr.state === 'open')) && (!me || pr.author?.toLowerCase() === me));
}

// labelColors are a label's pill colours from GitHub's: its colour faint
// behind, stronger around, and its text that colour lifted towards the
// screen's text so a dark label still reads on the dark screen.
export function labelColors(color: string): { bg: string; border: string; text: string } {
  const hex = /^[0-9a-f]{6}$/i.test(color) ? color.toLowerCase() : '8b949e';
  const mix = (i: number) => {
    const c = Number.parseInt(hex.slice(i, i + 2), 16);
    return Math.round(c * 0.6 + 0xe4 * 0.4)
      .toString(16)
      .padStart(2, '0');
  };
  return { bg: `#${hex}2e`, border: `#${hex}73`, text: `#${mix(0)}${mix(2)}${mix(4)}` };
}

export type RunTone = 'passing' | 'failing' | 'pending' | 'skipped';

// runTone is how one check run went: still running, passed, failed, or left
// out (skipped, neutral, cancelled), as the desktop's pull request view
// colours them.
export function runTone(run: T.PullCheck): RunTone {
  if (run.status !== 'completed') return 'pending';
  switch (run.conclusion) {
    case 'success':
      return 'passing';
    case 'failure':
    case 'timed_out':
    case 'action_required':
    case 'startup_failure':
      return 'failing';
    default:
      return 'skipped';
  }
}

// checkCounts is how many check runs went each way, failing ones first in
// sorted, which is what the screen lists.
export function checkCounts(runs: readonly T.PullCheck[]): { sorted: T.PullCheck[]; counts: Record<RunTone, number> } {
  const order: Record<RunTone, number> = { failing: 0, pending: 1, passing: 2, skipped: 3 };
  const counts: Record<RunTone, number> = { failing: 0, pending: 0, passing: 0, skipped: 0 };
  for (const r of runs) counts[runTone(r)]++;
  const sorted = [...runs].sort((a, b) => order[runTone(a)] - order[runTone(b)] || a.name.localeCompare(b.name));
  return { sorted, counts };
}

// toggled is a pull request's labels with one put on or taken off, as the
// screen shows them before GitHub answers.
export function toggled(labels: readonly T.Label[], label: T.Label, on: boolean): T.Label[] {
  const rest = labels.filter((l) => l.name !== label.name);
  return on ? [...rest, label] : rest;
}

// whenGreen says whether a pull request may be merged when green from the
// phone: the setting is on, the phone may merge, it is open with nothing in
// the way of merging, isn't marked already, and its checks are still running
// (green already, it is merged at once; failing, it's blocked). As the
// desktop's review offers it.
export function whenGreen(pr: T.PullRequest, pulls: T.ProjectPullRequests | undefined, settingOn: boolean, mayMerge: boolean): boolean {
  return settingOn && mayMerge && pr.state === 'open' && !pr.mergeWhenGreen && pr.checks === 'pending' && !mergeBlock(pr, pulls);
}

// waitKey is the i18n key of what a waiting merge when green waits on, or
// undefined before the daemon first looked (MergeWhenGreen.Waiting).
export function waitKey(mark: T.MergeWhenGreen): `mergeWhenGreen.wait.${'checks' | 'failing' | 'conflict' | 'draft' | 'retry'}` | undefined {
  switch (mark.waiting) {
    case 'checks':
    case 'failing':
    case 'conflict':
    case 'draft':
    case 'retry':
      return `mergeWhenGreen.wait.${mark.waiting}`;
    default:
      return undefined;
  }
}
