// When the phone says its connection dropped, apart from the component that
// shows it (ui/ConnectionNotice.tsx). A drop that heals within the grace period
// is never shown: over a phone's networks they are constant, and everything
// on screen stays as it was meanwhile. Nor is getting back, unless the drop was.
export type Notice = 'none' | 'lost' | 'back';

export interface NoticeState {
  // When the connection was lost (ms), while it is.
  lostAt?: number;
  // When it came back after a drop that was shown.
  backAt?: number;
}

export const grace = 4_000;
export const backFor = 2_000;

export const calm: NoticeState = {};

// heard is the state after the connection says how it is.
export function heard(s: NoticeState, connected: boolean, now: number): NoticeState {
  if (connected) return s.lostAt === undefined ? s : { backAt: noticeOf(s, now) === 'lost' ? now : undefined };
  return s.lostAt === undefined ? { lostAt: now } : s;
}

export function noticeOf(s: NoticeState, now: number): Notice {
  if (s.lostAt !== undefined) return now - s.lostAt >= grace ? 'lost' : 'none';
  return s.backAt !== undefined && now - s.backAt < backFor ? 'back' : 'none';
}

// nextLook is how long until the notice may change by itself.
export function nextLook(s: NoticeState, now: number): number | undefined {
  if (s.lostAt !== undefined) return now - s.lostAt < grace ? s.lostAt + grace - now : undefined;
  return s.backAt !== undefined && now - s.backAt < backFor ? s.backAt + backFor - now : undefined;
}

// woke is the state when the app is back in the foreground: a connection the
// phone's sleep cut starts its grace period now, when somebody can see it.
export const woke = (s: NoticeState, now: number): NoticeState => (s.lostAt === undefined ? s : { ...s, lostAt: now });
