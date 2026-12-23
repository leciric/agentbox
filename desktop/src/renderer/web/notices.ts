// The phone's notifications (GET /v1/notifications): where one leads, and how
// many the bell counts. A phone may read them but not mark one seen on the
// computer (internal/daemon/lan.go), so what this phone has looked at is kept
// here, in the browser: the bell counts what is unseen there and arrived since
// the list was last open here.
import { useSyncExternalStore } from 'react';
import type * as T from '../../shared/api';
import type { Route } from './route.ts';

// noticeRoute is the screen a notification opens: its project's chat, where a
// question is answered, as on the desktop (lib/notifications.ts's noticeView).
export const noticeRoute = (n: Pick<T.Notification, 'project'>): Route => ({ kind: 'project', project: n.project });

// isNew is whether a notification is unseen on the computer and here.
export const isNew = (n: Pick<T.Notification, 'seen' | 'at'>, looked: string): boolean => !n.seen && (Date.parse(n.at) || 0) > (Date.parse(looked) || 0);

// bellCount is how many are new: the newest page's, and the unseen beyond it
// (total) when all of the page is new, as the older ones may be too.
export function bellCount(page: Pick<T.NotificationPage, 'items' | 'total'> | undefined, looked: string): number {
  if (!page) return 0;
  const fresh = page.items.filter((n) => isNew(n, looked)).length;
  return fresh > 0 && fresh === page.items.length && !looked ? Math.max(fresh, page.total) : fresh;
}

const KEY = 'agentbox.phone.noticesLooked';
const listeners = new Set<() => void>();
let looked: string | undefined;

function lookedAt(): string {
  if (looked === undefined) {
    try {
      looked = localStorage.getItem(KEY) ?? '';
    } catch {
      looked = '';
    }
  }
  return looked;
}

export function markLooked(at = new Date()): void {
  looked = at.toISOString();
  try {
    localStorage.setItem(KEY, looked);
  } catch {
    // Kept for this visit.
  }
  for (const fn of listeners) fn();
}

// useLooked is when the list was last open on this phone, '' for never.
export const useLooked = (): string =>
  useSyncExternalStore((fn) => {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }, lookedAt);
