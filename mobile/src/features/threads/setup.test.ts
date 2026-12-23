import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { base64Bytes, fit, maxImageBytes, maxImages, room, uploads, type PendingImage } from './attachments.ts';
import { pickers, planning, runnerChoices, setupText, valueName } from './setup.ts';

const option = (id: string, category: string, value: string, choices: [string, string][]): T.ChatOption => ({
  id,
  name: id,
  category,
  type: 'select',
  value,
  choices: choices.map(([v, name]) => ({ value: v, name })),
});
const session = (options: T.ChatOption[]): T.ChatSession => ({ state: 'ready', tool: 'claude', options, commands: [] });

test('the pickers are the session’s model, context window and effort menus', () => {
  const model = option('model', 'model', 'default', [['default', 'Default (recommended)'], ['opus', 'Opus']]);
  const effort = option('effort', 'thought_level', 'high', [['low', 'Low'], ['high', 'High']]);
  const mode = option('mode', 'mode', 'default', [['default', 'Ask']]);
  const p = pickers(session([mode, model, effort]));
  assert.equal(p.model, model);
  assert.equal(p.effort, effort);
  assert.equal(p.contextWindow, undefined);
  assert.deepEqual(pickers(undefined), { model: undefined, contextWindow: undefined, effort: undefined, plan: undefined });
  assert.equal(setupText('claude', p), 'Claude Code · Default');
  const window = option('cw', 'context_window', '1m', [['200k', '200k'], ['1m', '1M']]);
  assert.equal(setupText('codex', { model: { ...model, value: 'opus' }, contextWindow: window }), 'Codex · Opus · 1M');
  // A model the tool no longer offers reads as its value, not the default.
  assert.equal(valueName({ ...model, value: 'sonnet-3' }), 'sonnet-3');
});

test('a lead’s runner rows: one per account, the current one marked, a tool not signed in kept', () => {
  const runners: T.LeadRunners = {
    tool: 'claude',
    account: 'work',
    runners: [
      { tool: 'claude', name: 'Claude Code', ready: true, installed: true, accounts: [{ name: 'work' }, { name: 'home' }] as T.LeadAccount[] },
      { tool: 'codex', name: 'Codex', ready: false, installed: true, reason: 'no login' },
      { tool: 'opencode', name: 'OpenCode', ready: true, installed: false },
    ],
  };
  const rows = runnerChoices(runners);
  assert.deepEqual(
    rows.map((r) => [r.tool, r.account, r.current, r.ready]),
    [
      ['claude', 'work', true, true],
      ['claude', 'home', false, true],
      ['codex', '', false, false],
      ['opencode', '', false, true],
    ],
  );
  assert.match(rows[2].note ?? '', /Codex/);
  assert.ok(rows[3].note);
  // A tool the agent's machine hasn't says so, rather than how to sign in.
  const missing = runnerChoices({ ...runners, runners: [{ tool: 'codex', name: 'Codex', ready: false, installed: false, missing: true }] });
  assert.match(missing[0].note ?? '', /machine/);
  assert.deepEqual(runnerChoices({ tool: 'claude' } as T.LeadRunners), []);
  // A switch waiting for the next message is what's marked.
  assert.deepEqual(
    runnerChoices({ ...runners, nextTool: 'opencode' }).filter((r) => r.current).map((r) => r.tool),
    ['opencode'],
  );
});

const pending = (n: number, mimeType = 'image/jpeg'): PendingImage[] =>
  Array.from({ length: n }, (_, i) => ({ key: `k${i}`, mimeType, data: 'aGk=', size: 2, width: 1, height: 1 }));

test('attached pictures go as images, or as files to a tool that can’t read them', () => {
  assert.deepEqual(uploads([], true), {});
  assert.deepEqual(uploads(pending(1), true), { images: [{ mimeType: 'image/jpeg', data: 'aGk=', name: undefined }] });
  assert.deepEqual(uploads(pending(2, 'image/png'), false), {
    files: [
      { mimeType: 'image/png', data: 'aGk=', name: 'image-1.png' },
      { mimeType: 'image/png', data: 'aGk=', name: 'image-2.png' },
    ],
  });
  assert.equal(room(pending(3)), maxImages - 3);
  assert.equal(room(pending(maxImages + 1)), 0);
});

test('sizes: base64 decoded, and pictures scaled to fit', () => {
  assert.equal(base64Bytes('aGk='), 2);
  assert.equal(base64Bytes('aGVsbG8='), 5);
  assert.equal(base64Bytes('aGVsbG8h'), 6);
  // 5 MiB of base64 is the cap.
  assert.equal(Math.ceil(maxImageBytes / 3) * 4, 5 << 20);
  assert.equal(fit(1000, 800, 2048), undefined);
  assert.deepEqual(fit(4032, 3024, 2048), { width: 2048, height: 1536 });
  assert.deepEqual(fit(3024, 4032, 1024), { width: 768, height: 1024 });
});

test('plan mode is the session’s own toggle, and off for a tool that has none', () => {
  const on = (value: string, type = 'boolean') => pickers({ options: [{ id: 'plan', name: 'Plan', category: '', type, value, choices: [] }] } as unknown as T.ChatSession);
  assert.equal(planning(on('true')), true);
  assert.equal(planning(on('false')), false);
  assert.ok(on('false').plan);
  assert.equal(on('plan', 'select').plan, undefined);
  assert.equal(planning(pickers(undefined)), false);
});
