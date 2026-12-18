import { useQueries, useQuery } from '@tanstack/react-query';
import { ComparisonBadge } from '../ComparisonBadge';
import { PrNumberLink } from '../PrNumberLink';
import { Check, CircleAlert, CircleCheck, GitMerge, GitPullRequest, Play, RotateCcw, ShieldAlert, ShieldCheck, ShieldQuestion } from 'lucide-react';
import { useState } from 'react';
import type * as T from '../../../shared/api';
import { api } from '../../lib/api';
import { AdversarialChip } from '../AdversarialReview';
import { useT } from '../../lib/i18n';
import { mediaUrl } from '../../lib/media';
import { pagesFor } from '../../lib/pages';
import { chapterAt, latestAdversarial, latestReview, proofOf, readableName } from '../../lib/review';
import { cn } from '../../lib/utils';
import { PageIcon } from '../pages/PageThumb';
import { useProjectPages } from '../pages/usePages';
import { clock } from '../ReviewProof';
import { AIIcon } from '../state';
import { Button } from '../ui/button';
import { Tip } from '../ui/tooltip';
import { mergedFinishes, visibleFinishes } from '../../lib/finished';
import { agentReviewQuery, useAgentReview, useOpenReview } from '../v2/ReviewV2';
import { usePhoneReview } from '../../lib/phoneReview';

// What an agent finished with, in its lead's chat, where the lead tells of it
// (api.ChatItem.Finished on the notice the daemon writes the lead): its latest
// recording playing muted, the check it's on named over it; what it checked;
// three screenshots; its pull request with its checks; and Review proof.
// Review proof, the video or a screenshot opens the review on the agent
// (ReviewV2), its media first. There's no Merge here: one click from the
// chat let work through unseen, so merging is the review's (S5 of the Case
// Review). With reviewing off or nothing to show, there's no card, as there
// was no notice.
//
// An agent that finishes again has a notice for each time, and every card draws
// its current state, so only the notice that is its latest (`latest`, from
// lib/finished) shows the card; the earlier ones are a line that scrolls to it.
export function FinishedCards({ item, latest }: { item: T.ChatItem; latest: Map<string, string> }) {
  const t = useT();
  const refs = item.finished ?? [];
  const [showMerged, setShowMerged] = useState(false);
  const merged = useMergedAgents(refs);
  const { shown, hidden } = visibleFinishes(refs, merged, showMerged);
  if (shown.length === 0 && hidden === 0) return null;
  return (
    <div className="mb-4 grid gap-3" data-chat-item="finished" data-chat-id={item.id}>
      {shown.map((ref) => (latest.get(ref) === item.id ? <EvidenceCard key={ref} agentRef={ref} /> : <SupersededFinish key={ref} agentRef={ref} />))}
      {(hidden > 0 || (showMerged && merged.size > 0)) && (
        <button
          type="button"
          onClick={() => setShowMerged((v) => !v)}
          className="flex min-w-0 items-center gap-1.5 px-1 text-left text-caption text-subtle hover:text-title"
          data-finished-merged-toggle
        >
          <GitMerge className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate">{showMerged ? t('evidence.hideMerged') : t('evidence.mergedHidden', { count: hidden })}</span>
        </button>
      )}
    </div>
  );
}

// useMergedAgents is which of `refs` have their pull request merged, as the app
// sees it now: the Pull requests list's read where it has the PR (kept fresh by
// the pulls event, so a merge seen hides the card live), else the review item's.
function useMergedAgents(refs: string[]): Set<string> {
  const reviews = useQueries({ queries: refs.map(agentReviewQuery) });
  const projects = [...new Set(refs.map((ref) => ref.split('/')[0]))];
  const lists = useQueries({
    queries: projects.map((project) => ({
      queryKey: ['pulls', project],
      queryFn: () => api.projectPullRequests(project),
      enabled: refs.some((ref, i) => ref.split('/')[0] === project && !!reviews[i]?.data?.pr),
    })),
  });
  const prs = new Map<string, T.PullRequest | null | undefined>();
  refs.forEach((ref, i) => {
    const pr = reviews[i]?.data?.pr;
    const list = lists[projects.indexOf(ref.split('/')[0])]?.data;
    prs.set(ref, (pr && list?.pullRequests.find((p) => p.number === pr.number)) || pr);
  });
  return mergedFinishes(refs, prs);
}

function SupersededFinish({ agentRef }: { agentRef: string }) {
  const t = useT();
  const review = useAgentReview(agentRef);
  const name = agentRef.split('/')[1];
  const title = review.data?.title || name;
  const show = () => {
    const cards = document.querySelectorAll(`[data-evidence-card="${CSS.escape(agentRef)}"]`);
    cards[cards.length - 1]?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  };
  return (
    <button type="button" onClick={show} className="flex min-w-0 items-center gap-1.5 px-1 text-left text-ui text-subtle hover:text-title" data-finished-earlier={agentRef}>
      <Check className="size-3.5 shrink-0" />
      <span className="min-w-0 truncate">{t('evidence.finishedEarlier', { title })}</span>
    </button>
  );
}

function EvidenceCard({ agentRef }: { agentRef: string }) {
  const t = useT();
  const open = useOpenReview();
  // On the phone: no finish review (its project's agent events) or pages,
  // which the daemon keeps from it, and Merge only where it may merge.
  const phone = usePhoneReview();
  const [project, name] = agentRef.split('/');
  const review = useAgentReview(agentRef);
  const media = useQuery({ queryKey: ['media', agentRef], queryFn: () => api.media(agentRef) });
  const pages = useProjectPages(project);
  const item = review.data;
  const pulls = useQuery({ queryKey: ['pulls', project], queryFn: () => api.projectPullRequests(project), enabled: !!item?.pr });
  // What the review of its finish found, before the lead was told
  // (internal/daemon/finishreview.go): the same list the rail reads.
  const events = useQuery({ queryKey: ['agentEvents', project], queryFn: () => api.agentEvents(project), enabled: !phone });
  const checked = latestReview(events.data, agentRef);
  const adversarial = latestAdversarial(events.data, agentRef);
  const pr = (item?.pr && pulls.data?.pullRequests.find((p) => p.number === item.pr?.number)) || item?.pr;
  const [time, setTime] = useState(0);
  const proof = proofOf(media.data ?? [], phone ? [] : pagesFor(pages.data, agentRef));
  const rec = proof.recordings[0];
  if (!open || (!item && !rec && proof.screenshots.length === 0 && (proof.pairs ?? []).length === 0)) return null;

  const chapters = rec?.chapters ?? [];
  const at = chapterAt(chapters, time);
  const length = rec?.media.meta.duration;
  // A comparison's after comes first, badged: it is a pair, not one picture.
  const pairShots = (proof.pairs ?? []).filter((p) => p.after.kind === 'screenshot').map((p) => p.after);
  const all = [...pairShots, ...proof.screenshots];
  const shots = all.slice(0, 3);
  const more = all.length - shots.length;
  const title = item?.title || rec?.media.agentTitle || name;
  const review_ = () => item && open({ item });
  const changes = item?.changes;

  return (
    <div className="@container overflow-hidden rounded-xl border border-line-strong bg-surface" data-evidence-card={agentRef}>
      <div className="flex flex-col @xl:flex-row">
        {rec && (
          <button type="button" onClick={review_} className="group relative aspect-[16/10] shrink-0 overflow-hidden bg-black @xl:w-[46%]" aria-label={t('evidence.review')} data-evidence-video>
            <video
              src={mediaUrl(rec.media)}
              autoPlay
              muted
              loop
              playsInline
              preload="metadata"
              onTimeUpdate={(e) => setTime(e.currentTarget.currentTime)}
              className="size-full object-cover object-top transition group-hover:scale-[1.02]"
            />
            {chapters.length > 0 && (
              <span className="absolute inset-x-2 top-2 flex gap-1" aria-hidden>
                {chapters.map((c, i) => {
                  const end = chapters[i + 1]?.at ?? length ?? c.at + 1;
                  const p = Math.max(0, Math.min(1, (time - c.at) / Math.max(end - c.at, 0.001)));
                  return (
                    <span key={`${c.at}-${i}`} className="h-0.5 flex-1 overflow-hidden rounded-full bg-white/25">
                      <span className="block h-full bg-white" style={{ width: `${p * 100}%` }} />
                    </span>
                  );
                })}
              </span>
            )}
            <span className="absolute inset-x-0 bottom-0 flex items-end gap-2 bg-gradient-to-t from-black/85 to-transparent px-3 pb-2 pt-8 text-left text-caption text-white">
              <span className="min-w-0 flex-1 truncate">{chapters[at] ? t('evidence.chapter', { title: chapters[at].title }) : readableName(rec.media.name)}</span>
              {length ? <span className="shrink-0 tabular-nums text-white/70">{clock(length)}</span> : null}
            </span>
            <span className="absolute left-1/2 top-1/2 flex size-11 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full bg-black/55 text-white opacity-0 backdrop-blur transition group-hover:opacity-100">
              <Play className="ml-0.5 size-5 fill-current" />
            </span>
          </button>
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-2.5 p-3.5">
          <div className="flex min-w-0 items-center gap-2">
            <AIIcon ai={item?.ai || 'claude'} className="size-4 shrink-0" />
            <span className="min-w-0 flex-1 truncate font-medium text-title" title={title}>
              {title}
            </span>
            <span className="shrink-0 text-caption text-subtle">{t('evidence.finished', { agent: name })}</span>
          </div>
          {chapters.length > 0 ? (
            <ul className="grid gap-1 text-ui" data-evidence-chapters>
              {chapters.slice(0, 5).map((c, i) => (
                <li key={`${c.at}-${i}`} className={cn('flex min-w-0 items-center gap-1.5', i === at ? 'text-title' : 'text-secondary')}>
                  <Check className="size-3.5 shrink-0 text-emerald-400" />
                  <span className="truncate">{c.title}</span>
                </li>
              ))}
            </ul>
          ) : (
            item?.summary && <p className="line-clamp-3 text-ui leading-relaxed text-secondary">{item.summary.replace(/[*_`#>]/g, '')}</p>
          )}
          {checked && <FinishReview review={checked} />}
          {adversarial && <AdversarialChip review={adversarial} className="w-fit" />}
          {proof.pages[0] && (
            <span className="inline-flex min-w-0 items-center gap-1.5 text-caption text-secondary">
              <PageIcon className="size-3.5 shrink-0 text-faint" />
              <span className="truncate">{proof.pages[0].title}</span>
            </span>
          )}
          <div className="mt-auto flex flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-subtle">
            {pr && (
              <span className={cn('inline-flex items-center gap-1', pr.state === 'merged' ? 'text-violet-300' : 'text-secondary')}>
                {pr.state === 'merged' ? <GitMerge className="size-3.5" /> : <GitPullRequest className="size-3.5" />}<PrNumberLink pr={pr} />
              </span>
            )}
            {changes && changes.files > 0 && (
              <span className="font-mono">
                <span className="text-emerald-300">+{changes.insertions}</span> <span className="text-rose-300">−{changes.deletions}</span>
              </span>
            )}
            {pr?.state === 'open' &&
              (pr.checks === 'failing' ? (
                <span className="inline-flex items-center gap-1 text-rose-300">
                  <CircleAlert className="size-3.5" />
                  {t('v2.card.checksFailing')}
                </span>
              ) : pr.checks === 'passing' ? (
                <span className="inline-flex items-center gap-1">
                  <CircleCheck className="size-3.5 text-emerald-400" />
                  {t('v2.card.checksPass')}
                </span>
              ) : null)}
          </div>
        </div>
      </div>
      {/* The thumbnails keep their width (flex-basis auto): where the card is
          too narrow for them and the actions, a phone's, the actions wrap to a
          row of their own, at its right, rather than lie over them. */}
      <div className="flex flex-wrap items-center gap-2 border-t border-line-faint p-2.5" data-evidence-actions>
        <div className="flex min-w-0 flex-[1_1_auto] gap-1.5 overflow-hidden">
          {shots.map((s) => (
            <button
              key={s.id}
              type="button"
              title={s.name}
              onClick={review_}
              className="relative h-12 w-20 shrink-0 overflow-hidden rounded-md border border-line-strong bg-black transition hover:border-line-heavy"
              data-evidence-shot
            >
              <img src={mediaUrl(s)} alt={s.name} draggable={false} className="size-full object-cover object-top" />
              {pairShots.includes(s) && <ComparisonBadge overlay className="left-0.5 top-0.5 px-1 [&>svg]:hidden" />}
            </button>
          ))}
          {more > 0 && (
            <button type="button" onClick={review_} className="flex h-12 w-12 shrink-0 items-center justify-center rounded-md border border-line text-caption text-subtle hover:text-title">
              {t('evidence.moreShots', { count: more })}
            </button>
          )}
        </div>
        {pr?.state === 'merged' && (
          <span className="ml-auto inline-flex h-8 items-center gap-1.5 px-2 text-ui text-violet-300" data-evidence-merged>
            <GitMerge className="size-4" />
            {t('evidence.merged')}
          </span>
        )}
        {item && (
          <Button size="sm" variant={pr?.state === 'merged' ? 'secondary' : 'primary'} className={cn(pr?.state !== 'merged' && 'ml-auto')} onClick={review_} data-evidence-review>
            {t('evidence.review')}
          </Button>
        )}
      </div>
    </div>
  );
}

// FinishReview is what the review of the agent's finish found, on its card:
// a pass (after rounds of fixes, when there were any), the problems sent
// back to it that it is fixing now, the problems left after the last round,
// or that the review couldn't run; then what the agent pushed back on, and
// the style notes, which never block.
function FinishReview({ review }: { review: T.AgentReview }) {
  const t = useT();
  const problems = review.problems ?? [];
  const earlier = review.earlier ?? [];
  const notes = review.notes ?? [];
  const pushback = review.pushback ?? [];
  const on = review.model ? t('evidence.reviewOn', { model: review.model, count: review.images ?? 0 }) : '';
  let icon = <ShieldCheck className="size-3.5 shrink-0 text-emerald-400" />;
  let label = t('evidence.reviewPass');
  let tip = on;
  let list: string[] = [];
  let tone = 'text-secondary';
  if (review.verdict === 'pass' && review.round > 1) {
    label = t('evidence.reviewPassAfterFix', { count: review.round - 1 });
    tip = [on, t('evidence.reviewFixed'), ...earlier.map((p) => `• ${p}`)].filter(Boolean).join('\n');
  } else if (review.verdict === 'problems' && review.sentBack) {
    icon = <RotateCcw className="size-3.5 shrink-0 text-amber-300" />;
    label = t('evidence.reviewSentBack', { count: problems.length });
    list = problems;
  } else if (review.verdict === 'problems') {
    icon = <ShieldAlert className="size-3.5 shrink-0 text-rose-300" />;
    label = t('evidence.reviewProblems', { count: problems.length });
    list = problems;
    tone = 'text-title';
  } else if (review.verdict !== 'pass') {
    icon = <ShieldQuestion className="size-3.5 shrink-0 text-faint" />;
    label = t('evidence.reviewError');
    tip = review.note ?? '';
    tone = 'text-subtle';
  }
  const line = (
    <span className={cn('inline-flex min-w-0 items-center gap-1.5 text-[12px]', tone)} data-evidence-review-verdict={review.verdict}>
      {icon}
      <span className="truncate">{label}</span>
    </span>
  );
  return (
    <div className="grid min-w-0 gap-1" data-evidence-finish-review>
      {tip ? (
        <Tip label={<span className="whitespace-pre-line">{tip}</span>}>
          <span className="w-fit max-w-full">{line}</span>
        </Tip>
      ) : (
        line
      )}
      {list.length > 0 && (
        <ul className="grid gap-0.5 pl-5 text-[12px] leading-snug text-secondary">
          {list.slice(0, 3).map((p, i) => (
            <li key={i} className="line-clamp-2 list-disc">
              {p}
            </li>
          ))}
        </ul>
      )}
      {pushback.length > 0 && (
        <Tip label={<span className="whitespace-pre-line">{pushback.map((p) => `• ${p.problem}\n  ${t('review.finish.reason', { reason: p.reason })}`).join('\n')}</span>}>
          <span className="w-fit max-w-full truncate pl-5 text-[12px] text-secondary" data-evidence-review-pushback>
            {t('evidence.reviewPushback', { count: pushback.length })}
          </span>
        </Tip>
      )}
      {notes.length > 0 && (
        <Tip label={<span className="whitespace-pre-line">{notes.map((n) => `• ${n}`).join('\n')}</span>}>
          <span className="w-fit max-w-full truncate pl-5 text-[12px] text-subtle" data-evidence-review-notes>
            {t('evidence.reviewNotes', { count: notes.length })}
          </span>
        </Tip>
      )}
    </div>
  );
}
