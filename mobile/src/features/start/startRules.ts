// The rules of what this phone starts on the computer (an agent, a schedule,
// a run of one), apart from the sending (start.ts), so that Node's test
// runner can load them.
//
// The daemon takes no ID with these requests (lanBodies in
// internal/daemon/lan.go), so it can't tell a second one from a new one, as
// it does a chat's messages (threads/outboxRules.ts): the phone never sends
// one twice instead. Each is a draft: a sheet that was opened, which may be
// taken once. Only an answer that it wasn't made, or a request that never
// left the phone, gives the draft back.
import * as T from '../../shared/api.ts';
import { unanswered, type Outcome } from '../threads/outboxRules.ts';

// Turn is whether a draft may go: "spent" is a second tap on it, or a try
// again after one that may have arrived; "going" is the same thing asked for
// from another sheet while the first is still on its way.
export type Turn = 'go' | 'spent' | 'going';

export interface Starts {
  // take is draft's turn to go out; what says what it would make.
  take: (draft: string, what: string) => Turn;
  // ended says how it went; made is false only when it certainly wasn't.
  ended: (draft: string, made: boolean) => void;
}

export function starts(): Starts {
  const spent = new Set<string>();
  const going = new Map<string, string>();
  return {
    take: (draft, what) => {
      if (spent.has(draft)) return 'spent';
      if ([...going.values()].includes(what)) return 'going';
      spent.add(draft);
      going.set(draft, what);
      return 'go';
    },
    ended: (draft, made) => {
      going.delete(draft);
      if (!made) spent.delete(draft);
    },
  };
}

// Failure is why a request wasn't done, as far as the phone can tell:
// "offline" never left it, "unsure" had no answer and may have arrived, "old"
// is a computer whose AgentBox doesn't let phones do this yet, "scope" one
// that doesn't let this phone, and "refused" anything else it said no to.
export type Failure = 'offline' | 'unsure' | 'old' | 'scope' | 'refused';

export function failureOf(o: Outcome): Failure {
  if (unanswered(o.status)) return o.left ? 'unsure' : 'offline';
  // lanAPI's words in internal/daemon/lan.go, for a route no phone may use
  // and for one this phone's scopes don't give it.
  if (o.status === 403 && /\b(POST|PATCH|DELETE) \/v1\/.+ works in the app on your computer/.test(o.error)) return 'old';
  if (o.status === 403 && o.error.startsWith('this phone may not ')) return 'scope';
  return 'refused';
}

// Heard is what the phone knows of a job it follows. It may not read one: only
// the event stream tells of it, and what was said while the stream was down is
// never said again.
export interface Heard {
  // The job as last told of, and when.
  job: T.Job;
  at: number;
  // When the stream last opened, 0 before it did.
  opened: number;
  // The agents, when they were read, and whether they are being read again.
  agents: readonly T.Agent[] | undefined;
  read: number;
  reading: boolean;
}

// wayOf is how the making of an agent goes: "lost" is one the phone missed the
// end of, as the agents read since the stream came back name none it is making.
export function wayOf({ job, at, opened, agents, read, reading }: Heard): 'making' | 'ended' | 'lost' {
  if (job.status !== T.JobRunning) return 'ended';
  if (at >= opened || !agents || reading || read < opened) return 'making';
  return agents.some((a) => a.createJob === job.id) ? 'making' : 'lost';
}
