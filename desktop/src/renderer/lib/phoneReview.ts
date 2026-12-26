// The review on the phone's web app (web/PhoneApp.tsx): the desktop's
// carousel (components/ReadyToReview.tsx) and the lead chat's evidence cards,
// limited to what the daemon lets a paired phone reach (lanReads and lanWrites
// in internal/daemon/lan.go). A phone reads an agent's media and its pull
// request's files and diffs; it doesn't read the agent's worktree diff, its
// review notes, its reports or its project's agent events, and it can't merge
// when green, merge without a pull request or share. What it may decide is its
// scopes': marking work reviewed and asking for changes take "answer"; merging,
// and declining, which closes the pull request, take "merge", confirmed on the
// phone.
import { createContext, useContext, type ReactNode } from 'react';
import type * as T from '../../shared/api';

export type PhoneReview = {
  // verdicts is whether the phone may mark work reviewed and ask for changes.
  verdicts: boolean;
  // merge is whether it may merge a pull request, or decline the work.
  merge: boolean;
  // files draws a pull request's files, each one's diff a tap away: the
  // review's Changes on the phone (web/PhonePullFiles.tsx).
  files: (project: string, pr: T.PullRequest) => ReactNode;
  // declined is told of an agent whose work was declined, and so deleted.
  declined?: (ref: string) => void;
};

export const PhoneReviewContext = createContext<PhoneReview | null>(null);

// usePhoneReview is the phone's limits under PhoneApp, and null in the
// desktop app, where the review has all of it.
export const usePhoneReview = () => useContext(PhoneReviewContext);

// phoneDecides is what a phone with these scopes may decide in a review.
export function phoneDecides(scopes: readonly string[] | undefined): Pick<PhoneReview, 'verdicts' | 'merge'> {
  const has = new Set(scopes ?? []);
  return { verdicts: has.has('answer'), merge: has.has('merge') };
}

// hasChangesPane is whether the review shows its Changes: on the phone only
// with a pull request, whose files it can read; the worktree's diff stays on
// the computer.
export function hasChangesPane(phone: PhoneReview | null, pr: T.PullRequest | undefined): boolean {
  return !phone || !!pr;
}
