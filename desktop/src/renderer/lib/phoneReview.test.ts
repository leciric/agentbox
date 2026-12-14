// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { hasChangesPane, phoneDecides, type PhoneReview } from './phoneReview.ts';

test('a phone decides what its scopes let it', () => {
  assert.deepEqual(phoneDecides(['read']), { verdicts: false, merge: false });
  assert.deepEqual(phoneDecides(['read', 'chat', 'answer']), { verdicts: true, merge: false });
  assert.deepEqual(phoneDecides(['read', 'merge']), { verdicts: false, merge: true });
  assert.deepEqual(phoneDecides(['read', 'chat', 'answer', 'merge']), { verdicts: true, merge: true });
  assert.deepEqual(phoneDecides(undefined), { verdicts: false, merge: false });
});

test("the phone's review shows Changes only with a pull request to read", () => {
  const phone: PhoneReview = { verdicts: true, merge: true, files: () => null };
  const pr = { number: 7, title: 'x', state: 'open', checks: 'passing', url: '' } as T.PullRequest;
  assert.equal(hasChangesPane(phone, pr), true);
  assert.equal(hasChangesPane(phone, undefined), false);
  // The desktop reads the worktree's diff without one.
  assert.equal(hasChangesPane(null, undefined), true);
  assert.equal(hasChangesPane(null, pr), true);
});
