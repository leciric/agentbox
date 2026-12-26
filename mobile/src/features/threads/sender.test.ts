import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import type { Outgoing } from './outboxRules.ts';
import { Sender, type Failure } from './sender.ts';

const tick = async () => {
  for (let i = 0; i < 5; i++) await new Promise((r) => setImmediate(r));
};
const msg = (id: string, more: Partial<Outgoing> = {}): Outgoing => ({ id, ref: 'web/lead', text: id, at: 1, state: 'waiting', ...more });

// world is a computer to send to: it answers what it is told to.
function world(held: Outgoing[] = []) {
  const w = {
    open: true,
    route: true,
    once: true,
    chatHeld: true,
    sent: [] as string[],
    timers: [] as { fn: () => void; ms: number }[],
    // What each send ends in: an answer, or a failure.
    next: [] as (Failure | 'hang' | undefined)[],
    onStart: () => {},
    sender: undefined as unknown as Sender,
  };
  w.sender = new Sender(held, {
    isOpen: () => w.open,
    routed: () => w.route,
    sendOnce: () => w.once,
    start: async () => w.onStart(),
    send: async (m) => {
      w.sent.push(m.id);
      const f = w.next.shift();
      if (f === 'hang') return new Promise<never>(() => {});
      if (f) throw f;
      return { id: m.id } as T.ChatItem;
    },
    failure: (err) => err as Failure,
    took: () => w.chatHeld,
    changed: () => {},
    newID: () => 'fresh',
    unsure: () => 'maybe',
    setTimer: (fn, ms) => w.timers.push({ fn, ms }),
    clearTimer: () => (w.timers = []),
  });
  return w;
}
const lost: Failure = { status: 0, left: true, error: 'unreachable' };
const states = (w: ReturnType<typeof world>) => w.sender.list().map((m) => `${m.id}:${m.state}`);

test('messages go in the order written, and leave as their chat has them', async () => {
  const w = world();
  w.route = false;
  w.next = [{ ...lost, left: false }, { ...lost, left: false }];
  w.sender.add(msg('a'));
  await tick();
  w.sender.add(msg('b'));
  await tick();
  w.sent = [];
  w.route = true;
  w.sender.sendWaiting();
  await tick();
  assert.deepEqual(w.sent, ['a', 'b']);
  assert.deepEqual(states(w), []);
});

test('a message waits for its own computer, whichever is open when a route comes', async () => {
  const w = world([msg('a')]);
  w.open = false;
  w.sender.sendWaiting();
  w.sender.sendWaiting(true);
  await tick();
  assert.deepEqual([w.sent, states(w)], [[], ['a:waiting']]);
  w.open = true;
  w.sender.sendWaiting();
  await tick();
  assert.deepEqual(w.sent, ['a']);
});

test('another computer opened while a chat starts keeps its message from going there', async () => {
  const w = world();
  w.onStart = () => {
    w.open = false;
  };
  w.sender.add(msg('a', { start: true }));
  await tick();
  assert.deepEqual([w.sent, states(w)], [[], ['a:waiting']]);
  const closed = world([msg('b')]);
  closed.sender.close();
  closed.sender.sendWaiting(true);
  await tick();
  assert.deepEqual(closed.sent, []);
});

test('nothing answered over a route that stays is tried again, later each time', async () => {
  const w = world();
  w.next = [{ ...lost, status: 502 }, lost, undefined];
  w.sender.add(msg('a'));
  await tick();
  assert.deepEqual([states(w), w.timers.map((t) => t.ms)], [['a:waiting'], [1_000]]);
  w.timers.pop()!.fn();
  await tick();
  assert.deepEqual(w.timers.map((t) => t.ms), [2_000]);
  w.timers.pop()!.fn();
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a', 'a', 'a'], []]);
});

test('one refused for good lets the next go', async () => {
  const w = world();
  w.route = false;
  w.next = ['hang'];
  w.sender.add(msg('hold', { ref: 'web/x' }));
  w.next = [{ status: 400, left: true, error: 'no' }, undefined];
  const two = world([msg('a'), msg('b')]);
  two.next = w.next;
  two.sender.sendWaiting();
  await tick();
  assert.deepEqual([two.sent, states(two)], [['a', 'b'], ['a:failed']]);
});

test('an AgentBox that would take it twice is not sent again what may have arrived', async () => {
  // Going when the app ended.
  const w = world([msg('a', { tried: true })]);
  w.once = false;
  w.sender.sendWaiting();
  await tick();
  assert.deepEqual([w.sent, states(w), w.sender.list()[0].error], [[], ['a:failed'], 'maybe']);
  // The user looked, and sends it again.
  w.sender.retry('a');
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a'], []]);
});

test('one answered with its chat not read yet stays on screen, and is not sent again', async () => {
  const w = world();
  w.chatHeld = false;
  w.sender.add(msg('a'));
  await tick();
  assert.deepEqual(states(w), ['a:sent']);
  w.sender.sendWaiting();
  w.sender.cancel('a');
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a'], ['a:sent']]);
  w.sender.drop(['a']);
  assert.deepEqual(states(w), []);
});

test('one waiting can be taken back, one going cannot', async () => {
  const w = world([msg('a')]);
  w.sender.cancel('a');
  assert.deepEqual(states(w), []);
  w.next = ['hang'];
  w.sender.add(msg('b'));
  w.sender.cancel('b');
  assert.deepEqual(states(w), ['b:sending']);
});

test('one that waits for a word lets the ones after it go', async () => {
  const w = world([msg('a', { tried: true }), msg('b')]);
  w.once = false;
  w.sender.sendWaiting();
  await tick();
  assert.deepEqual([w.sent, states(w)], [['b'], ['a:failed']]);
});

test('one refused and sent again is a new message, one that may have arrived the same', async () => {
  const w = world();
  w.next = [{ status: 400, left: true, error: 'lost' }];
  w.sender.add(msg('a'));
  await tick();
  w.sender.retry('a');
  await tick();
  assert.deepEqual(w.sent, ['a', 'fresh']);
});

test('one that may have arrived keeps its ID when it is refused later, and sent again', async () => {
  const w = world();
  w.next = [lost, { status: 403, left: true, error: 'no' }, { status: 403, left: true, error: 'no' }];
  w.sender.add(msg('a'));
  await tick();
  w.sender.sendWaiting();
  await tick();
  assert.deepEqual(states(w), ['a:failed']);
  // Refused twice: still the same message.
  for (let i = 0; i < 2; i++) {
    w.sender.retry('a');
    await tick();
  }
  assert.deepEqual([w.sent, states(w)], [['a', 'a', 'a', 'a'], []]);
});

test('one its chat has lets the next go, its own answer still to come', async () => {
  const w = world();
  w.next = ['hang'];
  w.sender.add(msg('a'));
  w.sender.add(msg('b'));
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a'], ['a:sending', 'b:waiting']]);
  w.sender.drop(['a']);
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a', 'b'], []]);
});

test('a message being edited waits, with those after it, and goes with its new text', async () => {
  const w = world([msg('a'), msg('b'), msg('other', { ref: 'web/x' })]);
  assert.equal(w.sender.hold('a'), true);
  w.sender.sendWaiting(true);
  await tick();
  assert.deepEqual(w.sent, ['other']);
  assert.equal(w.sender.edit('a', 'fixed'), true);
  assert.equal(w.sender.list()[0].text, 'fixed');
  await tick();
  assert.deepEqual(w.sent, ['other', 'a', 'b']);
  // On its way, or gone: there is nothing here to edit.
  assert.equal(w.sender.edit('a', 'again'), false);
});

test('an edit given up lets the message go as it was', async () => {
  const w = world([msg('a')]);
  w.sender.hold('a');
  w.sender.release('a');
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a'], []]);
});

test('one being sent, or that may have arrived, is not edited', async () => {
  const w = world([msg('b', { tried: true, ref: 'web/x' })]);
  assert.equal(w.sender.hold('b'), false);
  w.next = ['hang'];
  w.sender.add(msg('a'));
  await tick();
  assert.equal(w.sender.hold('a'), false);
  assert.equal(w.sender.edit('a', 'x'), false);
});

test('one AgentBox refused is sent again, as a new message, once edited', async () => {
  const w = world();
  w.next = [{ status: 400, left: true, error: 'too long' }];
  w.sender.add(msg('a'));
  await tick();
  assert.deepEqual(states(w), ['a:failed']);
  assert.equal(w.sender.hold('a'), true);
  assert.equal(w.sender.edit('a', 'short'), true);
  await tick();
  assert.deepEqual([w.sent, states(w)], [['a', 'fresh'], []]);
});
