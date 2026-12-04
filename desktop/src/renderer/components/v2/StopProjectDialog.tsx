import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import type * as T from '../../../shared/api';
import { api } from '../../lib/api';
import { useT } from '../../lib/i18n';
import { stopFailures } from '../../lib/projectStop';
import { ConfirmDialog } from '../ConfirmDialog';
import { JobProgress } from '../JobProgress';
import { finished } from '../ResourceControls';

// StopProjectDialog confirms "Stop project": it names the project and how
// many agents stop, then follows the stop job (its log, and each agent that
// didn't stop, in the dialog). The project's lead chat stays. refs are the
// agents when the menu was chosen, kept: the sidebar rows move as they stop,
// and an empty list must never be sent, which the daemon reads as every agent.
// SidebarV2 mounts it once, keyed by project, so no row's remount closes it.
export function StopProjectDialog({ onClose, label, refs }: { onClose: () => void; label: string; refs: string[] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [jobId, setJobId] = useState<string>();
  const [failures, setFailures] = useState<T.StopAgentFailure[]>([]);
  return (
    <ConfirmDialog
      open
      onOpenChange={(o) => !o && onClose()}
      title={t('v2.sidebar.stopProjectTitle', { project: label })}
      description={t('v2.sidebar.stopProjectBody', { count: refs.length })}
      confirmLabel={t('v2.sidebar.stopProjectConfirm')}
      destructive
      onConfirm={async () => {
        if (refs.length === 0) return;
        setFailures([]);
        try {
          const job = await api.stopAgents(refs);
          setJobId(job.id);
          const done = await finished(job.id);
          const failed = stopFailures(done, refs, t('vm.free.stopFailed'));
          if (failed.length > 0) {
            setFailures(failed);
            throw new Error(t('v2.sidebar.stopProjectPartial'));
          }
        } finally {
          await queryClient.invalidateQueries({ queryKey: ['agents'] });
        }
      }}
    >
      {jobId && <JobProgress jobId={jobId} header={false} />}
      {failures.length > 0 && (
        <ul className="space-y-1 text-ui text-secondary" aria-label={t('v2.sidebar.stopProjectFailed', { count: failures.length })}>
          {failures.map((f) => (
            <li key={f.ref} className="min-w-0 break-words">
              <span className="font-medium">{f.title || f.ref}</span>: {f.error}
            </li>
          ))}
        </ul>
      )}
    </ConfirmDialog>
  );
}
