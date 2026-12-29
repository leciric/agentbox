// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { applyPatch, effectiveDefault, isAllowed, throughProfile, togglePatch } from './accountMatrix.ts';

const project = (p: Partial<T.Project>): T.Project =>
  ({ name: 'pawly', claudeAccount: '', claudeAccounts: [], codexAccount: '', cursorAccount: '', geminiAccount: '', copilotAccount: '', openCodeAccounts: {}, allowedAccounts: {}, ...p }) as T.Project;
const accounts = [
  { name: 'default', default: true },
  { name: 'work', default: false },
  { name: 'home', default: false },
];

test('a project with no list allows every account, and defaults to the machine default', () => {
  const p = project({});
  assert.ok(isAllowed(p, 'codex', 'home'));
  assert.equal(effectiveDefault(p, 'codex', accounts), 'default');
});

test('taking one away stores the rest; allowing it again stores no list', () => {
  const p = project({});
  assert.deepEqual(togglePatch(p, 'codex', accounts, 'default'), { allowedAccounts: { codex: ['work', 'home'] } });
  const limited = project({ allowedAccounts: { codex: ['work', 'home'] } });
  assert.equal(effectiveDefault(limited, 'codex', accounts), 'work');
  assert.deepEqual(togglePatch(limited, 'codex', accounts, 'default'), { allowedAccounts: { codex: [] } });
});

test('the last account allowed stays', () => {
  const p = project({ allowedAccounts: { cursor: ['work'] } });
  assert.equal(togglePatch(p, 'cursor', accounts, 'work'), null);
});

test("taking away the project's default moves it to the first left", () => {
  const p = project({ claudeAccount: 'work', allowedAccounts: { claude: ['work', 'home'] } });
  assert.deepEqual(togglePatch(p, 'claude', accounts, 'work'), { allowedAccounts: { claude: ['home'] }, claudeAccount: 'home' });
  const o = project({ openCodeAccounts: { anthropic: 'home' } });
  assert.deepEqual(togglePatch(o, 'opencode/anthropic', accounts, 'home'), {
    allowedAccounts: { 'opencode/anthropic': ['default', 'work'] },
    openCodeAccounts: { anthropic: 'default' },
  });
});

test('applyPatch shows a tick and a star before the daemon answers', () => {
  const p = project({ codexAccount: 'work', allowedAccounts: { codex: ['work', 'home'], claude: ['a'] }, claudeAccounts: ['a'] });
  const untick = togglePatch(p, 'codex', accounts, 'work');
  assert.ok(untick);
  const next = applyPatch(p, untick);
  assert.deepEqual(next.allowedAccounts.codex, ['home']);
  assert.equal(next.codexAccount, 'home');
  // Every account ticked is no list at all, and Claude Code's mirror follows.
  const all = applyPatch(next, { allowedAccounts: { codex: [], claude: [] } });
  assert.equal(all.allowedAccounts.codex, undefined);
  assert.deepEqual(all.claudeAccounts, []);
  // The original is left alone, for rolling back.
  assert.deepEqual(p.allowedAccounts.codex, ['work', 'home']);
  const oc = applyPatch(p, { openCodeAccounts: { anthropic: 'team' } });
  assert.deepEqual(oc.openCodeAccounts, { anthropic: 'team' });
});

test('throughProfile takes the profile for every tool the project does not override', () => {
  const p = project({ codexAccount: 'solo', claudeAccount: 'mine', accountOverrides: ['codex'], allowedAccounts: { codex: ['solo'], claude: ['mine'] } });
  const profile = { id: 2, name: 'Work', default: false, claudeAccount: 'work', codexAccount: 'team', cursorAccount: '', geminiAccount: '', copilotAccount: '', openCodeAccounts: {}, allowedAccounts: { claude: ['work'], codex: ['team'] }, places: { allComputers: false, allowed: ['local', 'pool:eu'], default: 'pool:eu' }, projects: [] } as T.AccountProfile;
  p.places = { allComputers: true, allowed: [], default: 'local', ownAllowed: false, ownDefault: true };
  const q = throughProfile(p, profile);
  assert.deepEqual(q.places, { allComputers: false, allowed: ['local', 'pool:eu'], default: 'local', ownAllowed: false, ownDefault: true, problem: undefined });
  assert.equal(q.accountProfileName, 'Work');
  assert.equal(q.claudeAccount, 'work');
  assert.deepEqual(q.claudeAccounts, ['work']);
  assert.equal(q.codexAccount, 'solo');
  assert.deepEqual(q.allowedAccounts.codex, ['solo']);
});
