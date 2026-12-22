import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { refreshInbox } from '../lib/inboxPages';
import { ConfirmDialog } from './ConfirmDialog';

// RemoveRemoteDialog confirms taking an agent on another computer out of this
// one's lists (the daemon's remoteforget.go): forgotten here alone, with its
// review, until its own computer has something new of it.
export function RemoveRemoteDialog({ project, agent, open, onOpenChange, onRemoved }: { project: string; agent: Pick<T.RemoteAgent, 'machine' | 'machineId' | 'name' | 'title'>; open: boolean; onOpenChange: (open: boolean) => void; onRemoved?: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const name = agent.title || agent.name;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('agent.removeRemote.title', { name })}
      description={t('agent.removeRemote.description', { where: agent.machine || agent.machineId })}
      confirmLabel={t('agent.removeRemote.confirm')}
      destructive
      onConfirm={async () => {
        await api.removeRemoteAgent(project, agent.machineId, agent.name);
        toast(t('agent.removeRemote.done', { name }));
        onRemoved?.();
        void queryClient.invalidateQueries({ queryKey: ['agents'] });
        void queryClient.invalidateQueries({ queryKey: ['fleet', project] });
        refreshInbox(queryClient);
      }}
    />
  );
}
