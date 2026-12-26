import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, Check, ChevronLeft, ChevronRight, Clock, GitMerge, History, LoaderCircle, Moon, Play, Undo2 } from 'lucide-react';
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { diffGlance, isAfter, saidSince, testExcerpt, tilesOf, type Tile, type TileKind } from '../lib/evidence';
import { useT, type MessageKey } from '../lib/i18n';
import { refreshInbox } from '../lib/inboxPages';
import { clock, mediaThumbUrl, mediaUrl } from '../lib/media';
import { defaultMethod, loadMethodPrefs } from '../lib/mergeMethod';
import { pagesFor } from '../lib/pages';
import { latestAdversarial, latestReview, mergeBlock, mergeBlockReason, proofOf } from '../lib/review';
import { runState, testReports, testTotals } from '../lib/reviewCase';
import { checksOf } from '../lib/reviewDeck';
import { openReplay } from '../lib/replay';
import { awaitingReview } from '../lib/work';
import { cn, errorMessage } from '../lib/utils';
import { clickZoomed, type Size, type View } from '../lib/zoom';
import { cancelMergeWhenGreen, MergeWhenGreenNote } from './MergeWhenGreen';
import { pullDetailQuery } from './PullRequestModal';
import { usePullMerge } from './PullRequestsPanel';
import { AgentDiff, dropFromList, markItemReviewed } from './ReadyToReview';
import { CheckStage, type CaseData } from './ReviewCase';
import { ChecksBadge } from './ReviewDeck';
import { RiskReason } from './ReviewOrder';
import { PageFrame } from './ReviewProof';
import { barHeight, Clip, Placeholder, usePicSize, Viewport, ZoomControls } from './ReviewZoom';
import { ComparisonBadge } from './ComparisonBadge';
import { VideoStill } from './media/MediaParts';
import { PageIcon } from './pages/PageThumb';
import { useProjectPages } from './pages/usePages';
import { AIIcon } from './state';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Dialog, DialogContent, DialogTitle } from './ui/dialog';

// EvidenceReview is one agent's finished work on the desktop, on one page:
// who and what (agent · title, its pull request and whether its checks
// pass), what it did: the review's headline, made once (a title, a sentence
// and maybe a few bullets), else its summary's first sentence (lib/evidence.ts
// saidOf), and a grid of tiles, one per piece of proof it attached:
// recordings, screenshots, test runs, the diff, measurements and pages. A
// tile opens full size in a lightbox (Left and Right step through the recordings and screenshots; Esc or a click outside closes it).
// Under it, the verdicts: Decline, Ask for changes, and the positive ones.
// With an open pull request (or a branch to merge here) those are Merge and
// Mark reviewed; once it is merged or closed, or with none, nothing is left to
// merge, so they are Reviewed and Reviewed & retire (settleWith). Merge is
// never the only way to say yes. The claims, their marks
// and the case are still kept and served (the phone's review walks them,
// ReadyToReview.tsx ReviewCarousel); this page just doesn't walk them.
export function EvidenceReview({ item, work, onNext, onReopen, onClose }: { item: T.ReviewItem; work?: T.WorkItem; onNext: () => void; onReopen?: (item: T.ReviewItem) => void; onClose?: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const past = !!work?.past;
  const media = useQuery({
    queryKey: past ? ['media', item.ref, 'past'] : ['media', item.ref],
    queryFn: () => (past ? api.projectMedia(item.project, item.agent) : api.media(item.ref)),
  });
  const mediaItems = Array.isArray(media.data) ? media.data : [];
  const pages = useProjectPages(item.project);
  const proof = proofOf(mediaItems, pagesFor(pages.data, item.ref));
  const tests = testReports(mediaItems);
  // The diff, for its tile: the worktree's, or a past agent's kept branch's
  // (the same query AgentDiff reads, so its lightbox opens at once).
  const diff = useQuery({ queryKey: ['diff', item.ref, past], queryFn: () => (past ? api.archivedDiff(item.ref) : api.diff(item.ref)), retry: false });
  const glance = diff.data ? diffGlance(diff.data) : undefined;
  const hasDiff = !!glance?.files || !!item.changes?.files;
  const tiles = tilesOf({ proof, media: mediaItems, tests, diff: hasDiff });

  // What it said: the item's summary, else its report's, else its first claim.
  const reports = useQuery({ queryKey: ['memory', item.project, 'reports', item.agent], queryFn: () => api.memoryReports(item.project, item.agent), enabled: !item.summary && !work?.report?.summary });
  const caseQuery = useQuery({ queryKey: ['reviewCase', item.ref], queryFn: () => api.reviewCase(item.ref), enabled: !past, retry: false });
  const summary = item.summary || work?.report?.summary || reports.data?.[0]?.summary || caseQuery.data?.claims[0]?.text || '';
  // Work back from a Send back: what came since the request is marked New,
  // and the review opens on what changed (saidSince).
  const roundQuery = useQuery({ queryKey: ['reviewRound', item.ref], queryFn: () => api.reviewRound(item.ref), enabled: !past && !!item.fingerprint, retry: false });
  const since = roundQuery.data?.since;
  const { said, updated } = saidSince(item.headline, summary, since);

  // The pull request as the project's list has it now, its check runs, and
  // the finish and adversarial reviews: the header's one checks badge.
  const pulls = useQuery({ queryKey: ['pulls', item.project], queryFn: () => api.projectPullRequests(item.project), enabled: !!item.pr });
  const pr = (item.pr && pulls.data?.pullRequests.find((p) => p.number === item.pr?.number)) || item.pr;
  const detail = useQuery({ ...pullDetailQuery(item.project, pr?.number ?? 0), enabled: !!pr });
  const pullsRead = pulls.dataUpdatedAt;
  useEffect(() => {
    if (pullsRead && pr) void queryClient.invalidateQueries({ queryKey: pullDetailQuery(item.project, pr.number).queryKey });
    // Only a new read of the list says to.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pullsRead]);
  const events = useQuery({ queryKey: ['agentEvents', item.project], queryFn: () => api.agentEvents(item.project) });
  const finish = latestReview(events.data, item.ref);
  const adversarial = latestAdversarial(events.data, item.ref);
  const checks = checksOf({ runs: detail.data?.checkRuns, prChecks: pr?.checks, tests: tests.length ? testTotals(tests) : undefined, finish, adversarial });
  const caseData: CaseData = { said: summary, proof, changes: item.changes, notes: 0, pr, runs: detail.data?.checkRuns, tests, finish, adversarial, case: caseQuery.data ?? undefined };

  const [open, setOpen] = useState<Tile | 'checks'>();

  // Merge: the pull request with the project's method, or, when the project
  // has no remote, the branch into the one it started from. With Merge when
  // green on and the checks still running, the daemon merges once they pass.
  const awaiting = work ? work.status === 'review' : awaitingReview(item);
  const [deciding, setDeciding] = useState(false);
  const markReviewed = () => {
    setDeciding(true);
    void markItemReviewed(queryClient, item, t, true);
    onNext();
  };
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
      // The review moves on the moment Merge is confirmed.
      onStart: () => {
        setDeciding(true);
        dropFromList(queryClient, item.ref);
        onNext();
      },
      reopen: onReopen && (() => {
        refreshInbox(queryClient);
        onReopen(item);
      }),
    },
  );
  const method = defaultMethod(merge.methods, loadMethodPrefs(), item.project);
  const blocked = pr ? mergeBlock(pr, pulls.data) : null;
  const mergeReason = pr ? mergeBlockReason(pr, pulls.data) : undefined;
  const prOpen = pr?.state === 'open';
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const localMerge = !pr && !past && !!projects.data?.find((p) => p.name === item.project)?.noRemote;
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const mergeDisabled = localMerge ? false : !prOpen || !!mergeReason || merge.running.has(pr?.number ?? 0);
  const whenGreen = !!settings.data?.mergeWhenGreen && prOpen && !mergeDisabled && checks.state === 'run';
  const resolve = useMutation({
    mutationFn: ({ number }: { number: number }) => api.mergeWhenGreen(item.project, number, { method, agent: item.agent, fingerprint: item.fingerprint }),
    onMutate: () => onNext(),
    onSuccess: (m) =>
      toast(t('review.mergeWhenGreen.queued', { number: m.number }), {
        description: item.title || item.agent,
        action: { label: t('review.mergeWhenGreen.cancel'), onClick: () => void cancelMergeWhenGreen(queryClient, item.project, m.number, t) },
      }),
    onError: (err) => toast.error(t('review.mergeWhenGreen.failed', { error: errorMessage(err) })),
    onSettled: () => refreshInbox(queryClient),
  });
  const mergeHere = useMutation({
    mutationFn: () => api.mergeAgent(item.ref),
    onSuccess: (m) => {
      toast.success(t(m.upToDate ? 'review.mergeHere.upToDate' : 'review.mergeHere.done', { branch: m.branch, into: m.into }));
      void queryClient.invalidateQueries({ queryKey: ['diff', item.ref] });
      markReviewed();
    },
    onError: (err) => toast.error(t('review.mergeHere.failed', { error: errorMessage(err) })),
  });
  const doMerge = () => {
    if (deciding) return;
    if (localMerge) return !mergeHere.isPending && mergeHere.mutate();
    if (!pr || mergeDisabled) return;
    if (whenGreen) return !resolve.isPending && resolve.mutate({ number: pr.number });
    merge.mergeWith(pr, method);
  };
  const mergeWhy = localMerge
    ? t('review.mergeHere.note')
    : !pr
      ? t('review.mergeBlocked.none')
      : blocked === 'merged'
        ? t('review.mergeBlocked.merged')
        : blocked === 'closed'
          ? t('review.mergeBlocked.closed')
          : (mergeReason ?? (merge.failed[pr.number] ? t('memory.pulls.mergeFailed', { error: merge.failed[pr.number] }) : undefined));
  // Nothing to merge: its pull request merged or closed (auto-merged when
  // its checks passed, say), or none and no branch to merge here. Reviewed
  // is the primary then, not a Merge that can't.
  const settleOnly = !localMerge && !prOpen;
  const settleWhy = !pr ? t('review.settle.none') : pr.state === 'merged' ? t('review.settle.merged', { number: pr.number }) : t('review.settle.closed', { number: pr.number });
  // Reviewed & retire: reviewed, and the agent retired. Work only its machine
  // holds (uncommitted, or commits not pushed) is said first, in a box like
  // Decline's, and nothing is recorded until Retire anyway: the daemon stops
  // the machine then, keeping its worktree and branch (ReviewRequest.Retire).
  const [unsafe, setUnsafe] = useState<string>();
  const unsafeWhat = (u: string) => (u === 'uncommitted changes' ? t('review.settle.what.uncommitted') : u === 'commits that aren’t pushed' || u === "commits that aren't pushed" ? t('review.settle.what.unpushed') : u);
  const retire = useMutation({
    mutationFn: (force: boolean) => api.reviewAndRetire(item.ref, { verdict: 'reviewed', fingerprint: item.fingerprint, force }),
    onSuccess: (res) => {
      if (res?.unsafe) return setUnsafe(res.unsafe);
      setUnsafe(undefined);
      setDeciding(true);
      dropFromList(queryClient, item.ref);
      toast(t('review.settle.retired', { agent: item.title || item.agent }));
      refreshInbox(queryClient);
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      onNext();
    },
    onError: (err) => toast.error(t('review.settle.retireFailed', { error: errorMessage(err) })),
  });
  const settleWith = (andRetire: boolean) => {
    if (deciding || retire.isPending) return;
    if (andRetire) return retire.mutate(false);
    markReviewed();
  };

  // Ask for changes: what to change, and the checks that fail, to the
  // agent's chat (the daemon wakes its machine); the review goes on.
  const [asking, setAsking] = useState(false);
  const [ask, setAsk] = useState('');
  const failingRuns = (detail.data?.checkRuns ?? []).filter((r) => runState(r) === 'failed').map((r) => r.name);
  const checksLine = checks.state === 'fail' ? t('review.deck.sendChecks', { what: failingRuns.length ? failingRuns.slice(0, 5).join(', ') : t(checks.failed === 'tests' ? 'review.case.tests' : checks.failed === 'finish' ? 'review.case.finish' : checks.failed === 'adversarial' ? 'review.case.adversarial' : 'review.case.ci') }) : '';
  const send = useMutation({
    mutationFn: (text: string) => api.requestChanges(item.ref, { text, fingerprint: item.fingerprint }).then(() => text),
    onMutate: () => {
      toast(t('review.changesSent', { agent: item.agent }));
      onNext();
    },
    onSettled: () => refreshInbox(queryClient),
    onError: (err, text) =>
      toast.error(t('review.changesFailed', { error: errorMessage(err) }), {
        description: text,
        action: { label: t('common.copy'), onClick: () => window.agentbox.copyText(text) },
      }),
  });
  // Decline refuses the work outright and takes no input (Ask for changes is
  // where the user says what to do instead): asked inline first, as it can't
  // be undone. The daemon closes its pull request, marks the review declined
  // and deletes the agent with its worktree and branch.
  const [declining, setDeclining] = useState(false);
  const decline = useMutation({
    mutationFn: () => api.decline(item.ref, { fingerprint: item.fingerprint }),
    onSuccess: () => {
      dropFromList(queryClient, item.ref);
      toast(t('review.declined', { agent: item.agent }));
      refreshInbox(queryClient);
      onNext();
    },
    onError: (err) => toast.error(t('review.declineFailed', { error: errorMessage(err) })),
  });
  const sendAsk = () => {
    // Asking for changes takes an input: the failing checks alone aren't one.
    if (!ask.trim()) return;
    const text = [ask.trim(), checksLine].filter(Boolean).join('\n\n');
    if (!send.isPending && !deciding) send.mutate(text);
  };

  const title = item.title || item.agent;
  const loading = media.isPending;
  return (
    <>
      <DialogContent
        className="flex h-[min(52rem,calc(100vh-2rem))] max-h-none w-[min(72rem,calc(100vw-2rem))] max-w-none flex-col gap-0 overflow-hidden p-0 shadow-modal max-[520px]:h-full max-[520px]:w-full max-[520px]:rounded-none max-[520px]:border-0"
        data-review-carousel={item.ref}
        data-review-evidence
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          (event.currentTarget as HTMLElement | null)?.focus();
        }}
        // Esc closes the Ask for changes box first, then the review.
        onEscapeKeyDown={(event) => {
          if (declining) {
            event.preventDefault();
            if (!decline.isPending) setDeclining(false);
            return;
          }
          if (unsafe) {
            event.preventDefault();
            if (!retire.isPending) setUnsafe(undefined);
            return;
          }
          if (!asking) return;
          event.preventDefault();
          setAsking(false);
        }}
      >
        {/* The title and the sentence stay put at the top; only the tiles scroll.
            The dialog's own close (×, Esc) sits at the top right, past the bar. */}
        <div className="shrink-0 border-b border-line-faint">
        <header className="flex min-w-0 items-center gap-3 py-2.5 pl-4 pr-12 sm:pl-6" data-review-top>
          <AIIcon ai={item.ai || 'claude'} className="size-4 shrink-0 max-sm:hidden" />
          <DialogTitle className="min-w-0 flex-1 truncate text-ui font-medium text-secondary" title={`${item.agent} · ${title}`}>
            <span className="font-mono text-subtle">{item.agent}</span>
            {item.title && (
              <>
                <span className="px-1.5 text-faint">·</span>
                <span className="text-primary">{item.title}</span>
              </>
            )}
          </DialogTitle>
          {pr && (
            <button type="button" onClick={() => void window.agentbox.openExternal(pr.url)} className="shrink-0 font-mono text-ui text-secondary hover:text-primary" title={pr.title} data-review-pr={pr.number}>
              #{pr.number}
            </button>
          )}
          <ChecksBadge checks={checks} onOpen={() => setOpen('checks')} />
          <Button size="sm" variant="ghost" className="h-7 shrink-0 max-sm:px-2" onClick={() => openReplay({ ref: item.ref, title, past, onLeave: onClose })} aria-label={t('agent.menu.replay')} data-review-replay>
            <History />
            <span className="max-sm:hidden">{t('agent.menu.replay')}</span>
          </Button>
        </header>

        <section className="grid gap-1.5 px-4 pb-4 pt-1 sm:px-6" data-review-said>
              {updated && (
                <Badge variant="info" className="w-fit" data-review-updated>
                  {t('review.evidence.updated')}
                </Badge>
              )}
              {!item.verdict && <RiskReason risk={item.risk} className="text-ui" />}
              <p className="text-heading font-semibold sm:text-display leading-snug text-title [overflow-wrap:anywhere]" data-review-headline>
                {said.head || t('review.noSummary')}
              </p>
              {said.detail && (
                <p className="line-clamp-2 text-body text-muted [overflow-wrap:anywhere]" data-review-detail>
                  {said.detail}
                </p>
              )}
              {said.bullets && (
                <ul className="grid list-disc gap-0.5 pl-5 text-body text-muted marker:text-faint [overflow-wrap:anywhere]" data-review-bullets={said.bullets.length}>
                  {said.bullets.map((b, i) => (
                    <li key={i}>{b}</li>
                  ))}
                </ul>
              )}
            </section>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="grid w-full content-start gap-6 px-4 py-5 sm:px-6">
            {loading ? (
              <p className="text-ui text-subtle">{t('common.loading')}</p>
            ) : tiles.length ? (
              <ul className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(180px,1fr))]" aria-label={t('review.evidence.title')} data-review-tiles={tiles.length}>
                {tiles.map((tile) => (
                  <li key={tile.key} className="min-w-0">
                    <TileCard tile={tile} glance={tile.kind === 'diff' ? (glance ?? (item.changes && { ...item.changes, lines: [] })) : undefined} fresh={isAfter(tileAt(tile), since)} changedSince={tile.kind === 'diff' ? roundQuery.data?.files.length : undefined} onOpen={() => setOpen(tile)} />
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-ui text-subtle" data-review-no-evidence>
                {t('review.evidence.none', { agent: item.agent })}
              </p>
            )}
          </div>
        </div>

        <footer className="grid shrink-0 gap-2 border-t border-line-faint px-4 py-3 sm:px-6" data-review-footer>
          {declining && awaiting && (
            <div className="grid gap-1 rounded-xl border border-rose-500/40 bg-well p-3" role="alertdialog" aria-label={t('review.decline')} data-review-decline-box>
              <div className="text-body font-medium text-primary">{t('review.declineTitle', { agent: item.agent })}</div>
              <div className="text-ui text-muted">{pr && prOpen ? t('review.declineBodyPr', { number: pr.number }) : t('review.declineBody')}</div>
            </div>
          )}
          {unsafe && awaiting && (
            <div className="grid gap-1 rounded-xl border border-amber-500/40 bg-well p-3" role="alertdialog" aria-label={t('review.settle.retire')} data-review-retire-box>
              <div className="text-body font-medium text-primary">{t('review.settle.unsafeTitle', { agent: item.agent })}</div>
              <div className="text-ui text-muted">{t('review.settle.unsafeBody', { what: unsafeWhat(unsafe) })}</div>
            </div>
          )}
          {asking && awaiting && (
            <textarea
              autoFocus
              rows={2}
              value={ask}
              onChange={(e) => setAsk(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  sendAsk();
                }
              }}
              placeholder={t('review.evidence.askPlaceholder', { agent: item.agent })}
              aria-label={t('review.evidence.ask')}
              className="w-full resize-none rounded-lg bg-surface-faint px-2.5 py-2 text-body text-primary outline-none border border-line"
              data-review-changes-input
            />
          )}
          <div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
            {!awaiting ? (
              <span className="mr-auto text-ui text-subtle" data-review-looked>
                {t(past ? 'review.lookOnly.past' : item.verdict ? 'review.lookOnly.reviewed' : item.fingerprint ? 'review.lookOnly.done' : 'review.lookOnly.working')}
              </span>
            ) : (
              <>
                <span className="mr-auto min-w-0 flex-1 truncate text-caption text-subtle" data-review-why>
                  {asking ? (checksLine ? t('review.evidence.askChecks') : '') : settleOnly ? settleWhy : mergeDisabled ? mergeWhy : whenGreen ? t('review.mergeWhenGreen.why') : localMerge ? mergeWhy : ''}
                </span>
                <MergeWhenGreenNote item={item} />
                {declining ? (
                  <>
                    <Button variant="ghost" disabled={decline.isPending} onClick={() => setDeclining(false)} data-review-decline-cancel>
                      {t('common.cancel')}
                    </Button>
                    <Button variant="destructive" disabled={decline.isPending} onClick={() => decline.mutate()} data-review-decline-confirm>
                      {decline.isPending ? <LoaderCircle className="animate-spin" /> : <Ban />}
                      {t('review.declineConfirm')}
                    </Button>
                  </>
                ) : unsafe ? (
                  <>
                    <Button variant="ghost" disabled={retire.isPending} onClick={() => setUnsafe(undefined)} data-review-retire-cancel>
                      {t('common.cancel')}
                    </Button>
                    <Button variant="primary" disabled={retire.isPending} onClick={() => retire.mutate(true)} data-review-retire-confirm>
                      {retire.isPending ? <LoaderCircle className="animate-spin" /> : <Moon />}
                      {t('review.settle.unsafeConfirm')}
                    </Button>
                  </>
                ) : asking ? (
                  <>
                    <Button variant="ghost" onClick={() => setAsking(false)}>
                      {t('common.cancel')}
                    </Button>
                    <Button variant="primary" disabled={!ask.trim() || send.isPending || deciding} onClick={sendAsk} data-review-changes>
                      {send.isPending ? <LoaderCircle className="animate-spin" /> : <Undo2 />}
                      {t('review.evidence.send')}
                    </Button>
                  </>
                ) : (
                  <>
                    <Button variant="danger" disabled={deciding} onClick={() => setDeclining(true)} data-review-decline>
                      <Ban />
                      {t('review.decline')}
                    </Button>
                    <Button variant="secondary" disabled={deciding} onClick={() => setAsking(true)} data-review-ask>
                      <Undo2 />
                      {t('review.evidence.ask')}
                    </Button>
                    {settleOnly ? (
                      <>
                        <Button variant="secondary" disabled={deciding || retire.isPending} title={t('review.settle.retireHint', { agent: item.agent })} onClick={() => settleWith(true)} data-review-retire>
                          {retire.isPending ? <LoaderCircle className="animate-spin" /> : <Moon />}
                          {t('review.settle.retire')}
                        </Button>
                        <Button variant="primary" disabled={deciding || retire.isPending} title={t('review.settle.reviewedHint')} onClick={() => settleWith(false)} data-review-done>
                          <Check />
                          {t('review.settle.reviewed')}
                        </Button>
                      </>
                    ) : (
                    <>
                    <Button variant="secondary" disabled={deciding} title={t('review.settle.reviewedHint')} onClick={() => settleWith(false)} data-review-done>
                      <Check />
                      {t('review.settle.markReviewed')}
                    </Button>
                    <Button
                      variant="primary"
                      disabled={deciding || mergeDisabled || mergeHere.isPending || resolve.isPending}
                      title={mergeWhy}
                      onClick={doMerge}
                      data-review-merge
                      data-review-merge-when-green={whenGreen ? '' : undefined}
                      data-merge-method={method}
                    >
                      {(pr && merge.running.has(pr.number)) || mergeHere.isPending ? <LoaderCircle className="animate-spin" /> : whenGreen ? <Clock /> : <GitMerge />}
                      {localMerge ? t('review.mergeHere', { base: item.baseRef && item.baseRef !== 'HEAD' ? item.baseRef : 'main' }) : whenGreen && pr ? t('review.mergeWhenGreenNumber', { number: pr.number }) : t('review.evidence.merge')}
                    </Button>
                    </>
                    )}
                  </>
                )}
              </>
            )}
          </div>
        </footer>
      </DialogContent>
      {merge.dialog}
      <Lightbox
        open={open}
        onClose={() => setOpen(undefined)}
        onOpen={setOpen}
        tiles={tiles}
        project={item.project}
        agent={item.ref}
        past={past}
        caseData={caseData}
        glance={glance}
      />
    </>
  );
}

// kindLabel names a tile's kind, in small caps over its caption.
const kindLabel: Record<TileKind, MessageKey> = {
  recording: 'review.evidence.kind.recording',
  screenshot: 'review.evidence.kind.screenshot',
  tests: 'review.evidence.kind.tests',
  diff: 'review.evidence.kind.diff',
  measure: 'review.evidence.kind.measure',
  page: 'review.evidence.kind.page',
};

const okText = 'text-emerald-300 [:root[data-appearance=light]_&]:text-emerald-700';
const badText = 'text-rose-300 [:root[data-appearance=light]_&]:text-rose-700';

type Glance = { files: number; insertions: number; deletions: number; lines: { sign: '+' | '-' | ' '; text: string }[]; path?: string };

// TileCard is one piece of proof in the grid: a picture of it (a frame of a
// recording, a screenshot, a test run's counts, the diff's size and a few of
// its lines, a number) over its kind and a caption.
// fresh marks proof added since the user requested changes, and
// changedSince is, on the diff's tile, how many files changed since then.
function TileCard({ tile, glance, fresh, changedSince, onOpen }: { tile: Tile; glance?: Glance; fresh?: boolean; changedSince?: number; onOpen: () => void }) {
  const t = useT();
  const caption = tile.kind === 'diff' ? (changedSince ? t('review.evidence.diffSince', { count: changedSince }) : t('review.evidence.diffCaption', { files: glance?.files ?? 0 })) : tile.kind === 'tests' && !tile.caption ? t('review.case.tests') : tile.caption;
  return (
    <button
      type="button"
      onClick={onOpen}
      className="group grid w-full min-w-0 overflow-hidden rounded-xl border border-line bg-surface text-left transition-colors hover:border-line-strong"
      data-review-tile={tile.kind}
      data-review-tile-key={tile.key}
    >
      <div className="relative aspect-[16/10] min-w-0 overflow-hidden border-b border-line-faint bg-well">
        <TileFace tile={tile} glance={glance} />
        {(fresh || !!changedSince) && (
          <span className="absolute right-1.5 top-1.5 rounded bg-sky-500 px-1.5 text-micro font-medium leading-5 text-white" title={t('review.evidence.newHint')} data-review-tile-new>
            {t('review.evidence.new')}
          </span>
        )}
      </div>
      <div className="grid min-w-0 gap-0.5 px-3 py-2">
        <span className="text-caption font-medium text-subtle [font-variant-caps:all-small-caps]">{t(kindLabel[tile.kind])}</span>
        <span className="min-w-0 truncate text-ui text-primary" title={caption}>
          {caption}
        </span>
      </div>
    </button>
  );
}

// tileAt is when a tile's proof was kept, for whether it is new since the
// user requested changes; the diff's has none (its files say).
function tileAt(tile: Tile): string | undefined {
  if (tile.kind === 'tests') return tile.report.media.createdAt;
  if (tile.kind === 'page') return tile.page.updatedAt;
  if (tile.kind === 'diff') return undefined;
  return tile.media.createdAt;
}

function TileFace({ tile, glance }: { tile: Tile; glance?: Glance }) {
  const t = useT();
  if (tile.kind === 'recording') {
    const duration = tile.media.meta.duration;
    return (
      <>
        <VideoStill item={tile.media} />
        <span className="absolute inset-0 flex items-center justify-center">
          <span className="flex size-10 items-center justify-center rounded-full bg-black/60 text-white transition-transform group-hover:scale-110">
            <Play className="size-4 translate-x-px fill-current" />
          </span>
        </span>
        {!!duration && <span className="absolute bottom-1.5 right-1.5 rounded bg-black/70 px-1.5 text-micro tabular-nums leading-5 text-white">{clock(duration)}</span>}
        {tile.before && <ComparisonBadge overlay />}
      </>
    );
  }
  if (tile.kind === 'screenshot')
    return (
      <>
        <img src={mediaThumbUrl(tile.media)} alt="" draggable={false} className="size-full object-contain" />
        {tile.before && <ComparisonBadge overlay />}
      </>
    );
  if (tile.kind === 'tests') {
    const { passed, failed, skipped } = tile.report.tests;
    const lines = testExcerpt(tile.report.media.text, 3);
    return (
      <div className="grid size-full min-w-0 content-start gap-1 overflow-hidden p-3">
        <div className="flex flex-wrap items-baseline gap-x-2 text-ui font-medium tabular-nums">
          <span className={okText}>{t('review.evidence.passed', { count: passed })}</span>
          {failed > 0 && <span className={badText}>{t('review.evidence.failed', { count: failed })}</span>}
          {skipped > 0 && <span className="text-subtle">{t('review.evidence.skipped', { count: skipped })}</span>}
        </div>
        {lines.map((l, i) => (
          <code key={i} className={cn('truncate font-mono text-micro leading-4', /fail|✗|✘|✕/i.test(l) ? badText : 'text-muted')}>
            {l}
          </code>
        ))}
      </div>
    );
  }
  if (tile.kind === 'diff')
    return (
      <div className="grid size-full min-w-0 content-start gap-0.5 overflow-hidden p-3">
        <div className="flex flex-wrap items-baseline gap-x-1.5 text-ui font-medium tabular-nums">
          <span className={okText}>+{glance?.insertions ?? 0}</span>
          <span className={badText}>−{glance?.deletions ?? 0}</span>
          <span className="text-subtle">· {t('review.evidence.files', { count: glance?.files ?? 0 })}</span>
        </div>
        {glance?.path && <span className="truncate font-mono text-micro leading-4 text-subtle">{glance.path}</span>}
        {glance?.lines.slice(0, 3).map((l, i) => (
          <code key={i} className={cn('truncate whitespace-pre font-mono text-micro leading-4', l.sign === '+' ? okText : l.sign === '-' ? badText : 'text-muted')}>
            {l.sign}
            {l.text}
          </code>
        ))}
      </div>
    );
  if (tile.kind === 'measure')
    return (
      <div className="flex size-full items-center justify-center p-3">
        <span className={cn('text-balance text-center font-semibold tabular-nums text-title', tile.value.length > 10 ? 'text-heading' : 'text-display')}>{tile.value}</span>
      </div>
    );
  return (
    <div className="flex size-full items-center justify-center text-subtle">
      <PageIcon className="size-8" />
    </div>
  );
}

// Lightbox is a tile full size, over the page: a recording plays, a
// screenshot zooms (ReviewZoom), a test run, the diff or the checks show in
// full. Esc or a click outside it closes it (the page stays).
function Lightbox({ open, onClose, onOpen, tiles, project, agent, past, caseData, glance }: { open?: Tile | 'checks'; onClose: () => void; onOpen: (tile: Tile) => void; tiles: Tile[]; project: string; agent: string; past: boolean; caseData: CaseData; glance?: Glance }) {
  const t = useT();
  const tile = open === 'checks' ? undefined : open;
  const [side, setSide] = useState<'before' | 'after'>('after');
  useEffect(() => setSide('after'), [open]);
  const pairOf = tile && (tile.kind === 'recording' || tile.kind === 'screenshot') ? tile.before : undefined;
  const label = open === 'checks' ? t('review.evidence.checks') : tile ? t(kindLabel[tile.kind]) : '';
  const caption = open === 'checks' ? (caseData.pr ? `#${caseData.pr.number} · ${caseData.pr.title}` : '') : tile?.kind === 'diff' ? t('review.evidence.diffCaption', { files: glance?.files ?? 0 }) : tile?.caption;
  const mediaTile = tile && (tile.kind === 'recording' || tile.kind === 'screenshot') ? tile : undefined;
  const dark = !!mediaTile;
  // Left and Right walk the media tiles (not a text field, nor a focused
  // video, whose arrows seek).
  const medias = tiles.filter((x) => x.kind === 'recording' || x.kind === 'screenshot');
  const at = mediaTile ? medias.findIndex((x) => x.media.id === mediaTile.media.id) : -1;
  const walking = at >= 0;
  const go = (step: number) => {
    const next = medias[at + step];
    if (next) onOpen(next);
  };
  const goRef = useRef(go);
  goRef.current = go;
  useEffect(() => {
    if (!walking) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') || e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      const el = e.target as HTMLElement | null;
      if (el?.closest('input, textarea, select, video, [contenteditable]:not([contenteditable="false"])')) return;
      e.preventDefault();
      goRef.current(e.key === 'ArrowLeft' ? -1 : 1);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [walking]);
  // The box fits the window less a margin and never passes the media's own
  // size: width is the least of its width, the room across and the room down
  // (less the header and the controls) at its shape; height follows.
  const shown = mediaTile && pairOf && side === 'before' ? pairOf : mediaTile?.media;
  const pic = usePicSize(shown);
  const fit = dark && shown && pic ? fitBox(pic, shown.kind === 'recording' ? 44 + barHeight + 12 : 44 + 44 + 12) : undefined;
  let body: ReactNode = null;
  if (open === 'checks') body = <CheckStage stop={caseData.pr ? 'ci' : 'tests'} project={project} data={caseData} />;
  else if (tile?.kind === 'recording' || tile?.kind === 'screenshot') {
    const shown = side === 'before' && tile.before ? tile.before : tile.media;
    body = shown.kind === 'recording' ? <BigClip key={shown.id} media={shown} /> : <BigPicture key={shown.id} media={shown} />;
  } else if (tile?.kind === 'tests')
    body = (
      <>
        <CheckStage stop="tests" project={project} data={{ ...caseData, tests: [tile.report] }} />
        {tile.report.media.text && <pre className="mx-auto mb-5 w-full max-w-3xl overflow-x-auto rounded-xl border border-line bg-well p-4 font-mono text-caption text-secondary">{tile.report.media.text}</pre>}
      </>
    );
  else if (tile?.kind === 'diff') body = <AgentDiff agent={agent} past={past} />;
  else if (tile?.kind === 'measure')
    body = (
      <div className="grid h-full content-center justify-items-center gap-3 p-8 text-center">
        <span className="text-display font-semibold tabular-nums text-title">{tile.value}</span>
        <span className="text-body text-secondary">{tile.caption}</span>
        {noteRest(tile.media) && <p className="max-w-xl whitespace-pre-wrap text-ui text-muted">{noteRest(tile.media)}</p>}
      </div>
    );
  else if (tile?.kind === 'page') body = <PageFrame project={project} page={tile.page} className="size-full min-h-0" />;
  return (
    <Dialog open={!!open} onOpenChange={(o) => !o && onClose()}>
      {open && (
        <DialogContent
          style={fit}
          className={cn(
            'flex flex-col gap-0 overflow-hidden p-0',
            fit ? 'max-h-none max-w-none' : 'inset-3 left-3 top-3 h-auto max-h-none w-auto max-w-none translate-x-0 translate-y-0 sm:inset-8 sm:left-8 sm:top-8',
            dark && 'border-white/10 bg-black [&>button]:text-white/70 [&>button:hover]:bg-white/10 [&>button:hover]:text-white',
          )}
          data-review-lightbox={open === 'checks' ? 'checks' : open.kind}
        >
          <div className={cn('flex min-w-0 shrink-0 items-center gap-3 py-2.5 pl-4 pr-14', dark ? 'text-white' : 'border-b border-line-faint')}>
            <span className={cn('shrink-0 text-caption font-medium [font-variant-caps:all-small-caps]', dark ? 'text-white/60' : 'text-subtle')}>{label}</span>
            <DialogTitle className={cn('min-w-0 flex-1 truncate text-ui font-medium', dark ? 'text-white' : 'text-primary')}>{caption}</DialogTitle>
            {at >= 0 && medias.length > 1 && (
              <div className="flex shrink-0 items-center gap-1 text-caption tabular-nums text-white/70" data-review-position>
                <button type="button" disabled={at === 0} onClick={() => go(-1)} aria-label={t('review.evidence.prev')} title={t('review.evidence.prev')} className="rounded-md p-1 hover:bg-white/10 hover:text-white disabled:pointer-events-none disabled:opacity-30" data-review-prev>
                  <ChevronLeft className="size-4" />
                </button>
                <span>{at + 1} / {medias.length}</span>
                <button type="button" disabled={at === medias.length - 1} onClick={() => go(1)} aria-label={t('review.evidence.next')} title={t('review.evidence.next')} className="rounded-md p-1 hover:bg-white/10 hover:text-white disabled:pointer-events-none disabled:opacity-30" data-review-next>
                  <ChevronRight className="size-4" />
                </button>
              </div>
            )}
            {pairOf && (
              <div className="flex shrink-0 rounded-lg border border-white/10 p-0.5 text-caption" role="group">
                {(['before', 'after'] as const).map((s) => (
                  <button key={s} type="button" aria-pressed={side === s} onClick={() => setSide(s)} className={cn('rounded-md px-2.5 py-1 font-medium', side === s ? 'bg-white/15 text-white' : 'text-white/60 hover:text-white')} data-review-side={s}>
                    {t(s === 'before' ? 'review.evidence.before' : 'review.evidence.after')}
                  </button>
                ))}
              </div>
            )}
          </div>
          <div className={cn('flex min-h-0 flex-1 flex-col', dark ? 'p-3 pt-0' : 'overflow-y-auto')}>{body}</div>
        </DialogContent>
      )}
    </Dialog>
  );
}

// fitBox is the size of a lightbox for a picture of this size, with this much
// of it in header and controls: a CSS width no wider than the picture, the
// window less a 2rem margin all round, or what leaves room for the shape.
function fitBox(pic: Size, chrome: number): CSSProperties {
  const w = `min(${pic.w}px, 100vw - 4rem, (100vh - 4rem - ${chrome}px) * ${pic.w / pic.h})`;
  return { '--lb-w': `calc(${w})`, width: 'var(--lb-w)', height: `calc(var(--lb-w) * ${pic.h / pic.w} + ${chrome}px)` } as CSSProperties;
}

// noteRest is what a measurement's note says past the line its tile shows.
function noteRest(m: T.MediaItem): string {
  const text = (m.text ?? '').trim();
  return (text.startsWith(m.name) ? text.slice(m.name.length) : text).trim();
}

// BigPicture is a screenshot filling the lightbox, zoomed by the wheel with
// Ctrl or ⌘, a pinch, a double click or its buttons (ReviewZoom).
function BigPicture({ media }: { media: T.MediaItem }) {
  const pic = usePicSize(media);
  const [view, setView] = useState<View>('fit');
  const [port, setPort] = useState<Size>();
  if (!pic) return <Placeholder dark />;
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <Viewport
        pic={pic}
        view={view}
        onView={setView}
        onPort={(p) => setPort((was) => (was && was.w === p.w && was.h === p.h ? was : p))}
        onTap={(x, y) => port && setView(clickZoomed(view, port, pic, x, y))}
        className="min-h-0 flex-1"
        data-review-stage="screenshot"
      >
        <img src={mediaUrl(media)} alt={media.name} draggable={false} className="size-full object-contain" data-review-picture={media.id} />
      </Viewport>
      <div className="flex justify-center">
        <ZoomControls view={view} port={port} pic={pic} onView={setView} />
      </div>
    </div>
  );
}

// BigClip is a recording filling the lightbox, playing.
function BigClip({ media }: { media: T.MediaItem }) {
  const pic = usePicSize(media);
  const [view, setView] = useState<View>('fit');
  if (!pic) return <Placeholder dark />;
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <Clip item={media} pic={pic} view={view} onView={setView} dark autoPlay />
    </div>
  );
}
