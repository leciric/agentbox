// What the phone keeps of one computer between launches: its lists, as one
// file, its recently opened chats, a file each, and the messages on their way
// (cacheRules.ts and outboxRules.ts say what and how much). Read and written
// at once, on the JS thread: a chat is tens of kilobytes, read in a few
// milliseconds, where waiting for it would show the chat empty first.
//
// Each computer has a folder of its own, named after its key's hash, so
// unpairing is removing the folder. Nothing here throws: a file that can't be
// read isn't there, one that can't be written isn't kept.
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex, utf8ToBytes } from '@noble/hashes/utils.js';
import type * as T from '../shared/api.ts';
import { bytesOf, decode, decodeChat, decodeIndex, decodeLists, encode, encodeLists, evict, limits, trimThread, whole, type Entry, type Kept, type KeptList, type Limits } from './cacheRules.ts';

// Files is the storage, by path under the cache's own folder (disk.ts).
export interface Files {
  read: (path: string) => string | undefined;
  write: (path: string, text: string) => boolean;
  // remove removes a file, or a folder and all in it.
  remove: (path: string) => void;
  // list is the names in a folder, none when it isn't there.
  list: (path: string) => string[];
}

const unsentFiles = ['unsent.json', 'unsent.other.json'];

const hashed = (s: string) => bytesToHex(sha256(utf8ToBytes(s))).slice(0, 32);
export const folderOf = (computer: string) => hashed(computer);

export class ComputerCache {
  private readonly files: Files;
  private folder: string;
  private readonly now: () => number;
  private readonly max: Limits;
  private entries: Map<string, Entry>;
  // JSON of what was written last, by the data's identity: react-query keeps
  // the same object while an answer is the same.
  private json = new WeakMap<object, string>();
  private closed = false;

  constructor(files: Files, computer: string, now: () => number = Date.now, max: Limits = limits) {
    this.files = files;
    this.folder = folderOf(computer);
    this.now = now;
    this.max = max;
    const entries = decodeIndex(files.read(`${this.folder}/index.json`));
    this.entries = new Map(entries.map((e) => [e.ref, e]));
    // Chats no index names would stay for good.
    const named = new Set(entries.map((e) => this.nameOf(e.ref)));
    for (const name of files.list(`${this.folder}/chats`)) if (!named.has(name)) files.remove(`${this.folder}/chats/${name}`);
  }

  private nameOf = (ref: string) => `${hashed(ref)}.json`;
  private pathOf = (ref: string) => `${this.folder}/chats/${this.nameOf(ref)}`;

  // close stops keeping anything: the computer is being forgotten.
  close(): void {
    this.closed = true;
  }

  private saveIndex() {
    this.files.write(`${this.folder}/index.json`, encode('index', [...this.entries.values()], this.now()));
  }

  refs(): string[] {
    return [...this.entries.keys()];
  }

  // readAt is when a chat kept was read (ms), 0 for one that isn't.
  readAt(ref: string): number {
    return this.entries.get(ref)?.at ?? 0;
  }

  chat(ref: string): Kept<T.ChatThread> | undefined {
    const entry = this.entries.get(ref);
    if (!entry) return undefined;
    const kept = decodeChat(this.files.read(this.pathOf(ref)), ref);
    if (!kept) {
      this.dropChat(ref);
      return undefined;
    }
    entry.used = this.now();
    return kept;
  }

  // saveChat keeps a chat's latest page, making room for it. A chat only
  // peeked at isn't worth keeping, and doesn't replace a page kept before.
  saveChat(ref: string, thread: T.ChatThread, at = this.now()): void {
    if (this.closed) return;
    if (thread.items.length === 0) return this.dropChat(ref);
    if (!whole(thread)) return;
    const text = encode(`chat:${ref}`, { ...trimThread(thread), sent: undefined }, at);
    const next = new Map(this.entries).set(ref, { ref, bytes: bytesOf(text), used: this.now(), at });
    const { keep, drop } = evict([...next.values()], this.max);
    for (const e of drop) this.files.remove(this.pathOf(e.ref));
    const fits = keep.some((e) => e.ref === ref) && this.files.write(this.pathOf(ref), text);
    this.entries = new Map(keep.filter((e) => fits || e.ref !== ref).map((e) => [e.ref, e]));
    this.saveIndex();
  }

  dropChat(ref: string): void {
    if (this.closed || !this.entries.delete(ref)) return;
    this.files.remove(this.pathOf(ref));
    this.saveIndex();
  }

  lists(): KeptList[] {
    return decodeLists(this.files.read(`${this.folder}/lists.json`));
  }

  saveLists(entries: readonly KeptList[]): void {
    if (this.closed) return;
    const json = (data: unknown): string => {
      if (typeof data !== 'object' || data === null) return JSON.stringify(data);
      let text = this.json.get(data);
      if (text === undefined) this.json.set(data, (text = JSON.stringify(data)));
      return text;
    };
    this.files.write(`${this.folder}/lists.json`, encodeLists(entries, this.now(), json, this.max));
  }

  // small is a small thing kept by name: undefined when it isn't there.
  small(name: string): unknown {
    return decode(this.files.read(`${this.folder}/${name}.json`), name)?.data;
  }

  saveSmall(name: string, data: unknown): void {
    if (!this.closed) this.files.write(`${this.folder}/${name}.json`, encode(name, data, this.now()));
  }

  // unsent is what the user wrote and the computer doesn't have: unlike the
  // rest, it can't be read again. It has two files, written in turn, so one
  // cut short (the app ended, the phone is full) leaves the one before it.
  unsent(): unknown {
    return this.slots()[0]?.kept.data;
  }

  // saveUnsent says whether it was kept.
  saveUnsent(data: unknown): boolean {
    if (this.closed) return false;
    const held = this.slots();
    const to = unsentFiles.find((f) => f !== held[0]?.file)!;
    return this.files.write(`${this.folder}/${to}`, encode('unsent', data, Math.max(this.now(), (held[0]?.kept.at ?? 0) + 1)));
  }

  private slots() {
    return unsentFiles
      .flatMap((file) => {
        const kept = decode(this.files.read(`${this.folder}/${file}`), 'unsent');
        return kept ? [{ file, kept }] : [];
      })
      .sort((a, b) => b.kept.at - a.kept.at);
  }

  // moveTo takes all that is kept to another key: the computer turned out to
  // be one also paired another way (ComputerStore's aliases). merge joins
  // what was unsent there with what is unsent here. It answers false, and
  // stays where it is, when that can't be written there (the phone is full).
  moveTo(computer: string, merge: (there: unknown, here: unknown) => unknown): boolean {
    const there = new ComputerCache(this.files, computer, this.now, this.max);
    if (there.folder === this.folder) return true;
    if (!there.saveUnsent(merge(there.unsent(), this.unsent()))) return false;
    for (const e of [...this.entries.values()].sort((a, b) => a.used - b.used)) {
      const kept = this.chat(e.ref);
      if (kept && kept.at > there.readAt(e.ref)) there.saveChat(e.ref, kept.data, kept.at);
    }
    if (there.lists().length === 0) there.saveLists(this.lists());
    for (const name of ['chat', 'folds']) {
      const kept = this.small(name);
      if (kept !== undefined) there.saveSmall(name, kept);
    }
    this.files.remove(this.folder);
    this.folder = there.folder;
    this.entries = there.entries;
    return true;
  }

  // at is the folder it is in.
  at(): string {
    return this.folder;
  }
}

// sweep removes what is kept of every computer but these, the ones the phone
// is paired with: however a computer was forgotten, its chats go with it.
// using is the folder of the one open, which is behind its key when it
// couldn't be moved yet (moveTo).
export function sweep(files: Files, computers: readonly string[], using?: string): void {
  const paired = new Set([...computers.map(folderOf), ...(using ? [using] : [])]);
  for (const name of files.list('')) if (!paired.has(name)) files.remove(name);
}

// clearRead removes what was read from the computers and leaves what the user
// wrote (boot.ts, after a crash on start).
export function clearRead(files: Files): void {
  for (const folder of files.list('')) for (const name of files.list(folder)) if (!unsentFiles.includes(name)) files.remove(`${folder}/${name}`);
}
