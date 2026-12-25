import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { agentboxPlaces, placementValue, places, type PlaceKind } from '../lib/placement';
import { errorMessage } from '../lib/utils';
import { ConfirmDialog } from './ConfirmDialog';
import { PlacementPicker, useComputers, usePools } from './Placement';
import { useServer } from './ServerOff';

// MoveAgentDialog is "Continue in another place": the agent moves between
// this computer and a hub's pool with its branch, its uncommitted work and its
// conversation, and carries on there (POST …/move, agent.Manager.Move). It
// says plainly what comes along and what doesn't, since what ran in the old
// machine is gone once it moves. To a paired AgentBox (movepeer.go) it goes
// with its records too, and is a past agent here. The move runs as a job: the dialog closes at
// once, and a toast says how it ended.
export function MoveAgentDialog({ agent, open, onOpenChange }: { agent: T.Agent; open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const pools = usePools();
  const server = useServer();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: open });
  const share = useQuery({ queryKey: ['share'], queryFn: api.share, enabled: open });
  const project = projects.data?.find((p) => p.name === agent.project);
  const computers = useComputers(agent.project, open && !server);
  const here = placementValue(agent.placement);
  // Between this computer and a pool, or from this computer to a paired
  // AgentBox: an agent on a pool can only come back here first. The places
  // that leaves out are listed with that as the reason.
  const cannot = (kind: PlaceKind) => (kind === 'computer' ? t('placement.noMoveToComputer') : here !== 'local' && kind !== 'local' ? t('placement.moveBackFirst') : undefined);
  const options = [...places(project, pools.data ?? [], server, computers), ...agentboxPlaces(share.data?.remotes ?? [])]
    .filter((o) => o.value !== here)
    .map((o) => ({ ...o, unavailable: o.unavailable ?? cannot(o.kind) }));
  // The place picked, else the first one it can go to: what loads after the
  // dialog opens (the pools, the project) changes what is offered.
  const [picked, setPicked] = useState('');
  useEffect(() => {
    if (open) setPicked('');
  }, [open]);
  const target = options.find((o) => o.value === picked) ?? options.find((o) => !o.unavailable) ?? options[0];
  const to = target?.value ?? '';
  const name = agent.title || agent.name;

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('agent.move.title', { name })}
      description={t(target?.kind === 'agentbox' ? 'agent.move.descriptionAgentbox' : 'agent.move.description')}
      confirmLabel={t('agent.move.confirm')}
      confirmDisabled={!target || !!target.unavailable}
      onConfirm={async () => {
        const job = await api.moveAgent(agent.ref, { to });
        const where = target?.name ?? to;
        const id = toast.loading(t('agent.move.moving', { name, where }));
        void waitForJob(job.id).then(
          async (done) => {
            await queryClient.invalidateQueries({ queryKey: ['agents'] });
            await queryClient.invalidateQueries({ queryKey: ['fleet', agent.project] });
            if (done.status === 'succeeded')
              toast.success(t('agent.move.done', { name, where }), { id, description: t(target?.kind === 'agentbox' ? 'agent.move.doneNoteAgentbox' : 'agent.move.doneNote') });
            else toast.error(t('agent.move.failed', { name, where }), { id, description: done.error });
          },
          (err) => toast.error(t('agent.move.failed', { name, where }), { id, description: errorMessage(err) }),
        );
      }}
    >
      <div className="grid gap-3" data-move-agent={agent.ref}>
        {options.length === 0 ? (
          <p className="text-sm text-amber-300" data-move-nowhere>
            {t('agent.move.nowhere')}
          </p>
        ) : (
          <PlacementPicker label={t('agent.move.to')} value={to} options={options} onChange={setPicked} />
        )}
        <div className="grid gap-2 rounded-xl border border-line bg-surface-faint p-3.5 text-sm" data-move-travels>
          <p className="flex items-start gap-2 text-secondary">
            <Check className="mt-0.5 size-3.5 shrink-0 text-emerald-400" />
            <span>{t('agent.move.comes')}</span>
          </p>
          {target?.kind === 'agentbox' && (
            <p className="flex items-start gap-2 text-secondary" data-move-agentbox>
              <Check className="mt-0.5 size-3.5 shrink-0 text-emerald-400" />
              <span>{t('agent.move.comesAgentbox', { where: target.name })}</span>
            </p>
          )}
          <p className="flex items-start gap-2 text-secondary">
            <X className="mt-0.5 size-3.5 shrink-0 text-amber-300" />
            <span>{t('agent.move.stays')}</span>
          </p>
        </div>
      </div>
    </ConfirmDialog>
  );
}

// waitForJob resolves with a job once it has finished.
async function waitForJob(id: string): Promise<T.Job> {
  for (;;) {
    const job = await api.job(id);
    if (job.status !== 'running') return job;
    await new Promise((resolve) => setTimeout(resolve, 2_000));
  }
}
