import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { SavedComputer } from '../../shared/computers.ts';
import { afterAnswer, answerOf, dataOf, Once, outcomeOf, sendAnswer, targetsFor, type Fetch } from './answerRules.ts';

const question = { kind: 'needs_you', ref: 'web/agent-3', answer: 'question', question: 'q 1', phone: 'ph1' };
const permission = { kind: 'needs_you', ref: 'my app/agent-3', answer: 'permission', item: 'i1', allow: 'once', deny: 'no', phone: 'ph1' };

test('a button answers what its push carries', () => {
  assert.deepEqual(answerOf(question, 'reply', '  Yes, 20 a page '), {
    phone: 'ph1',
    path: '/v1/projects/web/questions/q%201/answer',
    body: { answer: 'Yes, 20 a page' },
    choice: 'reply',
    text: 'Yes, 20 a page',
  });
  assert.deepEqual(answerOf(permission, 'allow'), { phone: 'ph1', path: '/v1/agents/my%20app/agent-3/chat/permissions/i1', body: { optionId: 'once' }, choice: 'allow' });
  assert.deepEqual(answerOf(permission, 'deny')?.body, { optionId: 'no' });
  // a tap, an empty reply, a button of the other kind, a push without the phone
  assert.equal(answerOf(question, 'expo.modules.notifications.actions.DEFAULT'), undefined);
  assert.equal(answerOf(question, 'reply', '   '), undefined);
  assert.equal(answerOf(question, 'allow'), undefined);
  assert.equal(answerOf(permission, 'reply', 'yes'), undefined);
  assert.equal(answerOf({ ...permission, phone: undefined }, 'allow'), undefined);
  assert.equal(answerOf({ ...permission, ref: 'web' }, 'allow'), undefined);
  assert.equal(answerOf({ kind: 'needs_you', ref: 'web/agent-3' }, 'allow'), undefined);
  assert.equal(answerOf(undefined, 'reply', 'x'), undefined);
});

const computer = (over: Partial<SavedComputer>): SavedComputer => ({ key: 'c1', id: 'id1', name: 'Laptop', routes: [], credentials: {}, added: 1, ...over });

test('the answer goes to the computer that paired the phone, on its routes in order', () => {
  const other = computer({ key: 'c0', credentials: { a: { token: 'tok0', phone: 'ph0' } }, routes: [{ url: 'http://10.0.0.9:8787', kind: 'lan', learned: false, credential: 'a' }] });
  const mine = computer({
    credentials: { qr: { token: 'tok1', phone: 'ph1' }, cx: { token: 'tok2', phone: 'ph2' } },
    routes: [
      { url: 'https://relay.example', kind: 'connect', learned: false, credential: 'cx' },
      { url: 'https://t.example', kind: 'tunnel', learned: true, credential: 'qr' },
      { url: 'http://192.168.1.5:8787', kind: 'lan', learned: false, credential: 'qr' },
    ],
  });
  assert.deepEqual(targetsFor([other, mine], 'ph1'), [
    { origin: 'http://192.168.1.5:8787', token: 'tok1' },
    { origin: 'https://t.example', token: 'tok1' },
  ]);
  assert.deepEqual(targetsFor([other, mine], 'ph2'), [{ origin: 'https://relay.example', token: 'tok2' }]);
  assert.deepEqual(targetsFor([other, mine], 'gone'), []);
});

test('answered, answered already, or failed', () => {
  assert.equal(outcomeOf(200, '{}'), 'answered');
  assert.equal(outcomeOf(409, '{"error":"question q1 was already answered","code":"settled"}'), 'already');
  assert.equal(outcomeOf(404, '{"error":"no permission request"}'), 'already');
  assert.equal(outcomeOf(409, '{"error":"something else"}'), 'failed');
  assert.equal(outcomeOf(403, '{"error":"this phone may not answer"}'), 'failed');
  assert.equal(outcomeOf(401, ''), 'failed');
  assert.equal(outcomeOf(502, '<html>'), 'failed');
});

test('a route that is unreachable gives way to the next; a reply ends it', async () => {
  const a = answerOf(permission, 'allow')!;
  const calls: string[] = [];
  const fetch: Fetch = async (url, init) => {
    calls.push(`${url} ${init.headers.Authorization} ${init.body}`);
    if (url.startsWith('http://lan')) throw new Error('Network request failed');
    if (url.startsWith('https://tunnel')) return { status: 409, text: async () => '{"error":"x","code":"settled"}' };
    return { status: 200, text: async () => '{}' };
  };
  const targets = [
    { origin: 'http://lan', token: 't' },
    { origin: 'https://tunnel', token: 't' },
    { origin: 'https://hub', token: 't' },
  ];
  assert.deepEqual(await sendAnswer(a, targets, fetch), { outcome: 'already' });
  assert.deepEqual(calls, [
    'http://lan/api/v1/agents/my%20app/agent-3/chat/permissions/i1 Bearer t {"optionId":"once"}',
    'https://tunnel/api/v1/agents/my%20app/agent-3/chat/permissions/i1 Bearer t {"optionId":"once"}',
  ]);
  assert.deepEqual(await sendAnswer(a, targets.slice(0, 1), fetch), { outcome: 'failed', error: 'Network request failed' });
  assert.equal((await sendAnswer(a, [], fetch)).outcome, 'failed');
  const refused: Fetch = async () => ({ status: 403, text: async () => '{"error":"this phone may not answer"}' });
  assert.deepEqual(await sendAnswer(a, targets, refused), { outcome: 'failed', error: 'this phone may not answer' });
});

test('one tap is answered once', () => {
  let now = 0;
  const once = new Once(() => now);
  assert.equal(once.first('n1/allow'), true);
  assert.equal(once.first('n1/allow'), false);
  assert.equal(once.first('n1/deny'), true);
  now = 11 * 60_000;
  assert.equal(once.first('n1/allow'), true);
});

test('the data, wherever the delivery put it, and what the replacement keeps', () => {
  assert.deepEqual(dataOf({ dataString: JSON.stringify(question) }), { dataString: JSON.stringify(question), ...question });
  assert.deepEqual(dataOf(question), question);
  assert.equal(dataOf(null), undefined);
  assert.deepEqual(afterAnswer({ ...permission, pr: '7' }), { kind: 'needs_you', ref: 'my app/agent-3', pr: '7' });
});
