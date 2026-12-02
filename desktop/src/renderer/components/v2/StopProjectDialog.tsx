import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../../lib/api';
import { useT } from '../../lib/i18n';
import { ConfirmDialog } from '../ConfirmDialog';
import { JobProgress } from '../JobProgress';
import { finished } from '../ResourceControls';

// StopProjectDialog confirms "Stop project": it names the project and how
// many agents stop, then follows the stop job (its log, and its failure in
// the dialog) the way other jobs are shown. The project's lead chat stays.
export function StopProjectDialog({ open, onOpenChange, label, refs }: { open: boolean; onOpenChange: (open: boolean) => void; label: string; refs: string[] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [jobId, setJobId] = useState<string>();
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setJobId(undefined);
        onOpenChange(o);
      }}
      title={t('v2.sidebar.stopProjectTitle', { project: label })}
      description={t('v2.sidebar.stopProjectBody', { count: refs.length })}
      confirmLabel={t('v2.sidebar.stopProjectConfirm')}
      destructive
      onConfirm={async () => {
        try {
          const job = await api.stopAgents(refs);
          setJobId(job.id);
          const done = await finished(job.id);
          if (done.status !== 'succeeded') throw new Error(done.error || t('vm.free.stopFailed'));
        } finally {
          await queryClient.invalidateQueries({ queryKey: ['agents'] });
        }
      }}
    >
      {jobId && <JobProgress jobId={jobId} header={false} />}
    </ConfirmDialog>
  );
}
