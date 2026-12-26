// Run with `npm test`.
import assert from 'node:assert/strict';
import { test } from 'node:test';

const listeners: Record<string, ((event?: unknown) => void)[]> = {};
const listen = (name: string, fn: (event?: unknown) => void) => void (listeners[name] ??= []).push(fn);
const send = (name: string, event?: unknown) => listeners[name]?.forEach((fn) => fn(event));
let blurred = false;
const there: unknown[] = [];
Object.assign(globalThis, {
  document: { documentElement: { hasAttribute: () => blurred }, addEventListener: listen, getAnimations: () => there },
  addEventListener: listen,
});
const { slowDecorations } = await import('./decorations.ts');

function animation(iterations: number, element = { isConnected: true, offScreen: false }) {
  let time = 0;
  const a = {
    playState: 'running',
    moves: 0,
    effect: { target: { get isConnected() { return element.isConnected; }, closest: () => (element.offScreen ? {} : null) }, getComputedTiming: () => ({ iterations }) },
    pause: () => void (a.playState = 'paused'),
    get currentTime() { return time; },
    set currentTime(to: number) { time = to; a.moves++; },
  };
  return a;
}
const start = (...animations: unknown[]) => send('animationstart', { target: { getAnimations: () => animations }, pseudoElement: '' });

test('endless animations move 20 times a second, together, and only while looked at', (t) => {
  let now = 0;
  t.mock.method(performance, 'now', () => now);
  t.mock.timers.enable({ apis: ['setInterval'] });
  const pass = (ms: number) => {
    for (let i = 0; i < ms; i += 10) {
      now += 10;
      t.mock.timers.tick(10);
    }
  };
  const already = animation(Infinity);
  there.push(already);
  slowDecorations();
  const card = { isConnected: true, offScreen: false };
  const [one, other, once] = [animation(Infinity), animation(Infinity, card), animation(1)];
  start(one, other, once);
  start(one);
  pass(1000);
  assert.equal(once.playState, 'running', 'one that ends is the browser’s');
  assert.deepEqual([already.moves, one.moves, other.moves], [20, 20, 20]);
  assert.deepEqual([one.currentTime, other.currentTime], [1000, 1000], 'at its own speed');

  card.offScreen = true;
  pass(500);
  assert.deepEqual([one.currentTime, other.currentTime], [1500, 1000], 'off screen, it holds still');
  card.offScreen = false;

  blurred = true;
  pass(5000);
  const held = one.currentTime;
  blurred = false;
  send('focus');
  pass(500);
  assert.equal(held, 1500, 'out of focus, all hold still');
  assert.equal(one.currentTime, 2000, 'and go on from where they were');

  one.playState = 'idle';
  card.isConnected = false;
  pass(500);
  assert.deepEqual([one.moves, other.moves], [40, 30], 'one that is gone is let go of');
});
