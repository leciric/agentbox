// What the ⋯ of a project chat's session does to the lists the phone holds,
// and what it says when the computer didn't do it: apart from the screens
// (SessionBar.tsx, SessionSheet.tsx) so that Node's test runner can load it.
// The order, pins, groups and snooze times are the desktop's own
// (shared/sessions.ts).
import type * as T from '../../shared/api.ts';
import { t } from '../../shared/i18n.ts';
import { awake, moveBefore, rowSessions, sortTabs, tabRow, withSession, type RowItem } from '../../shared/sessions.ts';

// topicOf is a session's name: an untitled one's topic is the daemon's
// placeholder, in English.
export const topicOf = (s: Pick<T.LeadSession, 'topic' | 'untitled'>): string => (s.untitled ? t('sessions.untitled') : s.topic);

// rowOf is what the row shows of a chat's open sessions, the snoozed ones
// aside, and sessions is every one of them in the row's order, those folded
// in a group too.
export function rowOf(open: readonly T.LeadSession[], groups: readonly T.LeadSessionGroup[], now = Date.now()): { row: RowItem[]; sessions: T.LeadSession[] } {
  const row = tabRow(awake(open, now), groups);
  return { row, sessions: rowSessions(row) };
}

// placed is the open sessions with s as the computer answered it, where its
// pin and group put it; the list read again settles the rest.
export const placed = (open: readonly T.LeadSession[], s: T.LeadSession, groups: readonly T.LeadSessionGroup[]): T.LeadSession[] => sortTabs(withSession(open, s), groups);

// reordered is the open sessions with id moved before another of the row's
// (or last of its own lot): the row's in their new order, which is what the
// computer is asked for, then the snoozed ones, which the row doesn't have.
export function reordered(open: readonly T.LeadSession[], row: readonly T.LeadSession[], id: string, before: string | undefined, groups: readonly T.LeadSessionGroup[]): { ids: string[]; open: T.LeadSession[] } {
  const next = moveBefore(row, id, before, groups);
  const ids = next.map((s) => s.id);
  return { ids, open: [...next, ...open.filter((s) => !ids.includes(s.id))] };
}

// Refusal is why a change to the sessions wasn't made, or may not have been.
export type Refusal = 'offline' | 'unsure' | 'old' | 'noScope' | 'gone' | 'other';

// refusalOf tells them apart. A request with no route to the computer never
// left (api.ts' Unsent), so nothing changed; one cut off may have arrived.
//
// AgentBox before #1150 lets no phone make these changes: its phone port
// refuses them with a 403, which is told from a phone without the scope by
// its words (lanAPI in internal/daemon/lan.go), as both are the same status.
// A route it never had is a 404 or 405 with no reason of AgentBox's own,
// where a session closed meanwhile is a 404 that has one.
export function refusalOf(err: { status?: number; said?: boolean; message: string }, unsent: boolean): Refusal {
  if (unsent) return 'offline';
  switch (err.status) {
    case 0:
      return 'unsure';
    case 403:
      return err.message.startsWith('this phone may not') ? 'noScope' : 'old';
    case 404:
      return err.said ? 'gone' : 'old';
    case 405:
      return 'old';
    default:
      return 'other';
  }
}

// refusalText says it in the user's words; other is the computer's own reason.
export const refusalText = (why: Refusal, computer: string, message: string): string =>
  why === 'other' ? message : t(`mobile.session.${why}`, { computer: computer || t('mobile.session.yourComputer') });
