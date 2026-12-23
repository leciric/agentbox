// A project chat's sessions (api.LeadSession) as every AgentBox app shows
// them: which one a chat opens on, their order, where each stands, and the
// snoozed ones. One file for the desktop app (renderer/lib/sessions.ts, which
// adds what a window keeps) and the phone app (mobile/src/shared/sessions.ts).
// Pure, so the node tests can reach it.
import type * as T from './api.ts';
import { language } from './i18n/index.ts';

// byActivity is the sessions, the most recently active first.
export const byActivity = (sessions: readonly T.LeadSession[]): T.LeadSession[] =>
  [...sessions].sort((a, b) => new Date(b.activeAt).getTime() - new Date(a.activeAt).getTime());

// pickSession is the session a project's chat shows: the one chosen last, while
// it exists, and otherwise the most recently active; undefined with none.
export function pickSession(sessions: readonly T.LeadSession[], chosen: string | undefined): T.LeadSession | undefined {
  return sessions.find((s) => s.id === chosen) ?? byActivity(sessions)[0];
}

// withSession is sessions with s in it, replacing the one with its id: a
// session just made, before the list is read again.
export function withSession(sessions: readonly T.LeadSession[], s: T.LeadSession): T.LeadSession[] {
  return sessions.some((x) => x.id === s.id) ? sessions.map((x) => (x.id === s.id ? s : x)) : [...sessions, s];
}

// sortTabs is the open sessions in their tabs' order, as the daemon sorts them
// (state.SortTabs): the pinned first, then each tab group's in the groups'
// order, then the loose ones, each lot in the order it had. A session whose
// group isn't in groups counts as loose.
export function sortTabs(sessions: readonly T.LeadSession[], groups: readonly T.LeadSessionGroup[] = []): T.LeadSession[] {
  const rank = new Map(groups.map((g, i) => [g.id, i + 1]));
  const place = (s: T.LeadSession): number => (s.pinned ? 0 : (rank.get(s.group ?? '') ?? groups.length + 1));
  return [...sessions].sort((a, b) => place(a) - place(b));
}

// moveTab is the tabs with id dragged to index to (of the tabs as they were),
// kept on its side of the pinned ones and in its group: a pinned tab dropped
// among the others goes last of the pinned, an unpinned one dropped among
// them first after, and so with a group's.
export function moveTab(sessions: readonly T.LeadSession[], id: string, to: number, groups: readonly T.LeadSessionGroup[] = []): T.LeadSession[] {
  const from = sessions.findIndex((s) => s.id === id);
  if (from < 0) return [...sessions];
  const rest = sessions.filter((s) => s.id !== id);
  const at = Math.max(0, Math.min(from < to ? to - 1 : to, rest.length));
  return sortTabs([...rest.slice(0, at), sessions[from], ...rest.slice(at)], groups);
}

// afterClose is the session to show once id is closed: the one beside it.
export function afterClose(sessions: readonly T.LeadSession[], id: string): T.LeadSession | undefined {
  const i = sessions.findIndex((s) => s.id === id);
  const rest = sessions.filter((s) => s.id !== id);
  return rest[Math.min(Math.max(i, 0), rest.length - 1)];
}

// isUnread says a session has a message newer than when it was last seen,
// anywhere (seenAt, the daemon's) or here (seenHere). One never seen counts
// from when it was opened, so a new session isn't unread for being new.
export function isUnread(s: T.LeadSession, seenHere?: string): boolean {
  if (!s.last) return false;
  const times = [s.seenAt, seenHere].filter((x): x is string => !!x).map((x) => new Date(x).getTime());
  const since = times.length ? Math.max(...times) : new Date(s.createdAt).getTime();
  return new Date(s.last.at).getTime() > since;
}

export type SessionStatus = 'needsYou' | 'failed' | 'working' | 'idle';

// sessionStatus is where a session stands (LeadSession.status, the daemon's
// daemon/sessionstatus.go): something waits on you in it, its chat stopped
// or stalled, its lead works, or none of these. A daemon too old to say is
// read from its chat's state.
export function sessionStatus(s: T.LeadSession): SessionStatus {
  const known: readonly string[] = ['needsYou', 'failed', 'working', 'idle'] satisfies SessionStatus[];
  if (s.status && known.includes(s.status)) return s.status as SessionStatus;
  if (s.chat === 'waiting') return 'needsYou';
  if (s.chat === 'error') return 'failed';
  return isWorking(s) ? 'working' : 'idle';
}

// needsYouCount is how many things wait on you in s; at least 1 when an old
// daemon only says its chat waits.
export const needsYouCount = (s: T.LeadSession): number => (sessionStatus(s) === 'needsYou' ? Math.max(1, s.needsYou ?? 0) : 0);

// isWorking says a session's lead is in a turn.
export const isWorking = (s: T.LeadSession) => s.chat === 'running' || s.chat === 'starting' || s.chat === 'waiting';

// isSnoozed says a session is hidden from the tabs as of now, until its
// snoozedUntil (daemon/sessionsettle.go); one whose time has come is back,
// whether or not the daemon has said so yet.
export const isSnoozed = (s: T.LeadSession, now = Date.now()): boolean => !!s.snoozedUntil && new Date(s.snoozedUntil).getTime() > now;

// awake is the sessions the tabs show: the open ones not snoozed.
export const awake = (sessions: readonly T.LeadSession[], now = Date.now()): T.LeadSession[] => sessions.filter((s) => !isSnoozed(s, now));

// snoozedOf is the snoozed sessions, the first to come back first.
export const snoozedOf = (sessions: readonly T.LeadSession[], now = Date.now()): T.LeadSession[] =>
  sessions.filter((s) => isSnoozed(s, now)).sort((a, b) => new Date(a.snoozedUntil!).getTime() - new Date(b.snoozedUntil!).getTime());

// SnoozeChoice is one of the times the Snooze menu offers.
export type SnoozeChoice = { key: 'hour' | 'evening' | 'tomorrow' | 'week'; until: Date };

// snoozeChoices are the times the Snooze menu offers from now: in an hour,
// this evening at 18:00 while that is more than an hour away, tomorrow at
// 9:00, and next Monday at 9:00.
export function snoozeChoices(now: Date): SnoozeChoice[] {
  const at = (days: number, hour: number) => {
    const d = new Date(now);
    d.setDate(d.getDate() + days);
    d.setHours(hour, 0, 0, 0);
    return d;
  };
  const out: SnoozeChoice[] = [{ key: 'hour', until: new Date(now.getTime() + 3_600_000) }];
  const evening = at(0, 18);
  if (evening.getTime() - now.getTime() > 3_600_000) out.push({ key: 'evening', until: evening });
  out.push({ key: 'tomorrow', until: at(1, 9) });
  out.push({ key: 'week', until: at(((8 - now.getDay()) % 7) || 7, 9) });
  return out;
}

// wakeTime is when a snoozed session comes back, short: "Thu 09:00".
export function wakeTime(iso: string): string {
  return new Intl.DateTimeFormat(language(), { weekday: 'short', hour: 'numeric', minute: '2-digit' }).format(new Date(iso));
}
