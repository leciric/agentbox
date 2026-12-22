// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { connectOverRoutes } from './driver.ts';
import type { Preflight } from './hello.ts';
import type { Route, SavedComputer } from './model.ts';
import { backoffDelay, ConnectionSupervisor, type ConnectionState } from './supervisor.ts';
import { computer, fakeClock, route } from './testkit.ts';

const ready: Preflight = { result: 'ready', id: 'comp-1', name: 'studio' };
const silent: Preflight = { result: 'silent', error: 'no answer' };
const lan = route('http://192.168.1.20:7780', 'lan');
const tunnel = route('https://x.trycloudflare.com', 'tunnel');
const connect = route('https://ab-1.useagentbox.dev', 'connect');

// answers is what each route answers now, after `after` ms (0 by default).
function world(clock: ReturnType<typeof fakeClock>, initial: Record<string, Preflight | { p: Preflight; after: number }>) {
  const answers = { ...initial };
  const asked: string[] = [];
  const check = (_c: SavedComputer, r: Route) => {
    asked.push(r.url);
    const a = answers[r.url] ?? silent;
    if ('after' in a) return new Promise<Preflight>((resolve) => clock.setTimer(() => resolve(a.p), a.after));
    return Promise.resolve(a);
  };
  return { answers, asked, check };
}

function supervise(routes: Route[], initial: Parameters<typeof world>[1], random = 1) {
  const clock = fakeClock();
  const w = world(clock, initial);
  const c = computer(routes);
  const states: ConnectionState[] = [];
  const s = new ConnectionSupervisor({ computer: () => c, check: w.check, now: clock.now, setTimer: clock.setTimer, clearTimer: clock.clearTimer, random: () => random });
  s.subscribe((st) => states.push(st));
  return { clock, w, s, states, c };
}

const using = (s: ConnectionSupervisor) => s.route?.url;

test('the driver takes the first ready route in order, waiting a head start for earlier ones', async () => {
  const clock = fakeClock();
  const w = world(clock, { [lan.url]: { p: ready, after: 200 }, [tunnel.url]: ready });
  const a = connectOverRoutes([lan, tunnel], (r) => w.check(computer([]), r), clock);
  await clock.advance(300);
  assert.equal((await a).route?.url, lan.url, 'the LAN answered within the head start');

  const w2 = world(clock, { [lan.url]: { p: ready, after: 2000 }, [tunnel.url]: ready });
  const b = connectOverRoutes([lan, tunnel], (r) => w2.check(computer([]), r), clock);
  await clock.advance(600);
  assert.equal((await b).route?.url, tunnel.url, 'a slow LAN does not hold the tunnel past the head start');

  const w3 = world(clock, { [lan.url]: silent, [tunnel.url]: { result: 'refused', error: 'someone else' } });
  const c = connectOverRoutes([lan, tunnel], (r) => w3.check(computer([]), r), clock);
  await clock.advance(1);
  const none = await c;
  assert.equal(none.route, undefined);
  assert.deepEqual(none.results.map((r) => r.preflight.result), ['silent', 'refused']);
});

test('it connects over the first route that works, in order', async () => {
  const { clock, s } = supervise([connect, tunnel, lan], { [lan.url]: silent, [tunnel.url]: ready, [connect.url]: ready });
  s.start();
  await clock.advance(1);
  assert.equal(using(s), tunnel.url);
});

test('nothing answering backs off exponentially with jitter, up to 5 minutes', async () => {
  assert.equal(backoffDelay(0, 1), 1000);
  assert.equal(backoffDelay(0, 0), 500);
  assert.equal(backoffDelay(3, 1), 8000);
  assert.equal(backoffDelay(20, 1), 300_000);
  assert.equal(backoffDelay(20, 0), 150_000);
  const { clock, s, states } = supervise([lan], { [lan.url]: silent });
  s.start();
  await clock.advance(0);
  const waits: number[] = [];
  for (let i = 0; i < 12; i++) {
    const st = s.current;
    assert.equal(st.phase, 'backoff');
    if (st.phase !== 'backoff') return;
    waits.push(st.retryAt - clock.now());
    await clock.advance(st.retryAt - clock.now());
  }
  assert.deepEqual(waits.slice(0, 4), [1000, 2000, 4000, 8000]);
  assert.equal(Math.max(...waits), 300_000);
  assert.ok(states.some((st) => st.phase === 'connecting'));
});

test('a computer that no longer knows us waits for a wakeup instead of retrying', async () => {
  const { clock, s, w } = supervise([lan], { [lan.url]: { result: 'unauthorized', error: 'unpaired' } });
  s.start();
  await clock.advance(10 * 60_000);
  assert.deepEqual(s.current, { phase: 'waiting', reason: 'unauthorized', error: 'unpaired' });
  assert.equal(w.asked.length, 1, 'asked once');
  w.answers[lan.url] = ready;
  s.wakeup('retry');
  await clock.advance(1);
  assert.equal(using(s), lan.url);
});

test('offline waits for the network', async () => {
  const { clock, s, w } = supervise([lan], { [lan.url]: silent });
  s.start();
  await clock.advance(1);
  s.offline();
  await clock.advance(10 * 60_000);
  assert.equal(s.current.phase, 'waiting');
  const before = w.asked.length;
  s.wakeup('foreground');
  await clock.advance(1);
  assert.equal(w.asked.length, before, 'back in the foreground, still offline');
  w.answers[lan.url] = ready;
  s.wakeup('online');
  await clock.advance(1);
  assert.equal(using(s), lan.url);
});

test('on a later route it preflights the earlier ones and switches up', async () => {
  const { clock, s, w } = supervise([lan, tunnel], { [lan.url]: silent, [tunnel.url]: ready });
  s.start();
  await clock.advance(1);
  assert.equal(using(s), tunnel.url);
  await clock.advance(30_000);
  assert.equal(using(s), tunnel.url, 'the LAN still silent');
  w.answers[lan.url] = ready;
  await clock.advance(30_000);
  assert.equal(using(s), lan.url, 'home again: the LAN');
});

test('a route that fails soon after being switched to cools down, longer each time', async () => {
  const { clock, s, w } = supervise([lan, tunnel], { [lan.url]: silent, [tunnel.url]: ready });
  s.start();
  await clock.advance(1);
  w.answers[lan.url] = ready;
  await clock.advance(30_000);
  assert.equal(using(s), lan.url);
  // The LAN drops at once: flaky.
  w.answers[lan.url] = silent;
  s.transportFailed();
  assert.equal(s.coolingDown(lan.url), true);
  await clock.advance(2_000);
  assert.equal(using(s), tunnel.url);
  // It answers again, but cools down first: no switch for a minute.
  w.answers[lan.url] = ready;
  await clock.advance(30_000);
  assert.equal(using(s), tunnel.url);
  await clock.advance(31_000);
  assert.equal(using(s), lan.url, 'cooled down: switched up');
  s.transportFailed();
  await clock.advance(1);
  assert.equal(s.coolingDown(lan.url), true);
  // The second strike cools it for two minutes.
  await clock.advance(90_000);
  assert.equal(s.coolingDown(lan.url), true);
  await clock.advance(40_000);
  assert.equal(s.coolingDown(lan.url), false);
});

test('a route whose hello answers but whose connection fails at once is not landed on again', async () => {
  // The LAN says hello, and what follows it (the event stream, requests)
  // fails: the phone on its home Wi-Fi must end up on the tunnel, not go
  // back to the LAN on every attempt.
  const { clock, s } = supervise([lan, tunnel], { [lan.url]: ready, [tunnel.url]: ready });
  s.start();
  await clock.advance(1);
  assert.equal(using(s), lan.url);
  await clock.advance(5_000);
  s.transportFailed('the event stream never opened');
  assert.equal(s.coolingDown(lan.url), true);
  await clock.advance(2_000);
  assert.equal(using(s), tunnel.url);
  // Not switched back up while it cools down.
  await clock.advance(30_000);
  assert.equal(using(s), tunnel.url);
});

test('a wakeup probes the route in use: kept when it answers, replaced when not', async () => {
  const { clock, s, w, states } = supervise([lan, tunnel], { [lan.url]: ready, [tunnel.url]: ready });
  s.start();
  await clock.advance(1);
  const n = states.length;
  s.wakeup('foreground');
  await clock.advance(1);
  assert.equal(states.length, n, 'the LAN answered: nothing changes');
  w.answers[lan.url] = silent;
  s.wakeup('network');
  await clock.advance(600);
  assert.equal(using(s), tunnel.url);
});

test('a dropped transport reconnects, and the backoff starts over once up for a while', async () => {
  const { clock, s, w } = supervise([lan], { [lan.url]: ready });
  s.start();
  await clock.advance(1);
  w.answers[lan.url] = silent;
  s.transportFailed();
  await clock.advance(0);
  let st = s.current;
  assert.equal(st.phase, 'backoff');
  await clock.advance(1_000 + 2_000);
  st = s.current;
  assert.ok(st.phase === 'backoff' && st.retryAt - clock.now() === 4_000, 'third wait');
  w.answers[lan.url] = ready;
  await clock.advance(4_000);
  assert.equal(using(s), lan.url);
  await clock.advance(30_000);
  w.answers[lan.url] = silent;
  s.transportFailed();
  st = s.current;
  assert.ok(st.phase === 'backoff' && st.retryAt - clock.now() === 1_000, 'up long enough: back to 1 s');
});

test('stop ends everything scheduled', async () => {
  const { clock, s, w } = supervise([lan], { [lan.url]: silent });
  s.start();
  await clock.advance(1);
  s.stop();
  const n = w.asked.length;
  await clock.advance(10 * 60_000);
  assert.equal(w.asked.length, n);
  assert.deepEqual(s.current, { phase: 'idle' });
  assert.deepEqual(clock.pending(), []);
});

test('one credential refused says nothing of another whose route is silent for a moment', async () => {
  const paired = { ...lan, credential: 'phone:p1' };
  const signedIn = { ...connect, credential: 'phone:p2' };
  const unpaired: Preflight = { result: 'unauthorized', error: 'unpaired' };
  const { clock, s, w, c } = supervise([paired, signedIn], { [lan.url]: unpaired });
  c.credentials['phone:p2'] = { token: 'tok2', phone: 'p2' };
  s.start();
  await clock.advance(1);
  assert.equal(s.current.phase, 'backoff');
  w.answers[connect.url] = ready;
  await clock.advance(5_000);
  assert.equal(using(s), connect.url);
  // The one in use refused, the other may still do.
  w.answers[connect.url] = unpaired;
  w.answers[lan.url] = ready;
  s.wakeup('retry');
  await clock.advance(1_000);
  assert.equal(using(s), lan.url);
  // Both refused: the computer no longer knows this client.
  w.answers[lan.url] = unpaired;
  s.wakeup('retry');
  await clock.advance(1_000);
  assert.deepEqual([s.current.phase, 'reason' in s.current && s.current.reason], ['waiting', 'unauthorized']);
});
