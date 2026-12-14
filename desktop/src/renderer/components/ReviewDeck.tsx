import { useQuery } from '@tanstack/react-query';
import { Check, ChevronDown, ChevronLeft, ChevronRight, CircleCheck, CircleX, FileQuestion, Keyboard, LoaderCircle, MousePointerClick, ShieldAlert, TriangleAlert, X, type LucideIcon } from 'lucide-react';
import { useEffect, useRef, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { languageOfPath, parsePatch } from '../lib/pulls';
import { deckKeys, dotsMax, reasons, type Checks, type DeckAction, type DeckCard, type Mark, type Reason, type Risk } from '../lib/reviewDeck';
import { splitGitDiff } from '../lib/reviewNotes';
import { cn, errorMessage } from '../lib/utils';
import { DiffTable, useHighlighted } from './DiffTable';
import { Button } from './ui/button';
import { Kbd, Notice } from './ui/card';

// The claim deck's pieces (the review's body, ReviewCarousel in
// ReadyToReview.tsx, puts them together and keeps the state): the top bar
// with the dots, the checks badge, Details and ?; a card's head; the proof
// for the kinds of card that aren't a claim's media; the N and Y bar; the N
// box; the closing card; the Details drawer; and the keys.

type Tr = ReturnType<typeof useT>;
type TagTone = 'ok' | 'warn' | 'bad' | 'acc' | 'none';

const tagTone: Record<TagTone, string> = {
  ok: 'bg-emerald-400/10 text-emerald-300 [:root[data-appearance=light]_&]:text-emerald-700',
  warn: 'bg-amber-400/10 text-amber-200 [:root[data-appearance=light]_&]:text-amber-700',
  bad: 'bg-rose-500/10 text-rose-300 [:root[data-appearance=light]_&]:text-rose-700',
  acc: 'bg-brand-500/15 text-brand-300 [:root[data-appearance=light]_&]:text-brand-700',
  none: 'bg-surface-raised text-secondary',
};

const riskKey: Record<Risk, MessageKey> = { migration: 'review.deck.risk.migration', ci: 'review.deck.risk.ci', deps: 'review.deck.risk.deps', auth: 'review.deck.risk.auth' };
const riskWhy: Record<Risk, MessageKey> = { migration: 'review.deck.riskWhy.migration', ci: 'review.deck.riskWhy.ci', deps: 'review.deck.riskWhy.deps', auth: 'review.deck.riskWhy.auth' };

// tagOf is a card's tag, under its question: how we know, or what kind of
// machine card it is, in its tone.
export function tagOf(t: Tr, card: DeckCard): { label: string; tone: TagTone } {
  switch (card.kind) {
    case 'claim': {
      const s = card.claim?.status;
      if (s === 'failed') return { label: t('review.deck.tag.failed'), tone: 'bad' };
      if (s === 'checked') return { label: t('review.deck.tag.checked'), tone: 'ok' };
      if (s === 'shown') return { label: t('review.deck.tag.shown'), tone: 'acc' };
      return { label: t('review.deck.tag.said'), tone: 'warn' };
    }
    case 'checked':
      return { label: t('review.deck.tag.checked'), tone: 'ok' };
    case 'gap':
      return { label: t('review.deck.tag.notShown'), tone: 'warn' };
    case 'unclaimed':
      return { label: t('review.deck.tag.notClaimed'), tone: 'bad' };
    case 'risk':
      return { label: t('review.deck.tag.risky', { what: t(riskKey[card.risk ?? 'deps']) }), tone: 'bad' };
    case 'finding':
      return { label: t(card.check ? 'review.deck.tag.check' : 'review.deck.tag.dispute'), tone: card.check ? 'bad' : 'warn' };
    case 'media':
      return { label: t('review.deck.tag.shown'), tone: 'acc' };
  }
}

// questionOf is a card's question, its title.
export function questionOf(t: Tr, card: DeckCard): string {
  switch (card.kind) {
    case 'checked':
      return t('review.deck.q.checked', { count: card.claims?.length ?? 0 });
    case 'gap':
      return t('review.deck.q.gap', { text: card.text });
    case 'unclaimed':
      return card.files?.length === 1 ? t('review.deck.q.unclaimedOne', { file: card.files[0] }) : t('review.deck.q.unclaimed', { count: card.files?.length ?? 0 });
    case 'risk':
      return t('review.deck.q.risk', { file: card.text });
    case 'media':
      return t('review.deck.q.media');
    default:
      return card.text;
  }
}

// labelsOf is what N and Y say on a card: wrong and holds for a claim, and
// for the machines' cards what a yes and a no mean there.
export function labelsOf(t: Tr, card: DeckCard): [string, string] {
  if (card.kind === 'gap' || (card.kind === 'claim' && card.claim?.status === 'said')) return [t('review.deck.no.ask'), t('review.deck.yes.trust')];
  if (card.kind === 'unclaimed' || card.kind === 'risk') return [t('review.deck.no.why'), t('review.deck.yes.fine')];
  if (card.kind === 'checked') return [t('review.deck.no.closer'), t('review.deck.yes.accept', { count: card.claims?.length ?? 0 })];
  if (card.kind === 'finding') return [t('review.deck.no.problem'), t('review.deck.yes.notProblem')];
  if (card.kind === 'media') return [t('review.deck.no.wrong'), t('review.deck.yes.looks')];
  return [t('review.deck.no.wrong'), t('review.deck.yes.holds')];
}

// prefillOf is what the N box starts with on a card that asks for
// something by its nature: proof where nothing shows it, a reason where no
// claim explains a file.
export function prefillOf(t: Tr, card: DeckCard): string {
  if (card.kind === 'gap') return t('review.deck.pre.gap', { text: card.text });
  if (card.kind === 'claim' && card.claim?.status === 'said') return t('review.deck.pre.said');
  if (card.kind === 'unclaimed' || card.kind === 'risk') return t('review.deck.pre.unclaimed', { files: (card.files ?? []).join(', ') });
  return '';
}

export const reasonKey: Record<Reason, MessageKey> = { wrong: 'review.deck.reason.wrong', more: 'review.deck.reason.more', notAsked: 'review.deck.reason.notAsked' };

// reasonLabel is a reason as its chip says it: Show me more is Explain or
// revert on a file no claim explains.
export function reasonLabel(t: Tr, reason: Reason, card: DeckCard): string {
  if (reason === 'more' && (card.kind === 'unclaimed' || card.kind === 'risk')) return t('review.deck.reason.explain');
  return t(reasonKey[reason]);
}

// ChecksBadge is every check as one badge: red with what failed, amber with
// how many are done while they run, green with how many passed. A click
// opens Details at the checks.
export function ChecksBadge({ checks, onOpen }: { checks: Checks; onOpen: () => void }) {
  const t = useT();
  if (checks.state === 'none') return null;
  const tone = checks.state === 'fail' ? 'bad' : checks.state === 'run' ? 'warn' : 'ok';
  const label =
    checks.state === 'fail'
      ? t(checks.failed === 'tests' ? 'review.deck.checks.tests' : checks.failed === 'finish' ? 'review.deck.checks.finish' : checks.failed === 'adversarial' ? 'review.deck.checks.adversarial' : 'review.deck.checks.ci')
      : checks.state === 'run'
        ? t('review.deck.checks.running', { done: checks.passed, total: checks.total })
        : t('review.deck.checks.passed', { count: checks.passed });
  const Icon = checks.state === 'fail' ? CircleX : checks.state === 'run' ? LoaderCircle : CircleCheck;
  return (
    <button type="button" onClick={onOpen} title={t('review.deck.checks.tip')} className={cn('inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-caption font-medium transition-opacity hover:opacity-85', tagTone[tone])} data-review-checks-badge={checks.state}>
      <Icon className={cn('size-3.5', checks.state === 'run' && 'animate-spin')} />
      <span className="max-sm:hidden">{label}</span>
    </button>
  );
}

// Dots are the deck's progress: one per card, filled green for Y, red for
// N, the one on show ringed; claims kept from round one hollow green, not
// walked. Past dotsMax they're a segmented bar. One card has no dots, just
// "1 claim"; narrow, the count is n/N.
export function Dots({ cards, marks, kept, at, onGo, folded, narrow }: { cards: readonly DeckCard[]; marks: readonly Mark[]; kept: number; at: number | 'end'; onGo: (i: number) => void; folded: number; narrow: boolean }) {
  const t = useT();
  if (!cards.length) return null;
  const n = at === 'end' ? cards.length : at + 1;
  const count = narrow ? `${n}/${cards.length}` : t('review.deck.position', { n, count: cards.length });
  if (cards.length === 1 && !kept) {
    return (
      <span className="shrink-0 text-caption text-subtle" data-review-dots="1">
        {t('review.deck.one')}
      </span>
    );
  }
  const bar = cards.length + kept > dotsMax;
  const dot = (i: number) => (
    <button
      key={cards[i].id}
      type="button"
      onClick={() => onGo(i)}
      title={questionOf(t, cards[i])}
      aria-label={questionOf(t, cards[i])}
      aria-current={at === i || undefined}
      className={cn(
        'shrink-0 rounded-full transition-colors',
        bar ? 'h-1.5 min-w-1 flex-1' : 'size-2.5',
        marks[i] === 'y' ? 'bg-emerald-400' : marks[i] === 'n' ? 'bg-rose-400' : 'bg-surface-vivid',
        at === i && 'ring-2 ring-brand-400 ring-offset-1 ring-offset-chat',
      )}
      data-review-dot={marks[i] ?? 'open'}
    />
  );
  return (
    <span className={cn('flex min-w-0 items-center gap-2', bar && 'flex-1 max-w-64')} data-review-dots={cards.length}>
      {!narrow && (
        <span className={cn('flex min-w-0 items-center', bar ? 'flex-1 gap-0.5' : 'gap-1.5')}>
          {Array.from({ length: kept }, (_, i) => (
            <span key={`kept-${i}`} title={t('review.deck.kept')} className={cn('shrink-0 rounded-full border-2 border-emerald-400/70', bar ? 'h-1.5 min-w-1 flex-1' : 'size-2.5')} data-review-dot="kept" />
          ))}
          {cards.map((_, i) => dot(i))}
        </span>
      )}
      <span className="shrink-0 whitespace-nowrap text-caption tabular-nums text-subtle" data-review-position={`${n}/${cards.length}`}>
        {count}
        {folded > 0 && !narrow && <span className="max-lg:hidden"> · {t('review.deck.folded', { count: folded })}</span>}
      </span>
    </span>
  );
}

// CardHead is the card's question, large, its tag and what it rests on
// under it.
export function CardHead({ card, narrow, sub }: { card: DeckCard; narrow: boolean; sub?: ReactNode }) {
  const t = useT();
  const tag = tagOf(t, card);
  return (
    <div className="mx-auto grid w-full max-w-4xl min-w-0 gap-1.5 px-5 pt-4" data-review-card-head={card.kind}>
      <h2 className={cn('font-semibold text-title [overflow-wrap:anywhere]', narrow ? 'text-heading' : 'text-display leading-snug', (card.kind === 'risk' || (card.kind === 'unclaimed' && card.files?.length === 1)) && 'font-mono')} data-review-claim-text>
        {questionOf(t, card)}
      </h2>
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption text-subtle">
        <span className={cn('rounded-full px-2 py-0.5 font-medium', tagTone[tag.tone])} data-review-card-tag={card.kind === 'claim' ? card.claim?.status : card.kind}>
          {tag.label}
        </span>
        {sub}
      </div>
    </div>
  );
}

// Answered is round two's word on a card sent back: what you said, and
// what the agent says it did.
export function Answered({ note, agent }: { note: T.ReviewNote; agent: string }) {
  const t = useT();
  return (
    <div className="mx-auto grid w-full max-w-4xl gap-1 px-5" data-review-card-was>
      <div className="grid gap-1 rounded-lg border border-line-faint bg-surface-faint px-3 py-2 text-ui">
        <p className="text-secondary [overflow-wrap:anywhere]">
          <span className="font-medium text-rose-300 [:root[data-appearance=light]_&]:text-rose-700">{t('review.deck.youSaid')} </span>
          {note.body}
        </p>
        <p className="text-secondary [overflow-wrap:anywhere]">
          <span className="font-medium text-brand-300 [:root[data-appearance=light]_&]:text-brand-700">{agent}: </span>
          {note.answer || <span className="text-subtle">{t('review.deck.noAnswer')}</span>}
        </p>
      </div>
    </div>
  );
}

// Missing is a card with nothing to look at: what was asked or said and
// nothing shows, Try it to see for yourself, and N asks for proof.
export function Missing({ why, onTry }: { why: string; onTry?: () => void }) {
  const t = useT();
  return (
    <div className="flex min-h-full items-center justify-center p-5" data-review-gap>
      <div className="grid w-full max-w-xl justify-items-center gap-3 rounded-xl border border-dashed border-line-strong bg-surface-faint px-6 py-10 text-center">
        <TriangleAlert className="size-7 text-amber-400" />
        <div className="text-heading font-semibold text-title">{t('review.deck.nothingShows')}</div>
        <p className="text-ui text-secondary [overflow-wrap:anywhere]">{why}</p>
        <div className="flex flex-wrap items-center justify-center gap-2 text-caption text-subtle">
          {onTry && (
            <Button size="sm" variant="secondary" onClick={onTry} title={t('review.try.tip')} data-review-gap-try>
              <MousePointerClick />
              {t('review.deck.tryYourself')}
              <Kbd>T</Kbd>
            </Button>
          )}
          <span>{t('review.deck.orAsk')}</span>
        </div>
      </div>
    </div>
  );
}

// Fold is the checked claims, folded: each with how a machine knows. One Y
// accepts them all; N (or the button) opens them into cards.
export function Fold({ claims, onOpen }: { claims: readonly T.CaseClaim[]; onOpen: () => void }) {
  const t = useT();
  const shown = claims.slice(0, 6);
  return (
    <div className="mx-auto grid w-full max-w-2xl content-start gap-1.5 p-5" data-review-fold={claims.length}>
      {shown.map((c) => (
        <div key={c.id} className="flex min-w-0 items-start gap-2.5 rounded-lg border border-line-faint bg-surface px-3 py-2">
          <Check className="mt-0.5 size-4 shrink-0 text-emerald-400" />
          <span className="grid min-w-0 gap-0.5">
            <span className="text-ui text-primary [overflow-wrap:anywhere]">{c.text}</span>
            <span className="text-caption text-subtle [overflow-wrap:anywhere]">{c.reviewer || t('review.deck.checkedBy')}</span>
          </span>
        </div>
      ))}
      <button type="button" onClick={onOpen} className="justify-self-center rounded-md px-2 py-1 text-caption font-medium text-subtle hover:text-primary" data-review-fold-open>
        {claims.length > shown.length ? t('review.deck.foldMore', { count: claims.length - shown.length }) : t('review.deck.foldOpen')}
      </button>
    </div>
  );
}

// Finding is a dispute of the adversarial review's, or a fact of the diff
// check's: how bad, where, what, and the fix it suggests.
export function Finding({ finding, check }: { finding: T.AdversarialFinding; check: boolean }) {
  const t = useT();
  return (
    <div className="mx-auto grid w-full max-w-2xl content-start gap-3 p-5" data-review-finding={finding.severity}>
      <div className="grid gap-2 rounded-xl border border-line bg-surface p-4">
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption">
          <ShieldAlert className={cn('size-4', finding.severity === 'high' ? 'text-rose-400' : 'text-amber-400')} />
          <span className="font-medium text-secondary">{t(check ? 'review.deck.byCheck' : 'review.deck.bySkeptic')}</span>
          {finding.severity && <span className="text-subtle">· {finding.severity}</span>}
          {finding.file && (
            <span className="min-w-0 truncate font-mono text-subtle" title={finding.file}>
              · {finding.file}
              {finding.line ? `:${finding.line}` : ''}
            </span>
          )}
        </div>
        {finding.fix && (
          <p className="text-ui text-secondary [overflow-wrap:anywhere]">
            <span className="text-subtle">{t('review.deck.fix')} </span>
            {finding.fix}
          </p>
        )}
      </div>
    </div>
  );
}

// FilesDiff is the hunks of some of the agent's files, not its whole diff:
// a file no claim explains, or a code claim's own files. Read from the
// agent's worktree (the same read as Details' changes), a past agent's from
// its kept branch.
export function FilesDiff({ agent, past, files, note }: { agent: string; past?: boolean; files: readonly string[]; note?: string }) {
  const t = useT();
  const diff = useQuery({ queryKey: ['diff', agent, !!past], queryFn: () => (past ? api.archivedDiff(agent) : api.diff(agent)) });
  const want = new Set(files);
  const parts = diff.data ? splitGitDiff(diff.data).filter((f) => want.has(f.path)) : [];
  return (
    <div className="mx-auto grid w-full max-w-4xl min-w-0 content-start gap-3 p-5" data-review-files={files.length}>
      {diff.error ? (
        <Notice>{t('review.diffUnavailable', { error: errorMessage(diff.error) })}</Notice>
      ) : !diff.data ? (
        <div className="text-ui text-subtle">{t('common.loading')}</div>
      ) : parts.length ? (
        parts.slice(0, 6).map((f) => <FilePatch key={f.path} path={f.path} patch={f.patch} />)
      ) : (
        <ul className="grid gap-1 rounded-xl border border-line-faint bg-surface px-3 py-2">
          {files.map((f) => (
            <li key={f} className="flex min-w-0 items-center gap-2 font-mono text-caption text-secondary">
              <FileQuestion className="size-3.5 shrink-0 text-subtle" />
              <span className="truncate" title={f}>
                {f}
              </span>
            </li>
          ))}
        </ul>
      )}
      {parts.length > 6 && <p className="text-caption text-subtle">{t('review.claims.moreFiles', { count: parts.length - 6 })}</p>}
      {note && <p className="text-ui text-secondary [overflow-wrap:anywhere]">{note}</p>}
    </div>
  );
}

function FilePatch({ path, patch }: { path: string; patch: string }) {
  const lines = parsePatch(patch);
  const tokens = useHighlighted(lines, languageOfPath(path));
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-line-faint" data-pull-file={path}>
      <div className="truncate bg-surface-raised/40 px-3 py-1.5 font-mono text-caption text-secondary" title={path}>
        {path}
      </div>
      <div className="max-h-[50vh] overflow-auto border-t border-line-faint bg-well">
        <DiffTable path={path} lines={lines} tokens={tokens} />
      </div>
    </div>
  );
}

// RiskNote is why a risky path matters, under its diff.
export function riskNote(t: Tr, risk: Risk | undefined): string {
  return risk ? t(riskWhy[risk]) : '';
}

// Verdicts is the bar under the card: ‹, N and Y, big (the thumb's, on a
// phone), ›. A mark made shows on its button; the other key changes it.
export function Verdicts({ labels, mark, onNo, onYes, onPrevious, onNext, canPrevious, disabled }: { labels: [string, string]; mark: Mark; onNo: () => void; onYes: () => void; onPrevious: () => void; onNext: () => void; canPrevious: boolean; disabled?: boolean }) {
  const t = useT();
  const big = 'h-11 min-w-0 flex-1 basis-0 text-body sm:max-w-64';
  return (
    <div className="flex min-w-0 items-center justify-center gap-2 border-t border-line-faint bg-modal px-3 py-2.5" data-review-verdicts>
      <Button size="icon" variant="ghost" disabled={!canPrevious} onClick={onPrevious} aria-label={t('review.deck.previous')} title={`${t('review.deck.previous')} (←)`} data-review-previous>
        <ChevronLeft />
      </Button>
      <Button variant={mark === 'n' ? 'destructive' : 'secondary'} className={big} aria-pressed={mark === 'n'} disabled={disabled} onClick={onNo} data-review-mark-no>
        {mark === 'n' ? <X /> : null}
        <span className="truncate">{labels[0]}</span>
        <Hint k="N" on={mark === 'n'} />
      </Button>
      <Button variant={mark === 'y' ? 'primary' : 'secondary'} className={cn(big, mark !== 'y' && 'border-emerald-400/40')} aria-pressed={mark === 'y'} disabled={disabled} onClick={onYes} data-review-mark-yes>
        {mark === 'y' ? <Check /> : null}
        <span className="truncate">{labels[1]}</span>
        <Hint k="Y" on={mark === 'y'} />
      </Button>
      <Button size="icon" variant="ghost" onClick={onNext} aria-label={t('review.deck.next')} title={`${t('review.deck.next')} (→)`} data-review-next-card>
        <ChevronRight />
      </Button>
    </div>
  );
}

// Hint is a button's key, left out where the window is narrow.
export function Hint({ k, on }: { k: string; on?: boolean }) {
  return (
    <span className={cn('max-md:hidden', on && '[&_kbd]:border-white/30 [&_kbd]:bg-white/15 [&_kbd]:text-white')} aria-hidden>
      <Kbd>{k}</Kbd>
    </span>
  );
}

// NBox is what N opens, over the bar: why it doesn't hold, three chips (the
// card's kind picks one), and a line for the agent, prefilled where the card
// asks for something. A click on the picture pins the note there. Enter keeps
// it and goes on, Shift+Enter sends back now, Esc cancels.
export function NBox({ card, reason, text, onReason, onText, onKeep, onSendNow, onCancel, pinnable, sendNow }: { card: DeckCard; reason: Reason; text: string; onReason: (r: Reason) => void; onText: (s: string) => void; onKeep: () => void; onSendNow: () => void; onCancel: () => void; pinnable: boolean; sendNow: boolean }) {
  const t = useT();
  const box = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    el.focus();
    el.setSelectionRange(el.value.length, el.value.length);
  }, []);
  return (
    <div className="mx-auto mb-2 grid w-[min(42rem,calc(100%-1.5rem))] gap-2 rounded-xl border border-line-strong bg-modal p-3 shadow-pop" role="dialog" aria-label={t('review.deck.nTitle')} data-review-nbox>
      <div role="radiogroup" aria-label={t('review.deck.nTitle')} className="flex flex-wrap gap-1.5">
        {reasons.map((r) => (
          <button
            key={r}
            type="button"
            role="radio"
            aria-checked={reason === r}
            onClick={() => {
              onReason(r);
              box.current?.focus();
            }}
            className={cn('h-7 rounded-full border px-3 text-ui transition-colors', reason === r ? 'border-rose-400/60 bg-rose-500/15 text-title' : 'border-line text-secondary hover:border-line-heavy hover:text-primary')}
            data-review-reason={r}
          >
            {reasonLabel(t, r, card)}
          </button>
        ))}
      </div>
      <textarea
        ref={box}
        rows={2}
        value={text}
        onChange={(e) => onText(e.target.value)}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return;
          if (e.key === 'Enter' && e.shiftKey) {
            e.preventDefault();
            if (sendNow) onSendNow();
          } else if (e.key === 'Enter') {
            e.preventDefault();
            onKeep();
          } else if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            onCancel();
          }
        }}
        placeholder={pinnable ? t('review.deck.nPlaceholderPin') : t('review.deck.nPlaceholder')}
        aria-label={t('review.deck.nTitle')}
        className="w-full resize-none rounded-lg bg-surface-faint px-2.5 py-2 text-ui text-primary outline-none ring-1 ring-line focus:ring-brand-400"
        data-review-note-input
      />
      <div className="flex flex-wrap items-center justify-between gap-2 text-caption text-subtle">
        <span className="flex flex-wrap items-center gap-1 max-md:hidden">
          <Kbd>Enter</Kbd> {t('review.deck.nKeep')}
          {sendNow && (
            <>
              <span className="mx-1">·</span>
              <Kbd>⇧ Enter</Kbd> {t('review.deck.nSendNow')}
            </>
          )}
          <span className="mx-1">·</span>
          <Kbd>Esc</Kbd> {t('common.cancel')}
        </span>
        <span className="ml-auto flex gap-2">
          <Button size="sm" variant="ghost" onClick={onCancel}>
            {t('common.cancel')}
          </Button>
          <Button size="sm" variant="primary" onClick={onKeep} data-review-note-keep>
            {t('review.deck.nKeepButton')}
          </Button>
        </span>
      </div>
    </div>
  );
}

// A row of the closing card: a card's mark and question, its note under
// it; a click goes back to it.
export interface ClosingRow {
  card: DeckCard;
  mark: Mark;
  note?: string;
}

// Closing is the closing card: your marks (each a way back to its card),
// what you asked in one line, what the agent left open, then the one primary
// action the marks and checks point to, the rest under ▾, and why.
export function Closing({
  head,
  asked,
  rows,
  kept,
  left,
  onGo,
  primary,
  more,
  why,
  next,
  extra,
}: {
  head: string;
  asked?: string;
  rows: readonly ClosingRow[];
  kept: readonly string[];
  left: readonly string[];
  onGo: (i: number) => void;
  primary: ReactNode;
  more?: ReactNode;
  why?: ReactNode;
  next?: string;
  extra?: ReactNode;
}) {
  const t = useT();
  const markIcon = (m: Mark) => (m === 'y' ? <Check className="size-3.5" /> : m === 'n' ? <X className="size-3.5" /> : <span className="size-2 rounded-full border border-current" />);
  return (
    <div className="flex min-h-full justify-center overflow-y-auto p-4 sm:p-6" data-review-closing>
      <div className="grid h-fit w-full max-w-2xl gap-4 rounded-2xl border border-line bg-surface p-5">
        <h2 className="text-display font-semibold text-title" data-review-closing-head>
          {head}
        </h2>
        {asked && (
          <p className="border-l-2 border-brand-400 pl-3 text-ui text-secondary [overflow-wrap:anywhere]" data-review-closing-asked>
            <span className="font-medium text-primary">{t('review.deck.youAsked')} </span>
            <span className="line-clamp-3">{asked}</span>
          </p>
        )}
        {(rows.length > 0 || kept.length > 0) && (
          <div className="grid gap-0.5" data-review-closing-marks>
            {rows.map((r, i) => (
              <button key={r.card.id} type="button" onClick={() => onGo(i)} className="flex min-w-0 items-start gap-2.5 rounded-lg px-2 py-1.5 text-left hover:bg-surface-raised" data-review-closing-row={r.mark ?? 'open'}>
                <span className={cn('mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full', r.mark === 'y' ? 'bg-emerald-400/15 text-emerald-400' : r.mark === 'n' ? 'bg-rose-500/15 text-rose-400' : 'text-subtle')}>{markIcon(r.mark)}</span>
                <span className="grid min-w-0 gap-0.5">
                  <span className="text-ui text-primary [overflow-wrap:anywhere]">{questionOf(t, r.card)}</span>
                  {r.note && <span className="text-caption text-rose-300 [overflow-wrap:anywhere] [:root[data-appearance=light]_&]:text-rose-700">“{r.note}”</span>}
                  {!r.mark && <span className="text-caption text-subtle">{t('review.deck.notMarked')}</span>}
                </span>
              </button>
            ))}
            {kept.map((k) => (
              <div key={k} className="flex min-w-0 items-start gap-2.5 px-2 py-1.5 opacity-70" data-review-closing-row="kept">
                <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border-2 border-emerald-400/70 text-emerald-400">
                  <Check className="size-3" />
                </span>
                <span className="grid min-w-0 gap-0.5">
                  <span className="text-ui text-primary [overflow-wrap:anywhere]">{k}</span>
                  <span className="text-caption text-subtle">{t('review.deck.kept')}</span>
                </span>
              </div>
            ))}
          </div>
        )}
        {left.length > 0 && (
          <div className="border-l-2 border-amber-400 pl-3 text-ui text-secondary" data-review-closing-left>
            <span className="font-medium text-primary">{t('review.deck.leftOpen')} </span>
            {left.length === 1 ? (
              left[0]
            ) : (
              <ul className="mt-1 grid list-disc gap-0.5 pl-4">
                {left.map((l) => (
                  <li key={l}>{l}</li>
                ))}
              </ul>
            )}
          </div>
        )}
        {extra}
        <div className="flex flex-wrap items-center gap-2" data-review-actions>
          {primary}
          {more}
        </div>
        {why && (
          <p className="text-caption text-subtle" data-review-closing-why>
            {why}
          </p>
        )}
        {next && <p className="text-caption text-faint" data-review-closing-next>{next}</p>}
      </div>
    </div>
  );
}

// MoreButton is the ▾ beside the primary, for the rest.
export function MoreButton(props: { label?: string } & React.ComponentProps<'button'>) {
  const t = useT();
  const { label, ...rest } = props;
  return (
    <Button size="sm" variant="secondary" className="h-9" {...rest} data-review-more>
      {label ?? t('review.more')}
      <ChevronDown />
    </Button>
  );
}

// Drawer is Details: today's case, the rail and its stages, from the right
// over the dimmed card (a sheet from the bottom on a phone), the card left
// where it was. D or Esc closes it.
export function Drawer({ onClose, narrow, children, footer }: { onClose: () => void; narrow: boolean; children: ReactNode; footer?: ReactNode }) {
  const t = useT();
  return (
    <div className="absolute inset-0 z-20 flex" data-review-details>
      <button type="button" aria-label={t('common.close')} className="absolute inset-0 cursor-default bg-scrim" onClick={onClose} tabIndex={-1} />
      <div
        role="dialog"
        aria-label={t('review.deck.details')}
        className={cn('relative ml-auto flex min-h-0 flex-col overflow-hidden border-line-strong bg-chat shadow-modal', narrow ? 'mt-auto h-[88%] w-full animate-sheet-up rounded-t-2xl border-t' : 'h-full w-[min(1120px,92%)] animate-fade-in border-l')}
      >
        <div className="flex shrink-0 items-center gap-2 border-b border-line-faint px-4 py-2">
          <h2 className="flex-1 text-heading font-semibold text-title">{t('review.deck.details')}</h2>
          <Button size="sm" variant="ghost" onClick={onClose} data-review-details-close>
            {t('common.close')}
            <Hint k="Esc" />
          </Button>
        </div>
        <div className="flex min-h-0 flex-1">{children}</div>
        {footer && <div className="flex shrink-0 flex-wrap items-center gap-1 border-t border-line-faint px-3 py-2">{footer}</div>}
      </div>
    </div>
  );
}

const deckKeyLabels: Record<DeckAction, MessageKey> = {
  yes: 'review.deck.key.yes',
  no: 'review.deck.key.no',
  previous: 'review.deck.key.move',
  next: 'review.deck.key.move',
  before: 'review.deck.key.before',
  proof: 'review.deck.key.proof',
  play: 'review.deck.key.play',
  try: 'review.deck.key.try',
  details: 'review.deck.key.details',
  undo: 'review.deck.key.undo',
  primary: 'review.deck.key.primary',
  later: 'review.deck.key.later',
  help: 'review.key.help',
};

// DeckKeys is the ? overlay: every key the deck takes. It holds focus while
// it's open, and ?, Esc or a click outside it closes it.
export function DeckKeys({ onClose }: { onClose: () => void }) {
  const t = useT();
  const close = useRef<HTMLButtonElement>(null);
  useEffect(() => close.current?.focus(), []);
  return (
    <div className="absolute inset-0 z-30 flex items-center justify-center bg-scrim p-6" onClick={onClose} data-review-keys-help>
      <div role="dialog" aria-modal aria-labelledby="review-keys-title" className="grid w-full max-w-md gap-4 rounded-2xl border border-line-strong bg-modal p-5 shadow-modal" onClick={(e) => e.stopPropagation()}>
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
          {deckKeys.map((k) => (
            <li key={k.action} className="flex items-center gap-3">
              <span className="flex w-28 shrink-0 justify-end gap-1">
                {k.keys.map((key) => (
                  <Kbd key={key}>{key}</Kbd>
                ))}
              </span>
              <span className="text-secondary">{t(deckKeyLabels[k.action])}</span>
            </li>
          ))}
          <li className="flex items-center gap-3">
            <span className="flex w-28 shrink-0 justify-end gap-1">
              <Kbd>Esc</Kbd>
            </span>
            <span className="text-secondary">{t('review.key.close')}</span>
          </li>
        </ul>
        <p className="text-caption text-subtle">{t('review.keys.typing')}</p>
      </div>
    </div>
  );
}

// Banner is a line across the top of the first card: round two, or why
// there's nothing to mark on a phone.
export function Banner({ icon: Icon, children }: { icon?: LucideIcon; children: ReactNode }) {
  return (
    <div className="mx-auto mt-3 flex w-[min(56rem,calc(100%-2.5rem))] items-start gap-2 rounded-lg bg-brand-500/10 px-3 py-2 text-ui text-secondary" data-review-banner>
      {Icon && <Icon className="mt-0.5 size-4 shrink-0 text-brand-300" />}
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
    </div>
  );
}
