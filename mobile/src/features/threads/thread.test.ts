import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { agentStatus, leadStatus, liveStatus, rank, workLabel } from './activity.ts';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import { advance, applyChatEvents, behind, catchUp, chatKey, chatLoad, gapOf, joinGap, mergeLatest, prependPage, reread, resetChatEvents, withChanged, withItem } from './thread.ts';

const at = (s: number) => new Date(Date.UTC(2026, 9, 15, 12, 0, s)).toISOString();
const item = (id: string, kind: string, more: Partial<T.ChatItem> = {}): T.ChatItem => ({ id, turn: 'u1', kind, createdAt: at(Number(id.replace(/\D/g, '')) || 0), updatedAt: at(0), ...more });
const session = (state = 'ready'): T.ChatSession => ({ state, tool: 'claude', options: [], commands: [] });
const thread = (items: T.ChatItem[], seq = 1, state = 'ready'): T.ChatThread => ({ agent: 'web/lead', seq, session: session(state), items });
const agent = (more: Partial<T.Agent>): T.Agent => ({ ref: 'web/a', project: 'web', name: 'a', state: 'running', ...more }) as T.Agent;

test('events apply in order, and a missing one asks for the thread again', () => {
  const th = thread([item('u1', 'user', { text: 'hi' })]);
  const next = advance(th, [
    { agent: 'web/lead', seq: 2, item: item('a2', 'assistant', { text: 'Hel', streaming: true }) },
    { agent: 'web/lead', seq: 3, append: { id: 'a2', text: 'lo' } },
  ]);
  assert.notEqual(next, 'gap');
  if (next === 'gap') return;
  assert.equal(next.seq, 3);
  assert.equal(next.items.at(-1)?.text, 'Hello');
  // Old events are skipped; a jump is a gap.
  assert.equal(advance(next, [{ agent: 'web/lead', seq: 2, cleared: true }]), next);
  assert.equal(advance(next, [{ agent: 'web/lead', seq: 5, cleared: true }]), 'gap');
});

test('a rollback drops what came after, and clearing drops everything', () => {
  const th = thread([item('u1', 'user'), item('a2', 'assistant'), item('u3', 'user')]);
  const back = advance(th, [{ agent: 'web/lead', seq: 2, after: 'a2' }]);
  assert.deepEqual(back !== 'gap' && back.items.map((i) => i.id), ['u1', 'a2']);
  const cleared = advance(th, [{ agent: 'web/lead', seq: 2, cleared: true }]);
  assert.deepEqual(cleared !== 'gap' && cleared.items, []);
});

test('an older page goes in front, without repeating what is held', () => {
  const th = { ...thread([item('u3', 'user'), item('a4', 'assistant')]), older: true };
  const page = { ...thread([item('u1', 'user'), item('a2', 'assistant'), item('u3', 'user')]), older: false };
  const joined = prependPage(th, page);
  assert.deepEqual(joined.items.map((i) => i.id), ['u1', 'a2', 'u3', 'a4']);
  assert.equal(joined.older, false);
});

test('the status line says what the running turn does', () => {
  const tool = item('t2', 'tool', { tool: { callId: 'c', title: 'npm test', kind: 'execute', status: 'in_progress', command: 'npm test' } });
  const running = liveStatus(thread([item('u1', 'user'), tool], 2, 'running'));
  assert.equal(running?.command, 'npm test');
  assert.equal(running?.tone, 'live');
  assert.equal(running?.since, at(1));

  // A quiet lead's work is folded away in its chat, and here.
  assert.equal(liveStatus(thread([item('u1', 'user', { quiet: true }), tool], 2, 'running'))?.text, 'Working…');
  assert.equal(liveStatus(thread([item('u1', 'user', { quiet: true }), tool], 2, 'running'))?.command, undefined);

  const perm = item('p3', 'permission', { permission: { callId: 'c', title: 'Edit main.go', options: [] } });
  assert.equal(liveStatus(thread([item('u1', 'user'), perm], 3, 'waiting'))?.tone, 'urgent');

  const writing = liveStatus(thread([item('u1', 'user'), item('a2', 'assistant', { streaming: true })], 2, 'running'));
  assert.equal(writing?.text, 'Writing…');

  const done = thread([item('u1', 'user', { result: { stopReason: 'end_turn' } as T.ChatTurnResult }), item('a2', 'assistant')]);
  assert.equal(liveStatus(done), undefined);
  assert.equal(leadStatus('ready', done).text, 'Idle');
  assert.equal(leadStatus(undefined, undefined).text, 'Not started');
});

test("an agent's line is the rail's word when its chat shows nothing live", () => {
  assert.equal(agentStatus(agent({ chat: 'waiting' }), undefined).tone, 'urgent');
  assert.equal(agentStatus(agent({ chat: 'running', stalledSince: at(0) }), undefined).text, 'Stalled');
  assert.equal(agentStatus(agent({ state: 'stopped' }), undefined).text, 'Stopped');
  assert.ok(rank(agent({ chat: 'waiting' })) < rank(agent({ chat: 'running' })));
  assert.ok(rank(agent({ chat: 'running' })) < rank(agent({ state: 'stopped' })));
  // One in its project's queue says its place, and isn't among the finished.
  const queued = agent({ state: 'queued', queuePosition: 2 });
  assert.deepEqual([agentStatus(queued, undefined).text, agentStatus(queued, undefined).live], ['Queued #2', false]);
  assert.ok(rank(queued) < rank(agent({ state: 'stopped' })));
});

test('work rows name the file or command', () => {
  assert.equal(workLabel(item('t', 'tool', { tool: { callId: 'c', title: 'Read', kind: 'read', status: 'in_progress', paths: ['/w/src/app.ts'] } })), 'Reading app.ts');
  assert.equal(workLabel(item('t', 'tool', { tool: { callId: 'c', title: 'Run', kind: 'execute', status: 'completed', command: 'go test ./...' } })), 'go test ./...');
});

test('a chat whose thread is off yet, or failed, never loads forever', () => {
  const off = { isLoading: false, error: null };
  const loading = { isLoading: true, error: null };
  const failed = { isLoading: false, error: new Error('took too long') };
  // Waiting on the chat's own first read, or on what finds it (the agent, the lead's session).
  assert.deepEqual(chatLoad(loading, [off]), { kind: 'loading' });
  assert.deepEqual(chatLoad(off, [loading]), { kind: 'loading' });
  // A lead's chat that hasn't started, or an agent still starting: the thread is off, and that's not loading.
  assert.deepEqual(chatLoad(off, [off, off]), { kind: 'ready' });
  // A read that failed is said, whichever it was, rather than spinning.
  assert.deepEqual(chatLoad(failed, [off]), { kind: 'error', error: 'took too long' });
  assert.deepEqual(chatLoad(off, [failed]), { kind: 'error', error: 'took too long' });
  // A thread held stays on screen when reading it again fails.
  assert.deepEqual(chatLoad({ ...failed, data: thread([]) }, [off]), { kind: 'ready' });
});

test("a thought's streamed text isn't kept: the phone reads it lean", () => {
  const th = thread([item('th1', 'thought', { text: 'Thinking…', trimmed: true }), item('a2', 'assistant', { text: 'Hi' })]);
  const next = advance(th, [
    { agent: 'web/lead', seq: 2, append: { id: 'th1', text: ' a lot more' } },
    { agent: 'web/lead', seq: 3, append: { id: 'a2', text: ' there' } },
  ]);
  assert.notEqual(next, 'gap');
  if (next === 'gap') return;
  assert.equal(next.items[0].text, 'Thinking…');
  assert.equal(next.items[1].text, 'Hi there');
});

test('reading a chat again puts its latest page in place, keeping older pages held', () => {
  const held = { ...thread([item('u1', 'user'), item('a2', 'assistant'), item('u3', 'user'), item('a4', 'assistant', { text: 'old' })], 4), older: true };
  // The page reaches back to what's held: what's before it stays, the rest is the page's.
  const page = { ...thread([item('u3', 'user'), item('a4', 'assistant', { text: 'new' }), item('u5', 'user')], 9), older: true };
  const merged = mergeLatest(held, page);
  assert.deepEqual(merged.items.map((it) => it.id), ['u1', 'a2', 'u3', 'a4', 'u5']);
  assert.equal(merged.items[3].text, 'new');
  assert.equal(merged.seq, 9);
  assert.equal(merged.older, true);
  // One that holds the whole chat replaces it.
  const whole = { ...thread([item('u3', 'user')], 12), older: false };
  assert.equal(mergeLatest(held, whole), whole);
  assert.equal(mergeLatest(undefined, page), page);
});

test('a thread read while events came applies those after it, and a slim session keeps its options', () => {
  resetChatEvents();
  const qc = new QueryClient();
  const options = [{ id: 'model', name: 'Model', category: 'model', type: 'select', value: 'opus', choices: [] }] as T.ChatOption[];
  qc.setQueryData(chatKey('web/lead'), { ...thread([item('u1', 'user')], 1), session: { ...session(), options } });
  applyChatEvents(qc, [
    { agent: 'web/lead', seq: 2, item: item('a2', 'assistant', { text: 'Hel' }) },
    { agent: 'web/lead', seq: 3, append: { id: 'a2', text: 'lo' } },
    { agent: 'web/lead', seq: 4, session: session('running'), same: { options: true, commands: true } },
  ]);
  const now = qc.getQueryData<T.ChatThread>(chatKey('web/lead'))!;
  assert.equal(now.items.at(-1)?.text, 'Hello');
  assert.equal(now.session.state, 'running');
  assert.deepEqual(now.session.options, options);
  // A page read at seq 2 is brought up to date by the events it missed.
  const late = catchUp('web/lead', thread([item('u1', 'user'), item('a2', 'assistant', { text: 'Hel' })], 2));
  assert.equal(late.seq, 4);
  assert.equal(late.items.at(-1)?.text, 'Hello');
});

test('a missed event reads the thread again without cancelling a read under way', () => {
  resetChatEvents();
  const qc = new QueryClient();
  let reads = 0;
  let finish: (t: T.ChatThread) => void = () => {};
  const key = chatKey('web/a');
  qc.setQueryData(key, thread([item('u1', 'user')], 1));
  // Watched, as a screen would, so invalidating reads it.
  const unsub = new QueryObserver(qc, { queryKey: key, queryFn: () => new Promise<T.ChatThread>((resolve) => ((reads++, (finish = resolve)))), staleTime: Infinity }).subscribe(() => {});
  applyChatEvents(qc, [{ agent: 'web/a', seq: 5, cleared: true }]);
  applyChatEvents(qc, [{ agent: 'web/a', seq: 7, cleared: true }]);
  assert.equal(reads, 1);
  finish(thread([], 7));
  unsub();
});

test('a stream that opens first reads again only what is stale or under way', () => {
  const q = (key: string, ago: number, data?: unknown) => ({ queryKey: [key], state: { dataUpdatedAt: 1_000_000 - ago, data } });
  const first = reread(true, 1_000_000);
  assert.equal(first(q('projects', 1_000)), false);
  assert.equal(first(q('projects', 60_000)), true);
  assert.equal(first(q('chat', 1_000, thread([], 1, 'ready'))), false);
  assert.equal(first(q('chat', 1_000, thread([], 1, 'running'))), true);
  assert.equal(reread(false, 1_000_000)(q('projects', 1_000)), true);
});

const run = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => item(`m${from + i}`, 'user', { text: 'x' }));
const idsOf = (t: T.ChatThread) => t.items.map((it) => it.id);

test('a page that does not reach what is held leaves it on screen, with a gap between', () => {
  const held = { ...thread(run(1, 3)), older: true };
  const next = mergeLatest(held, { ...thread(run(8, 9), 9), older: true });
  assert.deepEqual(idsOf(next), ['m1', 'm2', 'm3', 'gap:m8', 'm8', 'm9']);
  assert.equal(next.seq, 9);
  // Read again: the gap stays while the page is after it.
  assert.deepEqual(idsOf(mergeLatest(next, { ...thread(run(8, 10), 10), older: true })), ['m1', 'm2', 'm3', 'gap:m8', 'm8', 'm9', 'm10']);
  // A second gap: only the last is kept.
  const twice = mergeLatest(next, { ...thread(run(20, 21), 21), older: true });
  assert.deepEqual(idsOf(twice), ['m8', 'm9', 'gap:m20', 'm20', 'm21']);
  assert.equal(twice.older, true);
});

test('a chat that went back, or was cleared, is what the page says', () => {
  const held = { ...thread(run(10, 12)), older: true };
  assert.deepEqual(idsOf(mergeLatest(held, { ...thread(run(4, 6)), older: true })), ['m4', 'm5', 'm6']);
  assert.deepEqual(idsOf(mergeLatest(held, thread(run(20, 21)))), ['m20', 'm21']);
});

test('reading a gap moves it up a page, and closes it where the page meets what was held', () => {
  const split = mergeLatest({ ...thread(run(1, 3)), older: true }, { ...thread(run(9, 10)), older: true });
  const up = joinGap(split, { ...thread(run(6, 8)), older: true });
  assert.deepEqual(idsOf(up), ['m1', 'm2', 'm3', 'gap:m6', 'm6', 'm7', 'm8', 'm9', 'm10']);
  const met = joinGap(up, { ...thread(run(3, 5)), older: true });
  assert.deepEqual(idsOf(met), ['m1', 'm2', 'm3', 'm4', 'm5', 'm6', 'm7', 'm8', 'm9', 'm10']);
  assert.equal(gapOf(met), -1);
  // It may reach past all that was held, or find nothing before it.
  assert.deepEqual(idsOf(joinGap(up, { ...thread(run(0, 5)), older: true })).slice(0, 4), ['m0', 'm1', 'm2', 'm3']);
  assert.equal(gapOf(joinGap(up, thread([]))), -1);
  assert.equal(joinGap(met, thread(run(1, 2))), met);
});

test('a message just sent shows once, whichever of its answer and its event comes first', () => {
  const sent = item('m5', 'user', { text: 'hi' });
  const th = withItem(thread(run(1, 2)), sent);
  assert.deepEqual(idsOf(th), ['m1', 'm2', 'm5']);
  assert.equal(withItem(th, sent), th);
  const after = advance(th, [{ agent: 'web/lead', seq: 2, item: sent }]);
  assert.notEqual(after, 'gap');
  if (after !== 'gap') assert.deepEqual(idsOf(after), ['m1', 'm2', 'm5']);
});

test('what is being read as the stream opens is not read twice, but a list after a drop', () => {
  const q = (key: string, fetchStatus: string) => ({ queryKey: [key], state: { dataUpdatedAt: 0, data: undefined, fetchStatus } });
  assert.equal(reread(true, 1_000_000)(q('projects', 'fetching')), false);
  // Asked before the stream heard anything: it may miss what came between.
  assert.equal(reread(false, 1_000_000)(q('projects', 'fetching')), true);
  assert.equal(reread(false, 1_000_000)(q('chat', 'fetching')), false);
  for (const first of [true, false]) assert.equal(reread(first, 1_000_000)(q('projects', 'idle')), true);
});

test('a chat that went on between its read and the stream is behind', () => {
  const held = thread(run(1, 2), 7);
  assert.equal(behind(held, 7), false);
  assert.equal(behind(held, 9), true);
  // Its events brought it past what was read.
  assert.equal(behind({ ...held, seq: 12 }, 9), false);
});

test('a message sent again that arrived long ago is not put at the end', () => {
  const th = thread(run(5, 6));
  assert.equal(withItem(th, item('m1', 'user', { text: 'old' })), th);
});

test('the chat on screen, read beside the stream, is not read again when it opens', () => {
  const chat = (dataUpdatedAt: number) => ({ queryKey: ['chat', 'web/lead'], state: { dataUpdatedAt, data: thread([], 1, 'running'), fetchStatus: 'idle' } });
  assert.equal(reread(false, 2_000, 1_000)(chat(1_500)), false);
  assert.equal(reread(false, 2_000, 1_000)(chat(900)), true);
});

test('a message answered before the page comes does not take what is held with it', () => {
  // A long drop: m1 to m3 held, m4 to m9 missed, m10 waiting and sent first.
  const held = withItem({ ...thread(run(1, 3)), older: true }, item('m10', 'user', { text: 'sent' }));
  const next = mergeLatest(held, { ...thread(run(8, 10), 10), older: true });
  assert.deepEqual(idsOf(next), ['m1', 'm2', 'm3', 'gap:m8', 'm8', 'm9', 'm10']);
  assert.equal(next.older, true);
  // Several of them, and a page that does reach what is held.
  const two = withItem(held, item('m11', 'user', { text: 'sent too' }));
  assert.deepEqual(idsOf(mergeLatest(two, { ...thread(run(9, 11), 11), older: true })), ['m1', 'm2', 'm3', 'gap:m9', 'm9', 'm10', 'm11']);
  assert.deepEqual(idsOf(mergeLatest(two, { ...thread(run(3, 11), 11), older: true })), ['m1', 'm2', ...idsOf(thread(run(3, 11)))]);
});

test('a page read just before a message arrived keeps it, once', () => {
  const held = withItem({ ...thread(run(1, 3)), older: true }, item('m10', 'user', { text: 'sent' }));
  const far = mergeLatest(held, { ...thread(run(8, 9), 9), older: true });
  assert.deepEqual(idsOf(far), ['m1', 'm2', 'm3', 'gap:m8', 'm8', 'm9', 'm10']);
  const near = mergeLatest(held, { ...thread(run(2, 4), 4), older: true });
  assert.deepEqual(idsOf(near), ['m1', 'm2', 'm3', 'm4', 'm10']);
  // In a chat a page holds whole, too.
  assert.deepEqual(idsOf(mergeLatest(held, thread(run(1, 4), 4))), ['m1', 'm2', 'm3', 'm4', 'm10']);
  // Not in the next either: the chat went back past it.
  assert.deepEqual(idsOf(mergeLatest(near, { ...thread(run(2, 4), 5), older: true })), ['m1', 'm2', 'm3', 'm4']);
});

test('a page that covers all after a gap, and not the gap, keeps what is before it', () => {
  const split = mergeLatest({ ...thread(run(1, 3)), older: true }, { ...thread(run(8, 9)), older: true });
  assert.deepEqual(idsOf(mergeLatest(split, { ...thread(run(6, 9), 9), older: true })), ['m1', 'm2', 'm3', 'gap:m6', 'm6', 'm7', 'm8', 'm9']);
});

test('a page that starts at a message just sent leaves a gap before it, unless events brought it', () => {
  const sent = item('m10', 'user', { text: 'sent' });
  const held = withItem({ ...thread(run(1, 3)), older: true }, sent);
  const page = { ...thread([sent, ...run(11, 12)]), older: true };
  const merged = mergeLatest(held, page);
  assert.equal(gapOf(merged), 3);
  assert.deepEqual(merged.items.map((it) => it.id).filter((id) => !id.startsWith('gap')), ['m1', 'm2', 'm3', 'm10', 'm11', 'm12']);
  // Its event came next after what is held: nothing is missing.
  const known = advance(held, [{ agent: held.agent, seq: held.seq + 1, item: sent } as Parameters<typeof advance>[1][number]]);
  assert.notEqual(known, 'gap');
  assert.equal(gapOf(mergeLatest(known as T.ChatThread, page)), -1);
});

test('the answer to a change goes in place, unless its event brought something newer', () => {
  const held = thread([item('u1', 'user'), item('m2', 'aside', { text: 'one', delivery: 'waiting', updatedAt: at(5) })]);
  const edited = item('m2', 'aside', { text: 'two', delivery: 'waiting', updatedAt: at(6) });
  assert.equal(withChanged(held, edited).items[1], edited);
  const sent = thread([item('u1', 'user'), item('m2', 'aside', { text: 'two', delivery: 'sent', updatedAt: at(7) })]);
  assert.equal(withChanged(sent, edited), sent);
  assert.equal(withChanged(held, item('m9', 'aside')), held);
});
