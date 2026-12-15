import assert from 'node:assert/strict';
import { test } from 'node:test';
import { reconnector, type AppStateStatus, type Network, type ReconnectorOptions } from './reconnect.ts';

// harness drives a reconnector with a fake clock, timers, app state and
// network, a stream that stays connecting until it is opened, and a link
// (the computer's supervisor) that records what it was told.
function harness(over: Partial<ReconnectorOptions> = {}) {
  let clock = 0;
  let stream: 'connecting' | 'connected' | 'disconnected' = 'disconnected';
  let follows = 0;
  let drops = 0;
  let linked = true;
  const told: string[] = [];
  const timers: { at: number; fn: () => void }[] = [];
  let tick: () => void = () => {};
  let onAppState: (next: AppStateStatus) => void = () => {};
  let onNetwork: (state: Network) => void = () => {};
  const appState = { currentState: 'active' as string, addEventListener: (_: 'change', fn: (next: AppStateStatus) => void) => void (onAppState = fn) };
  const r = reconnector({
    link: {
      wakeup: (reason) => told.push(reason),
      offline: () => told.push('offline'),
      transportFailed: () => told.push('failed'),
      linked: () => linked,
    },
    follow: () => {
      follows++;
      stream = 'connecting';
    },
    drop: () => {
      drops++;
      stream = 'disconnected';
    },
    connected: () => stream === 'connected',
    appState,
    network: (fn) => {
      onNetwork = fn;
    },
    now: () => clock,
    setTimer: (fn, ms) => {
      const timer = { at: clock + ms, fn };
      timers.push(timer);
      return timer;
    },
    clearTimer: (timer) => {
      const i = timers.indexOf(timer as (typeof timers)[number]);
      if (i >= 0) timers.splice(i, 1);
    },
    every: (fn) => {
      tick = fn;
    },
    ...over,
  });
  return {
    r,
    told,
    follows: () => follows,
    drops: () => drops,
    stream: () => stream,
    unlink: () => {
      linked = false;
    },
    // advance moves the clock a second at a time, firing timers and the 5 s check.
    advance: (ms: number) => {
      for (let left = ms; left > 0; left -= 1_000) {
        clock += Math.min(left, 1_000);
        for (const timer of timers.filter((x) => x.at <= clock)) {
          timers.splice(timers.indexOf(timer), 1);
          timer.fn();
        }
        if (clock % 5_000 === 0) tick();
      }
    },
    open: () => {
      stream = 'connected';
      r.opened();
    },
    fail: () => {
      stream = 'disconnected';
      r.failed();
    },
    // The phone locked: the app goes inactive, then to the background.
    lock: () => {
      for (const next of ['inactive', 'background'] as const) {
        appState.currentState = next;
        onAppState(next);
      }
    },
    unlock: () => {
      appState.currentState = 'active';
      onAppState('active');
    },
    network: (state: Network) => onNetwork(state),
    pending: () => timers.length,
  };
}

// connected starts a reconnector and opens its stream.
function connected() {
  const h = harness();
  h.r.started();
  h.r.follow();
  h.open();
  return h;
}

test('it does nothing before the app follows the stream, nor after it stops', () => {
  const h = harness();
  h.lock();
  h.advance(60_000);
  h.unlock();
  h.network({ online: false });
  h.network({ online: true });
  h.r.failed();
  h.r.now();
  h.advance(60_000);
  assert.equal(h.follows(), 0);
  assert.deepEqual(h.told, []);

  h.r.started();
  h.r.follow();
  h.r.stopped();
  h.advance(60_000);
  h.lock();
  h.advance(60_000);
  h.unlock();
  assert.equal(h.follows(), 1);
  assert.equal(h.pending(), 0);
});

test('a failed stream is the supervisor\'s to retry, never retried here', () => {
  const h = connected();
  h.fail();
  assert.deepEqual(h.told, ['failed']);
  h.advance(10 * 60_000);
  assert.equal(h.follows(), 1, 'no loop of its own');
});

test('an attempt that never opens is dropped and reported', () => {
  // After a sleep the request can go down a socket the OS already cut, and
  // wait there forever: the app stayed "Reconnecting" until it was closed.
  const h = harness();
  h.r.started();
  h.r.follow();
  assert.equal(h.stream(), 'connecting');
  h.advance(9_000);
  assert.equal(h.drops(), 0);
  h.advance(1_000);
  assert.equal(h.drops(), 1);
  assert.deepEqual(h.told, ['failed']);

  // One that opens in time is kept.
  h.r.follow();
  h.open();
  h.advance(30_000);
  assert.equal(h.drops(), 1);
});

test('unlocking after a while wakes the supervisor and follows the stream again at once', () => {
  const h = connected();
  h.lock();
  h.advance(60_000);
  h.unlock();
  assert.deepEqual(h.told, ['foreground']);
  assert.equal(h.follows(), 2);
  assert.equal(h.stream(), 'connecting');
});

test('unlocking with no route yet leaves following to the supervisor', () => {
  const h = connected();
  h.fail();
  h.unlink();
  h.lock();
  h.advance(60_000);
  h.unlock();
  assert.deepEqual(h.told, ['failed', 'foreground']);
  assert.equal(h.follows(), 1);
});

test('a stream killed without a close while the app was away is replaced', () => {
  // A short absence: it still looks connected, but the OS cut it.
  const h = connected();
  h.lock();
  h.advance(5_000);
  h.unlock();
  assert.equal(h.follows(), 1, 'not at once: it may well be alive');
  h.advance(20_000);
  assert.deepEqual(h.told, ['foreground']);
  h.advance(5_000);
  assert.deepEqual(h.told, ['foreground', 'failed'], 'no ping since coming back: reported');
  assert.equal(h.drops(), 1);
});

test('a stream that pings after coming back is kept', () => {
  const h = connected();
  h.lock();
  h.advance(5_000);
  h.unlock();
  h.advance(8_000);
  h.r.heard();
  h.advance(40_000);
  assert.equal(h.drops(), 0);
});

test('a stream that goes silent is reported; one that pings is kept', () => {
  const h = connected();
  for (let i = 0; i < 10; i++) {
    h.advance(15_000);
    h.r.heard();
  }
  assert.deepEqual(h.told, []);
  h.advance(50_000);
  assert.deepEqual(h.told, ['failed']);
});

test('the network going, coming back or changing', () => {
  const h = connected();
  h.network({ online: true, kind: 'WIFI' });
  assert.equal(h.follows(), 1, 'the first state heard is only where things stand');
  assert.deepEqual(h.told, []);

  h.network({ online: false, kind: 'NONE' });
  assert.deepEqual(h.told, ['offline']);
  h.network({ online: true, kind: 'WIFI' });
  assert.deepEqual(h.told, ['offline', 'online']);
  assert.equal(h.follows(), 2);

  h.open();
  h.network({ online: true, kind: 'CELLULAR' });
  assert.deepEqual(h.told, ['offline', 'online', 'network']);
  assert.equal(h.follows(), 3, 'Wi-Fi to mobile data needs a new socket');

  h.open();
  h.network({ online: true, kind: 'CELLULAR' });
  assert.equal(h.follows(), 3, 'nothing changed');
});

test('"Retry now" wakes the supervisor and follows over its route', () => {
  const h = connected();
  h.fail();
  h.r.now();
  assert.deepEqual(h.told, ['failed', 'retry']);
  assert.equal(h.follows(), 2);
});

test('a stream that ended without an error is reported', () => {
  let ended = false;
  const h = harness({ ended: () => ended });
  h.r.started();
  h.r.follow();
  h.open();
  h.advance(10_000);
  assert.deepEqual(h.told, []);
  ended = true;
  h.advance(5_000);
  assert.deepEqual(h.told, ['failed']);
});
