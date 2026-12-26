import assert from 'node:assert/strict';
import { test } from 'node:test';
import { QueryClient } from '@tanstack/react-query';
import type * as T from '../shared/api.ts';
import { chatKey } from '../features/threads/thread.ts';
import { clearRead, ComputerCache, folderOf, sweep, type Files } from './cache.ts';
import { bytesOf, cacheFormat, decode, decodeChat, decodeLists, encode, encodeLists, evict, isList, limits, trimThread, whole } from './cacheRules.ts';
import { decodeFolds, homeRows } from '../features/home/homeRows.ts';
import { persist, restore } from './persist.ts';

const at = (s: number) => new Date(Date.UTC(2026, 11, 22, 12, 0, s)).toISOString();
const item = (n: number, kind = 'user', more: Partial<T.ChatItem> = {}): T.ChatItem => ({ id: `i${n}`, turn: 't', kind, text: `text ${n}`, createdAt: at(n), updatedAt: at(n), ...more });
const thread = (items: T.ChatItem[], more: Partial<T.ChatThread> = {}): T.ChatThread => ({ agent: 'web/lead', seq: 5, session: { state: 'ready', tool: 'claude', options: [], commands: [] }, items, ...more });
const messages = (n: number, from = 0) => Array.from({ length: n }, (_, i) => item(from + i));

// memory is a phone's storage in a Map.
function memory(): Files & { held: Map<string, string>; full?: boolean } {
  const held = new Map<string, string>();
  return {
    held,
    read: (p) => held.get(p),
    write(p, text) {
      if (this.full) return false;
      held.set(p, text);
      return true;
    },
    remove: (p) => {
      for (const k of Array.from(held.keys())) if (k === p || k.startsWith(`${p}/`)) held.delete(k);
    },
    list: (p) => [...new Set([...held.keys()].filter((k) => !p || k.startsWith(`${p}/`)).map((k) => (p ? k.slice(p.length + 1) : k).split('/')[0]))],
  };
}

test('what is kept of another format, of something else, or cut short is not there', () => {
  assert.deepEqual(decode(encode('x', [1], 7), 'x'), { data: [1], at: 7 });
  assert.equal(decode(encode('x', [1], 7), 'y'), undefined);
  assert.equal(decode(JSON.stringify({ v: cacheFormat + 1, holds: 'x', at: 7, data: [1] }), 'x'), undefined);
  const text = encode('chat:web/lead', thread(messages(3)), 7);
  for (const bad of [undefined, '', 'null', '3', '[]', '{"v":1}', text.slice(0, -10), text.slice(5), '\0\0\0']) assert.equal(decodeChat(bad, 'web/lead'), undefined);
  assert.equal(decodeChat(text, 'web/lead')?.data.items.length, 3);
});

test('a chat kept with nonsense in it is made safe to draw', () => {
  const kept = decodeChat(encode('chat:a/b', { items: [null, 3, { id: 'ok', kind: 7, tool: 'x' }], session: 'no', seq: 'x' }, 1), 'a/b');
  assert.equal(kept?.data.items.length, 1);
  assert.equal(kept?.data.items[0].kind, '');
  assert.deepEqual(kept?.data.session.options, []);
});

test('a chat is kept from its latest page on, and not across a gap', () => {
  const long = trimThread(thread(messages(50)));
  assert.equal(long.items.length, 20);
  assert.equal(long.items[0].id, 'i30');
  assert.equal(long.older, true);
  const short = thread(messages(3), { older: false });
  assert.equal(trimThread(short), short);
  const split = trimThread(thread([...messages(5), item(5, 'gap'), ...messages(4, 6)]));
  assert.deepEqual(split.items.map((i) => i.id), ['i6', 'i7', 'i8', 'i9']);
  // One turn of many steps is bounded too.
  assert.equal(trimThread(thread(Array.from({ length: 900 }, (_, i) => item(i, 'tool')))).items.length, 300);
});

test('a chat only peeked at is not a page', () => {
  assert.equal(whole(thread([item(1)], { older: true })), false);
  assert.equal(whole(thread([item(1)])), true);
  assert.equal(whole(thread(messages(20), { older: true })), true);
  // A page AgentBox cut at its 120 items, most of them steps.
  assert.equal(whole(thread(Array.from({ length: 120 }, (_, i) => item(i, 'tool')), { older: true })), true);
});

test('the least recently used chats go first, by number, by size and in all', () => {
  const e = (ref: string, bytes: number, used: number) => ({ ref, bytes, used, at: 0 });
  const max = { ...limits, chats: 3, chatBytes: 100, totalBytes: 150 };
  assert.deepEqual(evict([e('a', 1, 1), e('b', 1, 4), e('c', 1, 3), e('d', 1, 2)], max).keep.map((x) => x.ref), ['b', 'c', 'd']);
  assert.deepEqual(evict([e('big', 101, 9), e('a', 1, 1)], max).drop.map((x) => x.ref), ['big']);
  assert.deepEqual(evict([e('a', 90, 3), e('b', 90, 2), e('c', 50, 1)], max).keep.map((x) => x.ref), ['a', 'c']);
});

test('chats come back after a start, and opening one keeps it from going', () => {
  const files = memory();
  let now = 1;
  const max = { ...limits, chats: 2 };
  const open = () => new ComputerCache(files, 'k1', () => now, max);
  const c = open();
  c.saveChat('web/lead', thread(messages(3)), 100);
  now = 2;
  c.saveChat('web/a', thread(messages(3)));
  assert.equal(open().chat('web/lead')?.at, 100);
  now = 3;
  assert.ok(c.chat('web/lead'));
  now = 4;
  c.saveChat('web/b', thread(messages(3)));
  const again = open();
  assert.deepEqual(again.refs().sort(), ['web/b', 'web/lead']);
  assert.equal(again.chat('web/a'), undefined);
  assert.equal(files.list(`${folderOf('k1')}/chats`).length, 2, 'its file went too');
});

test('a peek neither is kept nor replaces the page kept before, and an emptied chat goes', () => {
  const c = new ComputerCache(memory(), 'k1');
  c.saveChat('web/a', thread(messages(20), { older: true }));
  c.saveChat('web/a', thread([item(99)], { older: true }));
  assert.equal(c.chat('web/a')?.data.items.length, 20);
  c.saveChat('web/a', thread([]));
  assert.equal(c.chat('web/a'), undefined);
});

test('a broken chat, a broken index and a full phone lose the cache, never the app', () => {
  const files = memory();
  const c = new ComputerCache(files, 'k1');
  c.saveChat('web/a', thread(messages(3)));
  const path = [...files.held.keys()].find((k) => k.includes('/chats/'))!;
  files.held.set(path, '{"v":1,"holds":"chat:web/a","at":1,"data":{"items":[{"id"');
  assert.equal(c.chat('web/a'), undefined);
  assert.deepEqual(c.refs(), [], 'forgotten, not tried again');
  c.saveChat('web/b', thread(messages(3)));
  files.held.set(`${folderOf('k1')}/index.json`, 'garbage');
  const again = new ComputerCache(files, 'k1');
  assert.deepEqual(again.refs(), []);
  assert.deepEqual(files.list(`${folderOf('k1')}/chats`), [], 'no chat stays that nothing would ever remove');
  files.full = true;
  again.saveChat('web/c', thread(messages(3)));
  assert.equal(again.chat('web/c'), undefined);
});

test('unpairing a computer removes all that was kept of it, and only that', () => {
  const files = memory();
  for (const k of ['k1', 'k2']) {
    const c = new ComputerCache(files, k);
    c.saveChat('web/a', thread(messages(3)));
    c.saveLists([{ key: ['projects'], at: 1, data: [{ name: 'web' }] }]);
    c.saveUnsent({ all: [], drafts: { 'web/a': 'half' } });
  }
  sweep(files, ['k2']);
  assert.deepEqual(files.list(''), [folderOf('k2')]);
  assert.ok(new ComputerCache(files, 'k2').chat('web/a'));
  sweep(files, []);
  assert.equal(files.held.size, 0);
});

test('a cache closed for a computer being forgotten writes nothing more', () => {
  const files = memory();
  const c = new ComputerCache(files, 'k1');
  c.close();
  c.saveChat('web/a', thread(messages(3)));
  c.saveLists([{ key: ['projects'], at: 1, data: [] }]);
  c.saveUnsent({});
  assert.equal(files.held.size, 0);
});

test('only the lists of the first screens are kept, made safe, the big ones left out', () => {
  assert.equal(isList(['projects']), true);
  assert.equal(isList(['skills', 'web']), true);
  assert.equal(isList(['projectChat', 'web', undefined]), false);
  assert.equal(isList(['changes', 'web']), false);
  assert.equal(isList(['toString']), false);
  const max = { ...limits, listBytes: 90, listsBytes: 160 };
  const raw = encodeLists(
    [
      { key: ['projects'], at: 3, data: [{ name: 'web' }, null, { nope: 1 }] },
      { key: ['pulls', 'web'], at: 3, data: 'x'.repeat(100) },
      { key: ['questions', 'web'], at: 4, data: [] },
    ],
    9,
    JSON.stringify,
    max,
  );
  const back = decodeLists(raw);
  assert.deepEqual(back.map((l) => [l.key.join(), l.at]), [['projects', 3], ['questions,web', 4]]);
  assert.deepEqual((back[0].data as T.Project[]).map((p) => p.name), ['web']);
  assert.deepEqual(decodeLists('{"v":1'), []);
});

test('a client is given back its lists as old as they are, and its changes are written', () => {
  const files = memory();
  const cache = new ComputerCache(files, 'k1');
  const qc = new QueryClient();
  let run = () => {};
  const p = persist(qc, cache, (fn) => (run = fn), () => {});
  qc.setQueryData(['projects'], [{ name: 'web' }], { updatedAt: 50 });
  qc.setQueryData(chatKey('web/lead'), thread(messages(4)), { updatedAt: 60 });
  qc.setQueryData(['changes', 'web'], 'a diff');
  run();
  const next = new QueryClient();
  const reopened = new ComputerCache(files, 'k1');
  restore(next, reopened);
  assert.equal(next.getQueryState(['projects'])?.dataUpdatedAt, 50);
  assert.equal(next.getQueryData(['changes', 'web']), undefined);
  assert.equal(next.getQueryData(chatKey('web/lead')), undefined, 'a chat is read when it is opened');
  assert.equal(reopened.chat('web/lead')?.at, 60);
  // What waited is written when it stops.
  qc.setQueryData(chatKey('web/lead'), thread(messages(5)), { updatedAt: 70 });
  p.stop();
  assert.equal(new ComputerCache(files, 'k1').chat('web/lead')?.data.items.length, 5);
  qc.clear();
  next.clear();
});

test("Home opens grouped from what was kept: the folders, what is hidden and what is folded, and no media", () => {
  const files = memory();
  const cache = new ComputerCache(files, 'k1');
  const qc = new QueryClient();
  const p = persist(qc, cache, () => 1, () => {});
  const at = { updatedAt: 50 };
  qc.setQueryData(['projects'], [{ name: 'web', section: 's1' }, { name: 'old' }], at);
  qc.setQueryData(['sections'], [{ id: 's1', name: 'Work', color: 'mint', iconKind: 'image', iconVersion: 2 }], at);
  qc.setQueryData(['sidebarLayout'], { hidden: ['old'] }, at);
  qc.setQueryData(['sectionIcon', 's1', 2], { kind: 'image', image: 'data:image/png;base64,AA' }, at);
  qc.setQueryData(['sectionIcon', 's2', 1], { kind: 'image', image: 'x'.repeat(limits.iconBytes) }, at);
  qc.setQueryData(['mediaPages', { project: 'web' }], { pages: [{ items: [{ id: 'm1' }] }], pageParams: [''] }, at);
  qc.setQueryData(['mediaText', 'm1'], ['a log'], at);
  cache.saveSmall('folds', ['s:s1']);
  p.stop();
  const next = new QueryClient();
  const reopened = new ComputerCache(files, 'k1');
  restore(next, reopened);
  const rows = homeRows({
    projects: next.getQueryData<T.Project[]>(['projects'])!,
    sections: next.getQueryData<T.Section[]>(['sections']),
    hidden: next.getQueryData<T.SidebarLayout>(['sidebarLayout'])?.hidden,
    active: new Set(),
    needs: new Set(),
    shown: ['web', 'old'],
    searching: false,
    sidebarOrder: true,
    toggled: decodeFolds(reopened.small('folds')),
  });
  assert.deepEqual(rows.map((r) => (r.kind === 'folder' ? [r.group.id, r.folded] : r.project.name)), [['s:s1', true], ['hidden', true]]);
  assert.equal(next.getQueryData<T.SectionIcon>(['sectionIcon', 's1', 2])?.image, 'data:image/png;base64,AA');
  assert.equal(next.getQueryData(['sectionIcon', 's2', 1]), undefined, 'an image too big is read again');
  assert.deepEqual([isList(['mediaPages', 'web']), isList(['mediaCounts', 'web']), isList(['mediaText', 'm1'])], [false, false, false]);
  assert.equal(next.getQueryCache().getAll().length, 4);
  // A computer that turns out to be one known by another key keeps its folds.
  assert.equal(reopened.moveTo('k2', (_, here) => here ?? []), true);
  assert.deepEqual(new ComputerCache(files, 'k2').small('folds'), ['s:s1']);
  qc.clear();
  next.clear();
});

test('an agent the computer no longer has takes its chat along', async () => {
  const cache = new ComputerCache(memory(), 'k1');
  for (const ref of ['web/a', 'web/b', 'web/lead', 'web/lead.prod']) cache.saveChat(ref, thread(messages(3)));
  const qc = new QueryClient();
  const p = persist(qc, cache, () => 1, () => {});
  await qc.fetchQuery({ queryKey: ['agents'], queryFn: () => [{ ref: 'web/a' }] });
  assert.deepEqual(cache.refs().sort(), ['web/a', 'web/lead', 'web/lead.prod']);
  p.stop();
  qc.clear();
});

test('sizes are counted as written, in UTF-8', () => {
  for (const text of ['plain', 'ação', '界界', '👋 hi', '']) assert.equal(bytesOf(text), Buffer.byteLength(text));
  const wide = encodeLists([{ key: ['projects'], at: 1, data: '界'.repeat(100) }], 1, JSON.stringify, { ...limits, listBytes: 200 });
  assert.deepEqual(decodeLists(wide), [], 'a hundred characters, three hundred bytes');
});

test("a chat's tab groups are kept with its sessions, and its closed ones are not", () => {
  const group = { id: 'g1', project: 'web', name: 'Design', color: 'mint', collapsed: true, position: 0 };
  const raw = encodeLists(
    [
      { key: ['leadSessions', 'web'], at: 1, data: [{ id: 'a', ref: 'web/lead.a', topic: 'A', group: 'g1' }] },
      { key: ['leadSessionGroups', 'web'], at: 1, data: [group] },
    ],
    1,
  );
  const [sessions, groups] = decodeLists(raw);
  assert.equal((sessions.data as T.LeadSession[])[0].group, 'g1');
  assert.deepEqual(groups.data, [group]);
  assert.equal(isList(['closedLeadSessions', 'web']), false);
});

test('lists kept with nonsense in them are made safe to draw', () => {
  const raw = encodeLists(
    [
      { key: ['schedules', 'web'], at: 1, data: [{ id: 's1' }, null, 3, {}] },
      { key: ['notifications', 'unseen'], at: 1, data: { items: 'x' } },
      { key: ['projectIcon', 'web', 2], at: 1, data: { image: 4, emoji: '🦊' } },
    ],
    1,
  );
  assert.deepEqual(decodeLists(raw).map((l) => l.data), [[{ id: 's1' }], { items: [], total: 0 }, { image: undefined, emoji: '🦊' }]);
});

test('what is unsent survives a write cut short, and a crash on start', () => {
  const files = memory();
  let now = 10;
  const c = new ComputerCache(files, 'k1', () => now);
  c.saveUnsent('first');
  c.saveUnsent('second'); // the same moment: still the later one
  assert.equal(c.unsent(), 'second');
  const newest = [...files.held].find(([, text]) => text.includes('second'))![0];
  files.held.set(newest, '{"v":1,"holds":"unse');
  assert.equal(new ComputerCache(files, 'k1').unsent(), 'first');
  now = 20;
  c.saveUnsent('third');
  assert.equal(c.unsent(), 'third');
  c.saveChat('web/a', thread(messages(3)));
  c.saveLists([{ key: ['projects'], at: 1, data: [{ name: 'web' }] }]);
  clearRead(files);
  const again = new ComputerCache(files, 'k1');
  assert.equal(again.unsent(), 'third');
  assert.deepEqual([again.refs(), again.lists()], [[], []]);
});

test('a computer that turns out to be another one paired keeps all of both', () => {
  const files = memory();
  const old = new ComputerCache(files, 'old');
  const same = new ComputerCache(files, 'same');
  old.saveChat('web/a', thread(messages(5)), 200);
  old.saveChat('web/b', thread(messages(3)), 100);
  old.saveUnsent(['mine']);
  same.saveChat('web/a', thread(messages(2)), 100);
  same.saveChat('web/b', thread(messages(4)), 300);
  same.saveUnsent(['theirs']);
  old.moveTo('same', (there, here) => [...(there as string[]), ...(here as string[])]);
  sweep(files, ['same']);
  for (const c of [old, new ComputerCache(files, 'same')]) {
    assert.equal(c.chat('web/a')?.data.items.length, 5);
    assert.equal(c.chat('web/b')?.data.items.length, 4);
    assert.deepEqual(c.unsent(), ['theirs', 'mine']);
  }
  assert.deepEqual(files.list(''), [folderOf('same')]);
});

test('an agent gone takes along a chat waiting to be written', async () => {
  const cache = new ComputerCache(memory(), 'k1');
  const qc = new QueryClient();
  const p = persist(qc, cache, () => 1, () => {});
  qc.setQueryData(chatKey('web/gone'), thread(messages(3)));
  qc.setQueryData(chatKey('web/lead'), thread(messages(3)));
  await qc.fetchQuery({ queryKey: ['agents'], queryFn: () => [{ ref: 'web/a' }] });
  p.flush();
  assert.deepEqual(cache.refs(), ['web/lead']);
  p.stop();
  qc.clear();
});

test('what is unsent stays where it is when it cannot be moved', () => {
  const files = memory();
  const old = new ComputerCache(files, 'old');
  old.saveUnsent('mine');
  files.full = true;
  assert.equal(old.moveTo('same', () => 'both'), false);
  sweep(files, ['same'], old.at());
  assert.equal(old.unsent(), 'mine');
  files.full = false;
  assert.equal(old.moveTo('same', () => 'both'), true);
  sweep(files, ['same'], old.at());
  assert.equal(new ComputerCache(files, 'same').unsent(), 'both');
  assert.deepEqual(files.list(''), [folderOf('same')]);
});
