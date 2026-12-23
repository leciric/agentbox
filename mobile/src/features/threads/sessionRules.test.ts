import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api.ts';
import { setLanguage } from '../../shared/i18n.ts';
import { sessionMoves, snoozeChoices } from '../../shared/sessions.ts';
import { placed, refusalOf, refusalText, reordered, rowOf, topicOf } from './sessionRules.ts';

const now = Date.parse('2026-12-23T12:00:00Z');
const later = '2026-12-24T09:00:00Z';
const s = (id: string, over: Partial<T.LeadSession> = {}) => ({ id, ref: `web/lead.${id}`, topic: id, ...over }) as T.LeadSession;
const g = (id: string, position: number) => ({ project: 'web', id, name: id, color: 'sky', collapsed: true, position }) as T.LeadSessionGroup;
const groups = [g('ui', 0), g('api', 1), g('empty', 2)];
const ids = (list: readonly T.LeadSession[]) => list.map((x) => x.id);
const open = [s('a'), s('u1', { group: 'ui' }), s('z', { snoozedUntil: later }), s('p', { pinned: true }), s('b'), s('x', { group: 'api' }), s('u2', { group: 'ui' })];

test('the row is the pinned, then each group, then the rest, without the snoozed', () => {
  const { row, sessions } = rowOf(open, groups, now);
  assert.deepEqual(
    row.map((it) => (it.kind === 'tab' ? it.session.id : `${it.group.id}(${ids(it.sessions).join()})`)),
    ['p', 'ui(u1,u2)', 'api(x)', 'a', 'b'],
  );
  assert.deepEqual(ids(sessions), ['p', 'u1', 'u2', 'x', 'a', 'b']);
  assert.ok(ids(rowOf(open, groups, Date.parse(later) + 1).sessions).includes('z'), 'back once its time has come');
});

test('without the groups, as an older computer leaves them out, every session is still in the row', () => {
  assert.deepEqual(ids(rowOf(open, [], now).sessions), ['p', 'a', 'u1', 'b', 'x', 'u2']);
});

test('moving a place asks for the row in its new order and loses no snoozed session', () => {
  const { sessions } = rowOf(open, groups, now);
  const after = sessionMoves(sessions, 'a').after!;
  assert.equal(after.past.id, 'b');
  const next = reordered(open, sessions, 'a', after.before, groups);
  assert.deepEqual(next.ids, ['p', 'u1', 'u2', 'x', 'b', 'a']);
  assert.deepEqual(ids(next.open), ['p', 'u1', 'u2', 'x', 'b', 'a', 'z']);
  const before = sessionMoves(sessions, 'u2').before!;
  assert.deepEqual(reordered(open, sessions, 'u2', before.before, groups).ids, ['p', 'u2', 'u1', 'x', 'a', 'b'], 'within its group');
});

test('what the computer answers of a session takes its place', () => {
  assert.deepEqual(ids(rowOf(placed(open, s('b', { pinned: true }), groups), groups, now).sessions), ['p', 'b', 'u1', 'u2', 'x', 'a'], 'pinned');
  assert.deepEqual(ids(rowOf(placed(open, s('a', { group: 'api' }), groups), groups, now).row.flatMap((it) => (it.kind === 'group' && it.group.id === 'api' ? it.sessions : []))), ['a', 'x'], 'grouped');
  assert.equal(placed(open, s('new'), groups).length, open.length + 1, 'one reopened is added');
  assert.equal(placed(open, s('a', { topic: 'Renamed' }), groups).find((x) => x.id === 'a')?.topic, 'Renamed');
});

test('an untitled session is named in the user’s language', () => {
  setLanguage('pt-BR');
  assert.equal(topicOf({ topic: 'New session', untitled: true }), 'Nova sessão');
  setLanguage('en-US');
  assert.equal(topicOf({ topic: 'Billing' }), 'Billing');
});

test('the snooze times are the web page’s', () => {
  assert.deepEqual(snoozeChoices(new Date(2026, 11, 23, 12)).map((c) => c.key), ['hour', 'evening', 'tomorrow', 'week']);
  assert.deepEqual(snoozeChoices(new Date(2026, 11, 23, 20)).map((c) => c.key), ['hour', 'tomorrow', 'week']);
});

test('a refused change says why: disconnected, an older AgentBox, no scope, or gone', () => {
  const why = (status: number, message: string, said = true) => refusalOf({ status, message, said }, false);
  assert.equal(refusalOf({ status: 0, message: 'unreachable' }, true), 'offline');
  assert.equal(why(0, 'timed out', false), 'unsure');
  // The words of lanAPI, before #1150 and of a phone without "chat".
  assert.equal(why(403, 'a phone can\'t reach managing a project, whatever it may do: PATCH /v1/projects/web/sessions/a works in the app on your computer'), 'old');
  assert.equal(why(403, 'PATCH /v1/projects/web/sessions/a works in the app on your computer, not from a phone'), 'old');
  assert.equal(why(403, "this phone may not chat: allow it under Phone in AgentBox's settings on your computer"), 'noScope');
  assert.equal(why(404, '404 page not found', false), 'old');
  assert.equal(why(405, 'Method Not Allowed', false), 'old');
  assert.equal(why(404, "session a of web isn't open: not found"), 'gone');
  assert.equal(why(409, 'the session is closed'), 'other');
});

test('each reason names the computer, in both languages', () => {
  for (const lang of ['en-US', 'pt-BR']) {
    setLanguage(lang);
    for (const why of ['offline', 'unsure', 'old', 'gone'] as const) assert.match(refusalText(why, 'studio', ''), /studio/, `${lang} ${why}`);
    assert.doesNotMatch(refusalText('old', '', ''), /\{/);
  }
  setLanguage('en-US');
  assert.equal(refusalText('other', 'studio', 'the session is closed'), 'the session is closed');
});
