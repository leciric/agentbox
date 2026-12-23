// The phone's notifications (GET /v1/notifications): where one leads, and
// which were new as the list opened. What is seen is the daemon's to keep, so
// the phone's list and the computer's inbox agree.
import type * as T from '../../shared/api';
import type { Route } from './route.ts';

// noticeRoute is the screen a notification opens: its project's chat, where a
// question is answered, as on the desktop (lib/notifications.ts's noticeView).
export const noticeRoute = (n: Pick<T.Notification, 'project'>): Route => ({ kind: 'project', project: n.project });

// addFresh is the ids marked new while the list is open: those it had, and
// the ones just read that nobody has seen. Opening the list marks them seen,
// and the mark stays until it is left. The same set when there are no more.
export function addFresh(fresh: ReadonlySet<string>, items: readonly Pick<T.Notification, 'id' | 'seen'>[]): ReadonlySet<string> {
  const more = items.filter((n) => !n.seen && !fresh.has(n.id));
  return more.length ? new Set([...fresh, ...more.map((n) => n.id)]) : fresh;
}
