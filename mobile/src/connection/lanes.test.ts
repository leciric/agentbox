import assert from 'node:assert/strict';
import { test } from 'node:test';
import { beside, lanes, others } from './lanes.ts';

const tick = () => new Promise((r) => setImmediate(r));
function job() {
  let done: (v: string) => void = () => {};
  let started = 0;
  const p = new Promise<string>((r) => (done = r));
  return { fn: () => (started++, p), done: (v = '') => done(v), started: () => started };
}
const running = (jobs: ReturnType<typeof job>[]) => jobs.map((j) => j.started()).join('');

test("a chat's messages are read at once, whatever else waits, and hold the background back", async () => {
  const l = lanes();
  const jobs = Array.from({ length: 6 }, job);
  const all = jobs.map((j, i) => l.run('background', j.fn, `t${i}`));
  assert.equal(running(jobs), '111000');
  const tapped = job();
  const chat = l.run('chat', tapped.fn);
  assert.equal(tapped.started(), 1);
  jobs[0].done();
  jobs[1].done();
  await tick();
  assert.equal(running(jobs), '111000', 'no more beside a chat than one');
  jobs[2].done();
  await tick();
  assert.equal(running(jobs), '111100');
  assert.equal(beside, 1);
  tapped.done('messages');
  assert.equal(await chat, 'messages');
  await tick();
  assert.equal(running(jobs), '111111');
  assert.equal(l.idle(), false);
  for (const j of jobs) j.done();
  await Promise.all(all);
  await tick();
  assert.equal(l.idle(), true);
});

test('the screen opened last reads before the one under it, and both before the background', async () => {
  const l = lanes();
  const first = Array.from({ length: others }, job);
  for (const j of first) void l.run('screen', j.fn);
  const under = job();
  const back = job();
  const top = job();
  void l.run('background', back.fn);
  void l.run('screen', under.fn);
  void l.run('screen', top.fn);
  const seen = () => running([top, under, back]);
  assert.equal(seen(), '000');
  first[0].done();
  await tick();
  assert.equal(seen(), '100');
  first[1].done();
  await tick();
  assert.equal(seen(), '110');
  first[2].done();
  await tick();
  assert.equal(seen(), '111');
});

test('what waits in the background is asked for once, and goes at once when it is opened', async () => {
  const l = lanes();
  const first = Array.from({ length: others }, job);
  for (const [i, j] of first.entries()) void l.run('background', j.fn, `f${i}`);
  const peek = job();
  const a = l.run('background', peek.fn, 'chat:web/a');
  assert.equal(l.run('background', peek.fn, 'chat:web/a'), a);
  l.promote('chat:web/a');
  assert.equal(peek.started(), 1);
  l.promote('chat:web/a');
  assert.equal(peek.started(), 1);
  // Under way, it may miss what is new: another is another read.
  const later = job();
  void l.run('background', later.fn, 'chat:web/a');
  for (const j of first) j.done();
  peek.done('x');
  assert.equal(await a, 'x');
  await tick();
  assert.equal(later.started(), 1);
});

test('a read that fails gives its place up', async () => {
  const l = lanes();
  await assert.rejects(l.run('background', () => Promise.reject(new Error('gone'))), /gone/);
  await assert.rejects(
    l.run('screen', () => {
      throw new Error('thrown');
    }),
    /thrown/,
  );
  await assert.rejects(l.run('chat', () => Promise.reject(new Error('gone'))), /gone/);
  await tick();
  assert.equal(l.idle(), true);
});
