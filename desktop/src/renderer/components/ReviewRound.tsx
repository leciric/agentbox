import { useQuery } from '@tanstack/react-query';
import { CircleCheck, CircleDashed, FileDiff, GitCommitHorizontal, History, MessageSquareReply, MessageSquareWarning } from 'lucide-react';
import { useState, type ReactNode, type Ref } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { splitGitDiff } from '../lib/reviewNotes';
import { roundAlone, roundPairs } from '../lib/reviewCase';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { AgentFileDiff } from './ReadyToReview';
import { ReviewProof, type ProofHandle } from './ReviewProof';
import { Button } from './ui/button';

// Round two of a review (L3 of the Case Review): the stage the review opens
// on when an agent comes back from Send back. It says what changed since the
// verdict, top to bottom: what was asked, the commits since and the
// interdiff from the branch's tip then, each note sent with the agent's
// answer, and the proof that changed, round one's after against round two's
// (the comparison that matters now: not where the work started, but where
// it was when it was turned down). Claims the user marked right that nothing
// touched since stay marked, folded in the rail (CaseRail).

export function RoundStage({ agent, project, round, media, proofRef }: { agent: string; project: string; round: T.ReviewRound; media: readonly T.MediaItem[]; proofRef?: Ref<ProofHandle> }) {
  const t = useT();
  const was = round.round - 1;
  const sides = { before: t('review.round.roundSide', { round: was }), after: t('review.round.roundSide', { round: round.round }) };
  const pairs = roundPairs(round).map((p) => ({ ...p, sides }));
  const { added, gone } = roundAlone(round);
  const answered = round.notes.filter((n) => n.answer).length;
  const named = (id: string) =>
    media.find((m) => m.id === id)?.name ?? round.evidence.map((e) => (e.before?.id === id ? e.before : e.after?.id === id ? e.after : undefined)).find(Boolean)?.name ?? id;
  return (
    <div className="mx-auto grid w-full max-w-5xl content-start gap-4 p-5" data-review-slide="round">
      <header className="grid gap-1">
        <h2 className="flex items-center gap-2 text-title font-semibold text-title">
          <History className="size-4 text-brand-400" />
          {t('review.round.title', { round: round.round })}
        </h2>
        <p className="text-ui text-subtle">{t('review.round.since', { ago: timeAgo(round.since) })}</p>
        {round.asked && (
          <p className="text-ui text-secondary [overflow-wrap:anywhere]" data-review-round-asked>
            <span className="font-medium text-muted">{t('review.round.asked')}: </span>
            {round.asked}
          </p>
        )}
      </header>

      <Card icon={GitCommitHorizontal} title={t('review.round.commits')} extra={round.files.length > 0 && <Stat round={round} />} data="commits">
        {round.rewritten && <p className="px-4 pt-3 text-ui text-amber-400">{t('review.round.rewritten')}</p>}
        {round.commits.length ? (
          <ul className="grid gap-1 px-4 py-3">
            {round.commits.map((c) => (
              <li key={c.sha} className="flex min-w-0 items-baseline gap-2 text-ui">
                <span className="shrink-0 font-mono text-caption text-faint">{c.sha.slice(0, 7)}</span>
                <span className="min-w-0 truncate text-primary" title={c.subject}>
                  {c.subject}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="px-4 py-3 text-ui text-subtle">{t('review.round.noCommits')}</p>
        )}
        {round.files.length > 0 && <SinceDiff agent={agent} />}
      </Card>

      {round.notes.length > 0 && (
        <Card icon={MessageSquareReply} title={t('review.round.notes')} extra={<span className={cn('text-caption', answered < round.notes.length ? 'text-amber-400' : 'text-emerald-400')}>{t('review.round.answered', { answered, notes: round.notes.length })}</span>} data="notes">
          <ul className="grid divide-y divide-line-faint">
            {round.notes.map((n) => (
              <RoundNote key={n.id} note={n} agent={agent.split('/').pop() ?? agent} where={noteWhere(t, n, named)} />
            ))}
          </ul>
        </Card>
      )}

      <Card icon={FileDiff} title={t('review.round.evidence', { was, round: round.round })} extra={round.same > 0 && <span className="text-caption text-subtle">{t('review.round.same', { count: round.same })}</span>} data="evidence">
        {pairs.length > 0 && (
          <div className="flex h-[min(64vh,680px)] min-h-[320px] flex-col border-b border-line-faint">
            <ReviewProof ref={proofRef} project={project} proof={{ pairs, recordings: [], screenshots: [], pages: [] }} />
          </div>
        )}
        {added.length > 0 && <MediaList label={t('review.round.added')} items={added} />}
        {gone.length > 0 && <MediaList label={t('review.round.gone', { was })} items={gone} />}
        {round.evidence.length === 0 && <p className="px-4 py-3 text-ui text-subtle">{t('review.round.noEvidence')}</p>}
      </Card>
    </div>
  );
}

function Card({ icon: Icon, title, extra, data, children }: { icon: typeof History; title: string; extra?: ReactNode; data: string; children: ReactNode }) {
  return (
    <section className="flex min-w-0 flex-col overflow-hidden rounded-xl border border-line" {...{ [`data-review-round-${data}`]: '' }}>
      <h3 className="flex min-w-0 flex-wrap items-center gap-2 border-b border-line-faint px-4 py-2 text-ui font-medium text-primary">
        <Icon className="size-3.5 shrink-0 text-subtle" />
        <span className="min-w-0 flex-1">{title}</span>
        {extra}
      </h3>
      {children}
    </section>
  );
}

function Stat({ round }: { round: T.ReviewRound }) {
  const t = useT();
  return (
    <span className="text-caption text-subtle">
      {t('review.round.files', { count: round.files.length })} · <span className="font-mono tabular-nums text-emerald-400">+{round.insertions}</span> <span className="font-mono tabular-nums text-rose-400">−{round.deletions}</span>
    </span>
  );
}

// SinceDiff is the interdiff, read when asked for.
function SinceDiff({ agent }: { agent: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const diff = useQuery({ queryKey: ['diffSinceVerdict', agent], queryFn: () => api.diffSinceVerdict(agent), enabled: open });
  return (
    <div className="grid gap-3 border-t border-line-faint px-4 py-3">
      <Button variant="secondary" size="sm" className="w-fit" aria-expanded={open} onClick={() => setOpen((o) => !o)} data-review-round-diff-toggle>
        <FileDiff className="size-3.5" />
        {open ? t('review.round.hideDiff') : t('review.round.showDiff')}
      </Button>
      {open &&
        (diff.error ? (
          <p className="text-ui text-rose-400">{t('review.diffUnavailable', { error: errorMessage(diff.error) })}</p>
        ) : diff.data === undefined ? (
          <p className="text-ui text-subtle">{t('common.loading')}</p>
        ) : diff.data.trim() === '' ? (
          <p className="text-ui text-subtle">{t('review.round.diffEmpty')}</p>
        ) : (
          <div className="grid min-w-0 gap-3" data-review-round-diff>
            {splitGitDiff(diff.data).map((f) => (
              <AgentFileDiff key={f.path} path={f.path} patch={f.patch} />
            ))}
          </div>
        ))}
    </div>
  );
}

function noteWhere(t: ReturnType<typeof useT>, n: T.ReviewNote, named: (id: string) => string): string {
  if (n.target === 'claim') return t('review.round.onClaim', { claim: n.claimText ?? n.claim ?? '' });
  if (n.target === 'media') return t('review.round.onMedia', { media: named(n.media ?? '') });
  return n.start === n.end ? `${n.path}:${n.start}` : `${n.path}:${n.start}-${n.end}`;
}

function RoundNote({ note, agent, where }: { note: T.ReviewNote; agent: string; where: string }) {
  const t = useT();
  const resolved = note.status === 'resolved';
  return (
    <li className="grid gap-2 px-4 py-3" data-review-round-note={note.id} data-answered={note.answer ? '' : undefined}>
      <div className="flex min-w-0 items-center gap-2 text-caption">
        <span className="min-w-0 truncate font-mono text-subtle" title={where}>
          {where}
        </span>
        <span className={cn('ml-auto flex shrink-0 items-center gap-1', resolved ? 'text-emerald-400' : 'text-subtle')}>
          {resolved ? <CircleCheck className="size-3" /> : <CircleDashed className="size-3" />}
          {t(resolved ? 'review.round.status.resolved' : 'review.round.status.pending')}
        </span>
      </div>
      <p className="whitespace-pre-line text-ui text-primary [overflow-wrap:anywhere]">{note.body}</p>
      {note.answer ? (
        <div className="grid gap-0.5 rounded-lg border-l-2 border-brand-400 bg-surface-raised px-3 py-2">
          <span className="text-caption font-medium text-muted">{t('review.round.answerBy', { agent })}</span>
          <p className="whitespace-pre-line text-ui text-secondary [overflow-wrap:anywhere]">{note.answer}</p>
        </div>
      ) : (
        <p className="flex items-center gap-1.5 text-caption text-amber-400">
          <MessageSquareWarning className="size-3.5" />
          {t('review.round.noAnswer')}
        </p>
      )}
    </li>
  );
}

function MediaList({ label, items }: { label: string; items: T.MediaItem[] }) {
  return (
    <div className="grid gap-1 px-4 py-3">
      <span className="text-caption font-medium text-muted">{label}</span>
      {items.map((m) => (
        <span key={m.id} className="truncate text-ui text-secondary" title={m.name}>
          {m.name}
        </span>
      ))}
    </div>
  );
}
