// Which chats the phone reads before they are opened, and whether now is the
// time (prefetch.ts): the ones most likely to be opened next, on a
// connection that is good, while nothing else is being read.
import type * as T from '../../shared/api.ts';
import { agentLabel } from './activity.ts';

export interface Candidate {
  ref: string;
  // Lower goes first.
  rank: number;
  // When it last said something (ms).
  at: number;
}

// settled says a chat isn't doing anything: one read since it last spoke is
// as it was.
export const settled = (c: Candidate): boolean => c.rank >= 4;

const time = (at: string | undefined) => (at ? Date.parse(at) || 0 : 0);

// candidates are the chats in the order they are likely to be opened: what
// waits on you, then what works, then by when it last said something; a
// lead's before an agent's of the same standing.
export function candidates(leads: readonly T.ProjectChat[], agents: readonly T.Agent[], lastReply: (ref: string) => number): Candidate[] {
  const out: Candidate[] = [];
  for (const l of leads) {
    if (!l.started || !l.ref) continue;
    const rank = l.chat === 'waiting' ? 0 : l.chat === 'running' || l.chat === 'starting' ? 2 : 4;
    out.push({ ref: l.ref, rank, at: Math.max(time(l.last?.at), lastReply(l.ref)) });
  }
  for (const a of agents) {
    if (a.state !== 'running' && a.state !== 'stopped' && a.state !== 'paused') continue;
    const tone = agentLabel(a).tone;
    const rank = tone === 'urgent' || tone === 'error' ? 1 : tone === 'live' ? 3 : 5;
    out.push({ ref: a.ref, rank, at: lastReply(a.ref) });
  }
  return out.sort((x, y) => x.rank - y.rank || y.at - x.at || x.ref.localeCompare(y.ref));
}

// How many chats are read ahead, on Wi-Fi and on mobile data.
export const ahead = { wifi: 10, cellular: 4 };

// Pace is how the last reads went: what the connection can carry is judged
// from them, with nothing sent to measure it.
export interface Pace {
  // How long small reads took lately (ms), smoothed.
  ms?: number;
  failedAt?: number;
}

const slow = 1_500;
const calmFor = 20_000;

// timed is the pace after a read that took ms for bytes; big ones say more
// of their size than of the connection.
export const timed = (p: Pace, ms: number, bytes: number): Pace => (bytes > 40_000 ? p : { ...p, ms: p.ms === undefined ? ms : p.ms * 0.7 + ms * 0.3 });
export const failed = (p: Pace, now: number): Pace => ({ ...p, failedAt: now });
export const good = (p: Pace, now: number): boolean => p.ms !== undefined && p.ms < slow && (p.failedAt === undefined || now - p.failedAt > calmFor);
