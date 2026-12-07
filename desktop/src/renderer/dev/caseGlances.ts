import type * as T from '../../shared/api';

// glances are the cases at a glance the To review list shows (M4 of the
// Case Review): agent-15 and agent-41 need a look, the others look ready.
export const glances: Record<string, T.CaseGlance> = {
  'agent-15': { source: 'reviewer', claims: [{ status: 'checked' }, { status: 'shown' }, { status: 'shown' }, { status: 'said' }, { status: 'checked' }], gaps: 1, needs: ['said', 'gap'], suggest: 'look' },
  'agent-41': { source: 'reviewer', claims: [{ status: 'checked' }, { status: 'failed' }], needs: ['failed', 'ci'], suggest: 'look' },
  'agent-12': { source: 'reviewer', claims: [{ status: 'checked' }, { status: 'checked' }, { status: 'shown' }], suggest: 'merge' },
  'agent-17': { source: 'inferred', claims: [{ status: 'shown' }, { status: 'shown' }], suggest: 'merge' },
};
