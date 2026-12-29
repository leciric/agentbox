// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test, type TestContext } from 'node:test';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { api, type ChatPage } from './api.ts';
import {
  agentPermissionState,
  applyChatEvent,
  asleep,
  takesMessages,
  changedFiles,
  chatTool,
  chatKey,
  contextHint,
  currentPlan,
  entryLabel,
  formatDuration,
  formatTokens,
  isActive,
  isCredentialRequest,
  isMessage,
  isSilent,
  isWork,
  lastOwnMessage,
  retryLoad,
  retryLoadDelay,
  chatReadyRetry,
  retryChatReady,
  loadErrorMessage,
  fetchThread,
  resetChatEvents,
  forgetThread,
  lineCounts,
  liveLabel,
  loadOlder,
  loadWindowNewer,
  loadWindowOlder,
  openWindow,
  dropWindow,
  chatWindowKey,
  joinWindow,
  lastLineOf,
  applyWindowEvent,
  appendPage,
  windowSide,
  pageSize,
  pendingPermissions,
  peekThread,
  prependPage,
  timelineRows,
  toolOf,
  sessionShown,
  toolsReload,
  workSummary,
} from './chat.ts';
import { withSending, type Sending } from './sending.ts';

let seq = 0;
const item = (over: Partial<T.ChatItem>): T.ChatItem =>
  ({ id: `i${seq++}`, turn: 't1', kind: 'assistant', createdAt: '2026-01-01T00:00:00Z', updatedAt: '2026-01-01T00:00:00Z', ...over }) as T.ChatItem;

const tool = (over: Partial<T.ChatTool>): T.ChatTool => ({ callId: 'c1', title: 'a tool', kind: 'other', status: 'completed', ...over }) as T.ChatTool;

const thread = (items: T.ChatItem[], session: Partial<T.ChatSession> = {}): T.ChatThread => ({ agent: 'p/agent-01', seq: items.length, session: session as T.ChatSession, items }) as T.ChatThread;

test('chatKey is a stable query key per agent ref', () => {
  assert.deepEqual(chatKey('p/agent-01'), ['chat', 'p/agent-01']);
});

test('formatDuration moves from seconds to minutes to hours', () => {
  assert.equal(formatDuration(5), '5s');
  assert.equal(formatDuration(65), '1m 5s');
  assert.equal(formatDuration(3661), '1h 1m');
});

test('formatDuration never goes negative', () => {
  assert.equal(formatDuration(-5), '0s');
});

test('isWork is true for tools, thoughts and answered permissions only', () => {
  assert.equal(isWork(item({ kind: 'tool' })), true);
  assert.equal(isWork(item({ kind: 'thought' })), true);
  assert.equal(isWork(item({ kind: 'permission', permission: { outcome: 'allow' } as T.ChatPermission })), true);
  assert.equal(isWork(item({ kind: 'permission' })), false);
  assert.equal(isWork(item({ kind: 'assistant' })), false);
});

test('isCredentialRequest matches a request_credential tool call by name or title', () => {
  assert.equal(isCredentialRequest(item({ kind: 'tool', tool: tool({ name: 'mcp__memory__request_credential' }) })), true);
  assert.equal(isCredentialRequest(item({ kind: 'tool', tool: tool({ title: 'memory.request_credential' }) })), true);
  assert.equal(isCredentialRequest(item({ kind: 'tool', tool: tool({ name: 'read_file' }) })), false);
});

test('isSilent reflects the item\'s hidden flag', () => {
  assert.equal(isSilent(item({ hidden: true })), true);
  assert.equal(isSilent(item({})), false);
  // A finish notice naming its agents is shown, as their evidence cards.
  assert.equal(isSilent(item({ kind: 'notice', hidden: true, finished: ['api/agent-02'] })), false);
});

test('isActive is true for a streaming thought, a running tool, or a running subagent', () => {
  assert.equal(isActive(item({ kind: 'thought', streaming: true })), true);
  assert.equal(isActive(item({ kind: 'tool', tool: tool({ status: 'in_progress' }) })), true);
  assert.equal(isActive(item({ kind: 'tool', tool: tool({ status: 'completed' }) })), false);
  assert.equal(isActive(item({ kind: 'subagent', subagent: { state: 'running' } as T.ChatSubagent })), true);
  assert.equal(isActive(undefined), false);
});

test('pendingPermissions keeps only permission items without an outcome', () => {
  const answered = item({ kind: 'permission', permission: { outcome: 'allow' } as T.ChatPermission });
  const pending = item({ kind: 'permission', permission: { options: [] } as unknown as T.ChatPermission });
  const other = item({ kind: 'assistant' });
  assert.deepEqual(pendingPermissions(thread([answered, pending, other])), [pending]);
});

test('currentPlan is the last plan entry, only when it belongs to the last user turn', () => {
  const user1 = item({ kind: 'user' });
  const plan1 = item({ kind: 'plan', turn: user1.id, plan: [{ content: 'old', status: 'done' }] });
  const user2 = item({ kind: 'user' });
  assert.deepEqual(currentPlan(thread([user1, plan1, user2])), undefined);
  const plan2 = item({ kind: 'plan', turn: user2.id, plan: [{ content: 'new', status: 'pending' }] });
  assert.deepEqual(currentPlan(thread([user1, plan1, user2, plan2])), plan2.plan);
});

test('currentPlan is undefined with no plan item at all', () => {
  assert.equal(currentPlan(thread([item({ kind: 'user' })])), undefined);
});

test('toolOf finds the tool with a matching call id, the latest one', () => {
  const older = item({ kind: 'tool', tool: tool({ callId: 'x', status: 'in_progress' }) });
  const newer = item({ kind: 'tool', tool: tool({ callId: 'x', status: 'completed' }) });
  assert.equal(toolOf(thread([older, newer]), 'x'), newer.tool);
  assert.equal(toolOf(thread([older, newer]), 'missing'), undefined);
});

test('workSummary counts each kind of tool call, and files edited by path', () => {
  const items = [
    item({ kind: 'tool', tool: tool({ kind: 'execute' }) }),
    item({ kind: 'tool', tool: tool({ kind: 'read' }) }),
    item({ kind: 'tool', tool: tool({ kind: 'read' }) }),
    item({ kind: 'tool', tool: tool({ kind: 'edit', paths: ['a.ts'] }) }),
    item({ kind: 'tool', tool: tool({ kind: 'edit', paths: ['a.ts'] }) }),
  ];
  assert.equal(workSummary(items), 'Ran 1 command, edited 1 file and read 2 files');
});

test('workSummary falls back to thoughts and answers when there was no tool work', () => {
  assert.equal(workSummary([item({ kind: 'thought' }), item({ kind: 'thought' }), item({ kind: 'permission' })]), 'Thought 2 times and answered 1 request');
});

test('workSummary is empty for no items at all', () => {
  assert.equal(workSummary([]), '');
});

test('entryLabel describes a thought, an answered permission, and a tool call', () => {
  assert.equal(entryLabel(item({ kind: 'thought' })), 'Thought');
  const perm = item({
    kind: 'permission',
    permission: { outcome: 'allow', options: [{ id: 'allow', name: 'Allow', kind: 'allow' }], title: 'run rm -rf' } as T.ChatPermission,
  });
  assert.equal(entryLabel(perm), 'Allowed: run rm -rf');
  const auto = item({ kind: 'permission', permission: { ...perm.permission!, autoApproved: true } });
  assert.equal(entryLabel(auto), 'Approved automatically: run rm -rf');
  assert.equal(isWork(auto), true);
  assert.deepEqual(pendingPermissions(thread([auto])), []);
  assert.equal(workSummary([item({ kind: 'tool', tool: tool({ kind: 'execute' }) }), auto]), 'Ran 1 command and approved 1 request automatically');
  const rejected = item({
    kind: 'permission',
    permission: { outcome: 'reject', options: [{ id: 'reject', name: 'Deny', kind: 'reject_once' }], title: 'run rm -rf' } as T.ChatPermission,
  });
  assert.equal(entryLabel(rejected), 'Denied: run rm -rf');
  assert.equal(entryLabel(item({ kind: 'tool', tool: tool({ kind: 'execute', command: 'ls -la' }) })), 'ls -la');
  assert.equal(entryLabel(item({ kind: 'tool', tool: tool({ title: 'Read file.ts' }) })), 'Read file.ts');
});

test('liveLabel names what a running tool is doing, by kind', () => {
  assert.equal(liveLabel(item({ kind: 'thought' })), 'Thinking');
  assert.equal(
    liveLabel(item({ kind: 'tool', tool: tool({ kind: 'edit', status: 'in_progress', paths: ['src/a.ts'] }) })),
    'Editing a.ts',
  );
  assert.equal(liveLabel(item({ kind: 'tool', tool: tool({ kind: 'read', status: 'in_progress', paths: ['src/a.ts'] }) })), 'Reading a.ts');
  assert.equal(liveLabel(item({ kind: 'tool', tool: tool({ kind: 'execute', status: 'pending', command: 'ls' }) })), 'Running ls');
});

test('liveLabel falls back to entryLabel once the tool is no longer active', () => {
  const it = item({ kind: 'tool', tool: tool({ kind: 'execute', status: 'completed', command: 'ls' }) });
  assert.equal(liveLabel(it), entryLabel(it));
});

test('lineCounts sums added and removed lines from a diff', () => {
  const diff = { path: 'a.ts', oldText: 'one\ntwo\nthree\n', newText: 'one\ntwo changed\nthree\nfour\n' } as T.ChatDiff;
  const counts = lineCounts(diff);
  assert.equal(counts.added, 2);
  assert.equal(counts.removed, 1);
});

test('changedFiles sums diffs by path, for completed tool calls only', () => {
  const diff = { path: 'a.ts', oldText: 'one\n', newText: 'one\ntwo\n' } as T.ChatDiff;
  const done = item({ kind: 'tool', tool: tool({ status: 'completed', diffs: [diff] }) });
  const running = item({ kind: 'tool', tool: tool({ status: 'in_progress', diffs: [diff] }) });
  const files = changedFiles([done, running]);
  assert.equal(files.length, 1);
  assert.equal(files[0].path, 'a.ts');
  assert.equal(files[0].added, 1);
});

test('formatTokens abbreviates thousands and millions', () => {
  assert.equal(formatTokens(500), '500');
  assert.equal(formatTokens(1500), '2k');
  assert.equal(formatTokens(2_000_000), '2M');
  assert.equal(formatTokens(2_500_000), '2.5M');
});

test('contextHint reads a context-window size from a description or a value suffix', () => {
  assert.equal(contextHint({ value: 'opus', name: 'Opus', description: 'the 1M context model' } as T.ChatOptionChoice), '1M');
  assert.equal(contextHint({ value: 'opus[200k]', name: 'Opus' } as T.ChatOptionChoice), '200K');
  assert.equal(contextHint({ value: 'opus', name: 'Opus' } as T.ChatOptionChoice), undefined);
});

test('timelineRows turns a settled turn with tool calls into a fold and a work row', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const call = item({ kind: 'tool', turn: user.id, tool: tool({ status: 'completed' }) });
  const assistant = item({ kind: 'assistant', turn: user.id });
  const rows = timelineRows(thread([user, call, assistant]), new Set());
  const kinds = rows.map((r) => r.type);
  assert.deepEqual(kinds, ['user', 'fold', 'assistant']);
});

test('timelineRows keeps a goal row out of a settled turn\'s fold', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const goal = { objective: 'CI green', source: 'agentbox', status: 'active', checked: 0, updatedAt: '' } as T.AgentGoal;
  const set = item({ kind: 'goal', turn: user.id, goal });
  const call = item({ kind: 'tool', turn: user.id, tool: tool({ status: 'completed' }) });
  const met = item({ kind: 'goal', turn: user.id, goal: { ...goal, status: 'met' } });
  const rows = timelineRows(thread([user, set, call, item({ kind: 'assistant', turn: user.id }), met]), new Set());
  assert.deepEqual(rows.map((r) => r.type), ['user', 'fold', 'goal', 'assistant', 'goal']);
});

test('timelineRows says a turn stopped before it did anything was stopped', () => {
  const user = item({ kind: 'user', result: { state: 'cancelled', endedAt: '2026-01-01T00:00:05Z' } as T.ChatTurnResult });
  const rows = timelineRows(thread([user]), new Set());
  assert.deepEqual(rows.map((r) => r.type), ['user', 'fold']);
  const fold = rows[1] as Extract<(typeof rows)[number], { type: 'fold' }>;
  assert.equal(fold.empty, true);
  assert.match(fold.label, /^Stopped/);
  // A completed turn with nothing behind its reply has no fold at all.
  const done = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:00:05Z' } as T.ChatTurnResult });
  assert.deepEqual(timelineRows(thread([done, item({ kind: 'assistant', turn: done.id })]), new Set()).map((r) => r.type), ['user', 'assistant']);
});

test('timelineRows heads a turn the session woke for with what woke it, not a message', () => {
  const asked = item({ kind: 'user', text: 'watch CI', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const promise = item({ kind: 'assistant', turn: asked.id, text: "I'll report when it finishes." });
  const woken = item({ kind: 'user', woken: true, text: 'Watch CI run 42', result: { state: 'completed', endedAt: '2026-01-01T00:05:00Z' } as T.ChatTurnResult });
  const report = item({ kind: 'assistant', turn: woken.id, text: 'CI passed.' });
  const rows = timelineRows(thread([asked, promise, woken, report]), new Set());
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'assistant', 'woken', 'assistant'],
  );
});

test('timelineRows shows a message from another project\'s lead, and hides the notice that woke the lead with it', () => {
  const asked = item({ kind: 'user', text: 'ask @api about dates', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const card = item({ kind: 'notice', turn: asked.id, text: 'RFC 3339, in UTC.', projectMessage: { project: 'api', direction: 'in', thread: 'th1', kind: 'reply', hop: 1 } });
  const woke = item({ kind: 'user', hidden: true, text: "From api's lead …", result: { state: 'completed', endedAt: '2026-01-01T00:02:00Z' } as T.ChatTurnResult });
  const answer = item({ kind: 'assistant', turn: woke.id, text: 'api returns RFC 3339.' });
  const rows = timelineRows(thread([asked, card, woke, answer]), new Set());
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'note', 'assistant'],
  );
  assert.equal((rows[1] as { item: T.ChatItem }).item.projectMessage?.project, 'api');
});

test('timelineRows says what the session waits on between turns, and not while one runs', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const waiting = { ...thread([user]), session: { background: ['Watch CI run 42'] } as T.ChatSession };
  assert.deepEqual(timelineRows(waiting, new Set()).at(-1), { type: 'background', key: 'background', tasks: ['Watch CI run 42'], items: [], waiting: true });
  const running = { ...waiting, session: { ...waiting.session, turnStartedAt: '2026-01-01T00:02:00Z' } };
  assert.ok(!timelineRows(running, new Set()).some((r) => r.type === 'background'));
});

test('timelineRows lists background tasks item by item, during a turn and after they ended too', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const ended = { id: 'b1', kind: 'command', title: 'Watch CI run 42', status: 'failed', startedAt: '2026-01-01T00:00:30Z', endedAt: '2026-01-01T00:01:30Z' } as T.ChatBackgroundTask;
  const idle = { ...thread([user]), session: { backgroundTasks: [ended] } as T.ChatSession };
  assert.deepEqual(timelineRows(idle, new Set()).at(-1), { type: 'background', key: 'background', tasks: [], items: [ended], waiting: false });
  const running = { ...idle, session: { ...idle.session, turnStartedAt: '2026-01-01T00:02:00Z' } };
  assert.ok(timelineRows(running, new Set()).some((r) => r.type === 'background'));
});

test('timelineRows keeps every message of a settled turn in view, folding only the work', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const first = item({ kind: 'assistant', turn: user.id, text: 'Creating agent-12 for it.' });
  const call = item({ kind: 'tool', turn: user.id, tool: tool({ status: 'completed' }) });
  const thought = item({ kind: 'thought', turn: user.id });
  const last = item({ kind: 'assistant', turn: user.id, text: 'Done.' });
  const rows = timelineRows(thread([user, first, call, thought, last]), new Set());
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'fold', 'assistant', 'assistant'],
  );
  assert.deepEqual(
    rows.flatMap((r) => (r.type === 'assistant' ? [[r.item.id, r.final]] : [])),
    [
      [first.id, false],
      [last.id, true],
    ],
  );
});

test('timelineRows opens the fold when the turn is in openTurns', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const call = item({ kind: 'tool', turn: user.id, tool: tool({ status: 'completed' }) });
  const assistant = item({ kind: 'assistant', turn: user.id });
  const rows = timelineRows(thread([user, call, assistant]), new Set([user.id]));
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'fold', 'work', 'assistant'],
  );
});

test('timelineRows shows a running turn as working, then thinking once nothing is active', () => {
  const user = item({ kind: 'user' });
  const rows = timelineRows(thread([user]), new Set());
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'working', 'thinking'],
  );
});

// A conversation of n turns of a message and an answer, a minute apart.
const turns = (n: number, from = 0): T.ChatItem[] =>
  Array.from({ length: n }, (_, i) => {
    const at = new Date(Date.UTC(2026, 0, 1, 0, from + i)).toISOString();
    const user = item({ id: `u${from + i}`, kind: 'user', turn: `u${from + i}`, createdAt: at });
    return [user, item({ id: `a${from + i}`, kind: 'assistant', turn: user.id, createdAt: at })];
  }).flat();

// quietTurn is a quiet lead's turn (ChatItem.quiet) with everything that can
// be in one; result, once it has ended.
const quietTurn = (result?: T.ChatTurnResult): T.ChatItem[] => [
  item({ id: 'u1', kind: 'user', turn: 'u1', text: 'how is it going?', quiet: true, result }),
  item({ id: 'th', kind: 'thought', turn: 'u1', text: 'hm', work: true }),
  item({ id: 'a1', kind: 'assistant', turn: 'u1', text: 'Let me look.', work: true }),
  item({ id: 't1', kind: 'tool', turn: 'u1', work: true, tool: { callId: 't1', title: 'list_agents', kind: 'other', status: 'completed' } }),
  item({ id: 'say', kind: 'tool', turn: 'u1', work: true, hidden: true, tool: { callId: 'say', title: 'message_user', kind: 'other', status: 'completed' } }),
  item({ id: 'sub', kind: 'subagent', turn: 'u1', work: true, subagent: { name: 'Explore', task: 'look', state: 'completed' } }),
  item({ id: 'm1', kind: 'assistant', turn: 'u1', text: 'All merged.', toUser: true }),
  item({ id: 'as', kind: 'aside', turn: 'u1', text: 'and the docs?' }),
  item({ id: 'st', kind: 'status', turn: 'u1', text: 'done?', status: { state: 'answered', answer: 'nearly' } }),
  item({ id: 'fin', kind: 'notice', turn: 'u1', hidden: true, finished: ['p/agent-01'] }),
  item({ id: 'ask', kind: 'notice', turn: 'u1', agentPermission: {} as T.ChatAgentPermission }),
  item({ id: 'pm', kind: 'notice', turn: 'u1', text: 'hello', projectMessage: {} as T.ChatProjectMessage }),
  item({ id: 'run', kind: 'notice', turn: 'u1', text: 'check CI', scheduledRun: {} as T.ChatScheduledRun }),
  item({ id: 'err', kind: 'error', turn: 'u1', text: 'boom' }),
  item({ id: 'a2', kind: 'assistant', turn: 'u1', text: 'Told them.', work: true }),
];
const always = ['m1', 'as', 'st', 'fin', 'ask', 'pm', 'run', 'err'];

test('timelineRows keeps a quiet lead\'s work behind its fold, during the turn and after it', () => {
  const ended = { state: 'completed', endedAt: '2026-09-19T00:01:00Z' };
  const running = timelineRows(thread(quietTurn()), new Set());
  assert.deepEqual(running.map((r) => r.key), ['u1', 'working:u1', ...always, 'thinking:u1']);
  const working = running[1];
  assert.ok(working.type === 'working' && working.work?.open === false && working.work.turn === 'u1');
  const waiting = running.at(-1)!;
  assert.ok(waiting.type === 'thinking' && waiting.quiet);

  const settled = timelineRows(thread(quietTurn(ended)), new Set());
  assert.deepEqual(settled.map((r) => r.key), ['u1', 'fold:u1', ...always]);
  assert.ok(settled[1].type === 'fold' && settled[1].quiet && !settled[1].open);
  // The message it sent is the turn's answer, not what it wrote after it.
  assert.ok(settled.some((r) => r.type === 'assistant' && r.key === 'm1' && r.final && !r.work));

  const all = ['work:th', 'a1', 'work:t1', 'sub', ...always, 'a2'];
  const open = timelineRows(thread(quietTurn(ended)), new Set(['u1']));
  assert.deepEqual(open.map((r) => r.key), ['u1', 'fold:u1', ...all]);
  assert.ok(open.some((r) => r.type === 'assistant' && r.key === 'a2' && r.work && !r.final));
  assert.deepEqual(timelineRows(thread(quietTurn()), new Set(['u1'])).map((r) => r.key), ['u1', 'working:u1', ...all, 'thinking:u1']);
});

test('a running quiet turn never folds what waits on you, and says it works only while it does', () => {
  const head = item({ id: 'u1', kind: 'user', turn: 'u1', quiet: true });
  const credential = item({ id: 'c1', kind: 'tool', turn: 'u1', work: true, tool: { callId: 'c1', title: 'mcp__memory__request_credential', kind: 'other', status: 'in_progress' } });
  assert.deepEqual(timelineRows(thread([head, credential]), new Set()).map((r) => r.type), ['user', 'working', 'credential', 'thinking']);
  const permission = item({ id: 'p1', kind: 'permission', turn: 'u1', permission: { callId: 'c1', title: 'Push', options: [] } });
  const waits = thread([head, credential, permission]);
  assert.deepEqual(timelineRows(waits, new Set()).map((r) => r.type), ['user', 'working', 'credential']);
  assert.deepEqual(pendingPermissions(waits).map((it) => it.id), ['p1']);
  // Nothing done yet: nothing to show.
  const first = timelineRows(thread([head]), new Set())[1];
  assert.ok(first.type === 'working' && !first.work);
});

test('a page you published in a quiet turn stays in view: it is not the lead\'s work', () => {
  const page = item({ id: 'pg', kind: 'tool', turn: 'u1', tool: { callId: '', title: 'publish_page', kind: 'other', status: 'completed' } });
  for (const result of [undefined, { state: 'completed', endedAt: '2026-09-19T00:01:00Z' }]) {
    const rows = timelineRows(thread([...quietTurn(result), page]), new Set());
    assert.ok(rows.some((r) => r.type === 'work' && r.items.length === 1 && r.items[0].id === 'pg'));
  }
});

test('timelineRows is what it was for a turn that isn\'t quiet', () => {
  const plain = quietTurn({ state: 'completed', endedAt: '2026-09-19T00:01:00Z' }).map(({ quiet: _q, work: _w, toUser: _t, ...it }) => it as T.ChatItem);
  const rows = timelineRows(thread(plain), new Set());
  assert.deepEqual(rows.map((r) => r.key), ['u1', 'fold:u1', 'a1', ...always, 'a2']);
  for (const r of rows) for (const field of ['quiet', 'work']) assert.ok(!(field in r), `${r.key} has ${field}`);
  const running = timelineRows(thread([item({ id: 'u1', kind: 'user', turn: 'u1' }), plain[3]]), new Set());
  assert.deepEqual(running.map((r) => r.key), ['u1', 'working:u1', 'work:t1', 'thinking:u1']);
  for (const r of running) for (const field of ['quiet', 'work']) assert.ok(!(field in r), `${r.key} has ${field}`);
});

test('a quiet lead\'s own text is no message and no last line', () => {
  const [, , mine, , , , message] = quietTurn();
  assert.deepEqual([isMessage(mine), isMessage(message)], [false, true]);
  assert.equal(lastLineOf(mine), undefined);
  assert.equal(lastLineOf(message)?.text, 'All merged.');
});

test('isMessage counts what the timeline shows as a message, as the daemon pages', () => {
  assert.ok(isMessage(item({ kind: 'user' })));
  assert.ok(isMessage(item({ kind: 'aside' })));
  assert.ok(isMessage(item({ kind: 'assistant' })));
  assert.ok(!isMessage(item({ kind: 'assistant', parent: 'sub' })));
  assert.ok(!isMessage(item({ kind: 'user', hidden: true })));
  assert.ok(!isMessage(item({ kind: 'tool' })));
});

test('prependPage puts an older page in front, once', () => {
  const held = { ...thread(turns(2, 5)), seq: 10, older: true };
  const page = { ...thread(turns(5)), seq: 9, older: false };
  const next = prependPage(held, page, []);
  assert.deepEqual(
    next.items.map((it) => it.id),
    [...turns(5), ...turns(2, 5)].map((it) => it.id),
  );
  assert.equal(next.older, false);
  assert.equal(next.seq, 10, 'the thread stays as of its own events');
  assert.equal(prependPage(next, page, []), next, 'a page it already has changes nothing');
});

test('prependPage applies the events after the page to its items, and drops it after a clear', () => {
  const held = { ...thread(turns(1, 5)), seq: 12, older: true };
  const page = { ...thread(turns(1)), seq: 10, older: false };
  const events: T.ChatEvent[] = [
    { agent: 'p/agent-01', seq: 10, append: { id: 'a0', text: ' already in the page' } },
    { agent: 'p/agent-01', seq: 11, append: { id: 'a0', text: ' and more' } },
    { agent: 'p/agent-01', seq: 12, item: { ...page.items[0], text: 'edited' } },
  ];
  const next = prependPage(held, page, events);
  assert.equal(next.items[0].text, 'edited');
  assert.equal(next.items[1].text, ' and more');
  assert.equal(prependPage(held, page, [{ agent: 'p/agent-01', seq: 11, cleared: true }]), held);
});

test('an event for an item of a page not read yet waits for that page', () => {
  const queryClient = new QueryClient();
  const ref = 'p/agent-paged';
  queryClient.setQueryData(chatKey(ref), { ...thread(turns(1, 5)), agent: ref, seq: 1, older: true });
  const old = turns(1)[1];
  applyChatEvent(queryClient, { agent: ref, seq: 2, item: { ...old, text: 'edited' } });
  assert.deepEqual(
    queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.map((it) => it.id),
    ['u5', 'a5'],
  );
  // A new one goes at the end.
  const fresh = item({ id: 'new', kind: 'assistant', turn: 'u5', createdAt: '2026-01-02T00:00:00Z' });
  applyChatEvent(queryClient, { agent: ref, seq: 3, item: fresh });
  assert.equal(queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.at(-1)!.id, 'new');
});

test('a session event carries what the agent left running onto the agents list, and its end off it', () => {
  const queryClient = new QueryClient();
  const ref = 'p/agent-awaiting';
  queryClient.setQueryData<T.Agent[]>(['agents'], [{ ref, state: 'running', chat: 'running' } as T.Agent]);
  const session = (state: string, background?: string[]) => ({ state, background }) as T.ChatSession;
  applyChatEvent(queryClient, { agent: ref, seq: 1, session: session('ready', ['Watch CI run 42']) });
  let a = queryClient.getQueryData<T.Agent[]>(['agents'])![0];
  assert.equal(a.chat, 'ready');
  assert.deepEqual(a.background, ['Watch CI run 42']);
  applyChatEvent(queryClient, { agent: ref, seq: 2, session: session('running') });
  applyChatEvent(queryClient, { agent: ref, seq: 3, session: session('ready') });
  a = queryClient.getQueryData<T.Agent[]>(['agents'])![0];
  assert.equal(a.chat, 'ready');
  assert.equal(a.background, undefined);
});

test('a rollback drops what came after its turn, and refreshes the checkpoints', () => {
  const queryClient = new QueryClient();
  const ref = 'p/agent-rolled';
  queryClient.setQueryData(chatKey(ref), { ...thread(turns(3)), agent: ref, seq: 1 });
  queryClient.setQueryData(['checkpoints', ref], []);
  applyChatEvent(queryClient, { agent: ref, seq: 2, after: 'a0' });
  assert.deepEqual(
    queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.map((it) => it.id),
    ['u0', 'a0'],
  );
  assert.equal(queryClient.getQueryState(['checkpoints', ref])!.isInvalidated, true);
  // A checkpoint taken moves the thread's seq on and nothing else.
  applyChatEvent(queryClient, { agent: ref, seq: 3, checkpoint: 'u0' });
  assert.equal(queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.seq, 3);
});

test('timelineRows ends a settled turn that has a checkpoint with its marker', () => {
  const user = item({ kind: 'user', result: { state: 'completed', endedAt: '2026-01-01T00:01:00Z' } as T.ChatTurnResult });
  const assistant = item({ kind: 'assistant', turn: user.id });
  const running = item({ kind: 'user' });
  const checkpoint = { id: 'turn-1', kind: 'turn', turn: user.id, number: 1 } as T.Checkpoint;
  const rows = timelineRows(thread([user, assistant, running]), new Set(), new Map([[user.id, checkpoint]]));
  assert.deepEqual(
    rows.map((r) => r.type),
    ['user', 'assistant', 'turn', 'user', 'working', 'thinking'],
  );
});

test('a chat is read a page at a time, back to its start', async (t) => {
  const all = turns(25);
  const pages: { before?: string; limit: number }[] = [];
  // The daemon's paging, for messages that are all shown: limit of them, back to a turn.
  t.mock.method(api, 'chat', async (ref: string, page?: { before?: string; limit: number }) => {
    pages.push(page!);
    const end = page?.before ? all.findIndex((it) => it.id === page.before) : all.length;
    let start = Math.max(0, end - (page?.limit ?? end));
    while (start > 0 && all[start].kind !== 'user') start--;
    return { agent: ref, seq: 0, session: {} as T.ChatSession, items: all.slice(start, end), older: start > 0 };
  });
  const queryClient = new QueryClient();
  const ref = 'p/agent-long';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  assert.equal(queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.length, pageSize);
  let loads = 0;
  while (await loadOlder(queryClient, ref)) loads++;
  const held = queryClient.getQueryData<T.ChatThread>(chatKey(ref))!;
  assert.deepEqual(
    held.items.map((it) => it.id),
    all.map((it) => it.id),
  );
  assert.equal(held.older, false);
  assert.equal(loads, 2);
  assert.deepEqual(pages.slice(1), [
    { before: 'u15', limit: pageSize },
    { before: 'u5', limit: pageSize },
  ]);
  // Read again, it asks for as much as it already holds, from the first.
  await fetchThread(queryClient, ref);
  assert.deepEqual(pages.at(-1), { limit: 50, from: 'u0' });
});

// The daemon's paging with from: everything from that item, and at least limit messages.
const daemon = (all: T.ChatItem[], honourFrom = true) => async (ref: string, page?: { before?: string; from?: string; limit: number }) => {
  const end = page?.before ? all.findIndex((it) => it.id === page.before) : all.length;
  let start = Math.max(0, end - (page?.limit ?? end));
  const from = honourFrom && page?.from ? all.findIndex((it) => it.id === page.from) : -1;
  if (from >= 0 && from < start) start = from;
  while (start > 0 && all[start].kind !== 'user') start--;
  return { agent: ref, seq: 0, session: {} as T.ChatSession, items: all.slice(start, end), older: start > 0 };
};

for (const honourFrom of [true, false]) {
  test(`reading a chat again after messages it missed keeps every message it showed (daemon ${honourFrom ? 'with' : 'without'} from)`, async (t) => {
    const all = turns(25);
    t.mock.method(api, 'chat', daemon(all, honourFrom));
    const queryClient = new QueryClient();
    const ref = `p/agent-missed-${honourFrom}`;
    queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
    const shown = queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.map((it) => it.id);
    assert.equal(shown[0], 'u15');
    // Two turns land while the app isn't listening — a daemon restart, a
    // paused VM, a gap in the events — and the chat is read again.
    all.push(...turns(2, 25));
    queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
    const now = queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.map((it) => it.id);
    for (const id of shown) assert.ok(now.includes(id), `${id} was shown, and is gone after reading the chat again`);
    assert.deepEqual(now.slice(-4), ['u25', 'a25', 'u26', 'a26']);
  });
}

// The daemon's paging around an item and after one, for messages that are
// all shown, a message and an answer to a turn: whole turns either way.
const windowed = (all: T.ChatItem[]) => {
  const read = daemon(all);
  return async (ref: string, page?: ChatPage) => {
    const at = all.findIndex((it) => it.id === (page?.around ?? page?.after));
    if (!page || (page.around === undefined && page.after === undefined)) return read(ref, page);
    if (at < 0) return { agent: ref, seq: 0, session: {} as T.ChatSession, items: [] };
    let start = page.around === undefined ? at + 1 : Math.max(0, at - page.limit);
    while (start > 0 && all[start].kind !== 'user') start--;
    let end = Math.min(all.length, at + 1 + page.limit);
    while (end < all.length && all[end].kind !== 'user') end++;
    return { agent: ref, seq: 0, session: {} as T.ChatSession, items: all.slice(start, end), older: start > 0, newer: end < all.length };
  };
};
const ids = (thread?: T.ChatThread | null) => thread?.items.map((it) => it.id);

test('a search hit older than anything loaded opens a window on it, not the whole chat back to it', async (t) => {
  const all = turns(100);
  const pages: ChatPage[] = [];
  const read = windowed(all);
  t.mock.method(api, 'chat', async (ref: string, page?: ChatPage) => {
    pages.push(page!);
    return read(ref, page);
  });
  const queryClient = new QueryClient();
  const ref = 'p/agent-window';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  assert.ok(await openWindow(queryClient, ref, 'a30'));
  assert.deepEqual(pages.at(-1), { around: 'a30', limit: windowSide });
  // Five messages before it and five after, in whole turns: u28 to a33.
  const win = queryClient.getQueryData<T.ChatThread>(chatWindowKey(ref))!;
  assert.deepEqual(ids(win), all.slice(56, 68).map((it) => it.id));
  assert.equal(win.older, true);
  assert.equal(win.newer, true);
  // The chat itself is still its latest page.
  assert.equal(queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items.length, pageSize);

  // Scrolling up reads the page before it, and down the page after it.
  // The scroller measures itself right before the page goes in, not when it
  // was asked for: what is held then is what is on screen.
  const measured: string[] = [];
  assert.ok(await loadWindowOlder(queryClient, ref, () => measured.push(queryClient.getQueryData<T.ChatThread>(chatWindowKey(ref))!.items[0].id, pages.at(-1)!.before!)));
  assert.deepEqual(measured, ['u28', 'u28']);
  assert.deepEqual(pages.at(-1), { before: 'u28', limit: pageSize });
  assert.ok(await loadWindowNewer(queryClient, ref));
  assert.deepEqual(pages.at(-1), { after: 'a33', limit: pageSize });
  assert.deepEqual(ids(queryClient.getQueryData(chatWindowKey(ref))), all.slice(36, 88).map((it) => it.id));

  // Reading on until it reaches the chat's latest page joins the two: no
  // window, and the chat holds everything from the window's start on.
  while (await loadWindowNewer(queryClient, ref));
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
  const chat = queryClient.getQueryData<T.ChatThread>(chatKey(ref))!;
  assert.deepEqual(ids(chat), all.slice(36).map((it) => it.id));
  assert.equal(chat.older, true);

  // A hit the daemon no longer has opens nothing.
  assert.equal(await openWindow(queryClient, ref, 'gone'), false);
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
  // Nor one you left for somewhere else while it was read.
  let wanted = true;
  const opening = openWindow(queryClient, ref, 'a10', () => wanted);
  wanted = false;
  assert.equal(await opening, false);
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
});

test('a window next to the latest page is joined to the chat at once', async (t) => {
  const all = turns(30);
  t.mock.method(api, 'chat', windowed(all));
  const queryClient = new QueryClient();
  const ref = 'p/agent-window-near';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  // The latest page is u20 on; around a17 reaches u20.
  assert.ok(await openWindow(queryClient, ref, 'a17'));
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
  assert.deepEqual(ids(queryClient.getQueryData(chatKey(ref))), all.slice(30).map((it) => it.id));
});

test('dropping a window goes back to the chat\'s end', async (t) => {
  t.mock.method(api, 'chat', windowed(turns(100)));
  const queryClient = new QueryClient();
  const ref = 'p/agent-window-drop';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  assert.ok(await openWindow(queryClient, ref, 'u10'));
  dropWindow(queryClient, ref);
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
  assert.equal(await loadWindowNewer(queryClient, ref), false, 'with no window there is nothing to read on');
  assert.equal(ids(queryClient.getQueryData(chatKey(ref)))![0], 'u90');
});

test('joinWindow joins a window that reaches the chat, and only then', () => {
  const live = { ...thread(turns(10, 20)), seq: 5, older: true };
  const reaching = { ...thread(turns(12, 10)), seq: 5, older: true, newer: true };
  assert.deepEqual(ids(joinWindow(reaching, live)), [...turns(10, 10), ...turns(10, 20)].map((it) => it.id));
  const short = { ...thread(turns(5, 10)), seq: 5, older: true, newer: true };
  assert.equal(joinWindow(short, live), undefined);
  // A window that runs to the chat's end is its latest part itself.
  const tail = { ...thread(turns(3, 27)), seq: 5, older: true, newer: false };
  assert.deepEqual(ids(joinWindow(tail, { ...live, items: [] })), ids(tail));
});

test('events change what a window holds, and a clear or a rollback before it drops it', () => {
  const win = { ...thread(turns(5, 10)), seq: 3, older: true, newer: true };
  const ev = (over: Partial<T.ChatEvent>): T.ChatEvent => ({ agent: 'p/agent-01', seq: 4, ...over });
  const edited = applyWindowEvent(win, ev({ item: { ...win.items[1], text: 'edited' } }), false)!;
  assert.equal(edited.items[1].text, 'edited');
  assert.equal(applyWindowEvent(edited, ev({ append: { id: 'a10', text: '!' } }), false)!.items[1].text, 'edited', 'an event it already has changes nothing');
  assert.equal(applyWindowEvent(win, ev({ append: { id: 'a10', text: ' more' } }), false)!.items[1].text, ' more');
  // A new item belongs at the chat's end, not the window's.
  assert.deepEqual(ids(applyWindowEvent(win, ev({ item: item({ id: 'new' }) }), false)), ids(win));
  assert.equal(applyWindowEvent(win, ev({ cleared: true }), false), null);
  // A rollback into it leaves it at the chat's end; one after it, alone; one before it drops it.
  const back = applyWindowEvent(win, ev({ after: 'a12' }), false)!;
  assert.deepEqual(ids(back), ['u10', 'a10', 'u11', 'a11', 'u12', 'a12']);
  assert.equal(back.newer, false);
  assert.deepEqual(ids(applyWindowEvent(win, ev({ after: 'a40' }), true)), ids(win));
  assert.equal(applyWindowEvent(win, ev({ after: 'a2' }), false), null);
});

test('a rollback into a window makes it the chat', async (t) => {
  t.mock.method(api, 'chat', windowed(turns(100)));
  const queryClient = new QueryClient();
  const ref = 'p/agent-window-rollback';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  assert.ok(await openWindow(queryClient, ref, 'a30'));
  applyChatEvent(queryClient, { agent: ref, seq: 1, after: 'a30' });
  assert.equal(queryClient.getQueryData(chatWindowKey(ref)), null);
  assert.deepEqual(ids(queryClient.getQueryData(chatKey(ref))), ['u28', 'a28', 'u29', 'a29', 'u30', 'a30']);
});

test('appendPage puts a newer page at the end, once, with the events after it', () => {
  const win = { ...thread(turns(2)), seq: 10, newer: true };
  const page = { ...thread(turns(2, 2)), seq: 9, newer: false };
  const next = appendPage(win, page, [{ agent: 'p/agent-01', seq: 10, append: { id: 'a3', text: ' later' } }]);
  assert.deepEqual(ids(next), ['u0', 'a0', 'u1', 'a1', 'u2', 'a2', 'u3', 'a3']);
  assert.equal(next.items.at(-1)!.text, ' later');
  assert.equal(next.newer, false);
  assert.equal(appendPage(next, page, []), next);
});

test('a page loaded while the chat is read again stays', async (t) => {
  const all = turns(25);
  const read = daemon(all);
  let answer = () => {};
  const answered = new Promise<void>((resolve) => (answer = resolve));
  t.mock.method(api, 'chat', async (ref: string, page?: { before?: string; from?: string; limit: number }) => {
    if (page?.from) await answered;
    return read(ref, page);
  });
  const queryClient = new QueryClient();
  const ref = 'p/agent-race';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  // The read starts, then you scroll up and the older page lands first.
  const reading = fetchThread(queryClient, ref);
  assert.ok(await loadOlder(queryClient, ref));
  answer();
  queryClient.setQueryData(chatKey(ref), await reading);
  assert.equal(queryClient.getQueryData<T.ChatThread>(chatKey(ref))!.items[0].id, 'u5');
});

test('a chat cleared meanwhile is read again whole, not kept', async (t) => {
  const all = turns(25);
  t.mock.method(api, 'chat', daemon(all));
  const queryClient = new QueryClient();
  const ref = 'p/agent-cleared';
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  all.splice(0, all.length, ...turns(1, 100));
  const next = await fetchThread(queryClient, ref);
  assert.deepEqual(
    next.items.map((it) => it.id),
    ['u100', 'a100'],
  );
});

test('asleep is a stopped or paused agent, whose chat stays readable and wakes it on send', () => {
  assert.equal(asleep({ ref: 'p/a', state: 'stopped' }), 'stopped');
  assert.equal(asleep({ ref: 'p/a', state: 'paused' }), 'paused');
  for (const state of ['running', 'queued', 'initializing', 'incomplete', 'missing']) assert.equal(asleep({ ref: 'p/a', state }), undefined, state);
  // A project's chat has no machine to start.
  assert.equal(asleep({ ref: 'p', state: 'stopped' }), undefined);
  assert.equal(asleep({ ref: 'p/lead', state: 'stopped' }), undefined);
});

test('the composer sends while anything is still starting, and only a machine that is gone refuses', () => {
  for (const state of ['running', 'initializing', 'queued', 'stopped', 'paused']) assert.equal(takesMessages({ ref: 'p/a', state }), true, state);
  for (const state of ['incomplete', 'missing']) assert.equal(takesMessages({ ref: 'p/a', state }), false, state);
  assert.equal(takesMessages({ ref: 'p/lead', state: 'running' }), true);
});

test('toolsReload is ready only for an idle running session', () => {
  const session = (over: Partial<T.ChatSession>) => ({ state: 'ready', tool: 'claude', options: [], commands: [], ...over }) as T.ChatSession;
  assert.equal(toolsReload(undefined), 'off');
  assert.equal(toolsReload(session({ state: 'off' })), 'off');
  assert.equal(toolsReload(session({ state: 'error' })), 'off');
  assert.equal(toolsReload(session({ state: 'starting' })), 'busy');
  assert.equal(toolsReload(session({ state: 'running', turnStartedAt: '2026-01-01T00:00:00Z' })), 'busy');
  assert.equal(toolsReload(session({ state: 'waiting' })), 'busy');
  assert.equal(toolsReload(session({ background: ['npm run dev'] })), 'busy');
  assert.equal(toolsReload(session({})), 'ready');
});

test('sessionShown shows the chat\'s state only when it isn\'t the usual ready', () => {
  assert.equal(sessionShown(undefined), undefined);
  assert.equal(sessionShown({ state: 'ready' }), undefined);
  assert.equal(sessionShown({ state: 'off' }), undefined);
  assert.equal(sessionShown({ state: '' }), undefined);
  assert.equal(sessionShown({ state: 'running' }), undefined);
  assert.equal(sessionShown({ state: 'waiting' }), undefined);
  assert.equal(sessionShown({ state: 'ready', background: ['npm run dev'] }), 'awaiting');
  assert.equal(sessionShown({ state: 'starting' }), 'starting');
  assert.equal(sessionShown({ state: 'error' }), 'error');
});

test('peekThread reads only the latest message of a chat it doesn\'t hold, and the usual page of one it does', async (t) => {
  const asked: (ChatPage | undefined)[] = [];
  const user = item({ kind: 'user', turn: '' });
  t.mock.method(api, 'chat', async (_ref: string, page?: ChatPage) => {
    asked.push(page);
    return { ...thread([user]), older: true };
  });
  const queryClient = new QueryClient();
  const peeked = await peekThread(queryClient, 'p/agent-01');
  assert.deepEqual(asked[0], { limit: 1 });
  assert.deepEqual(peeked.items, [user]);
  queryClient.setQueryData(chatKey('p/agent-01'), peeked);
  await peekThread(queryClient, 'p/agent-01');
  assert.deepEqual(asked[1], { limit: pageSize, from: user.id });
});

test('a lead’s finished message becomes its last line, and nothing else does', () => {
  const at = '2026-10-15T10:00:00Z';
  const item = (over: Partial<T.ChatItem>) => ({ id: 'i', turn: 't', kind: 'assistant', text: 'Merged #12.', createdAt: at, updatedAt: at, ...over }) as T.ChatItem;
  assert.deepEqual(lastLineOf(item({})), { kind: 'assistant', text: 'Merged #12.', at });
  assert.equal(lastLineOf(item({ streaming: true })), undefined);
  assert.equal(lastLineOf(item({ hidden: true })), undefined);
  assert.equal(lastLineOf(item({ kind: 'tool' })), undefined);
  assert.equal(lastLineOf(item({ kind: 'user', woken: true })), undefined);
  assert.equal(lastLineOf(item({ parent: 'sub' })), undefined);
  const queryClient = new QueryClient();
  queryClient.setQueryData(['projectChat', 'p'], { project: 'p', ref: 'p/lead', started: true, chat: 'ready' } satisfies T.ProjectChat);
  applyChatEvent(queryClient, { agent: 'p/lead', seq: 1, item: item({ kind: 'user', text: 'Ship it' }) });
  assert.equal(queryClient.getQueryData<T.ProjectChat>(['projectChat', 'p'])?.last?.text, 'Ship it');
  // An agent of the project isn't its lead.
  applyChatEvent(queryClient, { agent: 'p/agent-1', seq: 1, item: item({ text: 'Done' }) });
  assert.equal(queryClient.getQueryData<T.ProjectChat>(['projectChat', 'p'])?.last?.text, 'Ship it');
});

test('a project’s chat is as busy as its busiest session, and is only asked when an event can’t say', () => {
  const queryClient = new QueryClient();
  const key = ['projectChat', 'busy'];
  const chat = () => queryClient.getQueryData<T.ProjectChat>(key)?.chat;
  const asked = () => queryClient.getQueryState(key)?.isInvalidated;
  const say = (agent: string, state: string) => applyChatEvent(queryClient, { agent, seq: 1, session: { state } as T.ChatSession });
  const fresh = (state: string) => queryClient.setQueryData(key, { project: 'busy', ref: 'busy/lead', started: true, chat: state } satisfies T.ProjectChat);
  fresh('ready');
  queryClient.setQueryData(['leadSessions', 'busy'], [{ id: 'main' }, { id: 's2' }] as T.LeadSession[]);
  say('busy/lead.s2', 'running');
  assert.equal(chat(), 'running');
  assert.equal(asked(), false);
  // The other one is quiet: the chat still works.
  say('busy/lead', 'ready');
  assert.equal(chat(), 'running');
  assert.equal(asked(), true);
  fresh('running');
  // Said again, nothing moved: not asked again.
  say('busy/lead', 'ready');
  assert.equal(asked(), false);
  // The busiest calms down: what's left is the daemon's to say.
  say('busy/lead.s2', 'ready');
  assert.equal(asked(), true);
  // An only session is the chat.
  fresh('running');
  queryClient.setQueryData(['leadSessions', 'busy'], [{ id: 'main' }] as T.LeadSession[]);
  say('busy/lead', 'error');
  assert.equal(chat(), 'error');
  assert.equal(asked(), false);
  // An agent isn't a session of it.
  say('busy/agent-1', 'running');
  assert.equal(chat(), 'error');
  // After a reconnect, what a session said before it counts for nothing.
  queryClient.setQueryData(['leadSessions', 'busy'], [{ id: 'main' }, { id: 's2' }] as T.LeadSession[]);
  fresh('running');
  resetChatEvents();
  say('busy/lead.s2', 'ready');
  assert.equal(asked(), true);
});

test('agentPermissionState reads an agent request a lead shows as its outcome follows it', () => {
  const options: T.ChatPermissionOption[] = [
    { id: 'allow', name: 'Yes', kind: 'allow_once' },
    { id: 'always', name: 'Yes, and don’t ask again', kind: 'allow_always' },
    { id: 'reject', name: 'No', kind: 'reject_once' },
  ];
  const p = (outcome?: string): T.ChatPermission => ({ callId: 't1', title: 'npm test', options, outcome });
  assert.equal(agentPermissionState(p()), 'waiting');
  assert.equal(agentPermissionState(p('allow')), 'approved');
  assert.equal(agentPermissionState(p('always')), 'approvedAlways');
  assert.equal(agentPermissionState(p('reject')), 'denied');
  assert.equal(agentPermissionState(p('cancelled')), 'gone');
});

test('a load is retried a few times when the daemon could not be reached, and never for other errors', () => {
  const unreachable = { status: 503 };
  assert.equal(retryLoad(0, unreachable), true);
  assert.equal(retryLoad(3, { status: 0 }), true);
  assert.equal(retryLoad(4, unreachable), false);
  assert.equal(retryLoad(0, { status: 404 }), false);
  assert.ok(retryLoadDelay(0) < retryLoadDelay(2) && retryLoadDelay(10) <= 4000);
});

test('a chat that could not load says the connection was lost, not the errno', () => {
  assert.equal(loadErrorMessage({ status: 503, message: 'read ECONNRESET' }, 'other'), 'Lost the connection to AgentBox. Trying again…');
  assert.equal(loadErrorMessage({ status: 500 }, 'other'), 'other');
});

// A deleted session's id goes to the next new one. The app held the deleted
// session's thread under that ref, at its last event's number, and the new
// conversation counted from 1 again: every event up to that number was
// skipped as one already seen, the first message, queued while the tool
// started, among them. Its later changes then landed after the answer, and
// the message on its way stayed pending at the end until they did.
test('the first message of a session that reuses a deleted one\'s id is in the chat before its answer', async (t) => {
  const ref = 'p/lead.session-3';
  const at = '2026-10-30T12:00:00Z';
  const session = (state: string) => ({ state, tool: 'claude', options: [], commands: [] }) as unknown as T.ChatSession;
  const deleted: T.ChatThread = { agent: ref, seq: 14, session: session('ready'), items: [item({ id: 'old-u', kind: 'user', turn: 'old-u', text: 'about cats' }), item({ id: 'old-a', turn: 'old-u', text: 'Cats sleep a lot.' })] };

  // Held, the old thread takes the new conversation's events, numbered on
  // past a gap by the daemon, as a gap: it is read again, not added to.
  const held = new QueryClient();
  held.setQueryData(chatKey(ref), deleted);
  applyChatEvent(held, { agent: ref, seq: 16, session: session('starting') });
  assert.equal(held.getQueryData<T.ChatThread>(chatKey(ref)), deleted);
  assert.equal(held.getQueryState(chatKey(ref))!.isInvalidated, true);

  // Made, the session forgets it, and opens on its own chat.
  const queryClient = new QueryClient();
  queryClient.setQueryData(chatKey(ref), deleted);
  forgetThread(queryClient, ref);
  assert.equal(queryClient.getQueryData(chatKey(ref)), undefined);

  const user = item({ id: 'u1', kind: 'user', turn: 'u1', text: 'about dogs', createdAt: at, delivery: 'starting' });
  t.mock.method(api, 'chat', async () => ({ agent: ref, seq: 17, session: session('starting'), items: [user] }));
  queryClient.setQueryData(chatKey(ref), await fetchThread(queryClient, ref));
  // The message waits for the tool, then goes in, and the answer follows it.
  applyChatEvent(queryClient, { agent: ref, seq: 18, item: { ...user, delivery: undefined } });
  applyChatEvent(queryClient, { agent: ref, seq: 19, session: session('running') });
  applyChatEvent(queryClient, { agent: ref, seq: 20, item: item({ id: 'a1', turn: 'u1', text: 'Dogs know words.', createdAt: at, streaming: true }) });
  const live = queryClient.getQueryData<T.ChatThread>(chatKey(ref))!;
  assert.deepEqual(live.items.map((it) => it.id), ['u1', 'a1']);

  // What the composer showed while it was on its way is gone: the chat has it.
  const onItsWay: Sending = { key: 'sending-1', ref, text: 'about dogs', attachments: [], at, send: async () => user };
  const shown = withSending(live, [onItsWay]);
  assert.deepEqual(shown.items.map((it) => it.id), ['u1', 'a1']);
  assert.deepEqual(
    timelineRows(shown, new Set()).filter((r) => r.type === 'user' || r.type === 'assistant').map((r) => r.key),
    ['u1', 'a1'],
  );
});

test('a project chat waits for a project that is not there yet, and for the connection, but not for other errors', () => {
  assert.equal(retryChatReady(0, { status: 404 }), true);
  assert.equal(retryChatReady(0, { status: 503 }), true);
  assert.equal(retryChatReady(5, { status: 0 }), true);
  assert.equal(retryChatReady(6, { status: 404 }), false);
  assert.equal(retryChatReady(0, { status: 400 }), false);
  const interval = chatReadyRetry.refetchInterval;
  assert.equal(interval({ state: { status: 'error' } }), 5_000);
  assert.equal(interval({ state: { status: 'success' } }), false);
});

// A lead is handed to ChatTab as a Claude Code agent (leadAgentFrom): what the
// composer checks before sending goes by the tool picked for its session.
test('chatTool is the tool picked for the session, then the one it runs on, then the agent’s', () => {
  const lead = { ai: 'claude' } as Pick<T.Agent, 'ai'>;
  assert.equal(chatTool(lead), 'claude');
  assert.equal(chatTool(lead, { tool: '' }), 'claude');
  assert.equal(chatTool(lead, { tool: 'gemini' }), 'gemini');
  assert.equal(chatTool(lead, { tool: 'claude', nextTool: 'gemini' }), 'gemini');
});

test('a status question shows as its own row, stays when the turn folds, and a steered one is gone', () => {
  const user = item({ id: 'u', kind: 'user', turn: 'u', text: 'fix it', result: { state: 'completed', endedAt: '2026-01-01T00:05:00Z' } as T.ChatTurnResult });
  const work = item({ kind: 'tool', turn: 'u', tool: tool({ status: 'completed' }) });
  const asked = item({ id: 's1', kind: 'status', turn: 'u', text: 'how is it going?', status: { state: 'answered', answer: 'Tests pass.' } });
  const steered = item({ id: 's2', kind: 'status', turn: 'u', text: 'why?', hidden: true, status: { state: 'steered', sentItem: 'a' } });
  const rows = timelineRows(thread([user, work, asked, steered, item({ kind: 'assistant', turn: 'u', text: 'Done.' })]), new Set());
  assert.deepEqual(
    rows.filter((r) => r.type !== 'fold').map((r) => r.type),
    ['user', 'status', 'assistant'],
  );
  assert.equal(rows.find((r) => r.type === 'status')?.key, 's1');
});

test('your last message is your own, on the owner and on a peer', () => {
  const carol = { login: 'carol', userId: 7, number: 9, url: 'u', text: 'delete it' };
  // Alice has the project; Ana's AgentBox is paired with hers. Each app gets
  // its own user's messages without an author.
  const chat = (alice?: T.Person, ana?: T.Person) => [
    item({ id: 'alice', kind: 'user', text: 'fix the bug', author: alice }),
    item({ id: 'ana', kind: 'user', text: 'and the docs', author: ana }),
    item({ id: 'carol', kind: 'user', text: 'Message from @carol', author: { id: 'github:7', name: '@carol' }, steer: carol }),
  ];
  const owner = chat(undefined, { id: 'peer_1', name: 'Ana' });
  const peer = chat({ id: 'r1', name: 'Alice' }, undefined);
  assert.equal(lastOwnMessage(owner)?.id, 'alice');
  assert.equal(lastOwnMessage(peer)?.id, 'ana');
  assert.equal(lastOwnMessage([...peer].reverse())?.id, 'ana');
  assert.equal(lastOwnMessage(peer.filter((it) => it.id !== 'ana')), undefined);
});

// streaming is a chat whose answer grows by a word an event, read over a slow
// link: a read answers what the chat was when it was asked, readMs later.
function streaming(t: TestContext, ref: string, readMs = 600) {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const queryClient = new QueryClient();
  let seq = 1;
  let text = '';
  let reads = 0;
  const answer = () => item({ id: 'a1', kind: 'assistant', text, streaming: true });
  t.mock.method(api, 'chat', (agent: string) => {
    reads++;
    const now = { agent, seq, session: {} as T.ChatSession, items: [answer()] } as T.ChatThread;
    return new Promise((resolve) => setTimeout(() => resolve(now), readMs));
  });
  const flush = async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
  };
  return {
    queryClient,
    reads: () => reads,
    full: () => text,
    shown: () => queryClient.getQueryData<T.ChatThread>(chatKey(ref))?.items[0]?.text,
    // word is said by the AI tool; heard says the stream carries it here.
    word: (heard = true) => {
      const said = ` w${seq}`;
      text += said;
      seq++;
      if (heard) applyChatEvent(queryClient, { agent: ref, seq, append: { id: 'a1', text: said } } as T.ChatEvent);
    },
    // What connectEvents does when the stream opens again.
    reconnect: () => {
      resetChatEvents();
      void queryClient.invalidateQueries();
    },
    open: () => t.after(new QueryObserver(queryClient, { queryKey: chatKey(ref), queryFn: () => fetchThread(queryClient, ref), retry: false }).subscribe(() => {})),
    pass: async (ms: number) => {
      for (let at = 0; at < ms; at += 50) {
        t.mock.timers.tick(50);
        await flush();
      }
    },
  };
}

test('a chat that streams while it is read again after a reconnect catches up, and keeps moving', async (t) => {
  const c = streaming(t, 'p/agent-stream');
  c.open();
  await c.pass(700);
  for (let i = 0; i < 5; i++) c.word(false);
  c.reconnect();
  // More was missed: every event from here on finds the held thread behind.
  for (let i = 0; i < 60; i++) {
    c.word();
    await c.pass(100);
    if (i >= 7) assert.equal(c.shown(), c.full(), `frozen ${i * 100} ms after the reconnect`);
  }
  assert.ok(c.reads() <= 3, `${c.reads()} reads`);
});

test('a missed event in a chat that streams is one read, not one for each event', async (t) => {
  const c = streaming(t, 'p/agent-gap');
  c.open();
  await c.pass(700);
  c.word(false);
  for (let i = 0; i < 20; i++) {
    c.word();
    await c.pass(100);
  }
  assert.equal(c.shown(), c.full());
  assert.equal(c.reads(), 2);
});

test('a chat first read before the stream opened again is read once more, even with no event left to come', async (t) => {
  const c = streaming(t, 'p/agent-first');
  c.open();
  await c.pass(100);
  // The rest of the answer, and its end, fall while the stream is away.
  c.word(false);
  c.reconnect();
  await c.pass(550);
  assert.equal(c.shown(), '', 'what was read shows meanwhile');
  await c.pass(700);
  assert.equal(c.shown(), c.full());
  await c.pass(5_000);
  assert.equal(c.reads(), 2);
});

test('a read that answers behind is followed by another, and by no more when that one is no further', async (t) => {
  const c = streaming(t, 'p/agent-behind');
  c.open();
  await c.pass(700);
  c.word(false);
  c.word();
  await c.pass(100);
  // A hole after the read that is under way, and then nothing more.
  c.word(false);
  c.word();
  await c.pass(1_300);
  assert.equal(c.shown(), c.full());
  assert.equal(c.reads(), 3);

  // One that never gets there, as a daemon that answers an old page would.
  let stuck = 0;
  t.mock.method(api, 'chat', async (agent: string) => {
    stuck++;
    return { agent, seq: 1, session: {} as T.ChatSession, items: [] };
  });
  c.word(false);
  c.word();
  await c.pass(5_000);
  assert.equal(stuck, 2);
});

test('a turn says what it waited for, and counts from when it began', () => {
  const user = item({ kind: 'user', createdAt: '2026-12-23T06:00:00Z', result: {
    state: 'completed', startedAt: '2026-12-23T06:50:00Z', endedAt: '2026-12-23T14:53:19Z',
    waits: [{ part: 'permission', ms: 28_666_000 }, { part: 'from a newer daemon', ms: 90_000 }, { part: 'silent', ms: 360_000 }, { part: 'other', ms: 60_000 }],
  } });
  user.turn = user.id;
  const call = item({ kind: 'tool', turn: user.id, tool: { callId: 'c', title: 'ls', kind: 'execute', status: 'completed' } });
  const rows = timelineRows(thread([user, call, item({ kind: 'assistant', turn: user.id })]), new Set());
  const fold = rows.find((r) => r.type === 'fold') as Extract<(typeof rows)[number], { type: 'fold' }>;
  assert.equal(fold.label, 'Worked for 8h 3m · 7h 57m waiting for your permission · 6m 0s with no answer from the model');
});

test('a running turn that waited behind another counts from when it began, and says it is quiet', () => {
  const user = item({ kind: 'user', createdAt: '2026-12-23T06:00:00Z' });
  user.turn = user.id;
  const running = thread([user], { state: 'running', turnStartedAt: '2026-12-23T07:00:00Z', quietSince: '2026-12-23T07:05:00Z' });
  const row = timelineRows(running, new Set()).find((r) => r.type === 'working');
  assert.ok(row?.type === 'working' && row.since === '2026-12-23T07:00:00Z' && row.quietSince === '2026-12-23T07:05:00Z');
});
