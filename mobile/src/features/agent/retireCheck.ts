import type * as T from '../../shared/api.ts';

// What a phone's Retire dialog (PhoneAgentActions.tsx) knows from its dry
// run, and whether it may confirm: only once the check came back and the
// daemon wouldn't refuse. Unpushed commits, or not knowing, only warn.
export type RetireCheck = 'checking' | 'failed' | 'refused' | 'unpushed' | 'unknown' | 'ok';

export function retireCheck(q: { status: 'pending' | 'error' | 'success'; data?: T.RetireResult }): RetireCheck {
  if (q.status === 'pending') return 'checking';
  if (q.status === 'error' || !q.data) return 'failed';
  if (q.data.skipped.length > 0) return 'refused';
  const who = q.data.retired[0];
  if (!who) return 'failed';
  if (who.unpushed) return 'unpushed';
  if (who.unpushedUnknown) return 'unknown';
  return 'ok';
}

export const canConfirmRetire = (check: RetireCheck) => check === 'ok' || check === 'unpushed' || check === 'unknown';
