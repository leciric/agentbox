import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../shared/api.ts';
import { TrayLists } from './traylists.ts';
import { trayStatus } from './traymodel.ts';

const agent = (name: string, chat: string) => ({ ref: `web/${name}`, project: 'web', name, title: '', state: 'running', chat }) as T.Agent;
const chatEvent = (name: string, state: string) => ({ type: 'chat', data: { agent: `web/${name}`, seq: 1, session: { state } } });

// source answers each path when told to, so that events can come in between.
function source(agents: () => T.Agent[]) {
  const asked: string[] = [];
  const held = new Map<string, () => void>();
  let hold = '';
  const answer = (path: string): unknown => (path === '/v1/agents' ? agents() : path === '/v1/projects' ? [] : { items: [], total: 0 });
  return {
    asked,
    holdOn: (path: string) => (hold = path),
    release: (path: string) => held.get(path)!(),
    get: <V>(full: string): Promise<V> => {
      const path = full.split('?')[0];
      asked.push(path);
      const body = structuredClone(answer(path)) as V;
      if (path !== hold) return Promise.resolve(body);
      return new Promise((resolve) => held.set(path, () => resolve(body)));
    },
    computer: () => 'local',
    reviewing: () => true,
  };
}

test('a chat that moved while a read was under way stays moved', async () => {
  const from = source(() => [agent('agent-1', 'running'), agent('agent-2', 'running')]);
  const lists = new TrayLists(from);
  assert.equal(trayStatus(await lists.read()).working, 2);
  // The reviews take a while: the agents held are from before the read.
  from.asked.length = 0;
  from.holdOn('/v1/review');
  assert.equal(lists.onEvent({ type: 'review', data: 'web' }), true);
  const reviews = lists.read();
  assert.equal(lists.onEvent(chatEvent('agent-1', 'ready')), true);
  assert.equal(lists.onEvent(chatEvent('agent-2', 'waiting')), true);
  from.release('/v1/review');
  let status = trayStatus(await reviews);
  assert.deepEqual([status.working, status.waiting], [0, 1]);
  // The look that follows reads nothing, and says the same.
  status = trayStatus(await lists.read());
  assert.deepEqual([status.working, status.waiting], [0, 1]);
  assert.deepEqual(from.asked, ['/v1/review']);
});

test('so does one whose own list was on its way, the first read included', async () => {
  const from = source(() => [agent('agent-1', 'running')]);
  const lists = new TrayLists(from);
  from.holdOn('/v1/agents');
  const first = lists.read();
  lists.onEvent(chatEvent('agent-1', 'waiting'));
  lists.onEvent(chatEvent('agent-1', 'ready'));
  from.release('/v1/agents');
  assert.equal(trayStatus(await first).working, 0);
  assert.equal(trayStatus(await lists.read()).waiting, 0, 'the last event stands');
});

test('an agent event during a read has the agents read again, and one after it nothing', async () => {
  const from = source(() => [agent('agent-1', 'running')]);
  const lists = new TrayLists(from);
  from.holdOn('/v1/agents');
  const first = lists.read();
  lists.onEvent({ type: 'agent', data: { ref: 'web/agent-1', state: 'stopped' } });
  from.release('/v1/agents');
  assert.equal(trayStatus(await first).running, 0);
  from.holdOn('');
  from.asked.length = 0;
  await lists.read();
  assert.deepEqual(from.asked, ['/v1/agents']);
  lists.onEvent({ type: 'agent', data: { ref: 'web/agent-1', state: 'paused' } });
  assert.equal(trayStatus(await lists.read()).running, 0);
  assert.deepEqual(from.asked, ['/v1/agents']);
});

test('a read that failed keeps the rest, and only it is asked for again', async () => {
  const from = source(() => [agent('agent-1', 'running')]);
  let fail = ['/v1/agents'];
  const get = <V>(path: string): Promise<V> => (fail.includes(path.split('?')[0]) ? Promise.reject(new Error('HTTP 503')) : from.get<V>(path));
  const lists = new TrayLists({ ...from, get });
  const first = trayStatus(await lists.read());
  assert.deepEqual([first.connected, first.agentsKnown], [true, false]);
  fail = [];
  from.asked.length = 0;
  assert.equal(trayStatus(await lists.read()).working, 1);
  assert.deepEqual(from.asked, ['/v1/agents']);
  // Read before: as they last were.
  fail = ['/v1/agents'];
  lists.stale(['agents', 'review']);
  assert.equal(trayStatus(await lists.read()).working, 1);
});

test('nothing read is out of reach, and everything is asked for again', async () => {
  const from = source(() => []);
  let fail = true;
  const lists = new TrayLists({ ...from, get: (path) => (fail ? Promise.reject(new Error('HTTP 503')) : from.get(path)) });
  assert.equal(await lists.read(), undefined);
  fail = false;
  await lists.read();
  assert.equal(from.asked.length, 4);
});
