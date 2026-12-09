import type * as T from '../../shared/api';

// glances are the cases at a glance the review's closing card counts for the
// next agent in the walk.
export const glances: Record<string, T.CaseGlance> = {
  'agent-15': { claims: [{ status: 'checked' }, { status: 'shown' }, { status: 'shown' }, { status: 'said' }, { status: 'checked' }], gaps: 1 },
  'agent-41': { claims: [{ status: 'checked' }, { status: 'failed' }] },
  'agent-12': { claims: [{ status: 'checked' }, { status: 'checked' }, { status: 'shown' }] },
  'agent-17': { claims: [{ status: 'shown' }, { status: 'shown' }] },
};
