// What the phone keeps of a computer's chats and lists between launches, and
// what it lets go: the rules of cache.ts, apart from the storage so that
// Node's test runner can load them.
//
// Every file is an envelope that names the format it was written in and what
// it holds. One that can't be read, is another format's or holds something
// else is no file at all: what is kept here can always be read again from the
// computer, so nothing is migrated and nothing in it may stop the app.
import type * as T from '../shared/api.ts';
import * as P from '../connection/parse.ts';
import { gapKind, isMessage, pageSize } from '../features/threads/thread.ts';

// cacheFormat is the format's version: another number drops what was kept.
// Bump it when what is stored changes in a way parse.ts doesn't make safe.
export const cacheFormat = 1;

export const limits = {
  // How many chats are kept for each computer, the least recently used let go first.
  chats: 40,
  // The most one chat may take, after trimThread; a bigger one isn't kept.
  chatBytes: 600_000,
  // All of a computer's chats together.
  totalBytes: 8_000_000,
  // A project's icon, or a folder's.
  iconBytes: 40_000,
  // One of the lists (a project's pull requests, say), and all of them.
  listBytes: 300_000,
  listsBytes: 3_000_000,
};
export type Limits = typeof limits;

export interface Kept<D> {
  data: D;
  // When it was read from the computer (ms).
  at: number;
}

// bytesOf is how much text takes on the phone, written as UTF-8.
export function bytesOf(text: string): number {
  let bytes = text.length;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    // A surrogate pair is two units and four bytes.
    if (c >= 0x80) bytes += c < 0x800 || (c >= 0xd800 && c < 0xe000) ? 1 : 2;
  }
  return bytes;
}

export function encode(holds: string, data: unknown, at: number): string {
  return JSON.stringify({ v: cacheFormat, holds, at, data });
}

export function decode(raw: string | undefined, holds: string): Kept<unknown> | undefined {
  if (!raw) return undefined;
  try {
    const o = JSON.parse(raw) as { v?: unknown; holds?: unknown; at?: unknown; data?: unknown } | null;
    if (!o || o.v !== cacheFormat || o.holds !== holds || typeof o.at !== 'number' || o.data === undefined || o.data === null) return undefined;
    return { data: o.data, at: o.at };
  } catch {
    return undefined;
  }
}

// ---- Chats

// maxItems bounds a page made of one long turn: a page reaches back to the
// start of its turn, however many steps it took.
const maxItems = 300;

// trimThread is what is kept of a chat: its latest page, whole messages and
// the work between them, not the older pages scrolled back to.
export function trimThread(thread: T.ChatThread): T.ChatThread {
  const { items } = thread;
  let from = items.length;
  let messages = 0;
  while (from > 0 && messages < pageSize && items.length - from < maxItems) {
    // What is before a gap isn't joined to what is after it.
    if (items[from - 1].kind === gapKind) break;
    from--;
    if (isMessage(items[from])) messages++;
  }
  return from === 0 ? thread : { ...thread, items: items.slice(from), older: true };
}

// leanItems is the most items AgentBox puts in a page, however few of them
// are messages (internal/chat/lean.go).
const leanItems = 120;

// whole says a chat is worth keeping: a page of it was read, not only the
// latest message the list peeks at.
export const whole = (thread: T.ChatThread): boolean => !thread.older || thread.items.length >= leanItems || thread.items.filter(isMessage).length >= pageSize;

export function decodeChat(raw: string | undefined, ref: string): Kept<T.ChatThread> | undefined {
  const kept = decode(raw, `chat:${ref}`);
  if (!kept) return undefined;
  const thread = P.chatThread(kept.data);
  return thread.items.length > 0 ? { data: thread, at: kept.at } : undefined;
}

// Entry is one chat kept, as the index lists it.
export interface Entry {
  ref: string;
  bytes: number;
  // When it was last opened or written (ms).
  used: number;
  // When it was read from the computer (ms).
  at: number;
}

export function decodeIndex(raw: string | undefined): Entry[] {
  const kept = decode(raw, 'index');
  if (!Array.isArray(kept?.data)) return [];
  return (kept.data as Partial<Entry>[]).flatMap((e) => (e && typeof e.ref === 'string' && typeof e.bytes === 'number' && typeof e.used === 'number' && typeof e.at === 'number' ? [{ ref: e.ref, bytes: e.bytes, used: e.used, at: e.at }] : []));
}

// evict is which chats stay within the limits, the most recently used first,
// and which go.
export function evict(entries: readonly Entry[], max: Limits = limits): { keep: Entry[]; drop: Entry[] } {
  const keep: Entry[] = [];
  const drop: Entry[] = [];
  let bytes = 0;
  for (const e of [...entries].sort((a, b) => b.used - a.used)) {
    if (keep.length < max.chats && e.bytes <= max.chatBytes && bytes + e.bytes <= max.totalBytes) {
      keep.push(e);
      bytes += e.bytes;
    } else drop.push(e);
  }
  return { keep, drop };
}

// ---- Lists

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const withID = (v: unknown): Obj[] => (Array.isArray(v) ? v.filter((x): x is Obj => isObj(x) && typeof x.id === 'string') : []);
const text = (v: unknown) => (typeof v === 'string' ? v : undefined);

const notificationPage = (v: unknown) => (isObj(v) ? { ...v, items: withID(v.items), total: typeof v.total === 'number' ? v.total : 0 } : undefined);
const projectIcon = (v: unknown) => (isObj(v) ? { ...v, image: text(v.image), emoji: text(v.emoji) } : undefined);

// The queries kept for the first screen and a chat's header, by the first
// part of their key, each with what makes its answer safe to show: a cache
// written by another version of the app is as foreign as another AgentBox's
// answer (parse.ts).
const lists: Record<string, (v: unknown) => unknown> = {
  settings: P.settings,
  projects: P.projects,
  sections: P.sections,
  sidebarLayout: P.sidebarLayout,
  agents: P.agents,
  projectChat: P.projectChat,
  leadSessions: P.leadSessions,
  leadSessionGroups: P.leadSessionGroups,
  questions: P.questions,
  review: P.reviewPage,
  pulls: P.pulls,
  todoCounts: P.todoCounts,
  skills: P.skills,
  schedules: withID,
  notifications: notificationPage,
  projectIcon,
  sectionIcon: projectIcon,
};

export const isList = (key: readonly unknown[]): boolean => typeof key[0] === 'string' && Object.hasOwn(lists, key[0]) && key.every((k) => typeof k === 'string' || typeof k === 'number');

export interface KeptList extends Kept<unknown> {
  key: (string | number)[];
}

// encodeLists is the lists' file. json answers a list's data as JSON, so the
// caller can keep it for the ones that didn't change. A list too big is left
// out, and so are those past the total, in the order given.
export function encodeLists(entries: readonly KeptList[], at: number, json: (data: unknown) => string = JSON.stringify, max: Limits = limits): string {
  const out: string[] = [];
  let bytes = 0;
  for (const e of entries) {
    const one = `{"key":${JSON.stringify(e.key)},"at":${e.at},"data":${json(e.data)}}`;
    const size = bytesOf(one) + 1;
    if (size > (e.key[0] === 'projectIcon' || e.key[0] === 'sectionIcon' ? max.iconBytes : max.listBytes) || bytes + size > max.listsBytes) continue;
    bytes += size;
    out.push(one);
  }
  return `{"v":${cacheFormat},"holds":"lists","at":${at},"data":[${out.join(',')}]}`;
}

export function decodeLists(raw: string | undefined): KeptList[] {
  const kept = decode(raw, 'lists');
  if (!Array.isArray(kept?.data)) return [];
  const out: KeptList[] = [];
  for (const e of kept.data as Partial<KeptList>[]) {
    if (!e || !Array.isArray(e.key) || !isList(e.key) || typeof e.at !== 'number' || e.data === undefined || e.data === null) continue;
    const data = lists[String(e.key[0])](e.data);
    if (data !== undefined) out.push({ key: e.key, at: e.at, data });
  }
  return out;
}
