// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { accountUsage, noLimits, pickMeter, projectLimits } from './usageMeter.ts';

const reading = (account: string, isDefault = false): T.ClaudeLimit => ({
  account,
  default: isDefault,
  at: '2026-09-25T10:00:00Z',
  status: 'allowed',
  windows: [{ name: 'five_hour', label: '5-hour', utilization: 0.4, resetsAt: '2099-01-01T00:00:00Z' }],
});
const limits = [reading('personal', true), reading('work')];
const project = (claudeAccount: string) => ({ name: 'agentbox', claudeAccount }) as T.Project;
const agent = (ai: string, claudeAccount = '') => ({ name: 'agent-07', title: '', ai, claudeAccount }) as T.Agent;

test('Home shows the default account', () => {
  const pick = pickMeter({ limits });
  assert.equal(pick.reading?.account, 'personal');
  assert.equal(pick.whose, "the machine's default account");
});

test("a project shows its own account, else the default", () => {
  assert.equal(pickMeter({ limits, project: project('work') }).reading?.account, 'work');
  assert.equal(pickMeter({ limits, project: project('work') }).whose, "agentbox's account");
  assert.equal(pickMeter({ limits, project: project('') }).reading?.account, 'personal');
});

test('an account with no reading shows nothing, not another account', () => {
  assert.equal(pickMeter({ limits, project: project('gone') }).reading, undefined);
  assert.equal(pickMeter({ limits: [reading('work')] }).reading, undefined);
});

test("a Claude agent shows the account it holds; one with no AI tool, its project's", () => {
  assert.equal(pickMeter({ limits, project: project(''), agent: agent('claude', 'work') }).reading?.account, 'work');
  assert.equal(pickMeter({ limits, project: project('work'), agent: agent('claude') }).reading?.account, 'personal');
  assert.equal(pickMeter({ limits, project: project('work'), agent: agent('none') }).reading?.account, 'work');
});

test('OpenCode and Cursor have no reading, and the meter says so', () => {
  for (const ai of ['opencode', 'cursor']) {
    const pick = pickMeter({ limits, project: project('work'), agent: agent(ai) });
    assert.equal(pick.tool, ai);
    assert.equal(pick.reading, undefined);
    assert.equal(noLimits(ai), true);
  }
  assert.equal(noLimits('claude'), false);
  assert.equal(noLimits('codex'), false);
});

test('a Codex agent shows its Codex account, else the default one, and never a Claude reading', () => {
  const codexLimits = [{ ...reading('personal', true), tool: 'codex' }, { ...reading('work'), tool: 'codex' }];
  const codexAgent = (codexAccount: string) => ({ name: 'agent-07', title: '', ai: 'codex', codexAccount }) as T.Agent;
  assert.equal(pickMeter({ limits, codexLimits, project: project(''), agent: codexAgent('work') }).reading?.tool, 'codex');
  assert.equal(pickMeter({ limits, codexLimits, project: project(''), agent: codexAgent('work') }).reading?.account, 'work');
  assert.equal(pickMeter({ limits, codexLimits, project: project(''), agent: codexAgent('') }).reading?.account, 'personal');
  assert.equal(pickMeter({ limits, project: project(''), agent: codexAgent('work') }).reading, undefined);
});

test("a project's Tokens tab shows its own account first, then its agents', and no other", () => {
  const all = [reading('personal', true), reading('work'), reading('side')];
  const mine = (ai: string, claudeAccount = '', of = 'agentbox') => ({ project: of, ai, claudeAccount }) as T.Agent;
  const accounts = (p: T.Project, agents: T.Agent[] = []) => projectLimits({ limits: all, project: p, agents }).map((l) => l.account);
  assert.deepEqual(accounts(project('work')), ['work']);
  assert.deepEqual(accounts(project('')), ['personal']);
  assert.deepEqual(accounts(project('work'), [mine('claude', 'work'), mine('claude'), mine('codex', 'side'), mine('claude', 'side', 'other')]), ['work', 'personal']);
  assert.deepEqual(accounts(project('gone'), [mine('claude', 'side')]), ['side']);
});

test("a chat switched in its composer shows its own tool and account", () => {
  const lead = (tool: string, account = '') => ({ tool, account, runners: [] }) as T.LeadRunners;
  assert.equal(pickMeter({ limits, project: project('work'), lead: lead('claude', 'personal') }).reading?.account, 'personal');
  const codex = pickMeter({ limits, project: project('work'), lead: lead('codex') });
  assert.equal(codex.tool, 'codex');
  assert.equal(codex.reading, undefined);
  const named = pickMeter({ limits, codexLimits: [{ ...reading('work'), tool: 'codex' }], project: project(''), lead: { ...lead('codex'), toolAccounts: { codex: 'work' } } });
  assert.equal(named.reading?.account, 'work');
  assert.equal(pickMeter({ limits, lead: lead('claude', 'work') }).reading?.account, 'work');
});

test("Settings shows each account's own reading, by tool", () => {
  const codexLimits = [reading('openai')];
  const usage = (tool: string, account: string) => accountUsage({ tool, account, limits, codexLimits });
  const claudeWork = usage('claude', 'work');
  assert.equal(claudeWork.kind === 'reading' && claudeWork.reading.account, 'work');
  const codex = usage('codex', 'openai');
  assert.equal(codex.kind === 'reading' && codex.reading, codexLimits[0]);
  // A Claude account's name means nothing to Codex's readings, and back.
  assert.equal(usage('codex', 'work').kind, 'notYet');
  assert.equal(usage('claude', 'openai').kind, 'notYet');
  for (const tool of ['opencode', 'cursor', 'gemini', 'copilot']) assert.equal(usage(tool, 'work').kind, 'none');
});
