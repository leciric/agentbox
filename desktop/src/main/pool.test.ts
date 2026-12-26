import assert from 'node:assert/strict';
import http from 'node:http';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { agent, Lane, laneFor } from './pool.ts';

test('writes and the version take no lane, slow reads one of their own', () => {
  assert.equal(laneFor('POST', '/v1/projects/a/pulls'), undefined);
  assert.equal(laneFor('DELETE', '/v1/projects/a'), undefined);
  assert.equal(laneFor('GET', '/v1/version'), undefined);
  const quick = laneFor('GET', '/v1/projects');
  const slow = laneFor('GET', '/v1/projects/a/fleet');
  assert.ok(quick && slow && quick !== slow);
  for (const path of ['/v1/projects/a%2Fb/review?limit=200', '/v1/review?limit=50', '/v1/work', '/v1/usage?interval=500ms', '/v1/usage/cpu', '/v1/processes']) assert.equal(laneFor('GET', path), slow, path);
  for (const path of ['/v1/projects/a/lead', '/v1/projects/fleet', '/v1/agents', '/v1/projects/a/questions?all=1', '/v1/agents/a/review/chat', '/v1/usage-stats/pending']) assert.equal(laneFor('GET', path), quick, path);
});

test('a lane lets a few through, in order, and nothing waits past its patience', async () => {
  const lane = new Lane(2, 40);
  const order: number[] = [];
  const enter = (n: number) => lane.enter().then((leave) => (order.push(n), leave));
  const first = await enter(1);
  const second = await enter(2);
  const third = enter(3);
  const fourth = enter(4);
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(order, [1, 2]);
  first();
  first(); // leaving twice frees one place
  const leaveThird = await third;
  assert.deepEqual(order, [1, 2, 3]);
  // The second and third hang: the fourth goes anyway.
  const leaveFourth = await fourth;
  assert.deepEqual(order, [1, 2, 3, 4]);
  // Three are in a lane of two: the next waits until fewer than two are.
  const fifth = enter(5);
  leaveFourth();
  await new Promise((r) => setImmediate(r));
  assert.equal(order.length, 4);
  leaveThird();
  (await fifth)();
  second();
  assert.deepEqual(order, [1, 2, 3, 4, 5]);
});

test('a burst goes over a bounded number of connections, and a later read over a kept one', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'pool-'));
  const socketPath = join(dir, 's.sock');
  let connections = 0;
  const server = http.createServer((_req, res) => setTimeout(() => res.end('ok'), 2));
  server.on('connection', () => connections++);
  await new Promise<void>((r) => server.listen(socketPath, r));
  const get = async (path: string) => {
    const lane = laneFor('GET', path)!;
    const leave = await lane.enter();
    await new Promise<void>((resolve, reject) => {
      http.get({ socketPath, path, agent }, (res) => res.resume().on('end', resolve)).on('error', reject);
    });
    setImmediate(leave);
  };
  try {
    await Promise.all(Array.from({ length: 100 }, (_, i) => get(`/v1/projects/p${i}/lead`)));
    const size = laneFor('GET', '/v1/projects')!.size;
    assert.ok(connections <= size + 2, `${connections} connections for 100 reads`);
    const before = connections;
    await get('/v1/projects');
    assert.equal(connections, before);
  } finally {
    agent.destroy();
    server.close();
    rmSync(dir, { recursive: true });
  }
});
