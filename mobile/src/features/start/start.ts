// Sends what the phone starts or changes with the "agents" scope: agents,
// from a task or a todo, and schedules. Never kept for later: without a
// connection it says so and sends nothing, as an agent made an hour after it
// was asked for is not what was asked. startRules.ts has the rules.
import { ApiError, Unsent } from '../../connection/api.ts';
import { can, refreshPhone, session, useSession } from '../../connection/session.ts';
import { t } from '../../shared/i18n.ts';
import { failureOf, starts, type Failure } from './startRules.ts';

export class StartError extends Error {
  readonly why: Failure | 'going';
  constructor(why: Failure | 'going', message: string) {
    super(message);
    this.why = why;
  }
}

const all = starts();

let drafts = 0;
// newDraft names one opened sheet, what startOnce takes once.
export const newDraft = (): string => `draft${++drafts}`;

// startOnce sends what draft asks for, at most once: undefined is a second tap,
// with nothing to say. what names what it would make, and unsure is what to
// tell the user when it went out and nothing answered.
export async function startOnce<R>(draft: string, what: string, unsure: string, send: () => Promise<R>): Promise<R | undefined> {
  const s = session();
  if (!s?.route) throw offline();
  const turn = all.take(draft, `${s.key} ${what}`);
  if (turn === 'spent') return undefined;
  if (turn === 'going') throw new StartError('going', t('mobile.start.going'));
  try {
    const made = await send();
    all.ended(draft, true);
    return made;
  } catch (err) {
    const e = explained(err, unsure);
    all.ended(draft, e.why === 'unsure');
    throw e;
  }
}

// change sends a change that is the same done twice (an edit, a pause, a delete).
export async function change<R>(send: () => Promise<R>): Promise<R> {
  if (!session()?.route) throw offline();
  try {
    return await send();
  } catch (err) {
    throw explained(err);
  }
}

const offline = () => new StartError('offline', t('mobile.start.offline'));

function explained(err: unknown, unsure = t('mobile.start.unsure')): StartError {
  const error = err instanceof Error ? err.message : String(err);
  const why = failureOf({ status: err instanceof ApiError ? err.status : 0, left: !(err instanceof Unsent), error });
  if (why === 'offline') return offline();
  if (why === 'unsure') return new StartError(why, unsure);
  if (why === 'old') return new StartError(why, t('mobile.start.old'));
  if (why === 'scope') {
    // It was taken back since: the screens go by what it says now.
    void refreshPhone();
    return new StartError(why, t('mobile.start.schedulesOff'));
  }
  return new StartError(why, error);
}

// useMayStart says whether the computer lets this phone create agents and
// change schedules, which is off until it is turned on there.
export const useMayStart = (): boolean => can(useSession(), 'agents');
