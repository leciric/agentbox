// The claim deck (components/ReviewDeck.tsx): the review as one card at a
// time, each a question only the user can answer, Y it holds, N it doesn't.
// The agent's claims are the cards it chose; the machines add the cards for
// what it didn't say: what was asked and nothing shows (Not shown), files no
// claim explains and risky paths (Not claimed), the diff check's findings and
// the adversarial review's disputes. Where the machines agree there's no
// question: claims a test or the reviewer checked fold into one card a single
// Y accepts, and CI, the tests, the finish and adversarial reviews are one
// badge. A closing card holds the marks and the one verdict they point to.
// Everything here is worked out from the case the client already reads
// (api.ReviewCase, the marks against the finish, the notes and round two):
// no daemon change.
import type * as T from '../../shared/api';
import { adversarialTone, ciCounts, finishTone, type Tone } from './reviewCase.ts';

// A card's kind: a claim of the agent's (or the reviewer's), the fold of the
// claims machines checked, something asked for that nothing shows (a gap),
// files no claim explains, a risky path no claim explains, a finding of the
// diff check or of the adversarial review, or, for work with no claims at
// all, what its media shows.
export type CardKind = 'claim' | 'checked' | 'gap' | 'unclaimed' | 'risk' | 'finding' | 'media';

export interface DeckCard {
  // id is the claim's for a claim; for the rest it's made from what the card
  // is about (gap:…, file:…), so a note on it (a claim note, with this ID)
  // finds its card again in round two.
  id: string;
  kind: CardKind;
  // text is the question, as the card's title says it.
  text: string;
  claim?: T.CaseClaim;
  // claims are the fold's.
  claims?: T.CaseClaim[];
  files?: string[];
  risk?: Risk;
  finding?: T.AdversarialFinding;
  // check is a finding of the diff check (a fact), not the reviewer's.
  check?: boolean;
}

// A risky path is one whose change matters beyond the task, by rule (not a
// model): a migration, CI, dependencies, or auth and secrets.
export type Risk = 'migration' | 'ci' | 'deps' | 'auth';

const riskRules: [Risk, RegExp][] = [
  ['migration', /(^|\/)(migrations?|migrate)(\/|\.|$)|internal\/state\/state\.go$|\.sql$/i],
  ['ci', /(^|\/)\.github\/|(^|\/)\.gitlab-ci\.yml$|(^|\/)Jenkinsfile$|(^|\/)\.circleci\//i],
  ['deps', /(^|\/)(go\.mod|go\.sum|package\.json|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|Cargo\.toml|Cargo\.lock|requirements[^/]*\.txt|pyproject\.toml|Gemfile(\.lock)?|mise\.toml)$/i],
  ['auth', /(^|\/)(auth|oauth|secrets?|credentials?)(\/|\.|_|$)|(^|\/)[^/]*(secret|credential|password|keychain)[^/]*$|(^|\/)\.env(\.|$)/i],
];

// riskOf is why a changed path is risky, if it is.
export function riskOf(path: string): Risk | undefined {
  return riskRules.find(([, re]) => re.test(path))?.[0];
}

// idOf makes a card's ID from what it's about: short and stable, as a claim
// note's claim must be (64 bytes at most, internal/daemon/reviewnotes.go).
export function idOf(prefix: string, text: string): string {
  let h = 5381;
  for (let i = 0; i < text.length; i++) h = ((h << 5) + h + text.charCodeAt(i)) >>> 0;
  return `${prefix}:${h.toString(36)}`;
}

export interface DeckInput {
  case?: Pick<T.ReviewCase, 'claims' | 'gaps' | 'unlinked'>;
  adversarial?: T.AdversarialReview;
  // media is whether there's proof to look at outside the claims: with no
  // claims, it's a card of its own.
  media?: boolean;
  // openFold is the fold opened (N on it): its claims are cards of their own.
  openFold?: boolean;
}

// foldMin is how many checked claims make a fold; one is just a card.
const foldMin = 2;

// deckOf is the cards in the order they need you: disputes first (a claim
// found untrue, then what the adversarial review disputes), then the claims
// only shown, then the claims only said, then what was asked and nothing
// shows, then what no claim explains (risky paths first, the diff check's
// findings with them), then the fold of what the machines checked. Claims
// carried from round one (marked right, untouched since) aren't cards: they
// show as kept dots.
export function deckOf(input: DeckInput): DeckCard[] {
  const claims = (input.case?.claims ?? []).filter((c) => !c.carried);
  const claim = (c: T.CaseClaim): DeckCard => ({ id: c.id, kind: 'claim', text: c.text, claim: c });
  const by = (status: string) => claims.filter((c) => c.status === status).map(claim);
  const others = claims.filter((c) => !['failed', 'shown', 'said', 'checked'].includes(c.status)).map(claim);
  const checked = claims.filter((c) => c.status === 'checked');
  const adv = input.adversarial;
  const disputes: DeckCard[] =
    adv && (adv.verdict === 'concerns' || adv.verdict === 'fail') ? (adv.findings ?? []).map((f) => ({ id: idOf('finding', `${f.file ?? ''}:${f.summary}`), kind: 'finding', text: f.summary, finding: f, files: f.file ? [f.file] : undefined })) : [];
  const checks: DeckCard[] = (adv?.checks ?? []).map((f) => ({ id: idOf('check', `${f.file ?? ''}:${f.summary}`), kind: 'finding', text: f.summary, finding: f, check: true, files: f.file ? [f.file] : undefined }));
  const gaps: DeckCard[] = (input.case?.gaps ?? []).map((g) => ({ id: idOf('gap', g), kind: 'gap', text: g }));
  const unlinked = input.case?.unlinked ?? [];
  const risky: DeckCard[] = unlinked.filter((f) => riskOf(f)).map((f) => ({ id: idOf('file', f), kind: 'risk', text: f, files: [f], risk: riskOf(f) }));
  const plain = unlinked.filter((f) => !riskOf(f));
  const unclaimed: DeckCard[] = plain.length ? [{ id: idOf('file', plain.join('\n')), kind: 'unclaimed', text: plain.length === 1 ? plain[0] : '', files: plain }] : [];
  const fold: DeckCard[] = checked.length >= foldMin && !input.openFold ? [{ id: 'checked', kind: 'checked', text: '', claims: checked }] : checked.map(claim);
  const media: DeckCard[] = !claims.length && !(input.case?.claims ?? []).length && input.media ? [{ id: 'media', kind: 'media', text: '' }] : [];
  return [...by('failed'), ...disputes, ...by('shown'), ...others, ...by('said'), ...media, ...gaps, ...risky, ...checks, ...unclaimed, ...fold];
}

// A mark is Y (it holds), N (it doesn't), or none yet.
export type Mark = 'y' | 'n' | undefined;

// markOf is a card's mark: a claim's is the daemon's, kept against the
// finish; the fold's is Y when every claim in it is; a machine's card's is
// the review's own (local), N too when a note on it waits to go back.
export function markOf(card: DeckCard, local: Readonly<Record<string, 'y' | 'n'>>, noted: ReadonlySet<string>): Mark {
  if (card.kind === 'claim') return card.claim?.mark === 'y' ? 'y' : card.claim?.mark === 'n' ? 'n' : undefined;
  if (card.kind === 'checked') return card.claims?.length && card.claims.every((c) => c.mark === 'y') ? 'y' : card.claims?.some((c) => c.mark === 'n') ? 'n' : undefined;
  if (noted.has(card.id)) return 'n';
  return local[card.id];
}

// The verdict the closing card offers, one primary: ask for proof when
// there's nothing to walk; go to the first card not marked while there is
// one; Send back with an N or a failing check; Merge when green while the
// checks run (where it's on); else Merge, or Approve where there's no open
// pull request to merge.
export type Primary = 'ask' | 'first' | 'sendBack' | 'green' | 'merge' | 'approve';

export interface Tally {
  held: number;
  wrong: number;
  unmarked: number;
  // first is the first card not marked, by its place in the deck.
  first: number;
}

export function tallyOf(marks: readonly Mark[]): Tally {
  return { held: marks.filter((m) => m === 'y').length, wrong: marks.filter((m) => m === 'n').length, unmarked: marks.filter((m) => !m).length, first: marks.findIndex((m) => !m) };
}

export function primaryOf(cards: number, tally: Tally, checks: ChecksState, opts: { prOpen: boolean; whenGreen: boolean; drafts?: number }): Primary {
  if (!cards) return 'ask';
  if (tally.unmarked) return 'first';
  if (tally.wrong || checks === 'fail' || (opts.drafts ?? 0) > 0) return 'sendBack';
  if (!opts.prOpen) return 'approve';
  if (checks === 'run' && opts.whenGreen) return 'green';
  return 'merge';
}

// The checks, as one badge: what failed first, then still running, then
// all passed; none when no check ran.
export type ChecksState = 'fail' | 'run' | 'pass' | 'none';

export interface Checks {
  state: ChecksState;
  // failed names what failed first: CI, the tests the agent kept, or a
  // review.
  failed?: 'ci' | 'tests' | 'finish' | 'adversarial';
  passed: number;
  total: number;
}

export function checksOf(input: { runs?: readonly T.PullCheck[]; prChecks?: string; tests?: T.TestCounts; finish?: T.AgentReview; adversarial?: T.AdversarialReview }): Checks {
  let passed = 0;
  let total = 0;
  let running = 0;
  let failed: Checks['failed'];
  const fail = (what: NonNullable<Checks['failed']>) => (failed ??= what);
  if (input.runs?.length) {
    const c = ciCounts(input.runs);
    passed += c.passed;
    total += input.runs.length - c.skipped;
    running += c.running;
    if (c.failed) fail('ci');
  } else if (input.prChecks === 'failing' || input.prChecks === 'pending' || input.prChecks === 'passing') {
    total++;
    if (input.prChecks === 'failing') fail('ci');
    else if (input.prChecks === 'pending') running++;
    else passed++;
  }
  if (input.tests && input.tests.passed + input.tests.failed > 0) {
    total++;
    if (input.tests.failed) fail('tests');
    else passed++;
  }
  const review = (tone: Tone, what: 'finish' | 'adversarial') => {
    if (tone === 'none') return;
    total++;
    if (tone === 'bad') fail(what);
    else passed++;
  };
  if (input.finish) review(finishTone(input.finish), 'finish');
  if (input.adversarial) review(adversarialTone(input.adversarial), 'adversarial');
  const state: ChecksState = failed ? 'fail' : running ? 'run' : total ? 'pass' : 'none';
  return { state, failed, passed, total };
}

// What N asks for, its reason: it doesn't hold, show me more (ask for
// proof), or not what I asked. A card's kind picks the one it starts on:
// Show me more where nothing shows it, Explain or revert (the same reason,
// said for a file) where no claim explains it.
export type Reason = 'wrong' | 'more' | 'notAsked';
export const reasons: readonly Reason[] = ['wrong', 'more', 'notAsked'];

export function reasonFor(card: Pick<DeckCard, 'kind' | 'claim'>): Reason {
  if (card.kind === 'gap' || card.kind === 'unclaimed' || card.kind === 'risk' || card.kind === 'checked') return 'more';
  if (card.kind === 'claim' && card.claim?.status === 'said') return 'more';
  return 'wrong';
}

// The deck's keys: one per verdict, as Linear's triage and Percy's are.
// None fires while typing, nor with Ctrl, Alt or ⌘ held (ReviewDeck).
export type DeckAction = 'yes' | 'no' | 'previous' | 'next' | 'before' | 'proof' | 'try' | 'details' | 'undo' | 'primary' | 'later' | 'help' | 'play';

export const deckKeys: readonly { keys: readonly string[]; match?: readonly string[]; action: DeckAction }[] = [
  { keys: ['Y'], action: 'yes' },
  { keys: ['N'], action: 'no' },
  { keys: ['←', '→'], match: ['ArrowRight'], action: 'next' },
  { keys: ['B'], action: 'before' },
  { keys: ['1–9'], match: ['1', '2', '3', '4', '5', '6', '7', '8', '9'], action: 'proof' },
  { keys: ['Space'], match: [' '], action: 'play' },
  { keys: ['T'], action: 'try' },
  { keys: ['D'], action: 'details' },
  { keys: ['Z'], action: 'undo' },
  { keys: ['Enter'], action: 'primary' },
  { keys: ['L'], action: 'later' },
  { keys: ['?'], action: 'help' },
];

const byKey = new Map(deckKeys.flatMap((k) => (k.match ?? k.keys).map((key) => [key.toLowerCase(), k.action] as const)));

// deckShortcut is the action a key press stands for in the deck, or null.
// Shift is allowed: ? is Shift+/ on most layouts. ← is previous, → next.
export function deckShortcut(e: { key: string; ctrlKey?: boolean; altKey?: boolean; metaKey?: boolean }): DeckAction | null {
  if (e.ctrlKey || e.altKey || e.metaKey) return null;
  if (e.key === 'ArrowLeft') return 'previous';
  return byKey.get(e.key.toLowerCase()) ?? null;
}

// holdMs is how long B is held before letting go goes back: a tap
// switches, a hold peeks.
export const holdMs = 350;

// dotsCompact is the most cards shown as dots; past it, a segmented bar.
export const dotsMax = 12;

// noteBody is what an N says to the agent: the reason, then what the user
// wrote, if anything.
export function noteBody(reason: string, text: string): string {
  const said = text.trim();
  return said ? `${reason}: ${said}` : reason;
}
