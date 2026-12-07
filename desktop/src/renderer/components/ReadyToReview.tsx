import { useMutation, useQuery, useQueryClient, type InfiniteData, type QueryClient } from '@tanstack/react-query';
import { PrNumberLink } from './PrNumberLink';
import { Archive, Check, ChevronDown, ChevronLeft, ChevronRight, CircleCheck, CircleDashed, CircleDot, CircleX, Clock, ExternalLink, GitBranch, GitMerge, GitPullRequest, Keyboard, LoaderCircle, MessageSquare, MessageSquareText, PanelLeftClose, PanelLeftOpen, Undo2, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { pagesFor } from '../lib/pages';
import { hasChangesPane, usePhoneReview } from '../lib/phoneReview';
import { projectLabel } from '../lib/projectName';
import { pageItems, refreshInbox, type useReviewPages, withoutAgent } from '../lib/inboxPages';
import { type Walk, gallery, goBack, goForward, isTyping, latestAdversarial, latestReview, mergeBlock, mergeBlockReason, pressable, proofKey, nextPending, proofOf, remainingAfter, repeatable, seeking, wrapWalk, walkItems, walkOrder, queueOf, reviewKeys, reviewShortcut, step, type ReviewAction } from '../lib/review';
import { claimIdOf, claimProof, marksVerdict, openingStop, otherProof, proofCount, roundPairs, stepStop, stopsOf, testReports, tryUrl, walkedClaims, withMark, type Stop } from '../lib/reviewCase';
import { defaultMethod, loadMethodPrefs, rememberMethod } from '../lib/mergeMethod';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { languageOfPath, parsePatch } from '../lib/pulls';
import { drafts, splitGitDiff } from '../lib/reviewNotes';
import { awaitingReview } from '../lib/work';
import { DiffTable, useHighlighted } from './DiffTable';
import { NotesList, ReviewNotesContext, reviewNotesKey, useReviewNotes } from './ReviewNotes';
import { ReviewProof, type ProofHandle } from './ReviewProof';
import { ShareButton } from './ShareButton';
import { useProjectPages } from './pages/usePages';
import { pullDetailQuery, PullRequestView } from './PullRequestModal';
import { CaseRail, CheckStage, ClaimCaption, GapStage, type CaseData } from './ReviewCase';
import { RoundStage } from './ReviewRound';
import { TryStage } from './ReviewTry';
import { cancelMergeWhenGreen, MergeWhenGreenNote } from './MergeWhenGreen';
import { methodLabels, usePullLabels, usePullMerge } from './PullRequestsPanel';
import { AIIcon } from './state';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Kbd, Notice } from './ui/card';
import { Dialog, DialogContent, DialogTitle } from './ui/dialog';
import { Menu, MenuContent, MenuItem, MenuTrigger } from './ui/menu';

// "Ready to review" is the agents that finished and wait for the user to look
// at their work, newest first, and the ones already reviewed (v2/ReviewV2.tsx
// lists both, a page at a time, lib/inboxPages.ts). Picking one opens the
// review carousel (ReviewDialog), which Review all walks through what's
// waiting. Mark reviewed moves it to Reviewed, until its work changes.

// A review session is the agent on screen and, when it walks through what's
// waiting, the order it walks them in (lib/review.ts queueOf). An agent
// reopened from Reviewed has none.
// project, when set, keeps the walk to that project's agents (openReview).
export type ReviewSession = Walk;

type ReviewPages = ReturnType<typeof useReviewPages>;

// ReviewDialog is the carousel on the session's agent, as the list has it now
// (its pull request merged, say), with the one after it in the walk. The
// Work page (WorkView) opens it on any agent's work, live or past: work is
// what it lists of the agent, and onOpenChat opens its whole chat.
export function ReviewDialog({
  session,
  pages,
  onSession,
  work,
  onOpenChat,
}: {
  session: ReviewSession | null;
  pages: ReviewPages;
  onSession: (session: ReviewSession | null) => void;
  work?: (ref: string) => T.WorkItem | undefined;
  onOpenChat?: (item: T.ReviewItem, past: boolean) => void;
}) {
  const t = useT();
  const items = walkItems(pageItems(pages.data), session?.project);
  const current = session && (items.find((i) => i.ref === session.item.ref) ?? session.item);
  // Work that waits for no verdict (Work's past, reviewed or running agents)
  // is looked at on its own: there's nothing to walk on to.
  const alone = !!session && !!work && work(session.item.ref)?.status !== 'review';
  const order = session && !alone ? walkOrder(session) : null;
  const next = session && order ? nextPending(order, session.item.ref, items) : undefined;
  const queue = order ? queueOf(order, items) : null;
  const position = queue && session ? { n: queue.indexOf(session.item.ref) + 1, count: queue.length } : undefined;
  // A walk that reaches the end of what's loaded reads the next page.
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = pages;
  const walking = session !== null;
  useEffect(() => {
    if (walking && !next && hasNextPage && !isFetchingNextPage) void fetchNextPage();
  }, [walking, next, hasNextPage, isFetchingNextPage, fetchNextPage]);
  // advance goes on to the next agent waiting. At the end of the walk it
  // looks again at what waits (agents skipped, or finished since) and goes
  // round to them; only when nothing is left does the review close.
  const advance = () => {
    if (!session || !order) return;
    // A review opened on one agent keeps the order it had then.
    if (next) return onSession(goForward({ ...session, order: queue ?? order }, next));
    const remaining = remainingAfter(order, session.item.ref, items);
    if (remaining.length) return onSession(wrapWalk(session, remaining));
    toast(t('review.allDone'));
    onSession(null);
  };
  return (
    <Dialog
      open={current !== null}
      onOpenChange={(open) => {
        if (!open) onSession(null);
      }}
    >
      {current && (
        <ReviewCarousel
          key={current.ref}
          item={current}
          work={work?.(current.ref)}
          position={position}
          next={next}
          canBack={!!session?.trail?.length}
          onNext={advance}
          onBack={() => session && onSession(goBack(session))}
          onOpenChat={onOpenChat}
        />
      )}
    </Dialog>
  );
}

// ReviewRow is one agent in the list: waiting, or (with a verdict) reviewed.
export function ReviewRow({ item, isNew, now, projects, onOpen }: { item: T.ReviewItem; isNew: boolean; now: number; projects?: T.Project[]; onOpen: () => void }) {
  const t = useT();
  const done = !!item.verdict;
  const queryClient = useQueryClient();
  const markReviewed = () => markItemReviewed(queryClient, item, t);
  return (
    <div
      data-review-row={done ? undefined : item.ref}
      data-reviewed-row={done ? item.ref : undefined}
      data-review-new={isNew ? '' : undefined}
      className={cn('flex w-full min-w-0 items-start gap-1 rounded-lg pr-2 transition hover:bg-surface-raised', isNew && 'bg-brand-500/10 ring-1 ring-inset ring-brand-500/30')}
    >
      <button type="button" className="flex min-w-0 flex-1 items-start gap-3 rounded-lg px-3 py-2.5 text-left" onClick={onOpen}>
        <AIIcon ai={item.ai || 'claude'} className={cn('mt-0.5 size-4 shrink-0', done && 'opacity-60')} />
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="flex min-w-0 items-baseline gap-2">
            <span className={cn('truncate text-ui font-medium', done ? 'text-secondary' : 'text-primary', !item.title && 'font-mono')}>{item.title || item.agent}</span>
            {isNew && <span className="shrink-0 rounded-full bg-brand-500 px-1.5 text-caption font-medium leading-4 text-white">{t('review.new')}</span>}
            <span className="ml-auto shrink-0 text-caption text-subtle">{done && item.reviewedAt ? <VerdictText item={item} now={now} /> : timeAgo(item.finishedAt, now)}</span>
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted">
            <span className="shrink-0 truncate">{projectLabel(item.project, projects)}</span>
            {item.branch && (
              <>
                <span aria-hidden className="text-faint">
                  ·
                </span>
                <GitBranch className="size-3 shrink-0 text-faint" />
                <span className="min-w-0 truncate font-mono text-caption">{item.branch}</span>
              </>
            )}
            {item.pr && <span className="ml-auto shrink-0 font-mono text-caption text-secondary">#{item.pr.number}</span>}
          </span>
        </span>
      </button>
      {!done && (
        <Button size="sm" variant="secondary" className="mt-2 h-7 shrink-0" onClick={markReviewed} title={t('review.approveHint', { agent: item.agent })} data-review-mark>
          <Check />
          {t('review.markReviewed')}
        </Button>
      )}
    </div>
  );
}

// markItemReviewed records the verdict on the work as shown and takes the
// agent off the list at once: reviewed (Approve, which stops the agent's
// machine once its work is safe, internal/daemon/reviewfree.go) or
// dismissed (Drop, which leaves the machine be). quiet leaves out its
// toast, for the review, which goes on to the next agent: "approved" over a
// "Merged" toast read as if the merge hadn't happened.
export function markItemReviewed(queryClient: QueryClient, item: T.ReviewItem, t: ReturnType<typeof useT>, quiet = false, verdict: 'reviewed' | 'dismissed' = 'reviewed') {
  dropFromList(queryClient, item.ref);
  return api
    .review(item.ref, { verdict, fingerprint: item.fingerprint })
    .then(() => !quiet && toast(t(verdict === 'dismissed' ? 'review.dropped' : 'review.marked', { agent: item.title || item.agent })))
    .catch((err) => toast.error(t('review.failed', { error: errorMessage(err) })))
    .finally(() => refreshInbox(queryClient));
}

// dropFromList takes an agent off the lists on screen at once, before the
// daemon's answer refreshes them.
function dropFromList(queryClient: QueryClient, ref: string) {
  queryClient.setQueriesData<T.ReviewPage | InfiniteData<T.ReviewPage, string>>({ queryKey: ['review'] }, (data) => withoutAgent(data, ref));
}

function VerdictText({ item, now }: { item: T.ReviewItem; now?: number }) {
  const t = useT();
  const when = item.reviewedAt ? timeAgo(item.reviewedAt, now) : '';
  return <>{t(item.verdict === 'dismissed' ? 'review.verdict.dismissed' : item.verdict === 'changes' ? 'review.verdict.changes' : 'review.verdict.reviewed', { when })}</>;
}

// settleMs is how long after an agent comes up its Merge and Reviewed wait
// before taking a click.
const settleMs = 400;

// armMs is how long M waits for its second press.
const armMs = 3000;

const keyLabels: Record<ReviewAction, MessageKey> = {
  markYes: 'review.key.markYes',
  markNo: 'review.key.markNo',
  pin: 'review.key.pin',
  merge: 'review.key.merge',
  requestChanges: 'review.key.requestChanges',
  reviewed: 'review.key.reviewed',
  nextItem: 'review.key.nextItem',
  previousItem: 'review.key.previousItem',
  previousStop: 'review.key.previousStop',
  nextStop: 'review.key.nextStop',
  toggleRail: 'review.key.toggleRail',
  toggleDiff: 'review.key.toggleDiff',
  nextFile: 'review.key.nextFile',
  previousFile: 'review.key.previousFile',
  previousMedia: 'review.key.previousMedia',
  nextMedia: 'review.key.nextMedia',
  play: 'review.key.play',
  previousChapter: 'review.key.previousChapter',
  nextChapter: 'review.key.nextChapter',
  compareMode: 'review.key.compareMode',
  swapRecording: 'review.key.swapRecording',
  highlight: 'review.key.highlight',
  zoomIn: 'review.key.zoomIn',
  zoomOut: 'review.key.zoomOut',
  zoomReset: 'review.key.zoomReset',
  openPr: 'review.key.openPr',
  tryIt: 'review.key.tryIt',
  help: 'review.key.help',
};

// isMac picks ⌘ over Ctrl in the hints.
const isMac = typeof navigator !== 'undefined' && navigator.platform.startsWith('Mac');

// ReviewCarousel is one agent's review, the Case Review's phase S: a view
// over the whole window, not a box in the middle of it (S3), so the proof
// gets the room. The header says what it is and whether it can merge; under
// it, the case's rail (ReviewCase.tsx: what was asked, the report once, the
// evidence, the checks, what's left open, S1) beside the stage, which shows
// the stop picked in the rail: the media (ReviewProof), the diff with its
// line notes (ReviewNotes), the pull request's description, or a check. F
// hides the rail. The footer is the verdict (S5): one primary, Merge (or
// Merge when green while checks run, or Approve where there's nothing to
// merge), Send back beside it, and the rest under More, Approve saying it
// stops the agent's machine. Every action has a key, shown on its button
// and listed by ?; none fires while typing (isTyping). Opening an agent
// only sees it; a verdict records it and goes on to the next agent.
function ReviewCarousel({
  item,
  work,
  position,
  next,
  canBack,
  onNext,
  onBack,
  onOpenChat,
}: {
  item: T.ReviewItem;
  // work is the agent as the Work page lists it: whether it's a past agent,
  // its task and its report.
  work?: T.WorkItem;
  position?: { n: number; count: number };
  next?: T.ReviewItem;
  // canBack is whether an agent was shown before this one in the walk.
  canBack: boolean;
  onNext: () => void;
  onBack: () => void;
  onOpenChat?: (item: T.ReviewItem, past: boolean) => void;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  // On the phone, what the daemon lets it reach (lib/phoneReview.ts).
  const phone = usePhoneReview();
  const past = !!work?.past;
  // A past agent's media is the project's under its name: its own routes
  // went with its machine.
  const media = useQuery({
    queryKey: past ? ['media', item.ref, 'past'] : ['media', item.ref],
    queryFn: () => (past ? api.projectMedia(item.project, item.agent) : api.media(item.ref)),
  });
  const mediaItems = Array.isArray(media.data) ? media.data : [];
  // The task and the final report. The Work page's rows carry them when
  // listed in full; opened elsewhere, the agent's own row of the project's
  // Work is read (found by its name), which has both.
  const listed = work?.task ? work : undefined;
  // The search matches more than the name (agent-1 finds agent-10, and any
  // task that mentions it), so it reads on, a few pages at most, until its
  // own row turns up.
  const found = useQuery({
    queryKey: ['work', item.project, 'case', item.agent],
    queryFn: async () => {
      let cursor = '';
      for (let i = 0; i < 5; i++) {
        const page = await api.workPage(new URLSearchParams({ q: item.agent, limit: '50', ...(cursor && { cursor }) }), item.project);
        const mine = page.items.find((w) => w.item.ref === item.ref);
        if (mine || !page.next) return mine ?? null;
        cursor = page.next;
      }
      return null;
    },
    enabled: !phone && !listed,
  });
  const workItem = listed ?? found.data ?? undefined;
  const reports = useQuery({
    queryKey: ['memory', item.project, 'reports', item.agent],
    queryFn: () => api.memoryReports(item.project, item.agent),
    enabled: !phone && !work?.report?.summary && !workItem?.report?.summary && (found.isFetched || !!listed),
  });
  const report = (work?.report?.summary ? work.report : undefined) ?? (workItem?.report?.summary ? workItem.report : undefined) ?? reports.data?.[0];
  const task = workItem?.task || work?.task || report?.task;
  // What the finish and adversarial reviews found, from the project's agent
  // events, as the agent list and the chat card read them.
  const events = useQuery({ queryKey: ['agentEvents', item.project], queryFn: () => api.agentEvents(item.project), enabled: !phone });
  const finish = latestReview(events.data, item.ref);
  const adversarial = latestAdversarial(events.data, item.ref);
  // The case (M1 of the Case Review): the agent's claims and the proof for
  // each, as the finish reviewer mapped them or the daemon inferred them. A
  // past agent's machine is gone: it is reviewed without claims, as phase S
  // did. The phone reads the case too (L5); round two, which reads the
  // worktree's diff, stays the computer's.
  const caseOn = !past;
  const caseKey = ['reviewCase', item.ref];
  const caseQuery = useQuery({ queryKey: caseKey, queryFn: () => api.reviewCase(item.ref), enabled: caseOn, retry: false });
  const theCase = caseQuery.data;
  const claims = theCase?.claims ?? [];
  // Round two (L3): the work came back from Send back, and the review opens
  // on what changed since. Claims marked right that nothing touched stay
  // marked and folded, out of the walk, unless the fold is opened.
  const roundQuery = useQuery({ queryKey: ['reviewRound', item.ref], queryFn: () => api.reviewRound(item.ref), enabled: caseOn && !phone, retry: false });
  const round = roundQuery.data ?? undefined;
  const [unfolded, setUnfolded] = useState(false);
  const walked = walkedClaims(claims, unfolded);
  const caseLoading = caseOn && (caseQuery.isPending || (!phone && roundQuery.isPending));
  // Merge, Mark reviewed and Request changes are verdicts on work that
  // waits for one; anything else is only looked at.
  const awaiting = work ? work.status === 'review' : awaitingReview(item);
  const pages = useProjectPages(item.project);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // The pull request as the project's list has it now, merged under us say,
  // and whether the project's account may merge at all.
  const pulls = useQuery({
    queryKey: ['pulls', item.project],
    queryFn: () => api.projectPullRequests(item.project),
    enabled: !!item.pr,
  });
  const pr = (item.pr && pulls.data?.pullRequests.find((p) => p.number === item.pr?.number)) || item.pr;
  // Its check runs, for the rail's CI row and the CI stop.
  // Read again whenever the project's pull requests are (the pulls event),
  // so a rerun that fails doesn't leave the rail saying they passed.
  const detail = useQuery({ ...pullDetailQuery(item.project, pr?.number ?? 0), enabled: !!pr && !phone });
  const pullsRead = pulls.dataUpdatedAt;
  useEffect(() => {
    if (pullsRead && pr) void queryClient.invalidateQueries({ queryKey: pullDetailQuery(item.project, pr.number).queryKey });
    // Only a new read of the list says to.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pullsRead]);
  const proof = proofOf(mediaItems, phone ? [] : pagesFor(pages.data, item.ref));
  const tests = testReports(mediaItems);
  const hasMedia = gallery(proof).length > 0;
  // With claims, the media stop is what no claim points at: Other evidence.
  const other = claims.length ? otherProof(proof, claims) : proof;
  const changesPane = hasChangesPane(phone, pr);
  const stops = stopsOf({ media: proofCount(other) > 0, diff: changesPane, pr: !!pr && !phone, ci: !!pr && !phone, tests: tests.length > 0, finish: !!finish, adversarial: !!adversarial, claims: walked.map((c) => c.id), round: !!round });
  // A stop picked by hand for this agent stays; otherwise the review opens
  // on the first claim that needs you, or without claims on the media, or
  // on the diff when there's none.
  const [picked, setPicked] = useState<Stop>();
  const stop = openingStop(stops, picked, hasMedia, !media.isPending && !pages.isPending && !caseLoading, walked);
  const claimId = claimIdOf(stop);
  const claimAt = claimId ? claims.findIndex((c) => c.id === claimId) : -1;
  const claim = claimAt >= 0 ? claims[claimAt] : undefined;
  const shownProof = claim ? claimProof(proof, claim) : undefined;
  // Whether the stage shows media, which takes the media's keys.
  const onProof = stop === 'proof' || (!!shownProof && proofCount(shownProof.proof) > 0) || (stop === 'round' && !!round && roundPairs(round).length > 0);
  // noting is the claim's note box open under the stage (N opens it).
  const [noting, setNoting] = useState(false);
  useEffect(() => setNoting(false), [stop]);
  // trying is Try it (L4) on the stage: the agent's own app on its desktop,
  // at url, with your mouse and keyboard on it while control is on. Only
  // while its machine is kept: never for a past agent, nor on the phone.
  // Another stop, or another agent, leaves it.
  const canTry = !phone && !past;
  const [trying, setTrying] = useState<{ url: string; control: boolean } | null>(null);
  useEffect(() => setTrying(null), [stop, item.ref]);
  const leaveTry = () => {
    setTrying(null);
    content.current?.focus();
  };
  const tryIt = () => canTry && setTrying((was) => (was ? null : { url: tryUrl(claim, mediaItems), control: true }));
  const tryAgent = { ref: item.ref, name: item.agent, project: item.project };
  // A mark shows at once; the daemon keeps it against the finish it's on,
  // and the lists read again, as a mark moves the agent in To review.
  const mark = useMutation({
    mutationFn: ({ id, value }: { id: string; value: string }) => api.markClaim(item.ref, { finish: theCase?.finish ?? '', claim: id, mark: value }),
    onMutate: ({ id, value }) => {
      const was = queryClient.getQueryData<T.ReviewCase>(caseKey);
      if (was) queryClient.setQueryData<T.ReviewCase>(caseKey, withMark(was, id, value));
      return { was };
    },
    onError: (err, _vars, ctx) => {
      if (ctx?.was) queryClient.setQueryData(caseKey, ctx.was);
      toast.error(t('review.claims.markFailed', { error: errorMessage(err) }));
    },
    onSettled: () => refreshInbox(queryClient),
  });
  const markClaim = (value: 'y' | 'n' | '') => {
    // A mark is an answer: a phone without that scope only looks.
    if (!claim || (phone && !phone.verdicts)) return;
    mark.mutate({ id: claim.id, value });
    // Right goes on to the next stop, for a run of Y; wrong stays, its
    // note open, as Send back will want to say why.
    if (value === 'y') setPicked(stepStop(stops, stop, 1));
    if (value === 'n') setNoting(true);
  };
  const marks = marksVerdict(claims, 0);
  const toggle = (s: Stop) => setPicked(stop === s ? 'proof' : s);
  // The rail, beside the stage where the window is wide and over it where
  // it isn't; F shows or hides it either way.
  const wide = useWide();
  const [railChosen, setRailChosen] = useState<boolean>();
  const rail = railChosen ?? wide;
  const [help, setHelp] = useState(false);
  const labels = usePullLabels(item.project);
  // The review's own "Merged" toast says whose it was and where it went.
  // There's no Undo: a merge can't be taken back.
  const merge = usePullMerge(
    item.project,
    (merged) => {
      toast.success(t('review.merged', { number: merged.number, agent: item.agent, base: merged.baseBranch || item.pr?.baseBranch || '' }), { description: merged.title });
      refreshInbox(queryClient);
    },
    { quiet: true, confirmed: !!phone },
  );
  const blocked = pr ? mergeBlock(pr, pulls.data) : null;
  const canMerge = !!pr && blocked !== 'merged' && blocked !== 'closed';
  const mergeReason = pr ? mergeBlockReason(pr, pulls.data) : undefined;

  const [marking, setMarking] = useState(false);
  // A click that lands within settleMs of an agent coming up is the second
  // half of a double click on the one before: it isn't a verdict on this one.
  const shownAt = useRef(Number.POSITIVE_INFINITY);
  useEffect(() => {
    shownAt.current = performance.now();
  }, []);
  const settled = () => performance.now() - shownAt.current > settleMs;
  const [pickedMethod, setPickedMethod] = useState<string>();
  const [methodOpen, setMethodOpen] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const method = pickedMethod && merge.methods.includes(pickedMethod) ? pickedMethod : defaultMethod(merge.methods, loadMethodPrefs(), item.project);
  const pickMethod = (m: string) => {
    setPickedMethod(m);
    rememberMethod(item.project, m);
  };
  const prOpen = pr?.state === 'open';
  // The review going on to the next agent is the news, so it marks quietly:
  // a "marked reviewed" toast would land over the "Merged" one, or over
  // "That's everything" at the end.
  const markReviewed = () => {
    setMarking(true);
    void markItemReviewed(queryClient, item, t, true);
    onNext();
  };
  const reviewAndGo = () => !marking && settled() && markReviewed();
  // Drop takes it off the list with no verdict on the work: its machine
  // stays, as for work that won't be used.
  const dropAndGo = () => {
    if (marking || !settled()) return;
    setMarking(true);
    void markItemReviewed(queryClient, item, t, false, 'dismissed');
    onNext();
  };
  // Merge when green (Settings, off by default): reviewed now, and merged by
  // the daemon with the method picked here once the checks pass, at once
  // when they already do. The review goes on; the toast can take it back.
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const resolve = useMutation({
    mutationFn: ({ number, method }: { number: number; method: string }) => api.mergeWhenGreen(item.project, number, { method, agent: item.agent, fingerprint: item.fingerprint }),
    onMutate: () => {
      dropFromList(queryClient, item.ref);
      onNext();
    },
    onSuccess: (mark) =>
      toast(t('review.mergeWhenGreen.queued', { number: mark.number }), {
        description: item.title || item.agent,
        action: { label: t('review.mergeWhenGreen.cancel'), onClick: () => void cancelMergeWhenGreen(queryClient, item.project, mark.number, t) },
      }),
    onError: (err) => toast.error(t('review.mergeWhenGreen.failed', { error: errorMessage(err) })),
    onSettled: () => refreshInbox(queryClient),
  });
  const resolveAndGo = () => pr && !mergeDisabled && !resolve.isPending && settled() && resolve.mutate({ number: pr.number, method });
  // Merged, it's reviewed too (quietly: the "Merged" toast is the news) and
  // the review goes on to the next agent.
  // A project with no remote has no pull requests: its agent's branch is
  // merged here, into the branch it started from (MergeAgentRequest).
  const noRemote = !!projects.data?.find((p) => p.name === item.project)?.noRemote;
  const localMerge = !pr && noRemote && !past && !phone;
  const mergeHere = useMutation({
    mutationFn: () => api.mergeAgent(item.ref),
    onSuccess: (m) => {
      toast.success(t(m.upToDate ? 'review.mergeHere.upToDate' : 'review.mergeHere.done', { branch: m.branch, into: m.into }));
      void queryClient.invalidateQueries({ queryKey: ['diff', item.ref] });
      markReviewed();
    },
    onError: (err) => toast.error(t('review.mergeHere.failed', { error: errorMessage(err) })),
  });
  const mergeAndGo = () => {
    if (localMerge) return !mergeHere.isPending && settled() && mergeHere.mutate();
    // A phone's merge is confirmed there first, as its Pull requests' is.
    if (phone) return pr && !mergeDisabled && settled() && merge.request(pr, { method, done: markReviewed });
    return pr && !mergeDisabled && settled() && merge.mergeWith(pr, method, markReviewed);
  };
  // A merge can't be undone and M is one key, so from the keyboard it takes
  // two: the first arms it (the footer says so), a second within armMs merges.
  // A click on Merge is deliberate enough on its own.
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const id = setTimeout(() => setArmed(false), armMs);
    return () => clearTimeout(id);
  }, [armed]);
  const mergeKey = () => {
    if (!localMerge && (!pr || mergeDisabled)) return;
    if (!armed) return setArmed(true);
    setArmed(false);
    mergeAndGo();
  };
  // Send back opens a box over the footer; what's written goes to the
  // agent's chat (the daemon wakes its machine), and the review goes on.
  // Notes on the diff's lines go with it (ReviewNotes), the drafts listed
  // in its box. Enter is a new line there; Ctrl or ⌘ with it sends.
  const [changing, setChanging] = useState(false);
  const [note, setNote] = useState('');
  const changesBox = useRef<HTMLTextAreaElement>(null);
  const notes = useReviewNotes(item.ref, !phone, mediaItems);
  const pendingNotes = drafts(notes.notes);
  // Claims marked wrong go back with the notes; one with a note of its own
  // is said by its note.
  const wrongClaims = claims.filter((c) => c.mark === 'n' && !pendingNotes.some((n) => n.target === 'claim' && n.claim === c.id));
  const wrongText = wrongClaims.length ? `${t('review.claims.wrongIntro')}\n${wrongClaims.map((c) => `- ${c.text}`).join('\n')}` : '';
  const verdict = marksVerdict(claims, pendingNotes.length);
  // The review moves on as soon as they're sent: the daemon may have to start
  // the agent's machine before it answers. If they don't go, the agent is
  // back in the list, and what was written is in the toast, to copy.
  const send = useMutation({
    mutationFn: (text: string) => api.requestChanges(item.ref, { text: [wrongText, text].filter(Boolean).join('\n\n'), fingerprint: item.fingerprint, notes: pendingNotes.map((n) => n.id) }),
    onMutate: () => {
      dropFromList(queryClient, item.ref);
      toast(t('review.changesSent', { agent: item.agent }));
      onNext();
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: reviewNotesKey(item.ref) });
      refreshInbox(queryClient);
    },
    onError: (err, text) => {
      refreshInbox(queryClient);
      toast.error(t('review.changesFailed', { error: errorMessage(err) }), {
        description: text || undefined,
        action: text ? { label: t('common.copy'), onClick: () => window.agentbox.copyText(text) } : undefined,
      });
    },
  });
  const sendChanges = () => {
    const text = note.trim();
    if ((text || pendingNotes.length > 0 || wrongText) && !send.isPending) send.mutate(text);
  };
  // C focuses the box, opening it when it's closed.
  const requestChanges = () => {
    setChanging(true);
    changesBox.current?.focus();
  };
  // The merge slot is always there; it says why it can't merge.
  const footerReason = !pr ? t('review.mergeBlocked.none') : blocked === 'merged' ? t('review.mergeBlocked.merged') : blocked === 'closed' ? t('review.mergeBlocked.closed') : mergeReason;
  const mergeDisabled = !prOpen || !!mergeReason || merge.running.has(pr?.number ?? 0);
  const footerNote = mergeDisabled ? footerReason : merge.failed[pr?.number ?? 0] ? t('memory.pulls.mergeFailed', { error: merge.failed[pr?.number ?? 0] }) : '';
  // The one primary: merge here, without a remote; Merge when green while
  // the checks run (when it's on in Settings); Approve where there's no
  // open pull request to merge; else Merge.
  const whenGreen = !phone && !!settings.data?.mergeWhenGreen && prOpen && pr?.checks === 'pending' && !mergeDisabled;
  // A merge under way keeps Merge (disabled) where it is: the list already
  // reads the pull request as merged, and Approve there would take a second
  // click as a verdict on work whose merge may yet fail.
  const merging = !!pr && merge.running.has(pr.number);
  // With a claim marked wrong or a note waiting (M2), the primary is Send
  // back, and the merge waits under More.
  const sendBackFirst = verdict.sendBack && !merging && (!phone || !!phone.verdicts);
  const primary: 'local' | 'green' | 'approve' | 'merge' | 'sendBack' = sendBackFirst ? 'sendBack' : localMerge ? 'local' : merging ? 'merge' : whenGreen ? 'green' : !prOpen ? 'approve' : 'merge';
  const pressPrimary = () =>
    primary === 'sendBack' ? (changing ? sendChanges() : requestChanges()) : primary === 'local' || primary === 'merge' ? mergeKey() : primary === 'green' ? resolveAndGo() : reviewAndGo();
  // What goes back with Send back: the notes, and the claims marked wrong
  // with none of their own.
  const sendCount = pendingNotes.length + wrongClaims.length;
  const approveLabel = prOpen ? t('review.approveKeepPr') : t('review.approve');
  const approveHint = t('review.approveHint', { agent: item.agent });

  // J and K move through the diff's files: in the tree, the file picked; in
  // the list, the one scrolled to the top. Elsewhere they open the diff.
  const body = useRef<HTMLElement>(null);
  const proofView = useRef<ProofHandle>(null);
  const fileAt = useRef(-1);
  const stepFile = (by: number) => {
    if (!changesPane) return;
    if (stop !== 'diff') return setPicked('diff');
    const root = body.current;
    if (!root) return;
    const tree = [...root.querySelectorAll<HTMLElement>('[data-tree-file]')];
    if (tree.length) {
      const i = tree.findIndex((b) => b.getAttribute('aria-current') === 'true');
      const to = tree[step(i < 0 ? (by > 0 ? -1 : tree.length) : i, tree.length, by)];
      to?.click();
      to?.focus();
      return;
    }
    const files = [...root.querySelectorAll<HTMLElement>('[data-pull-file]')];
    if (!files.length) return;
    fileAt.current = step(fileAt.current < 0 && by < 0 ? files.length : fileAt.current, files.length, by);
    const file = files[fileAt.current];
    file.tabIndex = -1;
    file.scrollIntoView({ block: 'start' });
    file.focus({ preventScroll: true });
  };
  useEffect(() => {
    fileAt.current = -1;
    body.current?.scrollTo({ top: 0 });
  }, [stop]);

  const act = (action: ReviewAction) => {
    switch (action) {
      case 'merge':
        return awaiting && mergeKey();
      case 'requestChanges':
        return awaiting && requestChanges();
      case 'reviewed':
        return awaiting && reviewAndGo();
      case 'nextItem':
        if (next) onNext();
        return;
      case 'previousItem':
        if (canBack) onBack();
        return;
      case 'previousStop':
        return setPicked(stepStop(stops, stop, -1));
      case 'nextStop':
        return setPicked(stepStop(stops, stop, 1));
      case 'toggleRail':
        return setRailChosen(!rail);
      case 'toggleDiff':
        return changesPane && toggle('diff');
      case 'nextFile':
        return stepFile(1);
      case 'previousFile':
        return stepFile(-1);
      case 'openPr':
        if (pr) void window.agentbox.openExternal(pr.url);
        return;
      case 'tryIt':
        return tryIt();
      case 'previousMedia':
        return proofView.current?.step(-1);
      case 'nextMedia':
        return proofView.current?.step(1);
      case 'play':
        return proofView.current?.hold(true);
      case 'previousChapter':
        return proofView.current?.chapter(-1);
      case 'nextChapter':
        return proofView.current?.chapter(1);
      case 'compareMode':
        return proofView.current?.compareMode();
      case 'swapRecording':
        return proofView.current?.swap();
      case 'highlight':
        return proofView.current?.highlight();
      case 'zoomIn':
        return proofView.current?.zoom(1);
      case 'zoomOut':
        return proofView.current?.zoom(-1);
      case 'zoomReset':
        return proofView.current?.zoom(0);
      case 'markYes':
        return claim && markClaim('y');
      case 'markNo':
        return claim && markClaim('n');
      case 'pin':
        if (onProof && !proofView.current?.pin()) toast(t('review.pins.nothing'));
        return;
      case 'help':
        return setHelp((h) => !h);
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || isTyping(e.target as HTMLElement)) return;
    // Trying it with control on, the keys are the agent's desktop's.
    if (trying?.control) return;
    // Ctrl or ⌘ with Enter presses the primary (a merge, from the keyboard,
    // still twice).
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && awaiting && !help && !e.repeat) {
      e.preventDefault();
      return void pressPrimary();
    }
    let action = reviewShortcut(e);
    // N is the next agent, but on a claim it marks it wrong (Y right).
    if (action === 'nextItem' && claim) action = 'markNo';
    if (!action || (e.repeat && !repeatable(action))) return;
    // The gallery's keys are the media's: in the diff the arrows scroll,
    // Space presses the button that has focus, and a player with focus plays
    // and seeks itself. ↑ ↓ always walk the case, the diff being one stop
    // on it; the diff scrolls with the wheel, Page Up and Down, and J K.
    if (proofKey(action) && (!onProof || (action === 'play' && pressable(e.target as HTMLElement)) || seeking(action, e.target as HTMLElement))) return;
    // With the keys listed, only ? (or Esc) does anything: it closes them.
    if (help && action !== 'help') return;
    e.preventDefault();
    act(action);
  };
  // Space let go ends a pair's look at its before.
  const onKeyUp = (e: KeyboardEvent) => {
    if (e.key === ' ' && onProof && !isTyping(e.target as HTMLElement)) proofView.current?.hold(false);
  };

  // A past agent said what its report says: the Work page's rows no longer
  // carry it (lib/work.ts workQuery).
  const said = item.summary || report?.summary || '';
  const content = useRef<HTMLDivElement>(null);
  const caseData: CaseData = { task, report, said, proof: other, changes: item.changes, notes: pendingNotes.filter((n) => !n.target || n.target === 'diff').length, pr: phone ? undefined : pr, runs: detail.data?.checkRuns, tests, finish, adversarial, case: theCase, round };

  return (
    <>
      <DialogContent
        ref={content}
        className="inset-0 left-0 top-0 flex h-full max-h-none w-full max-w-none translate-x-0 translate-y-0 animate-fade-in flex-col gap-0 overflow-hidden rounded-none border-0 bg-chat p-0 shadow-none"
        data-review-carousel={item.ref}
        data-review-pane={stop}
        data-review-rail={rail ? 'shown' : 'hidden'}
        onKeyDown={onKeyDown}
        onKeyUp={onKeyUp}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          (event.currentTarget as HTMLElement | null)?.focus();
        }}
        // Esc closes what's over the review first: the keys, a note's box,
        // the Send back box, then the rail where it lies over the stage, then
        // goes back to the media from another stop. Then it leaves the review.
        onEscapeKeyDown={(event) => {
          if (help) {
            event.preventDefault();
            setHelp(false);
            content.current?.focus();
            return;
          }
          // With control on, Esc is the agent's desktop's; else it leaves Try it.
          if (trying) {
            event.preventDefault();
            if (!trying.control) leaveTry();
            return;
          }
          if (proofView.current?.pinning()) {
            event.preventDefault();
            proofView.current.pin(false);
            return;
          }
          if (noting) {
            event.preventDefault();
            setNoting(false);
            content.current?.focus();
            return;
          }
          if (notes.composing || notes.editing !== null) {
            event.preventDefault();
            notes.compose(null);
            notes.setEditing(null);
            return;
          }
          if (changing) {
            event.preventDefault();
            setChanging(false);
            content.current?.focus();
            return;
          }
          if (rail && !wide) {
            event.preventDefault();
            setRailChosen(false);
            return;
          }
          if (stop !== 'proof' && !claim && hasMedia && stops.includes('proof')) {
            event.preventDefault();
            setPicked('proof');
          }
        }}
      >
        <ReviewNotesContext.Provider value={notes}>
          {/* What it is, and whether it can merge: that line is the finding,
              read before anything else, the reason Merge waits if it does. */}
          <header className="relative grid min-w-0 gap-1.5 border-b border-line-faint px-5 pb-3 pr-14 pt-3" inert={help}>
            {/* The session's progress, M4: how far through what waits. */}
            {position && position.count > 1 && (
              <div className="absolute inset-x-0 top-0 h-0.5 bg-surface-strong" role="progressbar" aria-valuemin={0} aria-valuemax={position.count} aria-valuenow={position.n - 1} aria-label={t('review.progress', { n: position.n, count: position.count })} data-review-progress={`${position.n}/${position.count}`}>
                <div className="h-full bg-brand-400 transition-[width]" style={{ width: `${((position.n - 1) / position.count) * 100}%` }} />
              </div>
            )}
            <div className="flex min-w-0 items-center gap-3">
              <Button size="icon-sm" variant="ghost" onClick={() => setRailChosen(!rail)} aria-pressed={rail} aria-label={rail ? t('review.case.hide') : t('review.case.show')} title={`${rail ? t('review.case.hide') : t('review.case.show')} (F)`} data-review-rail-toggle>
                {rail ? <PanelLeftClose /> : <PanelLeftOpen />}
              </Button>
              <AIIcon ai={item.ai || 'claude'} className="size-5 shrink-0" />
              <DialogTitle className={cn('min-w-0 truncate text-display font-semibold leading-snug', !item.title && 'font-mono')} title={item.title || item.agent}>
                {item.title || item.agent}
              </DialogTitle>
              {item.verdict && (
                <Badge variant={item.verdict === 'dismissed' ? 'default' : item.verdict === 'changes' ? 'warning' : 'success'} className="shrink-0" data-review-verdict={item.verdict}>
                  <VerdictText item={item} />
                </Badge>
              )}
              <div className="ml-auto flex shrink-0 items-center gap-1">
                {position && position.count > 1 && (
                  <>
                    <Button size="icon-sm" variant="ghost" disabled={!canBack} onClick={onBack} title={`${t('review.backTitle')} (P)`} aria-label={t('review.key.previousItem')} data-review-back>
                      <ChevronLeft />
                    </Button>
                    <span className="font-mono text-caption tabular-nums text-subtle" data-review-agent-position={`${position.n}/${position.count}`}>
                      {t('review.position', { n: position.n, count: position.count })}
                    </span>
                    <Button size="icon-sm" variant="ghost" disabled={!next} onClick={onNext} title={next ? `${t('review.nextIs', { agent: next.title || next.agent })} (N)` : undefined} aria-label={t('review.key.nextItem')} data-review-next>
                      <ChevronRight />
                    </Button>
                  </>
                )}
                {onOpenChat && (
                  <Button size="sm" variant="ghost" className="h-7 max-sm:px-2" onClick={() => onOpenChat(item, past)} aria-label={t('review.chat')} data-review-chat>
                    <MessageSquare />
                    <span className="max-sm:hidden">{t('review.chat')}</span>
                  </Button>
                )}
                {!phone && <ShareButton agentRef={item.ref} compact className="lg:hidden" />}
                {!phone && <ShareButton agentRef={item.ref} className="max-lg:hidden" />}
                {pr && (
                  <Button size="sm" variant="ghost" className="h-7 max-sm:px-2" onClick={() => void window.agentbox.openExternal(pr.url)} title={t('pulls.detail.openOnGitHub')} aria-label={t('review.github')} data-review-github>
                    <ExternalLink />
                    <span className="max-sm:hidden">{t('review.github')}</span>
                    <Hint k="O" />
                  </Button>
                )}
              </div>
            </div>
            <Readiness item={item} pr={pr} blocked={footerReason} />
          </header>
          <div className="relative flex min-h-0 min-w-0 flex-1">
            {rail && (
              <CaseRail
                data={caseData}
                unfolded={unfolded}
                onUnfold={setUnfolded}
                stops={stops}
                at={stop}
                onPick={(s) => {
                  setPicked(s);
                  if (!wide) setRailChosen(false);
                }}
                inert={help}
                onTry={canTry ? tryIt : undefined}
                className={cn(!wide && 'absolute inset-y-0 left-0 z-20 max-w-[calc(100%-3rem)] border-r-line-strong bg-modal')}
              />
            )}
            <section ref={body} className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto overflow-x-hidden" inert={help} data-review-body>
              {trying && !claim && <TryStage agent={tryAgent} url={trying.url} control={trying.control} onControl={(control) => setTrying({ ...trying, control })} onBack={leaveTry} />}
              {stop === 'round' && round && !trying && <RoundStage agent={item.ref} project={item.project} round={round} media={mediaItems} proofRef={proofView} />}
              {stop === 'proof' &&
                !trying &&
                (media.isPending || caseLoading ? <div className="p-6 text-ui text-subtle">{t('common.loading')}</div> : <ReviewProof ref={proofView} key={item.ref} project={item.project} proof={other} pins={!phone} />)}
              {claim && shownProof && (
                <div className="flex min-h-0 flex-1 flex-col" data-review-slide="claim">
                  <div className="relative min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
                    {trying ? (
                      <TryStage agent={tryAgent} url={trying.url} control={trying.control} onControl={(control) => setTrying({ ...trying, control })} onBack={leaveTry} />
                    ) : media.isPending ? (
                      <div className="p-6 text-ui text-subtle">{t('common.loading')}</div>
                    ) : proofCount(shownProof.proof) > 0 ? (
                      <ReviewProof ref={proofView} key={claim.id} project={item.project} proof={shownProof.proof} start={shownProof.at} startMedia={shownProof.atMedia} focus={shownProof.focus} pins={!phone} />
                    ) : (
                      <GapStage claim={claim} onDiff={changesPane ? () => setPicked('diff') : undefined} onTry={canTry ? tryIt : undefined} />
                    )}
                  </div>
                  <ClaimCaption claim={claim} n={claimAt + 1} count={claims.length} source={theCase?.source ?? ''} onMark={markClaim} noting={noting} onNoting={setNoting} onTry={canTry ? tryIt : undefined} trying={!!trying} />
                </div>
              )}
              {stop === 'diff' &&
                !trying &&
                (phone && pr ? (
                  <div className="flex min-h-0 flex-1 flex-col" data-review-slide="changes">
                    {phone.files(item.project, pr)}
                  </div>
                ) : pr ? (
                  <div className="flex min-h-0 flex-1 flex-col bg-modal" data-review-slide="changes">
                    <PullRequestView
                      inline
                      bare
                      view="files"
                      project={item.project}
                      pr={pr}
                      canMerge={canMerge}
                      mergeRunning={merge.running.has(pr.number)}
                      mergeError={merge.failed[pr.number]}
                      onMerge={() => merge.request(pr)}
                      edits={labels.edits}
                      onToggleLabel={(label, on) => labels.toggleLabel(pr, label, on)}
                    />
                  </div>
                ) : (
                  <AgentDiff agent={item.ref} past={past} />
                ))}
              {stop === 'pr' && pr && !phone && !trying && (
                <div className="mx-auto grid w-full max-w-4xl content-start gap-4 p-5" data-review-details>
                  <section className="flex min-w-0 flex-col overflow-hidden rounded-xl border border-line" data-review-slide="pr">
                    <h3 className="flex min-w-0 items-center gap-2 border-b border-line-faint px-4 py-2 text-ui font-medium text-primary">
                      <GitPullRequest className="size-3.5 shrink-0 text-subtle" />
                      <span className="min-w-0 truncate">{pr.title}</span>
                      <span className="shrink-0 font-mono text-subtle">#{pr.number}</span>
                    </h3>
                    <PullRequestView
                      inline
                      bare
                      view="description"
                      project={item.project}
                      pr={pr}
                      canMerge={canMerge}
                      mergeRunning={merge.running.has(pr.number)}
                      mergeError={merge.failed[pr.number]}
                      onMerge={() => merge.request(pr)}
                      edits={labels.edits}
                      onToggleLabel={(label, on) => labels.toggleLabel(pr, label, on)}
                    />
                  </section>
                </div>
              )}
              {(stop === 'ci' || stop === 'tests' || stop === 'finish' || stop === 'adversarial') && !trying && <CheckStage stop={stop} project={item.project} data={caseData} />}
            </section>
          </div>
          {changing && (
            <div className="mx-4 mb-3 grid gap-2 rounded-xl border border-line-strong bg-well p-3" inert={help} data-review-changes-box>
              <div className="text-caption text-muted">{t('review.changesTo', { agent: item.agent })}</div>
              {wrongText && (
                <div className="grid gap-1 rounded-lg border border-rose-400/30 bg-modal px-2.5 py-2" data-review-wrong-claims>
                  <span className="text-caption font-medium text-rose-300">{t('review.claims.wrongGoing', { count: wrongClaims.length })}</span>
                  <ul className="grid list-disc gap-0.5 pl-4 text-ui text-primary [overflow-wrap:anywhere]">
                    {wrongClaims.map((c) => (
                      <li key={c.id}>{c.text}</li>
                    ))}
                  </ul>
                </div>
              )}
              <NotesList notes={notes.notes} />
              <textarea
                ref={changesBox}
                autoFocus={notes.editing === null}
                rows={pendingNotes.length > 0 ? 2 : 3}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    sendChanges();
                  }
                }}
                placeholder={pendingNotes.length > 0 ? t('review.notes.extra') : t('review.changesPlaceholder')}
                aria-label={t('review.requestChanges')}
                className="w-full resize-none rounded-lg bg-surface-faint px-2.5 py-2 text-ui text-primary outline-none ring-1 ring-line focus:ring-brand-400"
                data-review-changes-input
              />
              <div className="flex justify-end gap-2">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    setChanging(false);
                    content.current?.focus();
                  }}
                >
                  {t('common.cancel')}
                  <Hint k="Esc" />
                </Button>
                <Button size="sm" variant="primary" disabled={(!note.trim() && pendingNotes.length === 0 && !wrongText) || send.isPending} onClick={sendChanges} data-review-changes-send>
                  {send.isPending ? <LoaderCircle className="animate-spin" /> : <MessageSquareText />}
                  {t('review.changesSend')}
                  <Hint k={isMac ? '⌘ Enter' : 'Ctrl Enter'} />
                </Button>
              </div>
            </div>
          )}
          {!phone && <MergeWhenGreenNote item={item} />}
          {/* The verdict: Send back, More (Approve, Drop, and Merge when the
              primary is Merge when green), then why the primary waits, then
              the primary, last and loudest. Narrow, they wrap rather than
              drop their labels (UX test, finding 8). */}
          <div className="flex flex-wrap items-center gap-2 border-t border-line-faint bg-modal px-4 py-2.5" inert={help} data-review-actions>
            <Button size="sm" variant="ghost" className="max-md:hidden" onClick={() => setHelp(true)} aria-label={t('review.keys.title')} data-review-keys>
              <Keyboard />
              <Hint k="?" />
            </Button>
            {awaiting && phone && !phone.verdicts && !phone.merge ? (
              <span className="min-w-0 flex-1 text-caption text-subtle" data-review-phone-look>
                {t('review.phoneLookOnly')}
              </span>
            ) : awaiting ? (
              <>
                {(!phone || phone.verdicts) && (
                  <>
                    {primary !== 'sendBack' && (
                      <Button size="sm" variant="secondary" aria-expanded={changing} onClick={requestChanges} data-review-changes>
                        <Undo2 />
                        <span>{t('review.requestChanges')}</span>
                        {sendCount > 0 && <NotesCount n={sendCount} />}
                        <Hint k="C" />
                      </Button>
                    )}
                    <Menu open={moreOpen} onOpenChange={setMoreOpen}>
                      <MenuTrigger asChild>
                        <Button size="sm" variant="secondary" disabled={marking} data-review-more>
                          {t('review.more')}
                          <ChevronDown />
                        </Button>
                      </MenuTrigger>
                      <MenuContent className="w-80" align="start">
                        {primary !== 'approve' && (
                          <MenuItem icon={Check} onSelect={reviewAndGo} data-review-done>
                            <span className="grid gap-0.5">
                              <span className="flex items-center gap-2">
                                {approveLabel}
                                <Kbd>R</Kbd>
                              </span>
                              <span className="text-caption text-subtle" data-review-approve-hint>
                                {approveHint}
                              </span>
                            </span>
                          </MenuItem>
                        )}
                        {(primary === 'green' || (primary === 'sendBack' && !mergeDisabled)) && pr && (
                          <MenuItem icon={GitMerge} onSelect={mergeAndGo} data-review-merge-now>
                            {primary === 'sendBack' ? t('review.claims.mergeAnyway', { number: pr.number }) : t('review.mergeNow', { number: pr.number })}
                          </MenuItem>
                        )}
                        <MenuItem icon={Archive} onSelect={dropAndGo} data-review-drop>
                          <span className="grid gap-0.5">
                            {t('review.drop')}
                            <span className="text-caption text-subtle">{t('review.dropHint')}</span>
                          </span>
                        </MenuItem>
                      </MenuContent>
                    </Menu>
                  </>
                )}
                {/* Why the primary waits, or what it does, beside it; narrow,
                    on a line of its own under the actions. */}
                <span className={cn('ml-auto min-w-0 flex-1 truncate text-right text-caption text-muted', (footerNote || primary === 'approve') && 'max-sm:order-last max-sm:basis-full max-sm:text-left')} data-merge-blocked title={primary === 'approve' ? approveHint : footerReason}>
                  {primary === 'sendBack'
                    ? t(marks.wrong ? 'review.claims.sendBackWhy' : 'review.claims.sendBackNotes', { count: marks.wrong })
                    : primary === 'local'
                    ? t('review.mergeHere.note')
                    : primary === 'approve'
                      ? approveHint
                      : primary === 'green'
                        ? t('review.mergeWhenGreen.why')
                        : armed && pr && !mergeDisabled
                          ? <span className="text-primary" data-review-merge-armed>{t('review.mergeArmed', { number: pr.number })}</span>
                          : footerNote}
                </span>
                {primary === 'sendBack' ? (
                  <Button size="sm" variant="primary" aria-expanded={changing} onClick={pressPrimary} data-review-changes data-review-primary="sendBack">
                    <Undo2 />
                    <span>{t('review.claims.sendBack', { count: sendCount })}</span>
                    <Hint k="C" onPrimary />
                  </Button>
                ) : phone && !phone.merge && primary !== 'approve' ? null : primary === 'local' ? (
                  <Button size="sm" variant="primary" disabled={mergeHere.isPending} title={t('review.mergeHere.title', { base: item.baseRef || 'main' })} onClick={mergeAndGo} data-review-merge-here>
                    {mergeHere.isPending ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
                    <span>{t('review.mergeHere', { base: item.baseRef && item.baseRef !== 'HEAD' ? item.baseRef : 'main' })}</span>
                    <Hint k="M" onPrimary />
                  </Button>
                ) : primary === 'approve' ? (
                  (!phone || phone.verdicts) && (
                    <Button size="sm" variant="primary" disabled={marking} onClick={reviewAndGo} title={approveHint} data-review-done data-review-primary="approve">
                      <Check />
                      <span>{approveLabel}</span>
                      <Hint k="R" onPrimary />
                    </Button>
                  )
                ) : primary === 'green' && pr ? (
                  <Button size="sm" variant="primary" disabled={resolve.isPending} onClick={resolveAndGo} title={t('review.mergeWhenGreen')} data-review-merge-when-green data-review-primary="green">
                    <Clock />
                    <span>{t('review.mergeWhenGreenNumber', { number: pr.number })}</span>
                    <Hint k={isMac ? '⌘ Enter' : 'Ctrl Enter'} onPrimary />
                  </Button>
                ) : (
                  <div className="flex shrink-0 items-stretch" data-review-merge-split data-review-primary="merge">
                    <Button size="sm" variant="primary" className="rounded-r-none" disabled={mergeDisabled} title={footerReason ?? t(methodLabels[method] ?? 'memory.pulls.merge')} onClick={mergeAndGo} data-review-merge data-merge-method={method}>
                      {pr && merge.running.has(pr.number) ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
                      <span>{pr ? t('review.mergeNumber', { number: pr.number }) : t('review.noPullRequest')}</span>
                      {pr && marks.unmarked > 0 && <span className="opacity-80" data-review-unmarked={marks.unmarked}>· {t('review.claims.unmarked', { count: marks.unmarked })}</span>}
                      {!mergeDisabled && <Hint k="M" onPrimary />}
                    </Button>
                    <Menu open={methodOpen} onOpenChange={setMethodOpen}>
                      <MenuTrigger asChild>
                        <Button size="sm" variant="primary" className="rounded-l-none border-l border-white/25 px-1.5" disabled={mergeDisabled} aria-label={t('memory.pulls.method')} data-review-merge-method>
                          <ChevronDown />
                        </Button>
                      </MenuTrigger>
                      <MenuContent className="min-w-40">
                        {merge.methods.map((m) => (
                          <MenuItem key={m} icon={m === method ? Check : undefined} onSelect={() => pickMethod(m)} data-merge-option={m}>
                            {methodLabels[m] ? t(methodLabels[m]) : m}
                          </MenuItem>
                        ))}
                      </MenuContent>
                    </Menu>
                  </div>
                )}
              </>
            ) : (
              <span className="ml-auto min-w-0 truncate text-caption text-subtle" data-review-looked>
                {t(past ? 'review.lookOnly.past' : item.verdict ? 'review.lookOnly.reviewed' : item.fingerprint ? 'review.lookOnly.done' : 'review.lookOnly.working')}
              </span>
            )}
          </div>
          {help && (
            <KeysHelp
              onClose={() => {
                setHelp(false);
                content.current?.focus();
              }}
            />
          )}
        </ReviewNotesContext.Provider>
      </DialogContent>
      {merge.dialog}
    </>
  );
}

// useWide is whether the window has room for the rail beside the stage.
function useWide(): boolean {
  const query = '(min-width: 1024px)';
  const [wide, setWide] = useState(() => typeof window === 'undefined' || window.matchMedia(query).matches);
  useEffect(() => {
    const list = window.matchMedia(query);
    const on = () => setWide(list.matches);
    list.addEventListener('change', on);
    return () => list.removeEventListener('change', on);
  }, []);
  return wide;
}

// Hint is a button's key, left out where the window is narrow.
function Hint({ k, onPrimary }: { k: string; onPrimary?: boolean }) {
  return (
    <span className={cn('max-md:hidden', onPrimary && '[&_kbd]:border-white/30 [&_kbd]:bg-white/15 [&_kbd]:text-white')} aria-hidden>
      <Kbd>{k}</Kbd>
    </span>
  );
}

// NotesCount is how many line notes wait to go with Request changes.
function NotesCount({ n }: { n: number }) {
  return (
    <span className="rounded-full bg-amber-400/20 px-1.5 text-caption font-semibold tabular-nums text-amber-200 [:root[data-appearance=light]_&]:text-amber-700" data-review-notes-count>
      {n}
    </span>
  );
}
const outcomeVariants: Record<string, 'success' | 'warning' | 'danger' | 'default'> = { done: 'success', partial: 'warning', blocked: 'warning', failed: 'danger' };

// outcomeLabels names a report's status.
export const outcomeLabels: Record<string, MessageKey> = {
  done: 'work.outcome.done',
  partial: 'work.outcome.partial',
  blocked: 'work.outcome.blocked',
  failed: 'work.outcome.failed',
  working: 'work.outcome.working',
};

// OutcomeBadge is what came of an agent's work, as its report says.
export function OutcomeBadge({ outcome }: { outcome: string }) {
  const t = useT();
  if (!outcome) return null;
  return (
    <Badge variant={outcomeVariants[outcome] ?? 'default'} className="shrink-0" title={outcome === 'working' ? undefined : t('work.outcome.tip')} data-work-outcome={outcome}>
      {outcomeLabels[outcome] ? t(outcomeLabels[outcome]) : outcome}
    </Badge>
  );
}

// AgentDiff is the agent's whole diff, for an agent that opened no pull
// request: file by file, as the pull request's are, notes and all. A past
// agent's is its kept branch's. A session's header shows its agents' together
// (chat/SessionHeader.tsx).
export function AgentDiff({ agent, past }: { agent: string; past?: boolean }) {
  const t = useT();
  const diff = useQuery({ queryKey: ['diff', agent, !!past], queryFn: () => (past ? api.archivedDiff(agent) : api.diff(agent)) });
  if (diff.error) return <Notice className="m-5">{t('review.diffUnavailable', { error: errorMessage(diff.error) })}</Notice>;
  if (!diff.data) return <div className="p-6 text-ui text-subtle">{t('common.loading')}</div>;
  return (
    <div className="grid min-w-0 flex-1 content-start gap-3 bg-sunken p-4" data-review-diff>
      {splitGitDiff(diff.data).map((f) => (
        <AgentFileDiff key={f.path} path={f.path} patch={f.patch} />
      ))}
    </div>
  );
}

export function AgentFileDiff({ path, patch }: { path: string; patch: string }) {
  const t = useT();
  const lines = useMemo(() => parsePatch(patch), [patch]);
  const tokens = useHighlighted(lines, languageOfPath(path));
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-line-faint" data-pull-file={path}>
      <div className="truncate bg-surface-raised/40 px-3 py-2 font-mono text-ui text-secondary" title={path}>
        {path}
      </div>
      {lines.length > 0 ? (
        <div className="overflow-x-auto border-t border-line-faint bg-well" data-pull-diff={path}>
          <DiffTable path={path} lines={lines} tokens={tokens} />
        </div>
      ) : (
        <p className="px-3 py-2 text-caption text-subtle">{t('pulls.detail.noDiff')}</p>
      )}
    </div>
  );
}

// Readiness is the header's second line: whether the work can merge, in one
// sentence (why Merge waits, the same words as beside it, or that it's
// ready), then what it is: its pull request, the branch into its base, how
// much it changed and when it finished. Colour is on the sentence's icon
// alone; the figures carry their signs.
function Readiness({ item, pr, blocked }: { item: T.ReviewItem; pr?: T.PullRequest; blocked?: string }) {
  const t = useT();
  const head = pr?.headBranch || item.branch;
  const state = !pr ? 'none' : pr.state === 'merged' ? 'merged' : blocked ? 'blocked' : pr.checks === 'pending' ? 'pending' : 'ready';
  const Icon = { none: CircleDashed, merged: GitMerge, blocked: CircleX, pending: CircleDot, ready: CircleCheck }[state];
  const tone = { none: 'text-faint', merged: 'text-subtle', blocked: 'text-rose-400', pending: 'text-amber-400', ready: 'text-emerald-400' }[state];
  const sentence = blocked ?? t(state === 'pending' ? 'review.readyPending' : 'review.ready', { base: pr?.baseBranch || '' });
  const dot = (
    <span aria-hidden className="text-faint">
      ·
    </span>
  );
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 pl-8 text-caption text-subtle" data-review-readiness={state} data-review-pr-state={pr?.state} data-review-checks={pr?.checks || undefined}>
      <span className="flex shrink-0 items-center gap-1.5 text-body text-primary">
        <Icon className={cn('size-4 shrink-0', tone)} />
        {sentence}
      </span>
      {pr && (
        <>
          {dot}
          <PrNumberLink pr={pr} className="shrink-0 font-mono" />
        </>
      )}
      {head && (
        <>
          {dot}
          <span className="flex min-w-0 items-center gap-1 font-mono">
            <GitBranch className="size-3 shrink-0 text-faint" />
            <span className="min-w-0 truncate">{head}</span>
            {pr?.baseBranch && <span className="shrink-0">→ {pr.baseBranch}</span>}
          </span>
        </>
      )}
      {item.changes && item.changes.files > 0 && (
        <>
          {dot}
          <span className="shrink-0">
            {t('pulls.detail.files', { count: item.changes.files })}{' '}
            <span className="font-mono tabular-nums">
              +{item.changes.insertions} −{item.changes.deletions}
            </span>
          </span>
        </>
      )}
      {dot}
      <span className="shrink-0">{t('review.finished', { when: timeAgo(item.finishedAt) })}</span>
      {item.machineKept && (
        <Badge variant="warning" data-review-machine-kept>
          {t('review.machineKept')}
        </Badge>
      )}
    </div>
  );
}

// KeysHelp is the ? overlay: every key the review takes. It holds focus
// while it's open (the review behind it is inert), and ?, Esc or a click
// outside it closes it.
function KeysHelp({ onClose }: { onClose: () => void }) {
  const t = useT();
  const close = useRef<HTMLButtonElement>(null);
  useEffect(() => close.current?.focus(), []);
  const row = (keys: readonly string[], label: string) => (
    <li key={label} className="flex items-center gap-3">
      <span className="flex w-24 shrink-0 justify-end gap-1">
        {keys.map((k) => (
          <Kbd key={k}>{k}</Kbd>
        ))}
      </span>
      <span className="text-secondary">{label}</span>
    </li>
  );
  return (
    <div className="absolute inset-0 z-20 flex items-center justify-center bg-scrim p-6" onClick={onClose} data-review-keys-help>
      <div role="dialog" aria-modal aria-labelledby="review-keys-title" className="grid w-full max-w-md gap-4 rounded-2xl border border-line-strong bg-modal p-5 shadow-pop" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center gap-2">
          <Keyboard className="size-4 text-subtle" />
          <h2 id="review-keys-title" className="flex-1 text-body font-semibold text-title">
            {t('review.keys.title')}
          </h2>
          <button ref={close} type="button" onClick={onClose} aria-label={t('common.close')} className="rounded-md p-1 text-subtle transition-colors hover:bg-surface-raised hover:text-primary">
            <X className="size-4" />
          </button>
        </div>
        <ul className="grid gap-2 text-ui">
          {reviewKeys.map((k) => row(k.keys, t(keyLabels[k.action])))}
          {row([isMac ? '⌘ Enter' : 'Ctrl Enter'], t('review.key.send'))}
          {row(['Esc'], t('review.key.close'))}
        </ul>
        <p className="text-caption text-subtle">{t('review.keys.typing')}</p>
      </div>
    </div>
  );
}
