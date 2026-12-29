import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { applyChatRead, chatReadKey, chatsUnreadKey, chatWentBack, laterRead, newBelow, readChatRead, readChatsUnread, readThrough, readToEnd, unreadFrom, unreadIn } from './chatRead.ts';

const item = (id: string, over: Partial<T.ChatItem> = {}): T.ChatItem => ({ id, turn: 'u1', kind: 'assistant', text: id, createdAt: '', updatedAt: '', ...over });
const thread = (items: T.ChatItem[], over: Partial<T.ChatThread> = {}): T.ChatThread => ({ agent: 'p/a', seq: 1, session: { state: 'ready', tool: 'claude', options: [], commands: [] }, items, ...over });
const read = (over: Partial<T.ChatRead> = {}): T.ChatRead => ({ agent: 'p/a', on: true, known: true, item: '', position: -1, epoch: 0, unread: 0, ...over });
const chat = [item('u1', { kind: 'user' }), item('a1'), item('t1', { kind: 'tool' }), item('a2'), item('a3')];
const ids = (items: T.ChatItem[]) => items.map((it) => it.id);
const all = () => true;

type Case = { name: string; position: number; marked?: string; gone?: string[]; first: string; unread: number; items: T.ChatItem[] };
for (const c of JSON.parse(readFileSync(new URL('../../../../internal/chat/testdata/unread.json', import.meta.url), 'utf8')) as Case[]) {
  test(`unread, as the daemon counts it: ${c.name}`, () => {
    const listed = new Set(c.items.flatMap((it) => (it.group && !c.gone?.includes(it.group) ? [it.group] : [])));
    const unread = unreadIn(c.items, c.position + 1, c.marked, listed);
    assert.equal(unread.length, c.unread);
    assert.equal(unread[0]?.id ?? '', c.first);
  });
}

test('unread starts after the last item read, at the first unread one when that page is not held, or nowhere it can tell', () => {
  assert.equal(unreadFrom(chat, read({ item: 'a1' })), 2);
  assert.equal(unreadFrom(chat, read({ item: 'gone', first: 'a2' }), true), 3);
  assert.equal(unreadFrom(chat, read({ item: 'gone', first: 'gone2' }), true), undefined);
  assert.equal(unreadFrom(chat, read()), 0);
  assert.equal(unreadFrom(chat, read(), true), undefined);
});

test('a chat with no position yet is read to its end', () => {
  assert.equal(unreadFrom(chat, read({ known: false })), chat.length);
  assert.equal(newBelow(thread(chat), null, read({ known: false }), undefined), 0);
});

test('what was on screen is read, up to the first message that was not', () => {
  const seen = new Set(['a1', 'a3']);
  assert.equal(readThrough(chat, 1, undefined, (id) => seen.has(id)), 'a1');
  assert.equal(readThrough(chat, 1, undefined, all), 'a3');
  assert.equal(readThrough(chat, 1, undefined, (id) => id === 'a3'), undefined);
  assert.equal(readThrough(chat, 5, undefined, all), undefined);
});

test('what the timeline draws nothing for is passed over, not waited for', () => {
  const seen = (id: string) => id !== 'w1' && id !== 'g1' && id !== 'a5';
  // A quiet lead's work, marked unread and folded away.
  const quiet = [item('a1'), item('w1', { work: true }), item('a2')];
  assert.equal(readThrough(quiet, 1, 'w1', seen), undefined);
  assert.equal(readThrough(quiet, 1, 'w1', seen, (it) => it.id !== 'w1'), 'a2');
  assert.equal(readThrough(quiet.slice(0, 2), 1, 'w1', seen, (it) => it.id !== 'w1'), 'w1', 'at the end the mark goes too');
  // A group's card, once the group has left the list, and while that isn't read.
  const group = [item('a1'), item('g1', { kind: 'notice', group: 'g' }), item('a2'), item('a5')];
  assert.equal(readThrough(group, 1, undefined, seen), undefined);
  assert.equal(readThrough(group, 1, undefined, seen, () => true, new Set(['g'])), undefined);
  assert.equal(readThrough(group, 1, undefined, seen, () => true, new Set()), 'a2');
  assert.equal(newBelow(thread(group), null, read({ item: 'a1' }), 'a1', new Set()), 2);
});

test('a reply still streaming is not read, however long it was on screen', () => {
  const live = [...chat, item('a4', { streaming: true })];
  assert.equal(readThrough(live, 1, undefined, all), 'a3');
  assert.equal(readThrough(live, 5, undefined, all), undefined);
  assert.equal(readToEnd(live), 'a3');
  assert.equal(readToEnd([item('a4', { streaming: true })]), '');
  assert.equal(readToEnd(chat), 'a3');
  assert.equal(readToEnd([]), '');
  const asked = [...chat, item('s1', { kind: 'status', status: { state: 'answering' } })];
  assert.equal(readThrough(asked, 5, undefined, all), undefined);
});

test('the count is of the new messages below what is in view', () => {
  const r = read({ item: 'u1', unread: 3, end: 'a3' });
  assert.equal(newBelow(thread(chat), null, r, 'u1'), 3);
  assert.equal(newBelow(thread(chat), null, r, 'a1'), 2);
  assert.equal(newBelow(thread(chat), null, r, 'a3'), 0);
  assert.equal(newBelow(thread(chat), null, read({ item: 'a2' }), 'u1'), 1);
});

test('in a window the count takes in what is between it and the end, and what came since', () => {
  const win = thread([item('b1'), item('b2'), item('b3')], { older: true, newer: true });
  const live = thread([...chat, item('a4')], { older: true });
  const r = read({ item: 'b1', first: 'b2', unread: 30, end: 'a3' });
  assert.equal(newBelow(live, win, r, 'b1'), 31);
  assert.equal(newBelow(live, win, r, 'b2'), 30);
  assert.equal(newBelow(live, win, read({ item: 'z', first: 'y', unread: 30 }), 'b2'), undefined);
});

test('in a window a group counts once, at its last notice, wherever that is', () => {
  const note = (id: string) => item(id, { kind: 'notice', group: 'g' });
  const listed = new Set(['g']);
  const live = thread([item('z1')], { older: true });
  const r = read({ item: 'b1', first: 'm1', unread: 3, end: 'z1' });
  // Its last notice is below in the window: only m1 was passed.
  assert.equal(newBelow(live, thread([item('b1'), note('g1'), item('m1'), note('g2')], { newer: true }), r, 'm1', listed), 2);
  // Or past the window, among the chat's latest.
  assert.equal(newBelow(thread([note('g2'), item('z1')], { older: true }), thread([item('b1'), note('g1'), item('m1')], { newer: true }), r, 'm1', listed), 2);
});

test('a position or a mark said while an older answer was on its way stands', async () => {
  const queryClient = new QueryClient();
  const late = async <V>(answer: V, said: T.ChatRead) => (applyChatRead(queryClient, said), answer);
  const mark = read({ item: 'a1', position: 1, epoch: 2, marked: 'a2' });
  assert.equal((await readChatRead(queryClient, 'p/a', () => late(read({ item: 'a3', position: 4, epoch: 1 }), mark))).epoch, 2);
  // With nothing said meanwhile the answer stands, whatever was held.
  assert.equal((await readChatRead(queryClient, 'p/a', async () => read({ epoch: 1 }))).epoch, 1);

  const other = read({ agent: 'p/b', epoch: 1, marked: 'b1' });
  assert.deepEqual((await readChatsUnread(queryClient, () => late({ marked: ['p/c'] }, other))).marked, ['p/c', 'p/b']);
  assert.deepEqual((await readChatsUnread(queryClient, () => late({ marked: ['p/b'] }, read({ agent: 'p/b', epoch: 1, position: 3 })))).marked, []);
  assert.deepEqual((await readChatsUnread(queryClient, async () => ({ marked: ['p/b'] }))).marked, ['p/b']);
  queryClient.clear();
});

test('of two positions, the later one stands: further on, or after going back', () => {
  const at = (position: number, epoch = 0) => read({ item: `i${position}`, position, epoch });
  assert.equal(laterRead(at(5), at(3)).item, 'i5');
  assert.equal(laterRead(at(5), at(7)).item, 'i7');
  assert.equal(laterRead(at(5), at(2, 1)).item, 'i2');
  assert.equal(laterRead(at(2, 1), at(9)).item, 'i2');
  assert.equal(laterRead(undefined, at(1)).item, 'i1');
});

test('marking a chat unread lights its dot, and reading on puts it out', () => {
  const queryClient = new QueryClient();
  queryClient.setQueryData<T.ChatsUnread>(chatsUnreadKey, { marked: [] });
  const marked = () => queryClient.getQueryData<T.ChatsUnread>(chatsUnreadKey)!.marked;
  applyChatRead(queryClient, read({ item: 'a1', position: 1, epoch: 1, marked: 'a2' }));
  assert.deepEqual(marked(), ['p/a']);
  // From before the mark: neither the position nor the dot moves.
  applyChatRead(queryClient, read({ item: 'a3', position: 4 }));
  assert.deepEqual(marked(), ['p/a']);
  assert.equal(queryClient.getQueryData<T.ChatRead>(chatReadKey('p/a'))!.item, 'a1');
  applyChatRead(queryClient, read({ item: 'a3', position: 4, epoch: 1 }));
  assert.deepEqual(marked(), []);
  assert.deepEqual(ids(chat).at(-1), 'a3');
  queryClient.clear();
});

test('a chat cleared or rolled back has its place and the unread dots read again', () => {
  const queryClient = new QueryClient();
  for (const ref of ['p/a', 'p/b']) queryClient.setQueryData(chatReadKey(ref), read({ agent: ref, marked: 'a2' }));
  queryClient.setQueryData<T.ChatsUnread>(chatsUnreadKey, { marked: ['p/a'] });
  chatWentBack(queryClient, 'p/a');
  const stale = (key: string[]) => queryClient.getQueryState(key)!.isInvalidated;
  assert.deepEqual([stale(chatReadKey('p/a')), stale(chatsUnreadKey), stale(chatReadKey('p/b'))], [true, true, false]);
  queryClient.clear();
});
