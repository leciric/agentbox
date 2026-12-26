import { useMutation, useQuery, useQueryClient, type InfiniteData, type QueryClient } from '@tanstack/react-query';
import { Archive, Ban, Check, ChevronLeft, Clock, ExternalLink, GitBranch, GitMerge, GitPullRequest, History, LoaderCircle, MessageSquare, MessageSquareText, MousePointerClick, PanelRight, Undo2 } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { pagesFor } from '../lib/pages';
import { hasChangesPane, usePhoneReview } from '../lib/phoneReview';
import { projectLabel } from '../lib/projectName';
import { pageItems, refreshInbox, type useReviewPages, withoutAgent } from '../lib/inboxPages';
import { type Proof, type Walk, goForward, isTyping, latestAdversarial, latestReview, mergeBlock, mergeBlockReason, pressable, nextPending, proofOf, remainingAfter, wrapWalk, walkItems, walkOrder, queueOf } from '../lib/review';
import { claimIdOf, claimProof, isClaimStop, otherProof, proofCount, runState, stopsOf, testReports, testTotals, tryUrl, withMark, type Stop } from '../lib/reviewCase';
import { checksOf, deckOf, deckShortcut, markOf, noteBody, primaryOf, reasonFor, tallyOf, type DeckCard, type Mark, type Reason } from '../lib/reviewDeck';
import { defaultMethod, loadMethodPrefs, rememberMethod } from '../lib/mergeMethod';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { languageOfPath, parsePatch } from '../lib/pulls';
import { drafts, parseNumstat, splitGitDiff, type DiffFileStat } from '../lib/reviewNotes';
import { awaitingReview } from '../lib/work';
import { DiffTable, useHighlighted } from './DiffTable';
import { FlaggedFiles, scrollToFile, useFlaggedFiles } from './FlaggedFiles';
import { ReviewNotesContext, reviewNotesKey, useReviewNotes } from './ReviewNotes';
import { ReviewProof, type ProofHandle } from './ReviewProof';
import { EvidenceReview } from './ReviewEvidence';
import { RiskReason } from './ReviewOrder';
import { ShareButton } from './ShareButton';
import { useProjectPages } from './pages/usePages';
import { pullDetailQuery, PullRequestView } from './PullRequestModal';
import { CaseRail, CheckStage, type CaseData } from './ReviewCase';
import { Answered, Banner, CardHead, ChecksBadge, Closing, DeckKeys, Dots, Drawer, FilesDiff, Finding, Fold, Hint, labelsOf, Missing, MoreButton, NBox, prefillOf, questionOf, reasonLabel, riskNote, Verdicts } from './ReviewDeck';
import { RoundStage } from './ReviewRound';
import { TryStage } from './ReviewTry';
import { cancelMergeWhenGreen, MergeWhenGreenNote } from './MergeWhenGreen';
import { methodLabels, usePullLabels, usePullMerge } from './PullRequestsPanel';
import { AIIcon } from './state';
import { ConfirmDialog } from './ConfirmDialog';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Kbd, Notice } from './ui/card';
import { Dialog, DialogContent, DialogTitle } from './ui/dialog';
import { Menu, MenuContent, MenuItem, MenuTrigger } from './ui/menu';

// "Ready to review" is the agents that finished and wait for the user to look
// at their work, riskiest or newest first (ReviewOrder.tsx), and the ones already reviewed (v2/ReviewV2.tsx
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
  // The desktop reviews on one page of evidence (ReviewEvidence.tsx); the
  // phone's web app keeps the claim deck (ReviewCarousel, below).
  const phone = usePhoneReview();
  const items = walkItems(pageItems(pages.data), session?.project);
  const current = session && (items.find((i) => i.ref === session.item.ref) ?? session.item);
  // Work that waits for no verdict (Work's past, reviewed or running agents)
  // is looked at on its own: there's nothing to walk on to.
  const alone = !!session && !!work && work(session.item.ref)?.status !== 'review';
  const order = session && !alone ? walkOrder(session) : null;
  const next = session && order ? nextPending(order, session.item.ref, items) : undefined;
  const queue = order ? queueOf(order, items) : null;
  // Opening work that came back from a Send back takes its "Updated" off the
  // lists: the daemon keeps that it was seen (POST .../round/seen).
  const queryClient = useQueryClient();
  const seen = current?.updated ? current.ref : undefined;
  useEffect(() => {
    if (!seen) return;
    api
      .seeRound(seen)
      .then(() => refreshInbox(queryClient))
      .catch(() => undefined);
  }, [seen, queryClient]);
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
      {current && !phone && <EvidenceReview key={current.ref} item={current} work={work?.(current.ref)} onNext={advance} onReopen={(i) => onSession({ item: i, order: null, project: session?.project })} onClose={() => onSession(null)} />}
      {current && phone && (
        <ReviewCarousel
          key={current.ref}
          item={current}
          work={work?.(current.ref)}
          next={next}
          onNext={advance}
          onReopen={(i) => onSession({ item: i, order: null, project: session?.project })}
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
            {isNew && <span className="shrink-0 rounded-full bg-brand-500 px-1.5 text-caption font-medium leading-4 text-on-brand">{t('review.new')}</span>}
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
export function dropFromList(queryClient: QueryClient, ref: string) {
  queryClient.setQueriesData<T.ReviewPage | InfiniteData<T.ReviewPage, string>>({ queryKey: ['review'] }, (data) => withoutAgent(data, ref));
}

function VerdictText({ item, now }: { item: T.ReviewItem; now?: number }) {
  const t = useT();
  const when = item.reviewedAt ? timeAgo(item.reviewedAt, now) : '';
  return <>{t(item.verdict === 'dismissed' ? 'review.verdict.dismissed' : item.verdict === 'declined' ? 'review.verdict.declined' : item.verdict === 'changes' ? 'review.verdict.changes' : 'review.verdict.reviewed', { when })}</>;
}

// settleMs is how long after an agent comes up its verdicts wait before
// taking a click.
const settleMs = 400;

// isMac picks ⌘ over Ctrl in the hints.
const isMac = typeof navigator !== 'undefined' && navigator.platform.startsWith('Mac');

// The deck's own marks, on the machines' cards (a gap, a file no claim
// explains, a finding): the daemon keeps a claim's mark against its finish,
// and these are kept the same way, by this browser, against the work as
// reviewed (its fingerprint), so reopening the review finds them.
const localKey = (item: T.ReviewItem) => `agentbox.reviewDeck.${item.ref}.${item.fingerprint}`;
function loadLocal(key: string): Record<string, 'y' | 'n'> {
  try {
    const v = JSON.parse(localStorage.getItem(key) ?? '{}') as unknown;
    return v && typeof v === 'object' ? (v as Record<string, 'y' | 'n'>) : {};
  } catch {
    return {};
  }
}

// noteSubject is what a note on a card says it's on, short enough for the
// daemon (500 bytes of a claim's text).
const noteSubject = (s: string) => (s.length > 160 ? `${s.slice(0, 159)}…` : s);

// toLook is how many cards an agent in the walk has for you, at a glance:
// its claims not checked or marked, and its gaps.
const toLook = (glance: T.CaseGlance | undefined) => (glance ? glance.claims.filter((c) => c.status !== 'checked' && !c.mark).length + (glance.gaps ?? 0) : 0);

// An undo is the marks one Y or N changed, as they were, and where it was.
interface Undo {
  at: number;
  card: string;
  marks: { id: string; local: boolean; was: Mark }[];
}

// ReviewCarousel is one agent's review: the claim deck (ReviewDeck.tsx,
// lib/reviewDeck.ts), over the whole window. The top bar says what it is,
// how far through the cards you are (the dots), whether the checks pass
// (one badge) and opens Details, which holds today's case: the rail and
// its stages (ReviewCase.tsx). Below, one card at a time: its question, its
// proof filling the stage, N and Y. Y marks it and goes on; N opens a box
// for why, which becomes a note that goes back with Send back. The machines
// choose the cards: the agent's claims that need you, then what it didn't
// say. After the last, the closing card: your marks, your ask, what's left
// open and the one primary, Merge or Send back. Every action has a key (?
// lists them); none fires while typing. Opening an agent only sees it; a
// verdict records it and goes on to the next agent.
function ReviewCarousel({
  item,
  work,
  next,
  onNext,
  onReopen,
  onOpenChat,
}: {
  item: T.ReviewItem;
  // work is the agent as the Work page lists it: whether it's a past agent,
  // its task and its report.
  work?: T.WorkItem;
  next?: T.ReviewItem;
  onNext: () => void;
  onReopen: (item: T.ReviewItem) => void;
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
  // The case: the agent's claims and the proof for each, as the finish
  // reviewer mapped them or the daemon inferred them. A past agent's machine
  // is gone: it is reviewed without claims. Round two, which reads the
  // worktree's diff, stays the computer's.
  const caseOn = !past;
  const caseKey = ['reviewCase', item.ref];
  const caseQuery = useQuery({ queryKey: caseKey, queryFn: () => api.reviewCase(item.ref), enabled: caseOn, retry: false });
  const theCase = caseQuery.data;
  const claims = theCase?.claims ?? [];
  const roundQuery = useQuery({ queryKey: ['reviewRound', item.ref], queryFn: () => api.reviewRound(item.ref), enabled: caseOn && !phone, retry: false });
  const round = roundQuery.data ?? undefined;
  const [unfolded, setUnfolded] = useState(false);
  const caseLoading = caseOn && (caseQuery.isPending || (!phone && roundQuery.isPending));
  // Merge, Approve and Send back are verdicts on work that waits for one;
  // anything else is only looked at.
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
  // Its check runs, for the badge and Details' CI. Read again whenever the
  // project's pull requests are (the pulls event), so a rerun that fails
  // doesn't leave the badge saying they passed.
  const detail = useQuery({ ...pullDetailQuery(item.project, pr?.number ?? 0), enabled: !!pr && !phone });
  const pullsRead = pulls.dataUpdatedAt;
  useEffect(() => {
    if (pullsRead && pr) void queryClient.invalidateQueries({ queryKey: pullDetailQuery(item.project, pr.number).queryKey });
    // Only a new read of the list says to.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pullsRead]);
  const proof = proofOf(mediaItems, phone ? [] : pagesFor(pages.data, item.ref));
  const tests = testReports(mediaItems);
  // With claims, Details' media is what no claim points at.
  const other = claims.length ? otherProof(proof, claims) : proof;
  const changesPane = hasChangesPane(phone, pr);
  const checks = checksOf({ runs: detail.data?.checkRuns, prChecks: pr?.checks, tests: tests.length ? testTotals(tests) : undefined, finish, adversarial });

  // The notes: what N said on each card (a claim note, on the card's ID),
  // and the line notes and pins of Details, all going back with Send back.
  // The phone can't keep notes: what N says there is kept here and goes in
  // Send back's text.
  const notes = useReviewNotes(item.ref, !phone, mediaItems);
  const pendingNotes = drafts(notes.notes);
  const [phoneNotes, setPhoneNotes] = useState<Record<string, string>>({});
  const noteOn = (id: string) => pendingNotes.find((n) => n.target === 'claim' && n.claim === id);
  const noted = new Set([...pendingNotes.filter((n) => n.target === 'claim' && n.claim).map((n) => n.claim!), ...Object.keys(phoneNotes)]);

  // The cards, and the marks on them.
  const [openFold, setOpenFold] = useState(false);
  const key = localKey(item);
  const [local, setLocal] = useState(() => loadLocal(key));
  useEffect(() => {
    try {
      localStorage.setItem(key, JSON.stringify(local));
    } catch {
      // Private mode, or full: the marks still hold while the review's open.
    }
  }, [key, local]);
  const cards = deckOf({ case: theCase, adversarial, media: proofCount(proof) > 0, openFold });
  const marks = cards.map((c) => markOf(c, local, noted));
  const tally = tallyOf(marks);
  const kept = claims.filter((c) => c.carried);
  const folded = cards.find((c) => c.kind === 'checked')?.claims?.length ?? 0;
  const loading = caseLoading || media.isPending;
  // Where the deck is: a card, or the closing card ('end'). It opens on the
  // first card not marked, every card marked on the closing card, and with
  // nothing to walk, there.
  const [picked, setPicked] = useState<number | 'end'>();
  const opening: number | 'end' = !cards.length ? 'end' : tally.first >= 0 ? tally.first : 'end';
  const at: number | 'end' = loading ? 0 : picked === undefined ? opening : picked === 'end' || !cards.length ? 'end' : Math.min(picked, cards.length - 1);
  const card = at === 'end' || loading ? undefined : cards[at];
  const cardAt = typeof at === 'number' ? at : -1;
  const narrow = !useWide('(min-width: 640px)');

  // Details: the rail (CaseRail) and the stop picked in it, over the card.
  // With nothing to walk, the closing card offers it beside Ask for proof.
  const [details, setDetails] = useState(false);
  const [stop, setStop] = useState<Stop>();
  const flagged = useFlaggedFiles(item.ref);
  const stops = stopsOf({ media: proofCount(other) > 0, diff: changesPane, pr: !!pr && !phone, ci: !!pr && !phone, tests: tests.length > 0, finish: !!finish, adversarial: !!adversarial, claims: claims.map((c) => c.id), round: !!round });
  // Details opens on what changed since the verdict, on round two; else the
  // media no claim points at, when there's any; else the changes.
  const firstStop: Stop = stops.includes('round') ? 'round' : proofCount(other) > 0 || !changesPane ? 'proof' : 'diff';
  const shownStop = stop && stops.includes(stop) && !isClaimStop(stop) ? stop : narrow ? undefined : firstStop;
  const openDetails = (s?: Stop) => {
    setStop(s);
    setDetails(true);
  };
  const checksStop: Stop | undefined = pr && !phone ? 'ci' : tests.length ? 'tests' : finish ? 'finish' : adversarial ? 'adversarial' : undefined;

  // Try it: the agent's own app on its desktop, in the card's stage, while
  // its machine is kept. Never for a past agent, nor on the phone.
  const canTry = !phone && !past;
  const [trying, setTrying] = useState<{ url: string; control: boolean } | null>(null);
  const content = useRef<HTMLDivElement>(null);
  const focusDeck = () => content.current?.focus();
  const leaveTry = () => {
    setTrying(null);
    focusDeck();
  };
  const tryIt = () => canTry && setTrying((was) => (was ? null : { url: tryUrl(card?.claim, mediaItems), control: true }));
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
  // A mark is an answer: a phone without that scope only looks.
  const canMark = awaiting && (!phone || phone.verdicts);
  const [nbox, setNbox] = useState<{ reason: Reason; text: string } | null>(null);
  const [help, setHelp] = useState(false);
  // said is what N said on each card, so N again starts from it, and Y
  // after N keeps it as a draft here while its note goes.
  const [said, setSaid] = useState<Record<string, { reason: Reason; text: string }>>({});
  const undos = useRef<Undo[]>([]);
  const proofView = useRef<ProofHandle>(null);

  const go = (to: number | 'end') => {
    setPicked(to === 'end' ? 'end' : Math.max(0, Math.min(cards.length - 1, to)));
    setNbox(null);
    setTrying(null);
    focusDeck();
  };
  const advance = () => go(cardAt >= 0 && cardAt < cards.length - 1 ? cardAt + 1 : 'end');
  const setMark = (c: DeckCard, value: 'y' | 'n') => {
    const changed: Undo['marks'] = [];
    const claimMark = (cl: T.CaseClaim) => {
      changed.push({ id: cl.id, local: false, was: cl.mark === 'y' || cl.mark === 'n' ? cl.mark : undefined });
      mark.mutate({ id: cl.id, value });
    };
    if (c.kind === 'claim' && c.claim) claimMark(c.claim);
    else if (c.kind === 'checked') c.claims?.forEach(claimMark);
    else {
      changed.push({ id: c.id, local: true, was: local[c.id] });
      setLocal((l) => ({ ...l, [c.id]: value }));
    }
    undos.current.push({ at: cardAt, card: c.id, marks: changed });
  };
  const dropNote = (id: string) => {
    const n = noteOn(id);
    if (n) notes.remove(n.id);
    setPhoneNotes((p) => {
      if (!(id in p)) return p;
      const rest = { ...p };
      delete rest[id];
      return rest;
    });
  };
  const yes = () => {
    if (!card || !canMark) return;
    // Y after N: the note doesn't go, but what it said stays in said.
    dropNote(card.id);
    setMark(card, 'y');
    advance();
  };
  const no = () => {
    if (!card || !canMark) return;
    // N on the fold opens it: its claims become cards, the first in its place.
    if (card.kind === 'checked') {
      setOpenFold(true);
      return focusDeck();
    }
    setNbox(said[card.id] ?? { reason: reasonFor(card), text: prefillOf(t, card) });
  };
  const keepNo = async (sendNow: boolean) => {
    if (!card || !nbox) return;
    const body = noteBody(reasonLabel(t, nbox.reason, card), nbox.text);
    setSaid((s) => ({ ...s, [card.id]: nbox }));
    setMark(card, 'n');
    setNbox(null);
    const existing = noteOn(card.id);
    const subject = noteSubject(questionOf(t, card));
    // The deck goes on at once (the box's going took the focus with it);
    // Send back now waits for the note, so it goes too.
    if (!sendNow) advance();
    else focusDeck();
    if (phone) setPhoneNotes((p) => ({ ...p, [card.id]: `${subject} — ${body}` }));
    else if (existing) await notes.edit(existing.id, body);
    else await notes.addOn({ target: 'claim', claim: card.id, claimText: subject }, body);
    if (sendNow) sendChanges();
  };
  const undo = () => {
    const u = undos.current.pop();
    if (!u) return toast(t('review.deck.nothingToUndo'));
    for (const m of u.marks) {
      if (!m.local) mark.mutate({ id: m.id, value: m.was ?? '' });
      else
        setLocal((l) => {
          const rest = { ...l };
          if (m.was) rest[m.id] = m.was;
          else delete rest[m.id];
          return rest;
        });
    }
    if (!u.marks.some((m) => m.was === 'n')) dropNote(u.card);
    go(u.at < 0 ? 'end' : u.at);
    toast(t('review.deck.undone'));
  };

  const labels = usePullLabels(item.project);
  // The review's own "Merged" toast says whose it was and where it went.
  // There's no Undo: a merge can't be taken back.
  const merge = usePullMerge(
    item.project,
    (merged) => {
      toast.success(t('review.merged', { number: merged.number, agent: item.agent, base: merged.baseBranch || item.pr?.baseBranch || '' }), { description: merged.title });
      // Recorded once GitHub took it: a merge that fails leaves the agent in
      // the inbox, where the failure toast can bring it back.
      void markItemReviewed(queryClient, item, t, true);
    },
    {
      quiet: true,
      confirmed: !!phone,
      // The review moves on the moment Merge is confirmed.
      onStart: () => {
        setMarking(true);
        dropFromList(queryClient, item.ref);
        onNext();
      },
      reopen: () => {
        refreshInbox(queryClient);
        onReopen(item);
      },
    },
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
  const [moreOpen, setMoreOpen] = useState(false);
  const method = pickedMethod && merge.methods.includes(pickedMethod) ? pickedMethod : defaultMethod(merge.methods, loadMethodPrefs(), item.project);
  const pickMethod = (m: string) => {
    setPickedMethod(m);
    rememberMethod(item.project, m);
  };
  const prOpen = pr?.state === 'open';
  // The review going on to the next agent is the news, so it marks quietly.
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
  // the daemon with the method picked here once the checks pass.
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const resolve = useMutation({
    mutationFn: ({ number, method }: { number: number; method: string }) => api.mergeWhenGreen(item.project, number, { method, agent: item.agent, fingerprint: item.fingerprint }),
    onMutate: () => {
      dropFromList(queryClient, item.ref);
      onNext();
    },
    onSuccess: (m) =>
      toast(t('review.mergeWhenGreen.queued', { number: m.number }), {
        description: item.title || item.agent,
        action: { label: t('review.mergeWhenGreen.cancel'), onClick: () => void cancelMergeWhenGreen(queryClient, item.project, m.number, t) },
      }),
    onError: (err) => toast.error(t('review.mergeWhenGreen.failed', { error: errorMessage(err) })),
    onSettled: () => refreshInbox(queryClient),
  });
  const mergeDisabled = !prOpen || !!mergeReason || merge.running.has(pr?.number ?? 0);
  const resolveAndGo = () => pr && !mergeDisabled && !resolve.isPending && settled() && resolve.mutate({ number: pr.number, method });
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
  // Merge, from the closing card: a deliberate press there, after every
  // card, so one is enough.
  const mergeAndGo = () => {
    if (localMerge) return !mergeHere.isPending && settled() && mergeHere.mutate();
    // A phone's merge is confirmed there first, as its Pull requests' is.
    if (phone) return pr && !mergeDisabled && settled() && merge.request(pr, { method });
    return pr && !mergeDisabled && settled() && merge.mergeWith(pr, method);
  };

  // Send back: the notes (every card's N, and Details' line notes and pins),
  // the claims marked wrong with no note of their own, the checks that fail,
  // and a line for everything, to the agent's chat (the daemon wakes its
  // machine); the review goes on. What's sent is read at the moment it goes,
  // so Shift+Enter's note, just kept, goes with it.
  const [everything, setEverything] = useState('');
  const [writing, setWriting] = useState(false);
  const failingRuns = (detail.data?.checkRuns ?? []).filter((r) => runState(r) === 'failed').map((r) => r.name);
  const checksLine = checks.state === 'fail' ? t('review.deck.sendChecks', { what: failingRuns.length ? failingRuns.slice(0, 5).join(', ') : t(checks.failed === 'tests' ? 'review.case.tests' : checks.failed === 'finish' ? 'review.case.finish' : checks.failed === 'adversarial' ? 'review.case.adversarial' : 'review.case.ci') }) : '';
  const send = useMutation({
    mutationFn: (extra: string) => {
      const fresh = drafts(queryClient.getQueryData<T.ReviewNote[]>(reviewNotesKey(item.ref)) ?? []);
      const nowClaims = queryClient.getQueryData<T.ReviewCase>(caseKey)?.claims ?? claims;
      const wrong = nowClaims.filter((c) => c.mark === 'n' && !fresh.some((n) => n.target === 'claim' && n.claim === c.id) && !phoneNotes[c.id]);
      const text = [wrong.length ? `${t('review.claims.wrongIntro')}\n${wrong.map((c) => `- ${c.text}`).join('\n')}` : '', Object.values(phoneNotes).map((n) => `- ${n}`).join('\n'), checksLine, extra].filter(Boolean).join('\n\n');
      return api.requestChanges(item.ref, { text, fingerprint: item.fingerprint, notes: fresh.map((n) => n.id) }).then(() => text);
    },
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
  const sendChanges = () => !send.isPending && settled() && send.mutate(everything.trim());
  const askProof = () => !send.isPending && settled() && send.mutate([t('review.deck.askText'), everything.trim()].filter(Boolean).join('\n\n'));

  // The closing card's one primary (lib/reviewDeck.ts primaryOf).
  const cardIds = new Set(cards.map((c) => c.id));
  const otherNotes = pendingNotes.filter((n) => !(n.target === 'claim' && n.claim && cardIds.has(n.claim))).length;
  const whenGreen = !phone && !!settings.data?.mergeWhenGreen && prOpen && !mergeDisabled;
  const primary = primaryOf(cards.length, tally, checks.state, { prOpen: prOpen || localMerge, whenGreen, drafts: otherNotes });
  const sendCount = tally.wrong + otherNotes;
  const merging = !!pr && merge.running.has(pr.number);
  const approveLabel = prOpen ? t('review.approveKeepPr') : t('review.approve');
  const approveHint = t('review.approveHint', { agent: item.agent });
  const footerReason = !pr ? t('review.mergeBlocked.none') : blocked === 'merged' ? t('review.mergeBlocked.merged') : blocked === 'closed' ? t('review.mergeBlocked.closed') : mergeReason;
  const decides = awaiting && (!phone || phone.verdicts || phone.merge);
  // Declining, on the phone, whose review this is: asked first, as it closes
  // the pull request and deletes the agent.
  const [declining, setDeclining] = useState(false);
  const pressPrimary = () => {
    if (!decides) return;
    if (primary === 'first') return go(tally.first);
    if (primary === 'ask') return askProof();
    if (primary === 'sendBack') return sendChanges();
    if (primary === 'green') return resolveAndGo();
    if (primary === 'approve') return reviewAndGo();
    return mergeAndGo();
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || isTyping(e.target as HTMLElement)) return;
    // Trying it with control on, the keys are the agent's desktop's.
    if (trying?.control) return;
    const action = deckShortcut(e);
    if (!action) return;
    // With the keys listed, only ? (or Esc) does anything; with Details
    // open, only D (or Esc) closes it, the rest being its own.
    if (help && action !== 'help') return;
    if (details && action !== 'details') return;
    if (e.repeat && action !== 'previous' && action !== 'next') return;
    // Space and Enter press the button that has focus.
    if ((action === 'play' || action === 'primary') && pressable(e.target as HTMLElement)) return;
    switch (action) {
      case 'help':
        setHelp((h) => !h);
        break;
      case 'details':
        if (details) {
          setDetails(false);
          focusDeck();
        } else openDetails();
        break;
      case 'previous':
        go(at === 'end' ? cards.length - 1 : cardAt - 1);
        break;
      case 'next':
        if (at !== 'end') advance();
        break;
      case 'undo':
        undo();
        break;
      case 'later':
        if (next) onNext();
        break;
      case 'primary':
        if (at !== 'end') return;
        pressPrimary();
        break;
      case 'yes':
        yes();
        break;
      case 'no':
        no();
        break;
      case 'before':
        proofView.current?.flip(true);
        break;
      case 'proof':
        proofView.current?.pick(Number(e.key) - 1);
        break;
      case 'play':
        proofView.current?.hold(true);
        break;
      case 'try':
        tryIt();
        break;
    }
    e.preventDefault();
  };
  // B let go: a hold goes back to what was on show.
  const onKeyUp = (e: KeyboardEvent) => {
    if ((e.key === 'b' || e.key === 'B') && !isTyping(e.target as HTMLElement)) proofView.current?.flip(false);
  };

  // A past agent said what its report says.
  const said0 = item.summary || report?.summary || '';
  const caseData: CaseData = { task, report, said: said0, proof: other, changes: item.changes, notes: pendingNotes.filter((n) => !n.target || n.target === 'diff').length, pr: phone ? undefined : pr, runs: detail.data?.checkRuns, tests, finish, adversarial, case: theCase, round };
  const asked = task || theCase?.task;
  const left = theCase?.left?.length ? theCase.left : (report?.remainingIssues ?? []);
  // Round two's word on a card: the note sent on it last round, answered.
  const answerOn = (id: string) => round?.notes.filter((n) => n.target === 'claim' && n.claim === id).at(-1);
  const earlier = Object.fromEntries((round?.evidence ?? []).filter((e) => e.before && e.after).map((e) => [e.after!.id, e.before!]));
  const title = item.title || item.agent;
  // cardProof is how much a card has to look at: a claim's proof, or, for
  // work with no claims, all of it.
  const cardProof = (c: DeckCard) => (c.kind === 'media' ? proofCount(proof) : c.claim ? proofCount(claimProof(proof, c.claim).proof) : 0);

  // The card's stage: its proof, or what stands for it.
  const cardBody = (c: DeckCard) => {
    if (trying) return <TryStage agent={tryAgent} url={trying.url} control={trying.control} onControl={(control) => setTrying({ ...trying, control })} onBack={leaveTry} />;
    if (c.kind === 'claim' || c.kind === 'media') {
      const shown = c.claim ? claimProof(proof, c.claim) : { proof, at: undefined, atMedia: undefined, focus: {} };
      if (proofCount(shown.proof) > 0)
        return <ReviewProof ref={proofView} key={c.id} deck project={item.project} proof={shown.proof} start={shown.at} startMedia={shown.atMedia} focus={shown.focus} earlier={earlier} pins={!phone} pinning={!!nbox && !phone} onPinned={focusDeck} />;
      if (c.claim && (c.claim.status === 'checked' || c.claim.status === 'failed')) {
        return c.claim.files?.length ? <FilesDiff agent={item.ref} past={past} files={c.claim.files} /> : <Missing why={c.claim.reviewer || t('review.deck.readInCode')} />;
      }
      return <Missing why={t('review.deck.saidWhy')} onTry={canTry ? tryIt : undefined} />;
    }
    if (c.kind === 'gap') return <Missing why={t('review.deck.gapWhy')} onTry={canTry ? tryIt : undefined} />;
    if (c.kind === 'unclaimed' || c.kind === 'risk') return <FilesDiff agent={item.ref} past={past} files={c.files ?? []} note={c.risk ? riskNote(t, c.risk) : t('review.deck.unclaimedWhy')} />;
    if (c.kind === 'finding' && c.finding)
      return (
        <>
          <Finding finding={c.finding} check={!!c.check} />
          {c.finding.file && <FilesDiff agent={item.ref} past={past} files={[c.finding.file]} />}
        </>
      );
    if (c.kind === 'checked') return <Fold claims={c.claims ?? []} onOpen={() => setOpenFold(true)} />;
    return null;
  };

  const closingHead = !cards.length ? t('review.deck.nothing') : tally.unmarked ? t('review.deck.head.unmarked', { count: tally.unmarked }) : tally.wrong ? t('review.deck.head.marks', { held: tally.held, wrong: tally.wrong }) : t('review.deck.head.allHold', { count: tally.held });
  const failedWhat = t(checks.failed === 'tests' ? 'review.deck.checks.tests' : checks.failed === 'finish' ? 'review.deck.checks.finish' : checks.failed === 'adversarial' ? 'review.deck.checks.adversarial' : 'review.deck.checks.ci');
  const why = !decides
    ? undefined
    : primary === 'first'
      ? t('review.deck.why.unmarked')
      : primary === 'ask'
        ? t('review.deck.why.ask')
        : primary === 'sendBack'
          ? checks.state === 'fail'
            ? t('review.deck.why.failing', { what: failedWhat })
            : tally.wrong
              ? t('review.deck.why.wrong', { count: tally.wrong })
              : t('review.claims.sendBackNotes')
          : primary === 'green'
            ? t('review.mergeWhenGreen.why')
            : primary === 'approve'
              ? approveHint
              : localMerge
                ? t('review.mergeHere.note')
                : mergeDisabled
                  ? footerReason
                  : merge.failed[pr?.number ?? 0]
                    ? t('memory.pulls.mergeFailed', { error: merge.failed[pr?.number ?? 0] })
                    : t('review.deck.why.ready');
  const enter = <Hint k="Enter" on />;
  const primaryButton = !awaiting ? (
    <span className="text-ui text-subtle" data-review-looked>
      {t(past ? 'review.lookOnly.past' : item.verdict ? 'review.lookOnly.reviewed' : item.fingerprint ? 'review.lookOnly.done' : 'review.lookOnly.working')}
    </span>
  ) : !decides ? (
    <span className="text-ui text-subtle" data-review-phone-look>
      {t('review.phoneLookOnly')}
    </span>
  ) : primary === 'first' ? (
    <Button variant="primary" onClick={pressPrimary} data-review-primary="first">
      {t('review.deck.goFirst')}
      {enter}
    </Button>
  ) : primary === 'ask' ? (
    <Button variant="primary" disabled={send.isPending || (!!phone && !phone.verdicts)} onClick={pressPrimary} data-review-primary="ask">
      <MessageSquareText />
      {t('review.deck.ask')}
      {enter}
    </Button>
  ) : primary === 'sendBack' ? (
    <Button variant="primary" disabled={send.isPending || (!!phone && !phone.verdicts)} onClick={pressPrimary} data-review-changes data-review-primary="sendBack">
      {send.isPending ? <LoaderCircle className="animate-spin" /> : <Undo2 />}
      {t('review.claims.sendBack', { count: sendCount })}
      {enter}
    </Button>
  ) : primary === 'green' && pr ? (
    <Button variant="primary" disabled={resolve.isPending} onClick={pressPrimary} data-review-merge-when-green data-review-primary="green">
      <Clock />
      {t('review.mergeWhenGreenNumber', { number: pr.number })}
      {enter}
    </Button>
  ) : primary === 'approve' ? (
    <Button variant="primary" disabled={marking} onClick={pressPrimary} title={approveHint} data-review-done data-review-primary="approve">
      <Check />
      {approveLabel}
      {enter}
    </Button>
  ) : localMerge ? (
    <Button variant="primary" disabled={mergeHere.isPending} title={t('review.mergeHere.title', { base: item.baseRef || 'main' })} onClick={pressPrimary} data-review-merge-here data-review-primary="merge">
      {mergeHere.isPending ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
      {t('review.mergeHere', { base: item.baseRef && item.baseRef !== 'HEAD' ? item.baseRef : 'main' })}
      {enter}
    </Button>
  ) : (
    <Button variant="primary" disabled={mergeDisabled || (!!phone && !phone.merge)} title={footerReason} onClick={pressPrimary} data-review-merge data-merge-method={method} data-review-primary="merge">
      {merging ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
      {pr ? t('review.mergeNumber', { number: pr.number }) : t('review.noPullRequest')}
      {!mergeDisabled && enter}
    </Button>
  );
  // The rest, under ▾: the merge the primary isn't (anyway, now, the
  // method), Send back where it isn't the primary, Approve, Drop, Later.
  const moreMenu = awaiting && decides && (
    <Menu open={moreOpen} onOpenChange={setMoreOpen}>
      <MenuTrigger asChild>
        <MoreButton disabled={marking} className={phone ? 'h-11' : 'h-9'} />
      </MenuTrigger>
      <MenuContent className="w-80" align="start">
        {pr && primary !== 'merge' && (!phone || phone.merge) && (
          <MenuItem icon={GitMerge} disabled={mergeDisabled} onSelect={mergeAndGo} data-review-merge-now>
            <span className="grid gap-0.5">
              {primary === 'green' ? t('review.mergeNow', { number: pr.number }) : t('review.claims.mergeAnyway', { number: pr.number })}
              {mergeDisabled && footerReason && <span className="text-caption text-subtle">{footerReason}</span>}
            </span>
          </MenuItem>
        )}
        {pr &&
          !mergeDisabled &&
          merge.methods.length > 1 &&
          merge.methods.map((m) => (
            <MenuItem key={m} icon={m === method ? Check : undefined} onSelect={() => pickMethod(m)} data-merge-option={m}>
              {methodLabels[m] ? t(methodLabels[m]) : m}
            </MenuItem>
          ))}
        {primary !== 'sendBack' && primary !== 'ask' && (!phone || phone.verdicts) && (
          <MenuItem icon={Undo2} onSelect={sendChanges} data-review-send-back>
            {t('review.claims.sendBack', { count: sendCount })}
          </MenuItem>
        )}
        {primary !== 'approve' && (!phone || phone.verdicts) && (
          <MenuItem icon={Check} onSelect={reviewAndGo} data-review-approve>
            <span className="grid gap-0.5">
              {approveLabel}
              <span className="text-caption text-subtle" data-review-approve-hint>
                {approveHint}
              </span>
            </span>
          </MenuItem>
        )}
        {(!phone || phone.verdicts) && (
          <MenuItem icon={Archive} onSelect={dropAndGo} data-review-drop>
            <span className="grid gap-0.5">
              {t('review.drop')}
              <span className="text-caption text-subtle">{t('review.dropHint')}</span>
            </span>
          </MenuItem>
        )}
        {phone?.merge && (
          <MenuItem icon={Ban} onSelect={() => setDeclining(true)} data-review-decline>
            <span className="grid gap-0.5">
              {t('review.decline')}
              <span className="text-caption text-subtle">{t('web.phone.declineHint')}</span>
            </span>
          </MenuItem>
        )}
        {next && (
          <MenuItem icon={Clock} onSelect={onNext} data-review-later>
            {t('review.deck.later')}
            <Kbd>L</Kbd>
          </MenuItem>
        )}
      </MenuContent>
    </Menu>
  );
  const closing = (
    <Closing
      head={closingHead}
      asked={asked}
      rows={cards.map((c, i) => ({ card: c, mark: marks[i], note: marks[i] === 'n' ? (said[c.id] ? noteBody(reasonLabel(t, said[c.id].reason, c), said[c.id].text) : noteOn(c.id)?.body) : undefined }))}
      kept={kept.map((c) => c.text)}
      left={left}
      onGo={(i) => go(i)}
      primary={primaryButton}
      more={moreMenu}
      why={why}
      next={next ? t('review.deck.nextAgent', { agent: next.title || next.agent, count: toLook(next.case) }) : undefined}
      extra={
        <>
          {!cards.length && (
            <p className="text-ui text-secondary [overflow-wrap:anywhere]" data-review-nothing>
              {t('review.deck.nothingBody', { agent: item.agent })}
              {said0 && <span className="text-primary"> “{said0.length > 240 ? `${said0.slice(0, 239)}…` : said0}”</span>}
            </p>
          )}
          {awaiting && decides && (!phone || phone.verdicts) && primary !== 'first' && (
            <div className="grid gap-1.5">
              {writing || everything ? (
                <textarea
                  autoFocus
                  rows={2}
                  value={everything}
                  onChange={(e) => setEverything(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      pressPrimary();
                    }
                  }}
                  placeholder={t('review.deck.everythingPlaceholder', { mod: isMac ? '⌘' : 'Ctrl' })}
                  aria-label={t('review.deck.everything')}
                  className="w-full resize-none rounded-lg bg-surface-faint px-2.5 py-2 text-ui text-primary border border-line outline-none focus:border-focus"
                  data-review-changes-input
                />
              ) : (
                <button type="button" onClick={() => setWriting(true)} className="w-fit text-caption font-medium text-subtle hover:text-primary" data-review-everything>
                  + {t('review.deck.everything')}
                </button>
              )}
            </div>
          )}
          {!cards.length && (
            <Button size="sm" variant="secondary" className="w-fit" onClick={() => openDetails()} data-review-nothing-details>
              <PanelRight />
              {t('review.deck.details')}
              <Hint k="D" />
            </Button>
          )}
          {!phone && <MergeWhenGreenNote item={item} />}
        </>
      }
    />
  );

  const [no0, yes0] = card ? labelsOf(t, card) : ['', ''];
  const answer = card ? answerOn(card.id) : undefined;
  const reviewer = card?.claim?.reviewer && card.claim.status !== 'checked' && card.claim.status !== 'failed' ? card.claim.reviewer : undefined;
  const head = (
    // The dialog's own close (×, Esc) sits at the top right, past the bar.
    <header className="flex min-w-0 shrink-0 items-center gap-2 border-b border-line-faint py-2 pl-4 pr-12 sm:gap-3" inert={help} data-review-top>
      <AIIcon ai={item.ai || 'claude'} className="size-4 shrink-0 max-sm:hidden" />
      <div className="grid min-w-0 flex-1 gap-0">
        <DialogTitle className={cn('min-w-0 truncate text-body font-semibold text-title', !item.title && 'font-mono')} title={title}>
          {title}
        </DialogTitle>
        <span className="min-w-0 truncate text-caption text-subtle">
          {item.agent}
          {pr && <> · #{pr.number}</>}
        </span>
        {!item.verdict && <RiskReason risk={item.risk} className="text-caption" />}
      </div>
      {item.verdict && (
        <Badge variant={item.verdict === 'dismissed' || item.verdict === 'declined' ? 'default' : item.verdict === 'changes' ? 'warning' : 'success'} className="shrink-0 max-sm:hidden" data-review-verdict={item.verdict}>
          <VerdictText item={item} />
        </Badge>
      )}
      {!loading && <Dots cards={cards} marks={marks} kept={kept.length} at={at} onGo={(i) => go(i)} folded={folded} narrow={narrow} />}
      <ChecksBadge checks={checks} onOpen={() => openDetails(checksStop)} />
      <Button size="sm" variant={details ? 'secondary' : 'ghost'} className="h-7 shrink-0 max-sm:px-2" aria-pressed={details} onClick={() => (details ? setDetails(false) : openDetails())} data-review-details-toggle>
        <PanelRight />
        <span className="max-sm:hidden">{t('review.deck.details')}</span>
        <Hint k="D" />
      </Button>
      {!narrow && (
        <Button size="icon-sm" variant="ghost" onClick={() => setHelp(true)} aria-label={t('review.keys.title')} title={t('review.keys.title')} data-review-keys>
          <span className="text-ui font-semibold">?</span>
        </Button>
      )}
    </header>
  );

  return (
    <>
      <DialogContent
        ref={content}
        className="inset-0 left-0 top-0 flex h-full max-h-none w-full max-w-none translate-x-0 translate-y-0 animate-fade-in flex-col gap-0 overflow-hidden rounded-none border-0 bg-chat p-0 shadow-none"
        data-review-carousel={item.ref}
        data-review-card={card ? card.kind : at === 'end' ? 'end' : 'loading'}
        data-review-card-id={card?.id}
        onKeyDown={onKeyDown}
        onKeyUp={onKeyUp}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          (event.currentTarget as HTMLElement | null)?.focus();
        }}
        // Esc closes what's over the deck first: the keys, Try it, a pin, the
        // N box, Details. Then it leaves the review.
        onEscapeKeyDown={(event) => {
          const close = (f: () => void) => {
            event.preventDefault();
            f();
            focusDeck();
          };
          if (help) return close(() => setHelp(false));
          // With control on, Esc is the agent's desktop's; else it leaves Try it.
          if (trying) {
            event.preventDefault();
            if (!trying.control) leaveTry();
            return;
          }
          if (proofView.current?.pinning()) return close(() => proofView.current?.pin(false));
          if (nbox) return close(() => setNbox(null));
          if (details) return close(() => setDetails(false));
        }}
      >
        <ReviewNotesContext.Provider value={notes}>
          {head}
          {flagged.data && flagged.data.length > 0 && (
            <FlaggedFiles
              files={flagged.data}
              onOpenDiff={(path) => {
                openDetails('diff');
                scrollToFile(path);
              }}
            />
          )}
          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col" inert={help}>
            {loading ? (
              <div className="p-6 text-ui text-subtle">{t('common.loading')}</div>
            ) : at === 'end' || !card ? (
              closing
            ) : (
              <>
                {round && cardAt === 0 && (
                  <Banner icon={History}>
                    {t('review.deck.round', { round: round.round, when: timeAgo(round.since), agent: item.agent, answered: round.notes.filter((n) => !!n.answer).length, count: round.notes.length, kept: kept.length })}
                  </Banner>
                )}
                {phone && !phone.verdicts && awaiting && cardAt === 0 && <Banner>{t('review.phoneLookOnly')}</Banner>}
                <CardHead
                  card={card}
                  narrow={narrow}
                  sub={
                    <>
                      {card.claim && round && card.claim.was === 'n' && <span className="text-rose-300 [:root[data-appearance=light]_&]:text-rose-700">{t('review.claims.wasN', { round: round.round - 1 })}</span>}
                      {canTry && !trying && cardProof(card) > 0 && (
                        <Button size="sm" variant="ghost" className="h-6 px-2 text-caption" onClick={tryIt} title={t('review.try.tip')} data-review-try-it>
                          <MousePointerClick />
                          {t('review.try.button')}
                          <Hint k="T" />
                        </Button>
                      )}
                    </>
                  }
                />
                {answer && <Answered note={answer} agent={item.agent} />}
                <section className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto overflow-x-hidden" data-review-body>
                  {cardBody(card)}
                </section>
                {reviewer && (
                  <p className="mx-auto line-clamp-2 w-full max-w-4xl px-5 pb-1 text-caption text-subtle [overflow-wrap:anywhere]" data-review-claim-reviewer>
                    <span className="font-medium text-secondary">{t('review.claims.reviewerSaid')} </span>
                    {reviewer}
                  </p>
                )}
                {nbox && (
                  <NBox
                    card={card}
                    reason={nbox.reason}
                    text={nbox.text}
                    onReason={(reason) => setNbox({ ...nbox, reason })}
                    onText={(text) => setNbox({ ...nbox, text })}
                    onKeep={() => void keepNo(false)}
                    onSendNow={() => void keepNo(true)}
                    onCancel={() => {
                      setNbox(null);
                      focusDeck();
                    }}
                    pinnable={!phone && (card.kind === 'claim' || card.kind === 'media')}
                    sendNow={awaiting}
                  />
                )}
                <Verdicts labels={[no0, yes0]} mark={marks[cardAt]} onNo={no} onYes={yes} onPrevious={() => go(cardAt - 1)} onNext={advance} canPrevious={cardAt > 0} disabled={!canMark} />
              </>
            )}
            {details && (
              <Drawer
                narrow={narrow}
                onClose={() => {
                  setDetails(false);
                  focusDeck();
                }}
                footer={
                  <>
                    {pr && (
                      <Button size="sm" variant="ghost" onClick={() => void window.agentbox.openExternal(pr.url)} data-review-github>
                        <ExternalLink />
                        {t('review.deck.onGitHub', { number: pr.number })}
                      </Button>
                    )}
                    {onOpenChat && (
                      <Button size="sm" variant="ghost" onClick={() => onOpenChat(item, past)} data-review-chat>
                        <MessageSquare />
                        {t('review.chat')}
                      </Button>
                    )}
                    {!phone && <ShareButton agentRef={item.ref} />}
                  </>
                }
              >
                {(!narrow || !shownStop) && (
                  <CaseRail
                    data={caseData}
                    unfolded={unfolded}
                    onUnfold={setUnfolded}
                    stops={stops}
                    at={shownStop ?? firstStop}
                    onPick={(s) => {
                      const id = claimIdOf(s);
                      if (!id) return setStop(s);
                      // A claim in the rail is its card.
                      const i = cards.findIndex((c) => c.id === id || c.claims?.some((x) => x.id === id));
                      setDetails(false);
                      if (i >= 0) go(i);
                    }}
                    inert={help}
                    onTry={canTry ? tryIt : undefined}
                    className={cn(narrow && 'w-full border-r-0')}
                  />
                )}
                {shownStop && (
                  <section className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto overflow-x-hidden" data-review-pane={shownStop}>
                    {narrow && (
                      <button type="button" onClick={() => setStop(undefined)} className="flex items-center gap-1 px-3 py-2 text-caption font-medium text-subtle hover:text-primary" data-review-details-back>
                        <ChevronLeft className="size-3.5" />
                        {t('review.deck.details')}
                      </button>
                    )}
                    <DetailsStage stop={shownStop} item={item} pr={pr} past={past} phone={!!phone} round={round} media={mediaItems} other={other} caseData={caseData} canMerge={canMerge} merge={merge} labels={labels} />
                  </section>
                )}
              </Drawer>
            )}
          </div>
          {help && (
            <DeckKeys
              onClose={() => {
                setHelp(false);
                focusDeck();
              }}
            />
          )}
        </ReviewNotesContext.Provider>
      </DialogContent>
      {merge.dialog}
      {phone?.merge && (
        <ConfirmDialog
          open={declining}
          onOpenChange={setDeclining}
          title={t('review.declineTitle', { agent: item.agent })}
          description={pr?.state === 'open' ? t('web.phone.declineBodyPr', { number: pr.number }) : t('web.phone.declineBody')}
          confirmLabel={t('review.declineConfirm')}
          destructive
          onConfirm={async () => {
            await api.decline(item.ref, { fingerprint: item.fingerprint, confirmed: true });
            dropFromList(queryClient, item.ref);
            toast(t('review.declined', { agent: item.agent }));
            refreshInbox(queryClient);
            void queryClient.invalidateQueries({ queryKey: ['agents'] });
            onNext();
            phone.declined?.(item.ref);
          }}
        />
      )}
    </>
  );
}

// DetailsStage is the stop picked in Details' rail, as today's review showed
// it: what changed since the verdict, the media no claim points at, the
// diff with its line notes, the pull request's description, or a check.
function DetailsStage({
  stop,
  item,
  pr,
  past,
  phone,
  round,
  media,
  other,
  caseData,
  canMerge,
  merge,
  labels,
}: {
  stop: Stop;
  item: T.ReviewItem;
  pr?: T.PullRequest;
  past: boolean;
  phone: boolean;
  round?: T.ReviewRound;
  media: readonly T.MediaItem[];
  other: Proof;
  caseData: CaseData;
  canMerge: boolean;
  merge: ReturnType<typeof usePullMerge>;
  labels: ReturnType<typeof usePullLabels>;
}) {
  const phoneReview = usePhoneReview();
  if (stop === 'round' && round) return <RoundStage agent={item.ref} project={item.project} round={round} media={media} />;
  if (stop === 'proof') return <ReviewProof key={item.ref} project={item.project} proof={other} pins={!phone} />;
  if (stop === 'diff') {
    if (phoneReview && pr)
      return (
        <div className="flex min-h-0 flex-1 flex-col" data-review-slide="changes">
          {phoneReview.files(item.project, pr)}
        </div>
      );
    if (pr)
      return (
        <div className="flex min-h-0 flex-1 flex-col bg-modal" data-review-slide="changes">
          <PullRequestView inline bare view="files" project={item.project} pr={pr} canMerge={canMerge} mergeRunning={merge.running.has(pr.number)} mergeError={merge.failed[pr.number]} onMerge={() => merge.request(pr)} edits={labels.edits} onToggleLabel={(label, on) => labels.toggleLabel(pr, label, on)} />
        </div>
      );
    return <AgentDiff agent={item.ref} past={past} />;
  }
  if (stop === 'pr' && pr && !phone)
    return (
      <div className="mx-auto grid w-full max-w-4xl content-start gap-4 p-5">
        <section className="flex min-w-0 flex-col overflow-hidden rounded-xl border border-line" data-review-slide="pr">
          <h3 className="flex min-w-0 items-center gap-2 border-b border-line-faint px-4 py-2 text-ui font-medium text-primary">
            <GitPullRequest className="size-3.5 shrink-0 text-subtle" />
            <span className="min-w-0 truncate">{pr.title}</span>
            <span className="shrink-0 font-mono text-subtle">#{pr.number}</span>
          </h3>
          <PullRequestView inline bare view="description" project={item.project} pr={pr} canMerge={canMerge} mergeRunning={merge.running.has(pr.number)} mergeError={merge.failed[pr.number]} onMerge={() => merge.request(pr)} edits={labels.edits} onToggleLabel={(label, on) => labels.toggleLabel(pr, label, on)} />
        </section>
      </div>
    );
  if (stop === 'ci' || stop === 'tests' || stop === 'finish' || stop === 'adversarial') return <CheckStage stop={stop} project={item.project} data={caseData} />;
  return null;
}

// useWide is whether the window matches query (a min-width).
function useWide(query: string): boolean {
  const [wide, setWide] = useState(() => typeof window === 'undefined' || window.matchMedia(query).matches);
  useEffect(() => {
    const list = window.matchMedia(query);
    const on = () => setWide(list.matches);
    on();
    list.addEventListener('change', on);
    return () => list.removeEventListener('change', on);
  }, [query]);
  return wide;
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
  const files = useQuery({ queryKey: ['diff', agent, !!past, 'files'], queryFn: () => api.diffFiles(agent, !!past), staleTime: Infinity });
  const list = useMemo(() => (files.data === undefined ? undefined : parseNumstat(files.data)), [files.data]);
  if (files.error) return <Notice className="m-5">{t('review.diffUnavailable', { error: errorMessage(files.error) })}</Notice>;
  if (files.data === undefined) return <div className="p-6 text-ui text-subtle">{t('common.loading')}</div>;
  // A daemon from before the file list answers with the whole diff: show it as it was.
  if (!list) return <WholeDiff text={files.data} />;
  if (list.length === 0) return <p className="p-6 text-ui text-subtle">{t('review.diffEmpty')}</p>;
  return <DiffByFile agent={agent} past={!!past} files={list} />;
}

function WholeDiff({ text }: { text: string }) {
  return (
    <div className="grid min-w-0 flex-1 content-start gap-3 bg-sunken p-4" data-review-diff>
      {splitGitDiff(text).map((f) => (
        <AgentFileDiff key={f.path} path={f.path} patch={f.patch} />
      ))}
    </div>
  );
}

// DiffByFile is a big change a file at a time: the files with their counts
// beside the selected file's diff (above it when narrow), the first selected.
// Only the selected file's patch is fetched or rendered, and kept once read.
// Up and Down, or k and j, move through the files.
function DiffByFile({ agent, past, files }: { agent: string; past: boolean; files: DiffFileStat[] }) {
  const t = useT();
  const [picked, setPicked] = useState<string>();
  const at = Math.max(0, files.findIndex((f) => f.path === picked));
  const current = files[at];
  const patch = useQuery({ queryKey: ['diff', agent, past, 'file', current.path], queryFn: () => api.diffFile(agent, past, current.path), staleTime: Infinity });
  const listRef = useRef<HTMLDivElement>(null);
  const step = (by: number) => setPicked(files[Math.min(files.length - 1, Math.max(0, at + by))].path);
  const stepRef = useRef(step);
  stepRef.current = step;
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      const by = e.key === 'ArrowDown' || e.key === 'j' ? 1 : e.key === 'ArrowUp' || e.key === 'k' ? -1 : 0;
      if (!by) return;
      if ((e.target as HTMLElement | null)?.closest('input, textarea, select, video, [contenteditable]:not([contenteditable="false"])')) return;
      e.preventDefault();
      stepRef.current(by);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
  useEffect(() => {
    listRef.current?.querySelector('[aria-current="true"]')?.scrollIntoView?.({ block: 'nearest' });
  }, [current.path]);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-sunken md:flex-row" data-review-diff data-review-diff-files={files.length}>
      <div ref={listRef} className="max-h-44 shrink-0 overflow-y-auto border-b border-line-faint p-1.5 md:sticky md:top-0 md:max-h-[min(80vh,48rem)] md:w-72 md:self-start md:border-b-0 md:border-r" role="listbox" aria-label={t('review.diffFiles')} data-review-diff-list>
        {files.map((f) => {
          const slash = f.path.lastIndexOf('/');
          return (
            <button
              key={f.path}
              type="button"
              role="option"
              aria-selected={f.path === current.path}
              aria-current={f.path === current.path}
              title={f.path}
              onClick={() => setPicked(f.path)}
              className={cn('flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left font-mono text-caption', f.path === current.path ? 'bg-surface-raised text-primary ring-1 ring-inset ring-line' : 'text-secondary hover:bg-surface-raised/50')}
              data-review-diff-file={f.path}
            >
              <span className="min-w-0 flex-1 truncate">
                {slash >= 0 && <span className="text-subtle">{f.path.slice(0, slash + 1)}</span>}
                {f.path.slice(slash + 1)}
              </span>
              <span className="shrink-0 tabular-nums">
                {f.binary ? (
                  <span className="text-subtle">{t('review.diffBinary')}</span>
                ) : (
                  <>
                    <span className="text-emerald-400">+{f.added}</span> <span className="text-rose-400">−{f.removed}</span>
                  </>
                )}
              </span>
            </button>
          );
        })}
      </div>
      <div className="min-w-0 flex-1 p-4">
        {patch.error ? (
          <Notice>{t('review.diffUnavailable', { error: errorMessage(patch.error) })}</Notice>
        ) : patch.data === undefined ? (
          <div className="text-ui text-subtle">{t('common.loading')}</div>
        ) : (
          <AgentFileDiff key={current.path} path={current.path} patch={splitGitDiff(patch.data)[0]?.patch ?? ''} />
        )}
      </div>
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
