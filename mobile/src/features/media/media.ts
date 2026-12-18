// What the phone's Media screen and viewer show of an agent's media, as the
// desktop's Media tab (components/media/MediaView.tsx) and its viewer
// (MediaParts.tsx MediaViewer) do: screenshots and recordings, newest first.
// Notes, logs, reports and files stay the computer's to open: a report is a
// web page that would run as the phone's own (web.phone.mediaReportElsewhere).
import type * as T from '../../shared/api.ts';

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

// elsewhere counts what the phone leaves to the computer: kept items it can't
// show.
export const elsewhere = (items: readonly T.MediaItem[]) => items.filter((m) => !m.removed && !shows(m)).length;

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
// item when one is given.
export const mediaRoute = (ref: string, open?: string) => `/media/${ref.split('/').map(encodeURIComponent).join('/')}${open ? `?open=${encodeURIComponent(open)}` : ''}`;
