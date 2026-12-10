// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { checksOf, deckOf, deckShortcut, idOf, markOf, noteBody, primaryOf, reasonFor, riskOf, tallyOf } from './reviewDeck.ts';

const claim = (id: string, status: string, more: Partial<T.CaseClaim> = {}): T.CaseClaim => ({ id, text: `claim ${id}`, kind: 'visual', status, by: 'agent', ...more });

test('cards go by need: disputes, shown, said, gaps, what no claim explains, then the fold', () => {
  const cards = deckOf({
    case: { claims: [claim('a', 'checked'), claim('b', 'shown'), claim('c', 'said'), claim('d', 'failed'), claim('e', 'checked')], gaps: ['pt-BR'], unlinked: ['desktop/src/lib/zoom.ts', 'go.mod'] },
    adversarial: { verdict: 'concerns', findings: [{ severity: 'medium', summary: 'labels clip at 800' }], checks: [{ severity: 'high', summary: 'a test was deleted', file: 'x_test.go' }], round: 1, route: '', finish: '' },
  });
  assert.deepEqual(
    cards.map((c) => c.kind + (c.claim ? `:${c.claim.id}` : '')),
    ['claim:d', 'finding', 'claim:b', 'claim:c', 'gap', 'risk', 'finding', 'unclaimed', 'checked'],
  );
  assert.equal(cards.find((c) => c.kind === 'risk')?.risk, 'deps');
  assert.equal(cards.find((c) => c.kind === 'unclaimed')?.text, 'desktop/src/lib/zoom.ts');
  assert.deepEqual(cards.at(-1)?.claims?.map((c) => c.id), ['a', 'e']);
});

test('agreement is silence: an adversarial OK adds no card, one checked claim is no fold', () => {
  const cards = deckOf({ case: { claims: [claim('a', 'checked'), claim('b', 'shown')] }, adversarial: { verdict: 'ok', findings: [{ severity: 'low', summary: 'nit' }], round: 1, route: '', finish: '' } });
  assert.deepEqual(cards.map((c) => c.kind), ['claim', 'claim']);
});

test('the fold opens into its claims, and carried claims are no cards', () => {
  const claims = [claim('a', 'checked'), claim('b', 'checked'), claim('c', 'shown', { carried: true, mark: 'y' })];
  assert.deepEqual(deckOf({ case: { claims }, openFold: true }).map((c) => c.id), ['a', 'b']);
  assert.deepEqual(deckOf({ case: { claims } }).map((c) => c.id), ['checked']);
});

test('20 claims, 15 of them checked, are 5 cards and a fold', () => {
  const claims = Array.from({ length: 20 }, (_, i) => claim(`c${i}`, i < 15 ? 'checked' : 'shown'));
  const cards = deckOf({ case: { claims } });
  assert.equal(cards.length, 6);
  assert.equal(cards.at(-1)?.claims?.length, 15);
});

test('no claims: the media is a card when there is any, else nothing to walk', () => {
  assert.deepEqual(deckOf({ case: { claims: [] }, media: true }).map((c) => c.kind), ['media']);
  assert.deepEqual(deckOf({ case: { claims: [] } }), []);
  assert.deepEqual(deckOf({}), []);
});

test('several files no claim explains are one card; risky ones are their own', () => {
  const cards = deckOf({ case: { claims: [], unlinked: ['a.ts', 'b.ts', '.github/workflows/ci.yml', 'internal/state/migrations/0042.sql', 'hub/internal/auth/entra.go'] } });
  assert.deepEqual(
    cards.map((c) => [c.kind, c.risk ?? c.files?.length]),
    [
      ['risk', 'ci'],
      ['risk', 'migration'],
      ['risk', 'auth'],
      ['unclaimed', 2],
    ],
  );
  assert.equal(cards.at(-1)?.text, '');
});

test('risky paths are found by rule, and design tokens or sessions are not secrets', () => {
  assert.equal(riskOf('go.sum'), 'deps');
  assert.equal(riskOf('desktop/package.json'), 'deps');
  assert.equal(riskOf('.env.local'), 'auth');
  assert.equal(riskOf('internal/secrets/store.go'), 'auth');
  assert.equal(riskOf('desktop/src/renderer/tokens.css'), undefined);
  assert.equal(riskOf('desktop/src/renderer/components/chat/SessionHeader.tsx'), undefined);
  assert.equal(riskOf('desktop/src/renderer/components/ReviewDeck.tsx'), undefined);
});

test('a card ID is short and stable', () => {
  assert.equal(idOf('gap', 'pt-BR'), idOf('gap', 'pt-BR'));
  assert.notEqual(idOf('gap', 'pt-BR'), idOf('gap', 'en-US'));
  assert.ok(idOf('file', 'x'.repeat(500)).length < 64);
});

test('marks: a claim’s is the daemon’s, the fold’s is all of its claims’, a machine card’s is local or its note', () => {
  const [d] = deckOf({ case: { claims: [claim('a', 'shown', { mark: 'n' })] } });
  assert.equal(markOf(d, {}, new Set()), 'n');
  const [fold] = deckOf({ case: { claims: [claim('a', 'checked', { mark: 'y' }), claim('b', 'checked')] } });
  assert.equal(markOf(fold, {}, new Set()), undefined);
  assert.equal(markOf({ ...fold, claims: fold.claims!.map((c) => ({ ...c, mark: 'y' })) }, {}, new Set()), 'y');
  const [gap] = deckOf({ case: { claims: [], gaps: ['pt-BR'] } });
  assert.equal(markOf(gap, {}, new Set()), undefined);
  assert.equal(markOf(gap, { [gap.id]: 'y' }, new Set()), 'y');
  assert.equal(markOf(gap, { [gap.id]: 'y' }, new Set([gap.id])), 'n');
});

test('the closing card’s one primary', () => {
  const open = { prOpen: true, whenGreen: true };
  assert.equal(primaryOf(0, tallyOf([]), 'pass', open), 'ask');
  assert.equal(primaryOf(2, tallyOf(['y', undefined]), 'pass', open), 'first');
  assert.equal(tallyOf(['y', undefined, 'n']).first, 1);
  assert.equal(primaryOf(2, tallyOf(['y', 'n']), 'pass', open), 'sendBack');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'fail', open), 'sendBack');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'run', open), 'green');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'run', { ...open, whenGreen: false }), 'merge');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'pass', open), 'merge');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'pass', { ...open, drafts: 1 }), 'sendBack');
  assert.equal(primaryOf(2, tallyOf(['y', 'y']), 'pass', { prOpen: false, whenGreen: false }), 'approve');
});

test('the checks are one badge: what failed first, else running, else passed', () => {
  const run = (name: string, status: string, conclusion?: string): T.PullCheck => ({ name, status, conclusion }) as T.PullCheck;
  assert.deepEqual(checksOf({}), { state: 'none', failed: undefined, passed: 0, total: 0 });
  assert.deepEqual(checksOf({ runs: [run('a', 'completed', 'success'), run('b', 'completed', 'failure'), run('c', 'completed', 'skipped')] }), { state: 'fail', failed: 'ci', passed: 1, total: 2 });
  assert.equal(checksOf({ runs: [run('a', 'in_progress')], tests: { passed: 3, failed: 0, skipped: 0 } }).state, 'run');
  assert.deepEqual(checksOf({ prChecks: 'passing', tests: { passed: 3, failed: 1, skipped: 0 } }), { state: 'fail', failed: 'tests', passed: 1, total: 2 });
  const finish = { verdict: 'pass', round: 1, finish: '' } as T.AgentReview;
  assert.deepEqual(checksOf({ prChecks: 'passing', finish }), { state: 'pass', failed: undefined, passed: 2, total: 2 });
});

test('N starts on the reason the card asks for', () => {
  assert.equal(reasonFor({ kind: 'gap' }), 'more');
  assert.equal(reasonFor({ kind: 'unclaimed' }), 'more');
  assert.equal(reasonFor({ kind: 'claim', claim: claim('a', 'said') }), 'more');
  assert.equal(reasonFor({ kind: 'claim', claim: claim('a', 'shown') }), 'wrong');
  assert.equal(noteBody('It doesn’t hold', '  '), 'It doesn’t hold');
  assert.equal(noteBody('It doesn’t hold', 'pt-BR clips'), 'It doesn’t hold: pt-BR clips');
});

test('one key per verdict, none with a modifier', () => {
  assert.equal(deckShortcut({ key: 'y' }), 'yes');
  assert.equal(deckShortcut({ key: 'N' }), 'no');
  assert.equal(deckShortcut({ key: 'ArrowLeft' }), 'previous');
  assert.equal(deckShortcut({ key: 'ArrowRight' }), 'next');
  assert.equal(deckShortcut({ key: '3' }), 'proof');
  assert.equal(deckShortcut({ key: 'Enter' }), 'primary');
  assert.equal(deckShortcut({ key: 'y', metaKey: true }), null);
  assert.equal(deckShortcut({ key: 'm' }), null);
});
