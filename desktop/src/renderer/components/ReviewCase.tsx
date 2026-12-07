import { useQuery } from '@tanstack/react-query';
import { Check, ChevronsUpDown, CircleAlert, CircleCheck, CircleDashed, CircleDot, CircleHelp, CircleMinus, CircleX, ExternalLink, FileDiff, FileQuestion, FlaskConical, GitPullRequest, History, Images, MessageSquarePlus, MousePointerClick, RotateCcw, ShieldAlert, ShieldCheck, ShieldQuestion, ShieldX, ThumbsDown, ThumbsUp, TriangleAlert, X, type LucideIcon } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { useT, type MessageKey } from '../lib/i18n';
import type { Proof } from '../lib/review';
import { adversarialTone, byState, roundCounts, ciCounts, claimIdOf, claimStop, findingsFirst, finishTone, proofCount, runState, standingOf, testTotals, type RunState, type Standing, type Stop, type TestReport, type Tone } from '../lib/reviewCase';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { findingText } from './AdversarialReview';
import { Markdown } from './chat/Markdown';
import { pullDetailQuery } from './PullRequestModal';
import { OutcomeBadge } from './ReadyToReview';
import { Button } from './ui/button';
import { Kbd } from './ui/card';
import { NoteBox, NoteCard, useReviewNotesContext } from './ReviewNotes';

// The review's case (S1 of the Case Review): one rail beside the stage, in
// place of the header's summary line, the report strip, the old case column
// and Details. Read top to bottom it is the case: what the agent was asked,
// what it reported (once), its evidence, the machines' checks on it, and
// what it left open. Every row of Evidence and Checks is a stop (lib/
// reviewCase.ts): a click, or ↑ ↓, puts it on the stage, so CI's runs, the
// tests the agent kept, the finish review and the adversarial findings are
// where the verdict is made, not chips elsewhere.

// The case's data, as the review has read it.
export interface CaseData {
  task?: string;
  report?: T.AgentReport;
  // said is what the agent said when it finished, for work with no report.
  said: string;
  proof: Proof;
  changes?: T.AgentChanges;
  notes: number;
  pr?: T.PullRequest;
  // runs is the pull request's check runs, once read.
  runs?: T.PullCheck[];
  tests: TestReport[];
  finish?: T.AgentReview;
  // case is the agent's case, once read (M1): its claims drive the rail.
  case?: T.ReviewCase;
  adversarial?: T.AdversarialReview;
  // round is what changed since the user sent the work back (L3), on work
  // that came back from it.
  round?: T.ReviewRound;
}

const toneText: Record<Tone, string> = { ok: 'text-emerald-400', warn: 'text-amber-400', bad: 'text-rose-400', none: 'text-subtle' };

// CaseRail is the rail. stops are the ones offered, at the one on stage.
export function CaseRail({ data, stops, at, onPick, inert, className, unfolded = false, onUnfold, onTry }: { data: CaseData; stops: readonly Stop[]; at: Stop; onPick: (s: Stop) => void; inert: boolean; className?: string; unfolded?: boolean; onUnfold?: (on: boolean) => void; onTry?: () => void }) {
  const t = useT();
  const remaining = data.case?.left?.length ? data.case.left : (data.report?.remainingIssues ?? []);
  const claims = data.case?.claims ?? [];
  const gaps = data.case?.gaps ?? [];
  const unlinked = data.case?.unlinked ?? [];
  const summary = data.report?.summary || data.said;
  const carried = claims.filter((c) => c.carried);
  const round = data.round;
  const row = (stop: Stop, icon: LucideIcon, label: string, value: ReactNode, tone: Tone = 'none') =>
    stops.includes(stop) && (
      <RailRow key={stop} stop={stop} on={at === stop} icon={icon} label={label} value={value} tone={tone} onPick={onPick} />
    );
  const checks = [
    data.pr && row('ci', ciIcon(data), t('review.case.ci'), ciValue(t, data), ciTone(data)),
    row('tests', FlaskConical, t('review.case.tests'), testsValue(t, data.tests), testTotals(data.tests).failed > 0 ? 'bad' : 'ok'),
    data.finish && row('finish', finishIcon(data.finish), t('review.case.finish'), finishValue(t, data.finish), finishTone(data.finish)),
    data.adversarial && row('adversarial', adversarialIcon(data.adversarial), t('review.case.adversarial'), adversarialValue(t, data.adversarial), adversarialTone(data.adversarial)),
  ].filter(Boolean);
  return (
    <aside aria-label={t('review.case.title')} className={cn('flex min-h-0 w-[320px] shrink-0 flex-col gap-5 overflow-y-auto border-r border-line-faint bg-surface-faint px-4 py-4', className)} inert={inert} data-review-case>
      {round && (
        <RailSection label={t('review.round.section')} flush>
          {row('round', History, t('review.round.row', { round: round.round }), roundValue(t, round), round.notes.some((n) => !n.answer) ? 'warn' : 'none')}
        </RailSection>
      )}
      <RailSection label={t('review.case.asked')}>
        {(data.task || data.case?.task) ? <Clamped text={data.task || data.case?.task || ''} lines={6} plain data="task" /> : <p className="text-ui text-subtle" data-review-case-task="">{t('review.case.noTask')}</p>}
      </RailSection>
      <RailSection label={t('review.case.reported')} extra={data.report && <OutcomeBadge outcome={data.report.status} />}>
        {summary ? <Clamped text={summary} lines={8} data="report" /> : <p className="text-ui text-subtle">{t('review.noSummary')}</p>}
      </RailSection>
      {claims.length > 0 && (
        <RailSection label={t('review.claims.title')} extra={<ClaimTally claims={claims} />} flush>
          {claims.map((c, i) => (!c.carried || unfolded ? <ClaimRow key={c.id} claim={c} n={i + 1} on={claimIdOf(at) === c.id} onPick={() => onPick(claimStop(c.id))} round={round?.round} /> : null))}
          {carried.length > 0 && onUnfold && (
            <button
              type="button"
              className="flex min-w-0 items-center gap-2.5 rounded-r-lg px-2 py-1.5 text-left text-caption text-subtle hover:bg-surface-raised hover:text-primary"
              title={unfolded ? undefined : t('review.claims.carriedTip')}
              aria-expanded={unfolded}
              onClick={() => onUnfold(!unfolded)}
              data-review-claims-carried={carried.length}
            >
              <ChevronsUpDown className="size-3.5 shrink-0 text-emerald-400" />
              <span className="min-w-0">{unfolded ? t('review.claims.carriedHide') : t('review.claims.carried', { count: carried.length })}</span>
            </button>
          )}
        </RailSection>
      )}
      {gaps.length > 0 && (
        <RailSection label={t('review.claims.gaps')} tone="warn">
          <ul className="grid gap-1 text-ui text-secondary [overflow-wrap:anywhere]" data-review-case-gaps>
            {gaps.map((g) => (
              <li key={g} className="flex min-w-0 gap-2">
                <FileQuestion className="mt-0.5 size-3.5 shrink-0 text-amber-400" />
                <span className="min-w-0">{g}</span>
              </li>
            ))}
          </ul>
          {onTry && (
            <Button size="sm" variant="ghost" className="h-7 w-fit" onClick={onTry} title={t('review.try.tip')} data-review-gaps-try>
              <MousePointerClick />
              {t('review.try.button')}
            </Button>
          )}
        </RailSection>
      )}
      <RailSection label={claims.length ? t('review.claims.other') : t('review.case.evidence')} flush>
        {row('proof', Images, t('review.case.media'), mediaValue(t, data.proof, claims.length > 0))}
        {row(
          'diff',
          FileDiff,
          t('review.case.changes'),
          data.changes && data.changes.files > 0 ? (
            <span className="font-mono tabular-nums">
              {data.notes > 0 && <span className="mr-1.5 font-sans text-amber-400">{t('review.case.notes', { count: data.notes })}</span>}+{data.changes.insertions} −{data.changes.deletions}
            </span>
          ) : data.notes > 0 ? (
            <span className="text-amber-400">{t('review.case.notes', { count: data.notes })}</span>
          ) : (
            ''
          ),
          unlinked.length > 0 ? 'warn' : 'none',
        )}
        {unlinked.length > 0 && (
          <div className="grid gap-0.5 px-2 pb-1 pl-8" data-review-case-unlinked>
            <span className="text-caption text-amber-400">{t('review.claims.unlinked', { count: unlinked.length })}</span>
            {unlinked.slice(0, 6).map((f) => (
              <span key={f} className="truncate font-mono text-caption text-subtle" title={f}>
                {f}
              </span>
            ))}
            {unlinked.length > 6 && <span className="text-caption text-faint">{t('review.claims.moreFiles', { count: unlinked.length - 6 })}</span>}
          </div>
        )}
        {data.pr && row('pr', GitPullRequest, t('review.case.pr'), <span className="font-mono">#{data.pr.number}</span>)}
      </RailSection>
      <RailSection label={t('review.case.checks')} flush>
        {checks.length ? checks : <p className="px-2 text-ui text-subtle">{t('review.case.noChecks')}</p>}
      </RailSection>
      {remaining.length > 0 && (
        <RailSection label={t('review.case.left')} tone="warn">
          <ul className="grid list-disc gap-1 pl-4 text-ui text-secondary [overflow-wrap:anywhere]" data-review-case-left>
            {remaining.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </RailSection>
      )}
      <p className="mt-auto flex flex-wrap items-center gap-1 text-caption text-faint max-md:hidden">
        <Kbd>↑</Kbd>
        <Kbd>↓</Kbd>
        {t('review.case.walk')}
        {claims.length > 0 && (
          <>
            <span className="mx-1">·</span>
            <Kbd>Y</Kbd>
            <Kbd>N</Kbd>
            {t('review.claims.markKeys')}
          </>
        )}
        <span className="mx-1">·</span>
        <Kbd>F</Kbd>
        {t('review.case.hideKey')}
      </p>
    </aside>
  );
}

function RailSection({ label, extra, tone, flush, children }: { label: string; extra?: ReactNode; tone?: 'warn'; flush?: boolean; children: ReactNode }) {
  return (
    <section className="grid min-w-0 gap-1.5">
      <h3 className={cn('flex min-w-0 items-center gap-2 text-caption font-medium', tone === 'warn' ? 'text-amber-400' : 'text-muted', flush && 'px-2')}>
        {label}
        {extra}
      </h3>
      {flush ? <div className="grid min-w-0 gap-0.5">{children}</div> : children}
    </section>
  );
}

// Clamped is a text cut to lines, the rest a click away.
function Clamped({ text, lines, plain, data }: { text: string; lines: number; plain?: boolean; data: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const long = text.length > lines * 45 || text.split('\n').length > lines;
  return (
    <div className="grid min-w-0 gap-1" {...{ [`data-review-case-${data}`]: '' }}>
      <div className={cn('min-w-0 text-ui text-secondary [overflow-wrap:anywhere]', !open && long && 'overflow-hidden')} style={!open && long ? { display: '-webkit-box', WebkitBoxOrient: 'vertical', WebkitLineClamp: lines } : undefined}>
        {plain ? <p className="whitespace-pre-line">{text}</p> : <Markdown text={text} className="text-ui" />}
      </div>
      {long && (
        <button type="button" className="w-fit text-caption font-medium text-subtle hover:text-primary" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {open ? t('review.case.less') : t('review.case.more')}
        </button>
      )}
    </div>
  );
}

// RailRow is a stop: its icon, what it is and what it says, in the tone of
// what it says. The one on stage is marked by a 1px line in the brand's
// colour at its left, as the review marks what's picked.
function RailRow({ stop, on, icon: Icon, label, value, tone, onPick }: { stop: Stop; on: boolean; icon: LucideIcon; label: string; value: ReactNode; tone: Tone; onPick: (s: Stop) => void }) {
  return (
    <button
      type="button"
      aria-current={on || undefined}
      onClick={() => onPick(stop)}
      className={cn(
        'relative flex min-w-0 items-center gap-2.5 rounded-r-lg px-2 py-1.5 text-left text-ui transition-colors before:absolute before:inset-y-1 before:left-0 before:w-px',
        on ? 'bg-surface-raised text-title before:bg-brand-400' : 'text-primary hover:bg-surface-raised',
      )}
      data-review-stop={stop}
    >
      <Icon className={cn('size-3.5 shrink-0', tone === 'none' ? 'text-subtle' : toneText[tone])} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {value !== '' && <span className={cn('min-w-0 shrink truncate text-right text-caption', tone === 'none' ? 'text-subtle' : toneText[tone])}>{value}</span>}
    </button>
  );
}

type Tr = ReturnType<typeof useT>;

// mediaValue is how much media the media stop holds: with claims, what no
// claim points at (the stop's proof is only that).
function mediaValue(t: Tr, proof: Proof, other: boolean): string {
  const n = proofCount(proof);
  return n ? t('review.case.pieces', { count: n }) : other ? t('review.claims.otherNone') : t('review.case.mediaNone');
}

// How each standing of a claim shows: its icon, tone and name.
export const standingIcon: Record<Standing, LucideIcon> = { yes: ThumbsUp, no: ThumbsDown, checked: CircleCheck, shown: Images, said: CircleHelp, failed: CircleX };
export const standingTone: Record<Standing, Tone> = { yes: 'ok', no: 'bad', checked: 'ok', shown: 'none', said: 'warn', failed: 'bad' };
const standingLabel: Record<Standing, MessageKey> = {
  yes: 'review.claims.yes',
  no: 'review.claims.no',
  checked: 'review.claims.checked',
  shown: 'review.claims.shown',
  said: 'review.claims.said',
  failed: 'review.claims.failed',
};

// ClaimTally is how many claims are marked, beside the section's name.
function ClaimTally({ claims }: { claims: readonly T.CaseClaim[] }) {
  const t = useT();
  const marked = claims.filter((c) => c.mark).length;
  return (
    <span className="ml-auto font-normal tabular-nums text-subtle" data-review-claims-marked={`${marked}/${claims.length}`}>
      {t('review.claims.marked', { marked, count: claims.length })}
    </span>
  );
}

// ClaimRow is a claim in the rail: its standing's icon, its number and
// text (two lines at most), and how we know it, or the user's mark.
function ClaimRow({ claim, n, on, onPick, round }: { claim: T.CaseClaim; n: number; on: boolean; onPick: () => void; round?: number }) {
  const t = useT();
  const standing = standingOf(claim);
  const Icon = standingIcon[standing];
  const tone = standingTone[standing];
  return (
    <button
      type="button"
      aria-current={on || undefined}
      onClick={onPick}
      className={cn(
        'relative flex min-w-0 items-start gap-2.5 rounded-r-lg px-2 py-1.5 text-left text-ui transition-colors before:absolute before:inset-y-1 before:left-0 before:w-px',
        on ? 'bg-surface-raised text-title before:bg-brand-400' : 'text-primary hover:bg-surface-raised',
      )}
      data-review-stop={claimStop(claim.id)}
      data-review-claim={claim.id}
      data-review-claim-standing={standing}
    >
      <Icon className={cn('mt-0.5 size-3.5 shrink-0', tone === 'none' ? 'text-subtle' : toneText[tone])} />
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="line-clamp-2 [overflow-wrap:anywhere]">{claim.text}</span>
        <span className={cn('text-caption', tone === 'none' ? 'text-subtle' : toneText[tone])}>
          <span className="tabular-nums text-faint">{n} · </span>
          {t(standingLabel[standing])}
          {claim.mark && claim.status !== 'shown' && <span className="text-subtle"> · {t(standingLabel[standingOf({ status: claim.status })])}</span>}
          {round && claim.carried && <span className="text-subtle" data-review-claim-kept=""> · {t('review.claims.kept', { round: round - 1 })}</span>}
          {round && claim.was && !claim.carried && (
            <span className={claim.was === 'n' ? 'text-rose-400' : 'text-subtle'} data-review-claim-was={claim.was}>
              {' · '}
              {t(claim.was === 'n' ? 'review.claims.wasN' : 'review.claims.wasY', { round: round - 1 })}
            </span>
          )}
        </span>
      </span>
    </button>
  );
}

// ClaimCaption is under the stage while a claim is on it: the claim again,
// how we know (and who said so), the reviewer's own words and the files
// behind it; then the marks, Y and N, and its notes. N opens a note for
// what's wrong, as Send back will want one.
export function ClaimCaption({ claim, n, count, source, onMark, noting, onNoting, onTry, trying = false }: { claim: T.CaseClaim; n: number; count: number; source: string; onMark: (mark: 'y' | 'n' | '') => void; noting: boolean; onNoting: (on: boolean) => void; onTry?: () => void; trying?: boolean }) {
  const t = useT();
  const notes = useReviewNotesContext();
  const standing = standingOf({ status: claim.status });
  const Icon = standingIcon[standing];
  const tone = standingTone[standing];
  const mine = (notes?.notes ?? []).filter((x) => x.target === 'claim' && x.claim === claim.id && x.status === 'draft');
  return (
    <div className="grid min-w-0 shrink-0 gap-2 border-t border-line-faint bg-surface-faint px-5 py-3" data-review-claim-caption={claim.id}>
      <div className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2">
        <div className="grid min-w-0 flex-1 basis-80 gap-1">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-caption text-subtle">
            <span className="tabular-nums">{t('review.claims.position', { n, count })}</span>
            <span aria-hidden className="text-faint">·</span>
            <span className={cn('flex items-center gap-1', toneText[tone])} data-review-claim-status={claim.status}>
              <Icon className="size-3.5" />
              {t(howKey[standing] ?? 'review.claims.how.said')}
            </span>
            <span aria-hidden className="text-faint">·</span>
            <span>{t(claim.by === 'agent' ? 'review.claims.byAgent' : claim.by === 'reviewer' || source === 'reviewer' ? 'review.claims.byReviewer' : 'review.claims.byInferred')}</span>
          </div>
          <p className="text-body font-medium text-title [overflow-wrap:anywhere]" data-review-claim-text>
            {claim.text}
          </p>
          {claim.reviewer && (
            <p className="text-ui text-secondary [overflow-wrap:anywhere]" data-review-claim-reviewer>
              <span className="text-subtle">{t('review.claims.reviewerSaid')} </span>
              {claim.reviewer}
            </p>
          )}
          {(claim.files?.length ?? 0) > 0 && (
            <p className="flex min-w-0 flex-wrap gap-1" data-review-claim-files>
              {claim.files?.map((f) => (
                <span key={f} className="max-w-full truncate rounded bg-surface-strong px-1.5 font-mono text-caption text-secondary" title={f}>
                  {f}
                </span>
              ))}
            </p>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5" role="group" aria-label={t('review.claims.markLabel')}>
          {onTry && (
            <Button size="sm" variant={trying ? 'primary' : 'ghost'} aria-pressed={trying} onClick={onTry} title={t('review.try.tip')} data-review-try-it>
              <MousePointerClick />
              {t('review.try.button')}
              <Kbd>T</Kbd>
            </Button>
          )}
          <Button size="sm" variant={claim.mark === 'y' ? 'primary' : 'secondary'} aria-pressed={claim.mark === 'y'} onClick={() => onMark(claim.mark === 'y' ? '' : 'y')} data-review-mark-yes>
            <Check />
            {t('review.claims.right')}
            <Kbd>Y</Kbd>
          </Button>
          <Button size="sm" variant={claim.mark === 'n' ? 'destructive' : 'secondary'} aria-pressed={claim.mark === 'n'} onClick={() => onMark(claim.mark === 'n' ? '' : 'n')} data-review-mark-no>
            <X />
            {t('review.claims.wrong')}
            <Kbd>N</Kbd>
          </Button>
          {notes && (
            <Button size="icon-sm" variant="ghost" onClick={() => onNoting(true)} aria-label={t('review.claims.note')} title={t('review.claims.note')} data-review-claim-note>
              <MessageSquarePlus />
            </Button>
          )}
        </div>
      </div>
      {notes && noting && (
        <NoteBox
          title={t('review.claims.noteTitle')}
          saveLabel={t('review.notes.save')}
          onSave={(body) => notes.addOn({ target: 'claim', claim: claim.id, claimText: claim.text }, body).then((ok) => (ok && onNoting(false), ok))}
          onCancel={() => onNoting(false)}
        />
      )}
      {mine.map((x) => (
        <NoteCard key={x.id} note={x} />
      ))}
    </div>
  );
}

const howKey: Partial<Record<Standing, MessageKey>> = {
  checked: 'review.claims.how.checked',
  shown: 'review.claims.how.shown',
  said: 'review.claims.how.said',
  failed: 'review.claims.how.failed',
};

// GapStage is a claim with nothing to show on the stage: what would prove
// it, Ask for proof (a note for Send back), Try it (L4: see for yourself on
// the agent's desktop, while its machine is kept), or its diff.
export function GapStage({ claim, onDiff, onTry }: { claim: T.CaseClaim; onDiff?: () => void; onTry?: () => void }) {
  const t = useT();
  const notes = useReviewNotesContext();
  const asked = (notes?.notes ?? []).some((x) => x.target === 'claim' && x.claim === claim.id && x.status === 'draft');
  const code = claim.kind === 'code' || claim.kind === 'behaviour';
  // Checked or failed with nothing to look at: a test or the reviewer read
  // it in the code, which is what the stage says, with the files behind it;
  // that isn't a gap.
  if (claim.status === 'checked' || claim.status === 'failed') {
    const failed = claim.status === 'failed';
    return (
      <div className="flex min-h-full items-center justify-center p-6" data-review-code-claim={claim.id}>
        <div className="grid w-full max-w-xl gap-3 rounded-xl border border-line bg-surface p-5">
          <div className={cn('flex items-center gap-2 text-body font-medium', failed ? 'text-rose-400' : 'text-emerald-400')}>
            {failed ? <CircleX className="size-4" /> : <CircleCheck className="size-4" />}
            {t(failed ? 'review.claims.codeFailed' : 'review.claims.codeChecked')}
          </div>
          {claim.reviewer && <p className="text-ui text-primary [overflow-wrap:anywhere]">{claim.reviewer}</p>}
          {(claim.files?.length ?? 0) > 0 && (
            <ul className="grid gap-0.5">
              {claim.files?.map((f) => (
                <li key={f} className="truncate font-mono text-caption text-secondary" title={f}>
                  {f}
                </li>
              ))}
            </ul>
          )}
          {onDiff && (
            <Button size="sm" variant="secondary" className="w-fit" onClick={onDiff} data-review-gap-diff>
              <FileDiff />
              {t('review.claims.seeDiff')}
            </Button>
          )}
        </div>
      </div>
    );
  }
  return (
    <div className="flex min-h-full items-center justify-center p-6" data-review-gap={claim.id}>
      <div className="grid max-w-md justify-items-center gap-3 rounded-xl border border-dashed border-line-strong bg-surface-faint px-6 py-10 text-center">
        <TriangleAlert className="size-7 text-amber-400" />
        <div className="text-body font-medium text-title">{t('review.claims.gapTitle')}</div>
        <p className="text-ui text-secondary">{t(code ? 'review.claims.gapCode' : 'review.claims.gapVisual')}</p>
        <div className="flex flex-wrap justify-center gap-2">
          {notes && (
            <Button size="sm" variant="secondary" disabled={asked} onClick={() => void notes.addOn({ target: 'claim', claim: claim.id, claimText: claim.text }, t('review.claims.askBody'))} data-review-ask-proof>
              <MessageSquarePlus />
              {asked ? t('review.claims.asked') : t('review.claims.ask')}
            </Button>
          )}
          {onTry && (
            <Button size="sm" variant="secondary" onClick={onTry} title={t('review.try.tip')} data-review-gap-try>
              <MousePointerClick />
              {t('review.try.button')}
            </Button>
          )}
          {onDiff && (
            <Button size="sm" variant="ghost" onClick={onDiff} data-review-gap-diff>
              <FileDiff />
              {t('review.claims.seeDiff')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}

function ciTone(data: CaseData): Tone {
  if (data.runs?.length) {
    const c = ciCounts(data.runs);
    return c.failed ? 'bad' : c.running ? 'warn' : 'ok';
  }
  const checks = data.pr?.checks;
  return checks === 'failing' ? 'bad' : checks === 'pending' ? 'warn' : checks === 'passing' ? 'ok' : 'none';
}

function ciIcon(data: CaseData): LucideIcon {
  const tone = ciTone(data);
  return tone === 'bad' ? CircleX : tone === 'warn' ? CircleDot : tone === 'ok' ? CircleCheck : CircleDashed;
}

function ciValue(t: Tr, data: CaseData): string {
  if (data.runs?.length) {
    const c = ciCounts(data.runs);
    const total = data.runs.length;
    if (c.failed) return t('review.case.ciFailed', { count: c.failed });
    if (c.running) return t('review.case.ciRunning', { done: total - c.running, total });
    return t('review.case.ciPassed', { passed: c.passed, total: total - c.skipped });
  }
  const checks = data.pr?.checks;
  return checks === 'failing' ? t('review.case.ciFailing') : checks === 'pending' ? t('review.case.ciPending') : checks === 'passing' ? t('review.case.ciPassing') : t('review.case.ciNone');
}

function testsValue(t: Tr, tests: readonly TestReport[]): string {
  const sum = testTotals(tests);
  return sum.failed ? t('review.case.testsFailed', { failed: sum.failed, passed: sum.passed }) : t('review.case.testsPassed', { passed: sum.passed });
}

function finishIcon(r: T.AgentReview): LucideIcon {
  if (r.verdict === 'pass') return ShieldCheck;
  if (r.verdict === 'problems') return r.sentBack ? RotateCcw : ShieldAlert;
  return ShieldQuestion;
}

function finishValue(t: Tr, r: T.AgentReview): string {
  const n = r.problems?.length ?? 0;
  if (r.verdict === 'pass') return r.round > 1 ? t('review.case.passAfterFix') : t('review.case.pass');
  if (r.verdict === 'problems') return r.sentBack ? t('review.case.sentBack', { count: n }) : t('review.case.problems', { count: n });
  return t('review.case.notRun');
}

function adversarialIcon(r: T.AdversarialReview): LucideIcon {
  if (r.verdict === 'ok') return ShieldCheck;
  if (r.verdict === 'concerns') return ShieldAlert;
  if (r.verdict === 'fail') return r.sentBack ? RotateCcw : ShieldX;
  return ShieldQuestion;
}

function adversarialValue(t: Tr, r: T.AdversarialReview): string {
  const n = (r.findings?.length ?? 0) + (r.checks?.length ?? 0);
  if (r.verdict === 'ok') return n ? t('review.case.okWith', { count: n }) : t('review.case.ok');
  if (r.verdict === 'concerns') return t('review.case.concerns', { count: n });
  if (r.verdict === 'fail') return r.sentBack ? t('review.case.sentBack', { count: n }) : t('review.case.failed', { count: n });
  return t('review.case.notRun');
}

// CheckStage is a check on the stage: one column of cards, as wide as reads
// well, scrolling in the stage.
export function CheckStage({ stop, project, data }: { stop: Stop; project: string; data: CaseData }) {
  return (
    <div className="mx-auto grid w-full max-w-3xl content-start gap-4 p-5" data-review-check={stop}>
      {stop === 'ci' && data.pr && <CiPanel project={project} pr={data.pr} />}
      {stop === 'tests' && <TestsPanel tests={data.tests} />}
      {stop === 'finish' && data.finish && <FinishPanel review={data.finish} />}
      {stop === 'adversarial' && data.adversarial && <AdversarialPanel review={data.adversarial} />}
    </div>
  );
}

function Card({ title, icon: Icon, tone = 'none', aside, children }: { title: ReactNode; icon?: LucideIcon; tone?: Tone; aside?: ReactNode; children?: ReactNode }) {
  return (
    <section className="grid min-w-0 gap-3 rounded-xl border border-line bg-surface p-4">
      <h3 className="flex min-w-0 items-center gap-2 text-body font-semibold text-title">
        {Icon && <Icon className={cn('size-4 shrink-0', toneText[tone])} />}
        <span className="min-w-0 flex-1">{title}</span>
        {aside}
      </h3>
      {children}
    </section>
  );
}

const runIcon: Record<RunState, LucideIcon> = { passed: CircleCheck, failed: CircleX, running: CircleDot, skipped: CircleMinus };
const runTone: Record<RunState, Tone> = { passed: 'ok', failed: 'bad', running: 'warn', skipped: 'none' };
const runLabel: Record<RunState, MessageKey> = { passed: 'review.ci.passed', failed: 'review.ci.failed', running: 'review.ci.running', skipped: 'review.ci.skipped' };

// CiPanel is every check run on the pull request's head, what failed first,
// each a link to its run.
function CiPanel({ project, pr }: { project: string; pr: T.PullRequest }) {
  const t = useT();
  const detail = useQuery(pullDetailQuery(project, pr.number));
  const runs = detail.data?.checkRuns ?? [];
  const c = ciCounts(runs);
  const counted = runs.length - c.skipped;
  // A head with commit statuses but no check runs has only the pull
  // request's aggregate state to say.
  const aggregate = pr.checks === 'failing' ? 'review.case.ciFailing' : pr.checks === 'pending' ? 'review.case.ciPending' : pr.checks === 'passing' ? 'review.case.ciPassing' : undefined;
  const title = !runs.length
    ? aggregate
      ? t('review.ci.aggregate', { number: pr.number, state: t(aggregate) })
      : t('review.ci.none', { number: pr.number })
    : c.failed
      ? t('review.ci.titleFailed', { count: c.failed, total: counted })
      : c.running
        ? t('review.ci.titleRunning', { count: c.running, total: counted })
        : t('review.ci.titlePassed', { count: c.passed, total: counted });
  const tone: Tone = !runs.length ? (pr.checks === 'failing' ? 'bad' : pr.checks === 'pending' ? 'warn' : pr.checks === 'passing' ? 'ok' : 'none') : c.failed ? 'bad' : c.running ? 'warn' : 'ok';
  return (
    <Card
      title={detail.isPending ? t('common.loading') : title}
      icon={tone === 'bad' ? CircleX : tone === 'warn' ? CircleDot : tone === 'ok' ? CircleCheck : CircleDashed}
      tone={tone}
      aside={
        <Button size="sm" variant="ghost" className="h-7 shrink-0" onClick={() => void window.agentbox.openExternal(`${pr.url}/checks`)} data-review-ci-open>
          <ExternalLink />
          {t('review.ci.open')}
        </Button>
      }
    >
      {detail.error && <p className="text-ui text-rose-400">{t('review.ci.error', { error: errorMessage(detail.error) })}</p>}
      {runs.length > 0 && (
        <ul className="grid min-w-0 gap-0.5" data-review-ci-runs>
          {byState(runs).map((run, i) => {
            const state = runState(run);
            const Icon = runIcon[state];
            return (
              <li key={`${run.name}-${i}`} className="flex min-w-0 items-center gap-2.5 rounded-md px-1 py-1 text-ui" data-review-ci-run={state}>
                <Icon className={cn('size-3.5 shrink-0', toneText[runTone[state]])} />
                <span className={cn('min-w-0 flex-1 truncate', state === 'skipped' ? 'text-subtle' : 'text-primary')} title={run.name}>
                  {run.name}
                </span>
                <span className={cn('shrink-0 text-caption', toneText[runTone[state]])}>{t(runLabel[state])}</span>
                {run.url && (
                  <button type="button" onClick={() => void window.agentbox.openExternal(run.url ?? '')} className="shrink-0 rounded p-0.5 text-subtle hover:text-primary" aria-label={t('review.ci.openRun', { name: run.name })} title={t('review.ci.openRun', { name: run.name })}>
                    <ExternalLink className="size-3.5" />
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

// TestsPanel is the test reports the agent kept: the totals as a bar, then
// each report.
function TestsPanel({ tests }: { tests: readonly TestReport[] }) {
  const t = useT();
  const sum = testTotals(tests);
  const total = sum.passed + sum.failed + sum.skipped;
  return (
    <Card title={t('review.tests.title', { ...sum })} icon={sum.failed ? CircleX : CircleCheck} tone={sum.failed ? 'bad' : 'ok'}>
      {total > 0 && (
        <div className="flex h-2 min-w-0 overflow-hidden rounded-full bg-surface-strong" aria-hidden data-review-tests-bar>
          <span className="bg-emerald-400" style={{ flex: sum.passed }} />
          <span className="bg-rose-400" style={{ flex: sum.failed }} />
          <span className="bg-line-heavy" style={{ flex: sum.skipped }} />
        </div>
      )}
      <ul className="grid min-w-0 gap-1">
        {tests.map((r) => (
          <li key={r.media.id} className="flex min-w-0 items-center gap-2.5 text-ui" data-review-test-report={r.media.id}>
            <FlaskConical className={cn('size-3.5 shrink-0', r.tests.failed ? 'text-rose-400' : 'text-subtle')} />
            <span className="min-w-0 flex-1 truncate font-mono text-secondary" title={r.media.name}>
              {r.media.name}
            </span>
            <span className={cn('shrink-0 text-caption tabular-nums', r.tests.failed ? 'text-rose-400' : 'text-subtle')}>{t('review.tests.counts', { ...r.tests })}</span>
            <span className="shrink-0 text-caption text-faint">{timeAgo(r.media.createdAt)}</span>
          </li>
        ))}
      </ul>
      <p className="text-caption text-subtle">{t('review.tests.how')}</p>
    </Card>
  );
}

// FinishPanel is what the finish reviewer found: its verdict, what it read,
// the problems it listed, and those it sent back once that were fixed.
function FinishPanel({ review }: { review: T.AgentReview }) {
  const t = useT();
  const problems = review.problems ?? [];
  const earlier = review.earlier ?? [];
  return (
    <Card title={`${t('review.case.finish')}: ${finishValue(t, review)}`} icon={finishIcon(review)} tone={finishTone(review)}>
      {review.model && <p className="text-caption text-subtle">{t('evidence.reviewOn', { model: review.model, count: review.images ?? 0 })}</p>}
      {problems.length > 0 && (
        <div className="grid gap-1">
          <span className="text-caption font-medium text-muted">{t('review.finish.problems')}</span>
          <ul className="grid list-disc gap-1 pl-5 text-ui text-primary [overflow-wrap:anywhere]" data-review-finish-problems>
            {problems.map((p, i) => (
              <li key={i}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {earlier.length > 0 && (
        <div className="grid gap-1">
          <span className="text-caption font-medium text-muted">{t('evidence.reviewFixed')}</span>
          <ul className="grid list-disc gap-1 pl-5 text-ui text-secondary [overflow-wrap:anywhere]">
            {earlier.map((p, i) => (
              <li key={i}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {review.note && <p className="text-ui text-secondary [overflow-wrap:anywhere]">{review.note}</p>}
      <p className="text-caption text-subtle">{t('review.finish.how')}</p>
    </Card>
  );
}

const severityTone: Record<string, Tone> = { high: 'bad', medium: 'warn', low: 'none' };

// AdversarialPanel is the adversarial review: the diff check's findings
// first (facts such as a deleted test), then the reviewer's, by severity,
// each with where it is and what would fix it; then what it ran.
function AdversarialPanel({ review }: { review: T.AdversarialReview }) {
  const t = useT();
  const found = findingsFirst(review);
  return (
    <Card
      title={`${t('review.case.adversarial')}: ${adversarialValue(t, review)}`}
      icon={adversarialIcon(review)}
      tone={adversarialTone(review)}
      aside={review.model && <span className="shrink-0 text-caption font-normal text-subtle">{review.model + (review.round > 1 ? ` · ${t('adversarial.secondRound')}` : '')}</span>}
    >
      {review.note && <p className="text-ui text-secondary [overflow-wrap:anywhere]">{review.note}</p>}
      {found.length === 0 && <p className="text-ui text-subtle">{t('review.adversarial.none')}</p>}
      <ul className="grid min-w-0 gap-2.5">
        {found.map(({ finding, check }, i) => {
          const tone = severityTone[finding.severity] ?? 'none';
          return (
            <li key={i} className="grid min-w-0 gap-1 rounded-lg border border-line-faint bg-surface-faint p-3" data-review-finding={finding.severity} title={findingText(t, finding)}>
              <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-caption">
                <CircleAlert className={cn('size-3.5 shrink-0', toneText[tone])} />
                <span className={cn('font-medium', toneText[tone])}>{t(severityKey(finding.severity))}</span>
                {check && <span className="rounded bg-surface-strong px-1.5 text-secondary">{t('review.adversarial.diffCheck')}</span>}
                {finding.file && <span className="min-w-0 truncate font-mono text-subtle">{finding.line ? `${finding.file}:${finding.line}` : finding.file}</span>}
              </div>
              <p className="text-ui text-primary [overflow-wrap:anywhere]">{finding.summary}</p>
              {finding.fix && <p className="text-ui text-secondary [overflow-wrap:anywhere]">{t('review.adversarial.fix', { fix: finding.fix })}</p>}
            </li>
          );
        })}
      </ul>
      {(review.ran?.length ?? 0) > 0 && (
        <div className="grid gap-1">
          <span className="text-caption font-medium text-muted">{t('adversarial.ran')}</span>
          <ul className="grid gap-0.5 font-mono text-caption text-secondary [overflow-wrap:anywhere]">
            {review.ran?.map((c, i) => (
              <li key={i}>{c}</li>
            ))}
          </ul>
        </div>
      )}
    </Card>
  );
}

const severityKey = (s: string): MessageKey => (s === 'high' ? 'adversarial.severity.high' : s === 'medium' ? 'adversarial.severity.medium' : 'adversarial.severity.low');

function roundValue(t: ReturnType<typeof useT>, round: T.ReviewRound): ReactNode {
  const c = roundCounts(round);
  return <span className="tabular-nums">{t('review.round.value', { commits: c.commits, answered: c.answered, notes: c.notes })}</span>;
}
