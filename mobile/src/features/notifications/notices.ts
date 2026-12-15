// What the notification list shows and where a tap goes (the desktop's
// renderer/lib/notifications.ts, which Metro doesn't watch).
import type * as T from '../../shared/api.ts';
import { formatDate, t } from '../../shared/i18n.ts';

const DAY = 24 * 60 * 60 * 1000;

// noticeVerb is what the agent did, after its name.
export const noticeVerb = (n: Pick<T.Notification, 'kind'>): string => t(n.kind === 'error' ? 'shell.notice.verb.error' : 'shell.notice.verb.question');

// noticeRef is the chat a notification opens: its agent's, else its project's.
export const noticeRef = (n: Pick<T.Notification, 'ref' | 'project'>): string => n.ref || n.project;

export function dayLabel(iso: string, now = Date.now()): string {
  const start = new Date(now);
  start.setHours(0, 0, 0, 0);
  const at = Date.parse(iso);
  if (at >= start.getTime()) return t('shell.notice.today');
  if (at >= start.getTime() - DAY) return t('shell.notice.yesterday');
  return formatDate(iso, { weekday: 'long', day: 'numeric', month: 'long' });
}

// byDay groups a newest-first list under dayLabel's headings, in order.
export function byDay<V>(list: readonly V[], at: (v: V) => string, now = Date.now()): [string, V[]][] {
  const groups = new Map<string, V[]>();
  for (const v of list) {
    const day = dayLabel(at(v), now);
    groups.set(day, [...(groups.get(day) ?? []), v]);
  }
  return [...groups];
}
