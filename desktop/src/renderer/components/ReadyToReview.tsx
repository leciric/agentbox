import { useMutation, useQuery, useQueryClient, type InfiniteData, type QueryClient } from '@tanstack/react-query';
import { PrNumberLink } from './PrNumberLink';
import { Check, ChevronDown, ChevronLeft, ChevronRight, CircleCheck, CircleDashed, CircleDot, CircleX, Clock, ExternalLink, FileDiff, GitBranch, GitMerge, GitPullRequest, Images, Info, Keyboard, LoaderCircle, MessageSquare, MessageSquareText, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { pagesFor } from '../lib/pages';
import { hasChangesPane, usePhoneReview } from '../lib/phoneReview';
import { projectLabel } from '../lib/projectName';
import { pageItems, refreshInbox, type useReviewPages, withoutAgent } from '../lib/inboxPages';
import { type Walk, firstLine, goBack, goForward, isTyping, mergeBlock, mergeBlockReason, pressable, proofKey, nextPending, proofOf, remainingAfter, repeatable, reviewPane, seeking, wrapWalk, walkItems, walkOrder, queueOf, reviewKeys, reviewShortcut, step, type Pane, type ReviewAction } from '../lib/review';
import { defaultMethod, loadMethodPrefs, rememberMethod } from '../lib/mergeMethod';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { languageOfPath, parsePatch } from '../lib/pulls';
import { drafts, splitGitDiff } from '../lib/reviewNotes';
import { awaitingReview } from '../lib/work';
import { Markdown } from './chat/Markdown';
import { DiffTable, useHighlighted } from './DiffTable';
import { NotesList, ReviewNotesContext, reviewNotesKey, useReviewNotes } from './ReviewNotes';
import { ReviewProof, type ProofHandle } from './ReviewProof';
import { ShareButton } from './ShareButton';
import { useProjectPages } from './pages/usePages';
import { PullRequestView } from './PullRequestModal';
import { cancelMergeWhenGreen, MergeWhenGreenNote } from './MergeWhenGreen';
import { methodLabels, usePullLabels, usePullMerge } from './PullRequestsPanel';
import { AIIcon } from './state';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Kbd, Notice } from './ui/card';
import { Dialog, DialogContent, DialogTitle, fullWhenNarrow } from './ui/dialog';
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
        <Button size="sm" variant="secondary" className="mt-2 h-7 shrink-0" onClick={markReviewed} data-review-mark>
          <Check />
          {t('review.markReviewed')}
        </Button>
      )}
    </div>
  );
}

// markItemReviewed records the verdict on the work as shown and takes the
// agent off the list at once. quiet leaves out its toast, for the review,
// which goes on to the next agent: "marked reviewed" over a "Merged" toast
// read as if the merge hadn't happened.
export function markItemReviewed(queryClient: QueryClient, item: T.ReviewItem, t: ReturnType<typeof useT>, quiet = false) {
  dropFromList(queryClient, item.ref);
  return api
    .review(item.ref, { verdict: 'reviewed', fingerprint: item.fingerprint })
    .then(() => !quiet && toast(t('review.marked', { agent: item.title || item.agent })))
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
  merge: 'review.key.merge',
  requestChanges: 'review.key.requestChanges',
  reviewed: 'review.key.reviewed',
  nextItem: 'review.key.nextItem',
  previousItem: 'review.key.previousItem',
  toggleDiff: 'review.key.toggleDiff',
  nextFile: 'review.key.nextFile',
  previousFile: 'review.key.previousFile',
  previousMedia: 'review.key.previousMedia',
  nextMedia: 'review.key.nextMedia',
  play: 'review.key.play',
  previousChapter: 'review.key.previousChapter',
  nextChapter: 'review.key.nextChapter',
  expand: 'review.key.expand',
  compareMode: 'review.key.compareMode',
  highlight: 'review.key.highlight',
  zoomIn: 'review.key.zoomIn',
  zoomOut: 'review.key.zoomOut',
  zoomReset: 'review.key.zoomReset',
  toggleDetails: 'review.key.toggleDetails',
  openPr: 'review.key.openPr',
  help: 'review.key.help',
};

// isMac picks ⌘ over Ctrl in the hints.
const isMac = typeof navigator !== 'undefined' && navigator.platform.startsWith('Mac');

// A pane is what the body shows: the proof, which the review opens on, or
// the diff or the details in its place (an agent with no media opens on the
// details). D and I (and their buttons in the header) show one and, pressed
// again, go back to the proof.

// ReviewCarousel is one agent's review, built around the decision. The
// header says what changed (the title and the first line of what the agent
// said) and where its pull request stands (state and checks); the body is
// its proof (ReviewProof); the footer is the verdicts, Merge first. The
// diff, with its line notes (ReviewNotes), and the details (everything the
// agent said, its branch, the pull request's description and checks) are a
// key or a click away, in the proof's place. Every action has a key, shown
// on its button and listed by ?; none fires while typing (isTyping).
// Opening an agent only sees it; Merge, Mark reviewed and Request changes
// record a verdict and go on to the next agent.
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
  // and its report.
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
  // Its final report, on top. The Work page's rows carry only its status
  // (lib/work.ts workQuery), which says whether there is one to read; work
  // listed in full has it, and opened elsewhere it's read.
  const listed = work?.report?.summary ? work.report : undefined;
  const reports = useQuery({
    queryKey: ['memory', item.project, 'reports', item.agent],
    queryFn: () => api.memoryReports(item.project, item.agent),
    enabled: !phone && !listed && (!work || !!work.report),
  });
  const report = listed ?? reports.data?.[0];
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
  const proof = proofOf(Array.isArray(media.data) ? media.data : [], phone ? [] : pagesFor(pages.data, item.ref));
  const proofCount = proof.recordings.length + proof.screenshots.length + proof.pages.length;
  // A pane picked by hand for this item stays; otherwise the review follows
  // what's there: the proof, or the details when the agent showed no media.
  const [chosenPane, setChosenPane] = useState<Pane>();
  const changesPane = hasChangesPane(phone, pr);
  const pane = reviewPane(proof, chosenPane === 'diff' && !changesPane ? undefined : chosenPane, !media.isPending && !pages.isPending);
  const toggle = (p: Pane) => setChosenPane((now) => {
    if ((now ?? pane) !== p) return p;
    return reviewPane(proof, undefined, true);
  });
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
  const [picked, setPicked] = useState<string>();
  const [methodOpen, setMethodOpen] = useState(false);
  const method = picked && merge.methods.includes(picked) ? picked : defaultMethod(merge.methods, loadMethodPrefs(), item.project);
  const pickMethod = (m: string) => {
    setPicked(m);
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
  // Resolved — merge when CI is green (Settings, off by default): reviewed
  // now, and merged by the daemon with the method picked here once the
  // checks pass, at once when they already do. The review goes on; the
  // toast can take it back.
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
  // Request changes opens a box over the footer; what's written goes to the
  // agent's chat (the daemon wakes its machine), and the review goes on.
  // Notes on the diff's lines go with it (ReviewNotes), the drafts listed
  // in its box. Enter is a new line there; Ctrl or ⌘ with it sends.
  const [changing, setChanging] = useState(false);
  const [note, setNote] = useState('');
  const changesBox = useRef<HTMLTextAreaElement>(null);
  const notes = useReviewNotes(item.ref, !phone);
  const pendingNotes = drafts(notes.notes);
  // The review moves on as soon as they're sent: the daemon may have to start
  // the agent's machine before it answers. If they don't go, the agent is
  // back in the list, and what was written is in the toast, to copy.
  const send = useMutation({
    mutationFn: (text: string) => api.requestChanges(item.ref, { text, fingerprint: item.fingerprint, notes: pendingNotes.map((n) => n.id) }),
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
    if ((text || pendingNotes.length > 0) && !send.isPending) send.mutate(text);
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

  // J and K move through the diff's files: in the tree, the file picked; in
  // the list, the one scrolled to the top. From the proof they open the diff.
  const body = useRef<HTMLElement>(null);
  const proofView = useRef<ProofHandle>(null);
  const fileAt = useRef(-1);
  const stepFile = (by: number) => {
    if (!changesPane) return;
    if (pane !== 'diff') return setChosenPane('diff');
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
  }, [pane]);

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
      case 'toggleDiff':
        return changesPane && toggle('diff');
      case 'toggleDetails':
        return toggle('details');
      case 'nextFile':
        return stepFile(1);
      case 'previousFile':
        return stepFile(-1);
      case 'openPr':
        if (pr) void window.agentbox.openExternal(pr.url);
        return;
      case 'previousMedia':
        return proofView.current?.step(-1);
      case 'nextMedia':
        return proofView.current?.step(1);
      case 'play':
        return proofView.current?.togglePlay();
      case 'previousChapter':
        return proofView.current?.chapter(-1);
      case 'nextChapter':
        return proofView.current?.chapter(1);
      case 'expand':
        return proofView.current?.toggleExpand();
      case 'compareMode':
        return proofView.current?.compareMode();
      case 'highlight':
        return proofView.current?.highlight();
      case 'zoomIn':
        return proofView.current?.zoom(1);
      case 'zoomOut':
        return proofView.current?.zoom(-1);
      case 'zoomReset':
        return proofView.current?.zoom(0);
      case 'help':
        return setHelp((h) => !h);
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || isTyping(e.target as HTMLElement)) return;
    const action = reviewShortcut(e);
    if (!action || (e.repeat && !repeatable(action))) return;
    // The gallery's keys are the proof's: in the diff the arrows scroll,
    // Space presses the button that has focus, and a player with focus plays
    // and seeks itself.
    if (proofKey(action) && (pane !== 'proof' || (action === 'play' && pressable(e.target as HTMLElement)) || seeking(action, e.target as HTMLElement))) return;
    // With the keys listed, only ? (or Esc) does anything: it closes them.
    if (help && action !== 'help') return;
    e.preventDefault();
    act(action);
  };

  // A past agent said what its report says: the Work page's rows no longer
  // carry it (lib/work.ts workQuery).
  const said = item.summary || report?.summary || '';
  const summary = firstLine(said);
  // The case, what the agent said and reported, sits beside the proof where
  // the window is wide; elsewhere it's the header's line and the report's
  // strip, and the details hold the rest.
  const withCase = pane === 'proof';
  const content = useRef<HTMLDivElement>(null);

  return (
    <>
      <DialogContent
        ref={content}
        className={cn('flex h-[min(94vh,1040px)] max-h-[94vh] w-[calc(100vw-2rem)] max-w-[1400px] flex-col gap-0 overflow-hidden p-0', fullWhenNarrow)}
        data-review-carousel={item.ref}
        data-review-pane={pane}
        onKeyDown={onKeyDown}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          (event.currentTarget as HTMLElement | null)?.focus();
        }}
        // Esc closes what's over the review first: the keys, a note's box,
        // the Request changes box, the viewer a piece of proof is open large in.
        // Then the review.
        onEscapeKeyDown={(event) => {
          if (!help && !changing && proofView.current?.collapse()) {
            event.preventDefault();
            return;
          }
          if (help) {
            event.preventDefault();
            setHelp(false);
            content.current?.focus();
            return;
          }
          if (!changing && pane !== 'proof' && !notes.composing && notes.editing === null) {
            event.preventDefault();
            toggle('proof');
            return;
          }
          if (notes.composing || notes.editing !== null) {
            event.preventDefault();
            notes.compose(null);
            notes.setEditing(null);
            return;
          }
          if (!changing) return;
          event.preventDefault();
          setChanging(false);
          content.current?.focus();
        }}
      >
        <ReviewNotesContext.Provider value={notes}>
          {/* What it is, and whether it can merge: that line is the finding,
              read before anything else, the reason Merge waits if it does. */}
          <header className="grid min-w-0 gap-1.5 px-5 pb-3 pr-14 pt-4" inert={help}>
            <div className="flex min-w-0 items-center gap-3">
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
                  <Button size="sm" variant="ghost" className="h-7" onClick={() => onOpenChat(item, past)} data-review-chat>
                    <MessageSquare />
                    {t('review.chat')}
                  </Button>
                )}
              </div>
            </div>
            <Readiness item={item} pr={pr} blocked={footerReason} />
            {/* Beside the proof, wide, the case says all of it, and the
                details do. */}
            {pane !== 'details' && (
              <p className={cn('min-w-0 truncate pl-8 text-ui', summary ? 'text-secondary' : 'text-subtle', withCase && 'lg:hidden')} title={said || undefined} data-review-summary-line>
                {summary || t('review.noSummary')}
              </p>
            )}
          </header>
          {/* Media, the diff or the details: one at a time, the one on screen
              underlined, so the way back to the media is always in sight (D
              and I go to theirs and back, as does Esc). */}
          <div className="flex min-w-0 items-center gap-x-4 border-b border-line-faint px-5 sm:pl-[3.25rem]" inert={help}>
            <div role="tablist" aria-label={t('review.panes')} className="flex min-w-0 items-center gap-x-5 overflow-x-auto [scrollbar-width:none]" data-review-panes>
              <PaneTab on={pane === 'proof'} onClick={() => setChosenPane('proof')} pane="proof">
                <Images />
                {t('review.media')}
                {proofCount > 0 && <span className="font-mono tabular-nums text-subtle">{proofCount}</span>}
              </PaneTab>
              {changesPane && (
              <PaneTab on={pane === 'diff'} onClick={() => setChosenPane('diff')} pane="diff">
                <FileDiff />
                {t('review.diff')}
                {item.changes && item.changes.files > 0 && (
                  <span className="font-mono tabular-nums text-subtle">
                    +{item.changes.insertions} −{item.changes.deletions}
                  </span>
                )}
                {pendingNotes.length > 0 && <NotesCount n={pendingNotes.length} />}
                <Hint k="D" />
              </PaneTab>
              )}
              <PaneTab on={pane === 'details'} onClick={() => setChosenPane('details')} pane="details">
                <Info />
                {t('review.details')}
                <Hint k="I" />
              </PaneTab>
            </div>
            <div className="ml-auto flex shrink-0 items-center gap-1 py-1">
              {/* Narrow, both are icons, so the tabs keep their words. */}
              {!phone && <ShareButton agentRef={item.ref} className="max-sm:hidden" />}
              {!phone && <ShareButton agentRef={item.ref} compact className="sm:hidden" />}
              {pr && (
                <Button size="sm" variant="ghost" className="h-7 max-sm:px-2" onClick={() => void window.agentbox.openExternal(pr.url)} title={t('pulls.detail.openOnGitHub')} aria-label={t('review.github')} data-review-github>
                  <ExternalLink />
                  <span className="max-sm:hidden">{t('review.github')}</span>
                  <Hint k="O" />
                </Button>
              )}
            </div>
          </div>
          {report && <ReportStrip report={report} inert={help} className={cn(withCase && 'lg:hidden')} />}
          <div className="flex min-h-0 min-w-0 flex-1">
            <section ref={body} className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto overflow-x-hidden" inert={help} data-review-body>
              {pane === 'proof' &&
                (media.isPending ? <div className="p-6 text-ui text-subtle">{t('common.loading')}</div> : <ReviewProof ref={proofView} key={item.ref} project={item.project} proof={proof} />)}
              {pane === 'diff' &&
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
              {pane === 'details' && (
                <div className="mx-auto grid w-full max-w-4xl content-start gap-6 p-5" data-review-details>
                  {/* Its branch, base and age are the header's line. */}
                  <span className="text-ui font-medium text-secondary">{projectLabel(item.project, projects.data)}</span>
                  <section data-review-summary>
                    <h3 className="mb-2 text-caption font-medium text-muted">{t('review.summary')}</h3>
                    {said ? <Markdown text={said} className="text-ui" /> : <p className="text-ui text-subtle">{t('review.noSummary')}</p>}
                  </section>
                  {pr && !phone && (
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
                  )}
                </div>
              )}
            </section>
            {withCase && <CaseRail item={item} report={report} inert={help} />}
          </div>
          {changing && (
            <div className="mx-4 mb-3 grid gap-2 rounded-xl border border-line-strong bg-well p-3" inert={help} data-review-changes-box>
              <div className="text-caption text-muted">{t('review.changesTo', { agent: item.agent })}</div>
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
                <Button size="sm" variant="primary" disabled={(!note.trim() && pendingNotes.length === 0) || send.isPending} onClick={sendChanges} data-review-changes-send>
                  {send.isPending ? <LoaderCircle className="animate-spin" /> : <MessageSquareText />}
                  {t('review.changesSend')}
                  <Hint k={isMac ? '⌘ Enter' : 'Ctrl Enter'} />
                </Button>
              </div>
            </div>
          )}
          {!phone && <MergeWhenGreenNote item={item} />}
          {/* The verdicts, Merge last and loudest. Narrow, they wrap rather
              than drop their labels: icons alone left Request changes and
              Merge to guess (UX test, finding 8). */}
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
                <Button size="sm" variant="secondary" aria-expanded={changing} onClick={requestChanges} data-review-changes>
                  <MessageSquareText />
                  <span>{t('review.requestChanges')}</span>
                  {pendingNotes.length > 0 && <NotesCount n={pendingNotes.length} />}
                  <Hint k="C" />
                </Button>
                <Button size="sm" variant="secondary" disabled={marking} onClick={reviewAndGo} data-review-done title={next ? t('review.nextIs', { agent: next.title || next.agent }) : undefined}>
                  <Check />
                  <span>{t('review.markReviewed')}</span>
                  <Hint k="R" />
                </Button>
                </>
                )}
                {!phone && settings.data?.mergeWhenGreen && prOpen && (
                  <Button size="sm" variant="secondary" disabled={mergeDisabled || resolve.isPending} onClick={resolveAndGo} title={footerReason ?? t('review.mergeWhenGreen')} data-review-merge-when-green>
                    <Clock />
                    <span className="max-lg:hidden">{t('review.mergeWhenGreen')}</span>
                    <span className="lg:hidden">{t('review.mergeWhenGreen.short')}</span>
                  </Button>
                )}
                {/* Why Merge can't, beside it, as the header's line says; narrow,
                    on a line of its own under the actions. */}
                <span className={cn('ml-auto min-w-0 flex-1 truncate text-right text-caption text-muted', footerNote && 'max-sm:order-last max-sm:basis-full max-sm:text-left')} data-merge-blocked title={footerReason}>
                  {localMerge ? t('review.mergeHere.note') : armed && pr && !mergeDisabled ? <span className="text-primary" data-review-merge-armed>{t('review.mergeArmed', { number: pr.number })}</span> : footerNote}
                </span>
                {phone && !phone.merge ? null : localMerge ? (
                  <Button size="sm" variant="primary" disabled={mergeHere.isPending} title={t('review.mergeHere.title', { base: item.baseRef || 'main' })} onClick={mergeAndGo} data-review-merge-here>
                    {mergeHere.isPending ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
                    <span>{t('review.mergeHere', { base: item.baseRef && item.baseRef !== 'HEAD' ? item.baseRef : 'main' })}</span>
                    <Hint k="M" onPrimary />
                  </Button>
                ) : (
                <div className="flex shrink-0 items-stretch" data-review-merge-split>
                  <Button size="sm" variant="primary" className="rounded-r-none" disabled={mergeDisabled} title={footerReason ?? t(methodLabels[method] ?? 'memory.pulls.merge')} onClick={mergeAndGo} data-review-merge data-merge-method={method}>
                    {pr && merge.running.has(pr.number) ? <LoaderCircle className="animate-spin" /> : <GitMerge />}
                    <span>{pr ? t('review.mergeNumber', { number: pr.number }) : t('review.noPullRequest')}</span>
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
// PaneTab is one of the review's panes in the tabs under the header. The one
// on screen is underlined by a 1px line in the brand's colour, as wide as its
// label: the review's one way of marking what's picked (the proof's strip, its
// chapters and a pair's modes say it the same way).
function PaneTab({ on, onClick, pane, children }: { on: boolean; onClick: () => void; pane: Pane; children: ReactNode }) {
  return (
    <button
      type="button"
      role="tab"
      aria-selected={on}
      onClick={onClick}
      className={cn(
        'relative inline-flex h-10 shrink-0 items-center gap-1.5 whitespace-nowrap text-ui font-medium transition-colors [&_svg]:size-3.5',
        'after:absolute after:inset-x-0 after:-bottom-px after:h-px',
        on ? 'text-title after:bg-brand-400' : 'text-subtle hover:text-primary',
      )}
      data-review-toggle={pane}
    >
      {children}
    </button>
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

// ReportStrip is the agent's final report, above whatever pane is open: its
// outcome and the start of its summary, the whole of it and what it left
// open a click away.
function ReportStrip({ report, inert, className }: { report: T.AgentReport; inert: boolean; className?: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const remaining = report.remainingIssues ?? [];
  return (
    <section className={cn('grid min-w-0 gap-1.5 border-b border-line-faint bg-surface-faint px-5 py-2.5', className)} inert={inert} data-review-report={report.status}>
      <div className="flex min-w-0 items-start gap-2.5">
        <span className="mt-0.5 shrink-0 text-caption font-medium text-muted">{t('review.report')}</span>
        <OutcomeBadge outcome={report.status} />
        <div className={cn('min-w-0 flex-1 text-ui text-secondary [overflow-wrap:anywhere]', !open && 'line-clamp-2')}>
          <Markdown text={report.summary} className="text-ui" />
        </div>
        <button type="button" className="shrink-0 rounded-md px-1.5 py-0.5 text-caption font-medium text-subtle hover:bg-surface-strong hover:text-primary" aria-expanded={open} onClick={() => setOpen((o) => !o)} data-review-report-toggle>
          {open ? t('review.reportLess') : remaining.length ? t('review.reportMoreOpen', { count: remaining.length }) : t('review.reportMore')}
        </button>
      </div>
      {open && remaining.length > 0 && (
        <div className="grid min-w-0 gap-1 pl-[4.5rem] text-caption">
          <span className="font-medium text-amber-400">{t('review.remaining')}</span>
          <ul className="grid list-disc gap-0.5 pl-4 text-secondary [overflow-wrap:anywhere]">
            {remaining.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </div>
      )}
    </section>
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

function AgentFileDiff({ path, patch }: { path: string; patch: string }) {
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

// CaseRail is the case beside the proof, where the window is wide: what the
// agent said when it finished, and its report with what it left open. The
// claim and the evidence side by side; narrower, the header's line, the
// report's strip and Details carry it.
function CaseRail({ item, report, inert }: { item: T.ReviewItem; report?: T.AgentReport; inert: boolean }) {
  const t = useT();
  const remaining = report?.remainingIssues ?? [];
  return (
    <aside aria-label={t('review.case')} className="grid w-[340px] shrink-0 content-start gap-6 overflow-y-auto border-l border-line-faint px-5 py-4 max-lg:hidden" inert={inert} data-review-case>
      <section className="min-w-0" data-review-summary>
        <h3 className="mb-1.5 text-caption font-medium text-muted">{t('review.summary')}</h3>
        {item.summary || report?.summary ? <Markdown text={item.summary || report?.summary || ''} className="text-body [overflow-wrap:anywhere]" /> : <p className="text-body text-subtle">{t('review.noSummary')}</p>}
      </section>
      {report && (
        <section className="grid min-w-0 gap-1.5" data-review-report={report.status}>
          <h3 className="flex items-center gap-2 text-caption font-medium text-muted">
            {t('review.report')}
            <OutcomeBadge outcome={report.status} />
          </h3>
          <Markdown text={report.summary} className="text-body [overflow-wrap:anywhere]" />
          {remaining.length > 0 && (
            <div className="mt-1.5 grid min-w-0 gap-1 text-ui">
              <span className="text-caption font-medium text-amber-400">{t('review.remaining')}</span>
              <ul className="grid list-disc gap-0.5 pl-4 text-secondary [overflow-wrap:anywhere]">
                {remaining.map((r) => (
                  <li key={r}>{r}</li>
                ))}
              </ul>
            </div>
          )}
        </section>
      )}
    </aside>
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
