// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { avatarMood, awaiting, chatLabel, isAsking, frozenTip, memoryHold, onHold, rank, settled, statusTip, summarizeStatus } from './agentStatus.ts';

const agent = (state: string, chat?: string): T.Agent => ({ state, chat }) as T.Agent;

test('chat waiting for you beats everything else', () => {
  assert.deepEqual(chatLabel(agent('running', 'waiting')), { text: 'Needs you', tone: 'urgent' });
});

test('a broken machine needs attention even mid-chat', () => {
  assert.deepEqual(chatLabel(agent('incomplete')), { text: 'Needs attention', tone: 'error' });
  assert.deepEqual(chatLabel(agent('missing')), { text: 'Missing', tone: 'error' });
});

test('initializing shows as live, not as needing attention', () => {
  assert.deepEqual(chatLabel(agent('initializing')), { text: 'Initializing', tone: 'live' });
});

test('an agent waiting for the base image says so, and reads as on its way', () => {
  const waiting = { ...agent('initializing'), waitingForImage: true } as T.Agent;
  assert.deepEqual(chatLabel(waiting), { text: 'Waiting for the base image', tone: 'live' });
  assert.equal(avatarMood(waiting), 'sleeping');
});

test('a running chat is Working, an idle one is Idle or Starting', () => {
  assert.deepEqual(chatLabel(agent('running', 'running')), { text: 'Working', tone: 'live' });
  assert.deepEqual(chatLabel(agent('running', 'starting')), { text: 'Starting', tone: 'muted' });
  assert.deepEqual(chatLabel(agent('running')), { text: 'Idle', tone: 'muted' });
});

test('a stalled turn is Stalled, not Working, and a stopped chat is not Idle', () => {
  const stalled = { ...agent('running', 'running'), stalledSince: '2026-09-29T18:00:00Z' } as T.Agent;
  assert.deepEqual(chatLabel(stalled), { text: 'Stalled', tone: 'error' });
  assert.equal(avatarMood(stalled), 'error');
  assert.equal(settled(stalled), false);
  assert.deepEqual(chatLabel(agent('running', 'error')), { text: 'Chat stopped', tone: 'error' });
  // Stopped with its machine, the chat's error is old news.
  assert.deepEqual(chatLabel(agent('stopped', 'error')), { text: 'Stopped', tone: 'muted' });
});

test('a queued agent shows its place in line, and the daemon\'s reason as its tip', () => {
  const queued = { ...agent('queued'), queuePosition: 2, waiting: 'Waiting: 2 agents running' } as T.Agent;
  assert.deepEqual(chatLabel(queued), { text: 'Queued #2', tone: 'muted' });
  assert.equal(statusTip(queued), 'Waiting: 2 agents running');
});

test('commands paused by pausing whole agents show as a warning; nothing shows them waiting', () => {
  const since = '2026-10-10T10:00:00Z';
  const paused = { ...agent('running', 'running'), memory: { paused: 1, since } } as T.Agent;
  assert.deepEqual(chatLabel(paused), { text: 'Paused for memory', tone: 'warning' });
  assert.match(memoryHold(paused)?.tip ?? '', /resume by themselves/);
  // Commands no longer wait for memory: a daemon before 19 Nov 2026 saying so shows nothing.
  const waiting = { ...agent('running', 'ready'), memory: { waiting: 2, since } } as T.Agent;
  assert.equal(memoryHold(waiting), undefined);
  assert.deepEqual(chatLabel({ ...paused, memory: { since } } as T.Agent), { text: 'Working', tone: 'live' });
  assert.equal(memoryHold({ ...paused, state: 'stopped' }), undefined);
  // The tip says what holds them now, as the fleet judged it.
  const gib = 1024 ** 3;
  const falling = { ...paused, memory: { paused: 1, since, why: 'falling', rate: 200 * 1024 ** 2, available: 5.9 * gib, total: 17.8 * gib } } as T.Agent;
  assert.match(memoryHold(falling)?.tip ?? '', /falling 200\.0 MiB a second/);
  // Needing you still comes first, and a hold isn't settled.
  assert.deepEqual(chatLabel({ ...paused, chat: 'waiting' } as T.Agent), { text: 'Needs you', tone: 'urgent' });
  assert.equal(settled(paused), false);
});

test('a whole machine paused or waiting for memory says its place in line, in its row and its chat', () => {
  const since = '2026-10-22T10:00:00Z';
  const gib = 1024 ** 3;
  // Frozen mid-turn: its chat still says running, and the machine paused.
  const frozen = { ...agent('paused', 'running'), memory: { machine: 'paused', ahead: 2, since, why: 'stalling', stalled: 40 } } as T.Agent;
  assert.deepEqual(chatLabel(frozen), { text: 'Paused: waiting for memory, 3rd in line', tone: 'warning' });
  assert.match(statusTip(frozen) ?? '', /resumes by itself once memory is back, oldest first.*take turns.*stalled on it 40%/);
  assert.deepEqual(memoryHold(frozen), { text: 'Paused: waiting for memory, 3rd in line', tip: statusTip(frozen) });
  // Waiting to boot, while it is being made.
  const booting = { ...agent('initializing'), memory: { machine: 'waiting', since, why: 'low', available: gib, total: 16 * gib } } as T.Agent;
  assert.deepEqual(chatLabel(booting), { text: 'On hold: waiting for memory, 1st in line', tone: 'warning' });
  assert.match(statusTip(booting) ?? '', /memory to boot it/);
});

test('an agent On hold to boot says why, with no place in line, and stops saying it once it runs', () => {
  // Its turn: a few seconds after the machine before it.
  const waiting = { ...agent('stopped'), hold: 'memory', memory: { machine: 'waiting', since: '2026-11-06T10:00:00Z', why: 'turn' } } as T.Agent;
  assert.deepEqual(chatLabel(waiting), { text: 'On hold: starting', tone: 'warning' });
  assert.match(statusTip(waiting) ?? '', /a few seconds apart/);
  assert.doesNotMatch(statusTip(waiting) ?? '', /memory|in line/);
  // The user's computer below its hard floor: it says so.
  const forHost = { ...waiting, memory: { ...waiting.memory, why: 'host' } } as T.Agent;
  assert.deepEqual(chatLabel(forHost), { text: 'On hold: waiting for your computer', tone: 'warning' });
  assert.match(statusTip(forHost) ?? '', /nearly out of memory outside AgentBox’s VM/);
  // Back from a restart, before the daemon has it in line again.
  const noPlace = { ...agent('stopped'), hold: 'memory' } as T.Agent;
  assert.deepEqual(chatLabel(noPlace), { text: 'On hold: starting', tone: 'warning' });
  const idle = { ...agent('stopped'), hold: 'idle' } as T.Agent;
  assert.deepEqual(chatLabel(idle), { text: 'On hold: idle', tone: 'muted' });
  assert.match(statusTip(idle) ?? '', /opening it, a message or its lead starts it again/);
  assert.equal(onHold({ ...agent('running'), hold: 'idle' } as T.Agent), undefined);
  // After AgentBox stopped unexpectedly, until you resume it: not memory.
  const restart = { ...agent('stopped'), hold: 'restart' } as T.Agent;
  assert.deepEqual(chatLabel(restart), { text: 'On hold: AgentBox stopped unexpectedly', tone: 'warning' });
  assert.match(statusTip(restart) ?? '', /Resume all, a message or starting it carries on/);
  assert.equal(onHold({ ...agent('running'), hold: 'restart' } as T.Agent), undefined);
});

test('a machine or a command paused with swap full says pausing it frees nothing', () => {
  const since = '2026-10-23T01:14:00Z';
  const frozen = { ...agent('paused', 'running'), memory: { machine: 'paused', ahead: 1, since, why: 'low', swapFull: true } } as T.Agent;
  assert.deepEqual(chatLabel(frozen), { text: 'Paused, swap full: waiting for memory, 2nd in line', tone: 'warning' });
  assert.match(statusTip(frozen) ?? '', /swap is full.*frees nothing/);
  const build = { ...agent('running', 'running'), memory: { paused: 1, since, why: 'low', swapFull: true } } as T.Agent;
  assert.equal(memoryHold(build)?.text, 'Paused for memory, swap full');
  assert.match(memoryHold(build)?.tip ?? '', /frees nothing/);
});

test('paused and stopped machines show their own state', () => {
  assert.deepEqual(chatLabel(agent('paused')), { text: 'Paused', tone: 'muted' });
  assert.deepEqual(chatLabel(agent('stopped')), { text: 'Stopped', tone: 'muted' });
});

test('an agent idle reclaim holds reads as idle with its memory reclaimed, until it works again', () => {
  const frozen = { ...agent('running', 'ready'), outcome: 'done', reclaimed: 'frozen' } as T.Agent;
  assert.deepEqual(chatLabel(frozen), { text: 'Idle, memory reclaimed', tone: 'muted' });
  assert.match(statusTip(frozen) ?? '', /frozen/);
  const stopped = { ...agent('stopped'), reclaimed: 'stopped' } as T.Agent;
  assert.deepEqual(chatLabel(stopped), { text: 'Idle, memory reclaimed', tone: 'muted' });
  assert.match(statusTip(stopped) ?? '', /message starts it again/);
  // A turn that started before the daemon caught up is working, and a
  // question it asked still needs you.
  assert.equal(chatLabel({ ...frozen, chat: 'running' }).text, 'Working');
  assert.equal(chatLabel({ ...frozen, outcome: 'asking' }).text, 'Waiting for an answer');
});

test('rank puts what needs you first, then running, paused, then the rest', () => {
  assert.equal(rank(agent('running', 'waiting')), 0);
  assert.equal(rank(agent('incomplete')), 0);
  assert.equal(rank(agent('running')), 1);
  assert.equal(rank(agent('paused')), 2);
  assert.equal(rank(agent('stopped')), 3);
});

test('initializing does not jump the queue the way needing you does', () => {
  assert.equal(rank(agent('initializing')), rank(agent('running')));
  assert.ok(rank(agent('initializing')) > rank(agent('incomplete')));
});

test('settled is true only for a quiet, non-starting agent', () => {
  assert.equal(settled(agent('running')), true);
  assert.equal(settled(agent('paused')), true);
  assert.equal(settled(agent('running', 'starting')), false);
  assert.equal(settled(agent('running', 'waiting')), false);
  assert.equal(settled(agent('running', 'running')), false);
});

test('initializing is not settled: it is still moving', () => {
  assert.equal(settled(agent('initializing')), false);
});

test('avatarMood reads error, sleeping, asking, working and idle from state and chat', () => {
  assert.equal(avatarMood({ state: 'incomplete' }), 'error');
  assert.equal(avatarMood({ state: 'running', chat: 'error' }), 'error');
  assert.equal(avatarMood({ state: 'paused' }), 'sleeping');
  assert.equal(avatarMood({ state: 'running', chat: 'waiting' }), 'asking');
  assert.equal(avatarMood({ state: 'running' }, true), 'asking');
  assert.equal(avatarMood({ state: 'running', chat: 'running' }), 'working');
  assert.equal(avatarMood({ state: 'running', chat: 'starting' }), 'working');
  assert.equal(avatarMood({ state: 'running' }), 'idle');
});

test('initializing does not read as broken the way incomplete does', () => {
  assert.equal(avatarMood({ state: 'incomplete' }), 'error');
  assert.notEqual(avatarMood({ state: 'initializing' }), 'error');
});

const question = (ref: string, status: string, kind?: string): T.Question => ({ ref, status, kind }) as T.Question;

test('isAsking is true for an escalated question, or a pending one with a kind', () => {
  const questions = [question('agent-01', 'escalated'), question('agent-02', 'pending', 'credential'), question('agent-03', 'pending')];
  assert.equal(isAsking(questions, 'agent-01'), true);
  assert.equal(isAsking(questions, 'agent-02'), true);
  assert.equal(isAsking(questions, 'agent-03'), false);
  assert.equal(isAsking(questions, 'agent-04'), false);
  assert.equal(isAsking(undefined, 'agent-01'), false);
});

test('summarizeStatus groups agents by label and counts them', () => {
  const items = summarizeStatus([agent('running'), agent('running'), agent('paused')]);
  assert.deepEqual(items, [
    { text: 'Idle', tone: 'muted', count: 2 },
    { text: 'Paused', tone: 'muted', count: 1 },
  ]);
});

test('summarizeStatus orders groups by urgency, not by first appearance', () => {
  const items = summarizeStatus([agent('paused'), agent('running', 'waiting'), agent('running', 'running')]);
  assert.deepEqual(
    items.map((i) => i.text),
    ['Needs you', 'Working', 'Paused'],
  );
});

test('a turn that ended on background work is Awaiting, kept out of Finished, until the work ends', () => {
  const waiting = { ...agent('running', 'ready'), background: ['Watch CI run 42'] } as T.Agent;
  assert.deepEqual(chatLabel(waiting), { text: 'Awaiting', tone: 'live' });
  assert.ok(awaiting(waiting));
  assert.ok(!settled(waiting), 'an awaiting agent went into Finished');
  // The work ends and wakes it: Working, whatever is still listed.
  assert.deepEqual(chatLabel({ ...waiting, chat: 'running' }), { text: 'Working', tone: 'live' });
  // Its follow-up turn ends with nothing pending: Idle, and Finished.
  const done = { ...waiting, background: undefined };
  assert.deepEqual(chatLabel(done), { text: 'Idle', tone: 'muted' });
  assert.ok(settled(done));
  // A stopped machine has nothing running, whatever it last said.
  assert.equal(chatLabel({ ...waiting, state: 'stopped' }).text, 'Stopped');
});

test('how its last turn left it: asking, stopped on an error, done, resuming', () => {
  const left = (outcome: string, outcomeNote?: string, chat = 'ready') => ({ ...agent('running', chat), outcome, outcomeNote }) as T.Agent;
  const asking = left('asking', 'Launch, change, or stop?');
  assert.deepEqual(chatLabel(asking), { text: 'Waiting for an answer', tone: 'urgent' });
  assert.equal(statusTip(asking), 'It ended its turn asking: Launch, change, or stop?');
  assert.equal(avatarMood(asking), 'asking');
  assert.equal(rank(asking), 0);
  assert.equal(settled(asking), false);
  const failed = left('failed', 'WebSocket closed with code 1006');
  assert.deepEqual(chatLabel(failed), { text: 'Stopped on an error', tone: 'error' });
  assert.equal(statusTip(failed), 'WebSocket closed with code 1006');
  assert.equal(avatarMood(failed), 'error');
  assert.equal(settled(failed), false);
  // Done and idle are both finished: the rail folds them into Finished.
  assert.deepEqual(chatLabel(left('done')), { text: 'Done', tone: 'muted' });
  assert.equal(settled(left('done')), true);
  assert.deepEqual(chatLabel(left('idle')), { text: 'Idle', tone: 'muted' });
  // A turn being carried on after a restart, while its machine starts.
  assert.deepEqual(chatLabel({ ...left('resuming'), state: 'stopped' } as T.Agent), { text: 'Resuming', tone: 'live' });
  // A running turn is working, whatever the last one said.
  assert.deepEqual(chatLabel(left('asking', 'Which?', 'running')), { text: 'Working', tone: 'live' });
  assert.equal(statusTip(left('asking', 'Which?', 'running')), undefined);
  // Background work it waits on still reads as awaiting, not as how the turn before it ended.
  assert.equal(chatLabel({ ...left('done'), background: ['Watch CI run 42'] } as T.Agent).text, 'Awaiting');
});

test('paused on a usage limit: neither finished nor failed, with the time it resumes', () => {
  const base = { ...agent('running', 'ready'), outcome: 'limited' } as T.Agent;
  const timed = chatLabel({ ...base, outcomeUntil: '2026-10-15T16:11:00Z' });
  assert.match(timed.text, /^Paused: usage limit, resumes at /);
  assert.equal(timed.tone, 'warning');
  assert.deepEqual(chatLabel(base), { text: 'Paused: usage limit', tone: 'warning' });
  // Not settled: the rail keeps it out of Finished while it waits.
  assert.equal(settled(base), false);
  // A turn running on it is working, whatever the last one said.
  assert.equal(chatLabel({ ...base, chat: 'running' } as T.Agent).text, 'Working');
});

test('an agent being made is starting whatever its chat says, and never needs you', () => {
  for (const chat of ['waiting', 'error', 'running', undefined]) {
    for (const state of ['initializing', 'queued']) {
      const a = agent(state, chat);
      assert.deepEqual(chatLabel(a), state === 'queued' ? { text: 'Queued #1', tone: 'muted' } : { text: 'Initializing', tone: 'live' }, `${state}/${chat}`);
      assert.equal(avatarMood(a), 'sleeping', `${state}/${chat}`);
      assert.equal(rank(a), 1, `${state}/${chat}`);
    }
  }
});

test('frozen: a machine paused for memory says its place in line, idle reclaim says it is idle', () => {
  const paused = { ...agent('running', 'ready'), memory: { machine: 'paused', ahead: 2 } } as T.Agent;
  assert.match(frozenTip(paused)!, /number 3 in line to resume/);
  const idle = { ...agent('running', 'ready'), reclaimed: 'frozen' } as T.Agent;
  assert.match(frozenTip(idle)!, /Frozen while idle/);
  // Working again, waiting to boot, or untouched: not frozen.
  assert.equal(frozenTip({ ...idle, chat: 'running' } as T.Agent), undefined);
  assert.equal(frozenTip({ ...agent('running', 'ready'), memory: { machine: 'waiting', ahead: 1 } } as T.Agent), undefined);
  assert.equal(frozenTip(agent('running', 'ready')), undefined);
});

test('rank puts an agent with a pending question first, stably', () => {
  const idle = agent('running', 'ready');
  assert.equal(rank(idle), 1);
  assert.equal(rank(idle, true), 0);
  assert.equal(rank(agent('paused'), true), 2);
  assert.equal(rank(agent('initializing'), true), 1);
  const list = [
    { ...agent('running', 'running'), ref: 'a' },
    { ...agent('running', 'ready'), ref: 'b' },
    { ...agent('running', 'waiting'), ref: 'c' },
    { ...agent('running', 'ready'), ref: 'd' },
  ] as T.Agent[];
  const asks = (a: T.Agent) => a.ref === 'd';
  const order = list.toSorted((x, y) => rank(x, asks(x)) - rank(y, asks(y))).map((a) => a.ref);
  assert.deepEqual(order, ['c', 'd', 'a', 'b']);
});

test('an agent whose pool can’t be reached says so, whatever it last was', () => {
  for (const a of [agent('running', 'running'), agent('running', 'waiting'), agent('unknown'), agent('stopped')]) {
    const away = { ...a, unreachable: true } as T.Agent;
    assert.deepEqual(chatLabel(away), { text: 'No connection to its pool', tone: 'warning' });
    assert.match(statusTip(away) ?? '', /may still be working/);
  }
});
