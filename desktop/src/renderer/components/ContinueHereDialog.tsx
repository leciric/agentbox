import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, X } from 'lucide-react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage, timeAgo } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';

// ContinueHereDialog is "Continue here" on an agent another of the user's
// computers runs in a synced project (computer sync, continuehere.go): it is
// carried on on this computer from the last copy of it sync brought and its
// work on GitHub, whether or not that computer is on. The agent is found by
// its id (GET …/synced-agents), since this computer may have an agent of the
// same name; the move runs as a job, and a toast says how it ended.
export function ContinueHereDialog({ project, agent, open, onOpenChange }: { project: string; agent: T.RemoteAgent; open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const synced = useQuery({ queryKey: ['synced-agents', project], queryFn: () => api.syncedAgents(project), enabled: open });
  const computer = agent.machineId.replace(/^connect:/, '');
  const copy = synced.data?.find((s) => s.computer === computer && s.name === agent.name);
  const name = agent.title || agent.name;
  const where = agent.machine;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('agent.continueHere.title', { name })}
      description={t('agent.continueHere.description', { where })}
      confirmLabel={t('agent.continueHere.confirm')}
      confirmDisabled={!copy}
      onConfirm={async () => {
        if (!copy) return;
        const job = await api.moveAgent(`${project}/${copy.id}`, { to: 'local' });
        const id = toast.loading(t('agent.continueHere.moving', { name, where }));
        void waitForJob(job.id).then(
          async (done) => {
            await queryClient.invalidateQueries({ queryKey: ['agents'] });
            await queryClient.invalidateQueries({ queryKey: ['fleet', project] });
            if (done.status === 'succeeded') toast.success(t('agent.continueHere.done', { name }), { id });
            else toast.error(t('agent.continueHere.failed', { name }), { id, description: done.error });
          },
          (err) => toast.error(t('agent.continueHere.failed', { name }), { id, description: errorMessage(err) }),
        );
      }}
    >
      <div className="grid gap-2 rounded-xl border border-line bg-surface-faint p-3.5 text-sm" data-continue-here={agent.name}>
        <p className="text-secondary" data-continue-age>
          {copy ? t('agent.continueHere.age', { where, ago: timeAgo(copy.updatedAt) }) : synced.isError ? errorMessage(synced.error) : t('agent.continueHere.finding')}
        </p>
        <p className="flex items-start gap-2 text-secondary">
          <Check className="mt-0.5 size-3.5 shrink-0 text-emerald-400" />
          <span>{t(copy?.wip ? 'agent.continueHere.comes' : 'agent.continueHere.comesBranch')}</span>
        </p>
        <p className="flex items-start gap-2 text-secondary">
          <X className="mt-0.5 size-3.5 shrink-0 text-amber-300" />
          <span>{t('agent.continueHere.stays', { where })}</span>
        </p>
      </div>
    </ConfirmDialog>
  );
}

async function waitForJob(id: string): Promise<T.Job> {
  for (;;) {
    const job = await api.job(id);
    if (job.status !== 'running') return job;
    await new Promise((resolve) => setTimeout(resolve, 2_000));
  }
}
