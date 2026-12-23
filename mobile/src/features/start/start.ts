// Sends what the phone starts or changes with the "agents" scope: agents,
// from a task or a todo, and schedules. Never kept for later: without a
// connection it says so and sends nothing, as an agent made an hour after it
// was asked for is not what was asked. startRules.ts has the rules.
import { useEffect, useRef, type RefObject } from 'react';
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
// with nothing to say. what names what it would make; says is what to tell the
// user when it went out and nothing answered, and when this phone may not.
export async function startOnce<R>(draft: string, what: string, says: Says, send: () => Promise<R>): Promise<R | undefined> {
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
    const e = explained(err, says);
    all.ended(draft, e.why === 'unsure');
    throw e;
  }
}

// change sends a change to a schedule that is the same done twice (an edit, a pause, a delete).
export async function change<R>(send: () => Promise<R>): Promise<R> {
  if (!session()?.route) throw offline();
  try {
    return await send();
  } catch (err) {
    throw explained(err, scheduleSays());
  }
}

// Says is what an error says of what was being sent.
export interface Says {
  unsure: string;
  off: string;
}
export const agentSays = (todo: boolean): Says => ({ unsure: t(todo ? 'mobile.start.unsureTodo' : 'mobile.start.unsureAgent'), off: t('mobile.start.agentsOff') });
export const scheduleSays = (unsure: 'mobile.start.unsure' | 'mobile.start.unsureSchedule' | 'mobile.start.unsureRun' = 'mobile.start.unsure'): Says => ({ unsure: t(unsure), off: t('mobile.start.schedulesOff') });

const offline = () => new StartError('offline', t('mobile.start.offline'));

function explained(err: unknown, says: Says): StartError {
  const error = err instanceof Error ? err.message : String(err);
  const why = failureOf({ status: err instanceof ApiError ? err.status : 0, left: !(err instanceof Unsent), error });
  if (why === 'offline') return offline();
  if (why === 'unsure') return new StartError(why, says.unsure);
  if (why === 'old') return new StartError(why, t('mobile.start.old'));
  if (why === 'scope') {
    // It was taken back since: the screens go by what it says now.
    void refreshPhone();
    return new StartError(why, says.off);
  }
  return new StartError(why, error);
}

// useMayStart says whether the computer lets this phone create agents and
// change schedules, which is off until it is turned on there.
export const useMayStart = (): boolean => can(useSession(), 'agents');

// useShown says whether the sheet that sent something is still open when the
// answer comes: closed, a failure is said over whatever is on screen, and a
// success closes nothing.
export function useShown(): RefObject<boolean> {
  const shown = useRef(true);
  useEffect(() => {
    shown.current = true;
    return () => {
      shown.current = false;
    };
  }, []);
  return shown;
}
