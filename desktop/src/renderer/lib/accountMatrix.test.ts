// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { effectiveDefault, isAllowed, togglePatch } from './accountMatrix.ts';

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
