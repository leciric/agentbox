// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import type { ConnectionState } from '../../preload';
import type * as T from '../../shared/api';

// A bridge whose events and connection changes the test sends itself.
let emit: (event: unknown) => void = () => {};
let reconnect: (state: ConnectionState) => void = () => {};
(globalThis as unknown as { window: unknown }).window = {
  agentbox: {
    onEvent: (fn: (event: unknown) => void) => {
      emit = fn;
      return () => {};
    },
    onConnection: (fn: (state: ConnectionState) => void) => {
      reconnect = fn;
      return () => {};
    },
    connection: async (): Promise<ConnectionState> => ({ state: 'connected' }),
  },
};
const { connectEvents } = await import('./events.ts');

const agent = (name: string) => ({ ref: `p/${name}`, project: 'p', name, state: 'running' }) as T.Agent;

// agentsQuery is ['agents'] as the sidebar and the rail watch it, holding two
// agents, with a fetch that waits until the test answers it.
async function agentsQuery() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  connectEvents(client);
  let answer: (agents: T.Agent[]) => void = () => {};
  let fetches = 0;
  const observer = new QueryObserver<T.Agent[]>(client, {
    queryKey: ['agents'],
    queryFn: () => {
      fetches++;
      return new Promise((resolve) => (answer = resolve));
    },
  });
  const seen: (T.Agent[] | undefined)[] = [];
  observer.subscribe((result) => seen.push(result.data));
  answer([agent('a'), agent('b')]);
  await new Promise((resolve) => setImmediate(resolve));
  return { client, seen, answer: (agents: T.Agent[]) => answer(agents), fetches: () => fetches };
}

const settle = () => new Promise((resolve) => setImmediate(resolve));

// An agent removed after its pull request merged makes the daemon announce
// it, and the list is fetched again: until the new list arrives, the one
// before is what's shown, never nothing.
test('the agents stay listed while a removal refetches them', async () => {
  const q = await agentsQuery();
  emit({ type: 'agent', data: { ref: 'p/b', state: '', removed: true } satisfies Partial<T.AgentChange> });
  await settle();
  assert.equal(q.fetches(), 2);
  assert.deepEqual(q.client.getQueryData<T.Agent[]>(['agents'])?.map((a) => a.name), ['a', 'b']);
  q.answer([agent('a')]);
  await settle();
  assert.deepEqual(q.client.getQueryData<T.Agent[]>(['agents'])?.map((a) => a.name), ['a']);
  assert.ok(q.seen.slice(1).every((data) => data !== undefined && data.length > 0), 'the list was never empty on the way');
});

test('the agents stay listed while a finished job refetches them', async () => {
  const q = await agentsQuery();
  emit({ type: 'job', data: { id: 'j1', kind: 'destroy', status: 'succeeded', createdAt: new Date().toISOString() } satisfies Partial<T.Job> });
  await settle();
  assert.equal(q.fetches(), 2);
  assert.equal(q.client.getQueryData<T.Agent[]>(['agents'])?.length, 2);
  q.answer([agent('a'), agent('b')]);
  await settle();
  assert.ok(q.seen.every((data, i) => i === 0 || data?.length === 2));
});

test('the agents stay listed while a reconnect refetches everything', async () => {
  const q = await agentsQuery();
  reconnect({ state: 'disconnected', error: 'gone' });
  reconnect({ state: 'connected' });
  await settle();
  assert.equal(q.client.getQueryData<T.Agent[]>(['agents'])?.length, 2);
  q.answer([agent('a'), agent('b')]);
  await settle();
  assert.ok(q.seen.every((data, i) => i === 0 || data?.length === 2));
});

// A re-read of GitHub that found nothing new still ends the tab's
// "refreshing"; only one that found something redraws the fleet too.
test('a pulls event refetches the tab, and the fleet only when something moved', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  connectEvents(client);
  client.setQueryData(['pulls', 'p'], { refreshing: true });
  client.setQueryData(['fleet', 'p'], {});
  const stale = (key: string) => client.getQueryState([key, 'p'])?.isInvalidated;
  emit({ type: 'pulls', data: { project: 'p', github: 'acme/x', fetchedAt: '', unchanged: true } satisfies T.PullsChange });
  await settle();
  assert.equal(stale('pulls'), true);
  assert.equal(stale('fleet'), false);
  emit({ type: 'pulls', data: { project: 'p', github: 'acme/x', fetchedAt: '' } satisfies T.PullsChange });
  await settle();
  assert.equal(stale('fleet'), true);
});

// Each review read again is dozens of git processes in the daemon, and an app
// with many projects has one for each and for each agent on screen: a change in
// one project reads its own again, and the lists of every project.
test('what moves in one project reads only its own reviews again', async () => {
  const mine = [['review', 'pages'], ['review', 'head'], ['review', 'project', 'p'], ['agentReview', 'p/agent-01'], ['work', 'pages']];
  const others = [['review', 'project', 'p2'], ['agentReview', 'p2/agent-01'], ['agentReview', 'other/agent-01']];
  const finished = { type: 'agent.event', data: { id: 'e1', project: 'p', agent: 'agent-01', kind: 'finished' } };
  const events: [string, unknown, boolean][] = [
    ['a pull request', { type: 'pulls', data: { project: 'p', github: 'acme/x', fetchedAt: '' } }, false],
    ['a verdict', { type: 'review', data: 'p' }, false],
    ['a finish', finished, false],
    // Another computer's agents: the event can't say whose.
    ['a mounted computer', { type: 'review', data: {} }, true],
  ];
  for (const [name, event, all] of events) {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    connectEvents(client);
    for (const key of [...mine, ...others]) client.setQueryData(key, {});
    emit(event);
    await settle();
    const stale = (key: string[]) => client.getQueryState(key)?.isInvalidated;
    for (const key of mine) assert.equal(stale(key), true, `${name}: ${key.join(' ')}`);
    for (const key of others) assert.equal(stale(key), all, `${name}: ${key.join(' ')}`);
  }
});

// The card over a finished agent's composer goes once it is sent more work.
test('a message to an agent reads its review again, and no other', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  connectEvents(client);
  for (const ref of ['p/agent-01', 'p/agent-02']) client.setQueryData(['agentReview', ref], {});
  const stale = (ref: string) => client.getQueryState(['agentReview', ref])?.isInvalidated;
  const item = (kind: string) => ({ type: 'chat', data: { agent: 'p/agent-01', seq: 1, item: { id: kind, turn: 'u1', kind, createdAt: '', updatedAt: '' } } });
  emit(item('assistant'));
  await settle();
  assert.equal(stale('p/agent-01'), false);
  emit(item('user'));
  await settle();
  assert.equal(stale('p/agent-01'), true);
  assert.equal(stale('p/agent-02'), false);
});

// A project just added announces itself once its chat has its first session:
// a session list read before that, empty or not found, is read again.
test('a project announced reads its chat sessions again', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  connectEvents(client);
  let fetches = 0;
  const observer = new QueryObserver(client, { queryKey: ['leadSessions', 'fresh'], queryFn: async () => (++fetches === 1 ? [] : [{ id: 'main' }]) });
  const unsubscribe = observer.subscribe(() => {});
  await settle();
  assert.deepEqual(observer.getCurrentResult().data, []);
  emit({ type: 'project', data: { name: 'fresh' } satisfies T.ProjectChange });
  await settle();
  await settle();
  assert.deepEqual(observer.getCurrentResult().data, [{ id: 'main' }]);
  emit({ type: 'project', data: { name: 'fresh', removed: true } satisfies T.ProjectChange });
  await settle();
  assert.equal(fetches, 2, 'a project removed reads nothing again');
  unsubscribe();
  client.clear();
});

test('a live resource sample lands on the agent history, and the window slides', async () => {
  const { appendResourcePoint } = await import('./events.ts');
  const client = new QueryClient();
  connectEvents(client);
  const point = (s: number, cpu: number): T.AgentResourcePoint => ({ at: new Date(Date.UTC(2026, 10, 6, 12, 0, s)).toISOString(), cpu, memory: 1, swap: 0, diskRead: 0, diskWrite: 0 });
  // No history fetched (the view isn't open): nothing is made up.
  emit({ type: 'agent-resources', data: { ref: 'p/a', point: point(2, 10) } });
  assert.equal(client.getQueryData(['agentResources', 'p/a']), undefined);
  client.setQueryData<T.AgentResourceHistory>(['agentResources', 'p/a'], { ref: 'p/a', intervalSeconds: 2, windowSeconds: 10, sampling: true, points: [point(0, 5)] });
  emit({ type: 'agent-resources', data: { ref: 'p/a', point: point(2, 10) } });
  emit({ type: 'agent-resources', data: { ref: 'p/a', point: point(2, 10) } }); // the same one twice
  emit({ type: 'agent-resources', data: { ref: 'p/a', point: point(11, 20) } });
  const h = client.getQueryData<T.AgentResourceHistory>(['agentResources', 'p/a']);
  assert.deepEqual(h?.points.map((p) => p.cpu), [10, 20]);
  assert.equal(appendResourcePoint(h!, point(1, 1)), h, 'an older sample changes nothing');
});

test('a stream that resumed reads again only what could not be read meanwhile', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const reads: string[] = [];
  let away = false;
  const watch = (key: string) =>
    new QueryObserver(client, {
      queryKey: [key],
      queryFn: async () => {
        reads.push(key);
        if (away) throw new Error('away');
        return key;
      },
    }).subscribe(() => {});
  const settle = () => new Promise((r) => setTimeout(r, 5));
  connectEvents(client);
  await settle();
  const stops = ['whole', 'failed', 'fileTree'].map(watch);
  await settle();
  // A first connection, whatever it says: this window saw nothing before it.
  reconnect({ state: 'disconnected' });
  away = true;
  await client.refetchQueries({ queryKey: ['failed'] });
  away = false;
  reads.length = 0;
  reconnect({ state: 'connected', resumed: true });
  await settle();
  assert.deepEqual(reads.sort(), ['failed', 'fileTree'], 'the watch on an open folder may have lapsed');
  // One read again over the link that broke, and never answered.
  let asked = 0;
  const hangs = new QueryObserver(client, { queryKey: ['hangs'], queryFn: () => (++asked === 1 ? new Promise<string>(() => {}) : 'now') });
  client.setQueryData(['hangs'], 'before', { updatedAt: 1 });
  const stopHangs = hangs.subscribe(() => {});
  reconnect({ state: 'disconnected' });
  reconnect({ state: 'connected', resumed: true });
  await settle();
  assert.equal(hangs.getCurrentResult().data, 'now');
  stopHangs();
  reads.length = 0;
  reconnect({ state: 'disconnected' });
  reconnect({ state: 'connected' });
  await settle();
  assert.deepEqual(reads.sort(), ['failed', 'fileTree', 'whole'], 'events may be missing: everything is read');
  stops.forEach((stop) => stop());

  // A window that opened while it was away.
  const late = new QueryClient();
  const real = window.agentbox.connection;
  window.agentbox.connection = async () => ({ state: 'disconnected' });
  connectEvents(late);
  await settle();
  window.agentbox.connection = real;
  late.setQueryData(['x'], 1);
  reconnect({ state: 'connected', resumed: true });
  assert.equal(late.getQueryState(['x'])?.isInvalidated, true);
});
