// The links in a terminal: which text is one, and which of them the pointer
// is on. What each opens is components/TerminalLinkCard.tsx's.
//
// Nothing here runs when a terminal prints. xterm.js asks for the links of
// one row, the row under the pointer, so a log going by costs nothing. What a
// terminal prints is untrusted: a link is only ever a web address, a pull
// request or issue number, or a file of the worktree, and only the pointer and
// a Ctrl+click (⌘ on a Mac) open one.
import type { IBufferCell, IBufferRange, ILink, Terminal } from '@xterm/xterm';
import type { WorktreeFiles } from '../../shared/api.ts';
import { fileLinkOf } from './files.ts';
import { tryOutside } from './reviewCase.ts';
import { onMac } from './utils.ts';

export type LinkTarget =
  // web is an address, opened in the browser.
  | { kind: 'web'; url: string }
  // preview is an address on the agent's own machine (localhost).
  | { kind: 'preview'; url: string }
  // forge is a pull request or an issue: its address, or #123 (GitLab's
  // !123), which has no url until it's read.
  | { kind: 'forge'; ref: string; url?: string }
  | { kind: 'file'; path: string; line?: number };

export interface FoundLink {
  start: number;
  // end is after its last character.
  end: number;
  text: string;
  target: LinkTarget;
}

// What the terminal's project can link to. Without forge, #123 is only text;
// without files, a path is.
export interface LinkContext {
  root: string;
  forge?: 'github' | 'gitlab';
  files?: () => Promise<WorktreeFiles>;
  // showsFiles is whether an opened file would show, asked each time a row is
  // read: the panel that shows it comes and goes after the terminal does.
  showsFiles?: () => boolean;
}

// webAddress is raw as an http or https address, spelled as the browser would
// open it (a look-alike host becomes its xn-- name), or undefined.
export function webAddress(raw: string): string | undefined {
  try {
    const u = new URL(raw);
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.hostname ? u.href : undefined;
  } catch {
    return undefined;
  }
}

// isLoopback is whether a host, as URL spells it, is the machine itself.
export function isLoopback(hostname: string): boolean {
  const h = hostname.toLowerCase().replace(/\.$/, '');
  return h === 'localhost' || h.endsWith('.localhost') || /^127(\.\d+){3}$/.test(h) || h === '0.0.0.0' || h === '[::1]' || h === '[::]' || /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4}\]$/.test(h);
}

const gitHubRef = /^\/[\w.-]+\/[\w.-]+\/(?:pull|issues)\/[1-9]\d{0,8}(?:\/|$)/;
const gitLabRef = /^\/[\w.-]+(?:\/[\w.-]+)+\/-\/(?:merge_requests|issues|work_items)\/[1-9]\d{0,8}(?:\/|$)/;

// targetOfUrl is what an address opens, or undefined when it isn't a web one.
export function targetOfUrl(raw: string): LinkTarget | undefined {
  const url = webAddress(raw);
  if (!url) return undefined;
  const u = new URL(url);
  if (isLoopback(u.hostname)) return { kind: 'preview', url };
  if ((/^(www\.)?github\.com$/.test(u.hostname) ? gitHubRef : gitLabRef).test(u.pathname)) return { kind: 'forge', ref: url, url };
  return { kind: 'web', url };
}

// previewOf is where the user's browser reaches an address on the agent's
// machine: the daemon's preview proxy at addr. One that is already a preview
// address stays. '' while the proxy is off: never the user's own computer.
export function previewOf(url: string, agent: { name: string; project: string }, addr: string | undefined): string {
  if (!addr) return '';
  const u = new URL(url);
  if (u.hostname.endsWith('.localhost') && u.port === addr.split(':').pop()) return url;
  u.hostname = 'localhost';
  return tryOutside(u.href, agent, addr);
}

// Every pattern starts only where a word does (the lookbehinds), so a line of
// thousands of characters is still read once.
const urls = /(?<![a-z0-9+.-])https?:\/\/[^\s"'`<>{}|\\^\u2028-\u202e\u2066-\u2069\u2500-\u259f]+/gi;
const refs = /(?<![\w#!&/.=-])([#!])([1-9]\d{0,5})(?![\w-])/g;
// path:12, path:12:3 and TypeScript's path(12,3).
const paths = /(?<![\w.@+~/-])([\w.@+~/-]+)(?::(\d{1,7})(?::\d+)?|\((\d{1,7}),\d+\))/g;

// trimUrl drops the punctuation of the sentence around an address, and a
// closing bracket the address itself never opened.
function trimUrl(url: string): string {
  const depth: Record<string, number> = { ')': 0, ']': 0 };
  for (const c of url) {
    if (c === '(') depth[')']--;
    else if (c === '[') depth[']']--;
    else if (c in depth) depth[c]++;
  }
  let end = url.length;
  for (; end > 0; end--) {
    const c = url[end - 1];
    if (c in depth && depth[c] > 0) depth[c]--;
    else if (!'.,;:!?*_…'.includes(c)) break;
  }
  return url.slice(0, end);
}

// findLinks is every link text holds, in order. A file here only looks like
// one: whether the worktree has it is existingFile's to say.
export function findLinks(text: string, context: LinkContext): FoundLink[] {
  const out: FoundLink[] = [];
  const add = (start: number, s: string, target: LinkTarget | undefined) => {
    const end = start + s.length;
    if (target && !out.some((l) => start < l.end && end > l.start)) out.push({ start, end, text: s, target });
  };
  for (const m of text.matchAll(urls)) {
    const url = trimUrl(m[0]);
    add(m.index, url, targetOfUrl(url));
  }
  if (context.forge) {
    for (const m of text.matchAll(refs)) {
      if (m[1] === '#' || context.forge === 'gitlab') add(m.index, m[0], { kind: 'forge', ref: m[0] });
    }
  }
  if (context.files && (context.showsFiles?.() ?? true)) {
    for (const m of text.matchAll(paths)) {
      const file = fileLinkOf(m[1], context.root);
      const line = Number(m[2] ?? m[3]);
      if (file && line > 0) add(m.index, m[0], { kind: 'file', path: file.path, line });
    }
  }
  return out.sort((a, b) => a.start - b.start);
}

// existingFile is the worktree's file a printed path names: the path itself,
// or the only file ending in it, for a tool that ran in a folder below.
export function existingFile(path: string, files: readonly string[]): string | undefined {
  if (files.includes(path)) return path;
  const found = files.filter((f) => f.endsWith(`/${path}`));
  return found.length === 1 ? found[0] : undefined;
}

type Rows = Pick<Terminal['buffer']['active'], 'getLine' | 'length'>;

// How many rows an address may be wrapped over, each way from the pointer.
const wrapRows = 30;

// wrapsInto says whether row y goes on in the row below it. xterm.js knows
// for a line it wrapped itself; a program that draws the screen (tmux after a
// scroll, a full-screen tool) breaks an address at the edge without saying, so
// a row whose last word is an address and reaches the edge goes on too.
function wrapsInto(rows: Rows, y: number, cols: number, depth = wrapRows): boolean {
  const next = rows.getLine(y + 1);
  const row = rows.getLine(y);
  if (!next || !row) return false;
  if (next.isWrapped) return true;
  const below = next.translateToString(true);
  if (!/^[^\s\u2500-\u259f]/.test(below) || /^https?:\/\//i.test(below)) return false;
  const text = row.translateToString(true);
  if (!row.getCell(cols - 1)?.getChars().trim()) return false;
  const word = text.slice(text.search(/\S+$/));
  if (/https?:\/\//i.test(word)) return true;
  return depth > 0 && y > 0 && word === text && wrapsInto(rows, y - 1, cols, depth - 1);
}

// lineAt is the whole line row y is part of, however many rows it wraps
// over, and the cell each of its characters is in.
export function lineAt(rows: Rows, y: number, cols: number): { text: string; cells: { x: number; y: number; width: number }[] } {
  let first = y;
  while (first > 0 && y - first < wrapRows && wrapsInto(rows, first - 1, cols)) first--;
  let last = y;
  while (last - y < wrapRows && wrapsInto(rows, last, cols)) last++;
  let text = '';
  const cells: { x: number; y: number; width: number }[] = [];
  let cell: IBufferCell | undefined;
  for (let row = first; row <= last; row++) {
    const line = rows.getLine(row);
    if (!line) break;
    for (let x = 0; x < Math.min(cols, line.length); x++) {
      cell = line.getCell(x, cell);
      // The right half of a wide character.
      if (!cell || cell.getWidth() === 0) continue;
      const chars = cell.getChars() || ' ';
      for (let i = 0; i < chars.length; i++) cells.push({ x, y: row, width: cell.getWidth() });
      text += chars;
    }
  }
  return { text, cells };
}

// HoveredLink is the link under the pointer. marked is a link the program
// marked itself (OSC 8), whose text can say anything: its address is shown
// before it can be opened.
export interface HoveredLink {
  target: LinkTarget;
  marked: boolean;
  // Its cells, counted from 1 as xterm.js does.
  range: IBufferRange;
}

const sameTarget = (a: LinkTarget, b: LinkTarget) => JSON.stringify(a) === JSON.stringify(b);

const opens = (event: MouseEvent) => event.button === 0 && !event.shiftKey && !event.altKey && (onMac ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey);

// How long a marked link's address must have been on screen for a click to
// open it.
const readMs = 300;
// Output can put another link under a click already on its way: one that has
// been there for less than this isn't the one that was aimed at.
const settleMs = 100;
// The pointer leaves a link and is back on it each time its row is drawn
// again: the card stays through that.
const leaveMs = 120;

// TerminalLinks follows the pointer over one terminal's links. element is the
// terminal's wrapper, outside xterm.js's own: it hears a click first.
export class TerminalLinks {
  private readonly term: Terminal;
  private context: LinkContext = { root: '' };
  private open?: (target: LinkTarget) => void;
  hovered: HoveredLink | null = null;
  private readonly listeners = new Set<() => void>();
  private under: HoveredLink | null = null;
  private since = 0;
  private armed: LinkTarget | null = null;
  private leaving?: ReturnType<typeof setTimeout>;
  private drawn = false;
  private asked = '';

  constructor(term: Terminal, element: HTMLElement) {
    this.term = term;
    term.options.linkHandler = {
      // Clicks are ours (press and release), so a plain one never opens.
      activate: () => {},
      hover: (_event, text, range) => {
        const target = targetOfUrl(text);
        if (target) this.enter({ target, marked: true, range });
      },
      leave: () => this.leave(),
      allowNonHttpProtocols: false,
    };
    term.registerLinkProvider({ provideLinks: (y, callback) => callback(this.linksAt(y).filter((l) => l.found.target.kind !== 'file').map((l) => this.link(l.found.target, l))) });
    // Files on their own: the list of them is read first, and the row's
    // other links don't wait for it.
    term.registerLinkProvider({
      provideLinks: (y, callback) => {
        const files = this.linksAt(y).filter((l) => l.found.target.kind === 'file');
        if (!files.length || !this.context.files) return callback(undefined);
        this.context.files().then(
          (list) =>
            callback(
              files.flatMap((l) => {
                const target = l.found.target;
                const path = target.kind === 'file' ? existingFile(target.path, list.files) : undefined;
                return path && target.kind === 'file' ? [this.link({ ...target, path }, l)] : [];
              }),
            ),
          () => callback(undefined),
        );
      },
    });
    term.onRender(() => {
      this.drawn = true;
    });
    element.addEventListener('mousemove', (event) => this.refresh(event), true);
    element.addEventListener('mousedown', (event) => this.press(event), true);
    element.addEventListener('mouseup', (event) => this.release(event), true);
  }

  // serve is the view the terminal is in saying what its links can be and
  // how one opens. What it returns takes that back.
  serve(context: LinkContext, open: (target: LinkTarget) => void): () => void {
    this.context = context;
    this.open = open;
    // What the pointer's row was said to hold may be another answer now.
    this.asked = '';
    this.drawn = true;
    return () => {
      if (this.open === open) this.open = undefined;
    };
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getHovered = (): HoveredLink | null => this.hovered;

  // clear forgets the link under the pointer, when the terminal leaves the page.
  clear(): void {
    clearTimeout(this.leaving);
    this.under = null;
    this.armed = null;
    this.show(null);
  }

  private linksAt(y: number): { found: FoundLink; range: IBufferRange }[] {
    const { text, cells } = lineAt(this.term.buffer.active, y - 1, this.term.cols);
    return findLinks(text, this.context).flatMap((found) => {
      const start = cells[found.start];
      const end = cells[found.end - 1];
      if (start.y > y - 1 || end.y < y - 1) return [];
      return [{ found, range: { start: { x: start.x + 1, y: start.y + 1 }, end: { x: end.x + end.width, y: end.y + 1 } } }];
    });
  }

  private link(target: LinkTarget, { found, range }: { found: FoundLink; range: IBufferRange }): ILink {
    return { range, text: found.text, activate: () => {}, hover: () => this.enter({ target, marked: false, range }), leave: () => this.leave() };
  }

  private enter(link: HoveredLink): void {
    clearTimeout(this.leaving);
    this.under = link;
    if (this.hovered && this.hovered.marked === link.marked && sameTarget(this.hovered.target, link.target)) return;
    this.since = Date.now();
    this.show(link);
  }

  private leave(): void {
    this.under = null;
    clearTimeout(this.leaving);
    this.leaving = setTimeout(() => this.show(null), leaveMs);
  }

  private show(link: HoveredLink | null): void {
    if (this.hovered === link) return;
    this.hovered = link;
    for (const listener of this.listeners) listener();
  }

  // refresh has xterm.js ask again for the pointer's row when what it says
  // changed since: it keeps a row's links while the pointer stays on the row,
  // and in tmux another line is drawn over the same row. A move onto the row
  // beside it, which only xterm.js's link code hears, is what makes it ask.
  private refresh(event: MouseEvent): void {
    const screen = this.term.element?.querySelector('.xterm-screen');
    if (!screen || !(event.target instanceof Node) || !screen.contains(event.target)) return;
    const box = screen.getBoundingClientRect();
    const height = box.height / this.term.rows;
    const row = Math.floor((event.clientY - box.top) / height);
    if (this.drawn) {
      this.drawn = false;
      const said = this.said(row);
      if (said !== this.asked) {
        const beside = box.top + (row > 0 ? row - 0.5 : row + 1.5) * height;
        screen.dispatchEvent(new MouseEvent('mousemove', { clientX: event.clientX, clientY: beside, bubbles: false }));
        this.asked = said;
      }
    } else if (!this.asked.startsWith(`${row}:`)) this.asked = this.said(row);
  }

  private said(row: number): string {
    return `${row}:${this.term.buffer.active.getLine(this.term.buffer.active.viewportY + row)?.translateToString(true) ?? ''}`;
  }

  // A press with the key held on a link is the link's: neither the selection
  // nor the program (tmux swaps panes on Ctrl+click) gets it.
  private press(event: MouseEvent): void {
    this.armed = null;
    if (!this.under || !opens(event)) return;
    this.armed = this.under.target;
    event.preventDefault();
    event.stopPropagation();
  }

  private release(event: MouseEvent): void {
    const armed = this.armed;
    this.armed = null;
    if (!armed) return;
    event.preventDefault();
    event.stopPropagation();
    if (!this.under || !sameTarget(armed, this.under.target)) return;
    if (Date.now() - this.since < (this.under.marked ? readMs : settleMs)) return;
    // What opens may cover the terminal: the card isn't left over it.
    this.show(null);
    this.open?.(armed);
  }
}
