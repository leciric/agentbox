// What the phone's Media screen and viewer show of an agent's media, as the
// desktop's Media tab (components/media/MediaView.tsx) and its viewer
// (MediaParts.tsx MediaViewer) do: screenshots and recordings, newest first.
// Notes, logs, reports and files are in the project's media
// (ProjectMediaScreen.tsx), after the web page's PhoneMedia.tsx.
import type * as T from '../../shared/api.ts';
import { fileKind } from '../../shared/media.ts';

// shows says the phone can show an item: a screenshot or a recording not
// removed.
export const shows = (m: Pick<T.MediaItem, 'kind' | 'removed'>) => !m.removed && (m.kind === 'screenshot' || m.kind === 'recording');

// viewable is what the Media screen lists, newest first (an RFC 3339 time
// sorts as text; the daemon's order breaks a tie).
export function viewable(items: readonly T.MediaItem[]): T.MediaItem[] {
  return items
    .map((m, i) => ({ m, i }))
    .filter(({ m }) => shows(m))
    .sort((a, b) => (a.m.createdAt < b.m.createdAt ? 1 : a.m.createdAt > b.m.createdAt ? -1 : a.i - b.i))
    .map(({ m }) => m);
}

// elsewhere counts what an agent's screen leaves to its project's media.
export const elsewhere = (items: readonly T.MediaItem[]) => items.filter((m) => !m.removed && !shows(m)).length;

// Body is how the viewer shows an item. 'page' is a report that is a web page:
// it would run its scripts with the phone's pairing, so it stays the
// computer's (web.phone.mediaReportElsewhere), as does a file the phone has
// nothing to draw with.
export type Body = 'image' | 'video' | 'note' | 'text' | 'page' | 'elsewhere';

// Text and sheets by name that aren't text inside.
const packed = /\.(docx?|rtf|odt|xlsx?|ods|numbers)$/i;

export function bodyOf(m: Pick<T.MediaItem, 'kind' | 'name' | 'mime' | 'meta'>): Body {
  switch (m.kind) {
    case 'screenshot':
      return 'image';
    case 'recording':
      return 'video';
    case 'note':
      return 'note';
    case 'log':
      return 'text';
    case 'report':
      return m.meta?.entry ? 'page' : 'text';
  }
  // Of the kinds with a file, only what is known to be one of these.
  switch (fileKind(m.name, m.mime)) {
    case 'image':
      return 'image';
    case 'video':
      return 'video';
    case 'code':
    case 'text':
    case 'sheet':
      return packed.test(m.name) ? 'elsewhere' : 'text';
  }
  return 'elsewhere';
}

// textLimit is how much of a file the viewer reads (bytes): a log can be
// larger than the phone can draw.
export const textLimit = 256_000;

// textBlocks is text in pieces of a few lines, each drawn as it comes near
// the screen; a line longer than a piece is cut across several. cut says the
// file goes on, so a character cut in half at the end is left out.
export function textBlocks(text: string, cut: boolean, lines = 40, chars = 4_000): string[] {
  const all = cut ? text.replace(/\uFFFD+$/, '') : text.replace(/\n$/, '');
  const out: string[] = [];
  let block: string[] = [];
  let size = 0;
  const flush = () => {
    if (block.length > 0) out.push(block.join('\n'));
    block = [];
    size = 0;
  };
  for (const line of all.split(/\r?\n/)) {
    if (block.length >= lines || size + line.length > chars) flush();
    if (line.length <= chars) {
      block.push(line);
      size += line.length;
      continue;
    }
    for (let i = 0; i < line.length; i += chars) out.push(line.slice(i, i + chars));
  }
  flush();
  return out;
}

// since is a list from the item that was its first when the viewer opened:
// one that arrives above it meanwhile would move every page under the finger.
export function since(items: readonly T.MediaItem[], first: string | undefined): readonly T.MediaItem[] {
  const at = first === undefined ? 0 : items.findIndex((m) => m.id === first);
  return at > 0 ? items.slice(at) : items;
}

// aspectOf is an item's width over its height, 16:10 when it doesn't say.
export function aspectOf(m: Pick<T.MediaItem, 'meta'>): number {
  const w = m.meta?.width;
  const h = m.meta?.height;
  return w && h && w > 0 && h > 0 ? w / h : 16 / 10;
}

// clock is a recording's length as the desktop's tiles show it: 0:07, 1:05:09.
export function clock(seconds: number | undefined): string {
  if (!seconds || !Number.isFinite(seconds) || seconds < 0) return '';
  const s = Math.round(seconds);
  const pad = (n: number) => String(n).padStart(2, '0');
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return h ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}

// pageAt is the page a paging list rests on after a swipe, kept in range.
export function pageAt(offset: number, width: number, count: number): number {
  if (width <= 0 || count <= 0) return 0;
  return Math.min(Math.max(Math.round(offset / width), 0), count - 1);
}

// indexOf is where the viewer opens on an item: its place in the list, or the
// first when it isn't there.
export const indexOf = (items: readonly Pick<T.MediaItem, 'id'>[], id: string | undefined) => Math.max(0, items.findIndex((m) => m.id === id));

// mediaRoute is the Media screen of an agent ("project/agent"), opened on an
// item when one is given; of a project ("project"), every agent's.
export const mediaRoute = (ref: string, open?: string) => `/media/${ref.split('/').map(encodeURIComponent).join('/')}${open ? `?open=${encodeURIComponent(open)}` : ''}`;
