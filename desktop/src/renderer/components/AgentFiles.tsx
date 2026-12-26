import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';
import { api } from '../lib/api';
import { errorMessage } from '../lib/utils';
import { formatBytes } from '../lib/skills';
import { useT, type MessageKey } from '../lib/i18n';
import type * as T from '../../shared/api';

// What new agents are given of the files git ignores. The repository chooses
// some (.worktreeinclude), so they are listed, not just described.

const reasons: Record<string, MessageKey> = {
  symlink: 'agentFiles.skip.symlink',
  'node-modules': 'agentFiles.skip.nodeModules',
  'build-output': 'agentFiles.skip.buildOutput',
  'too-large': 'agentFiles.skip.tooLarge',
  'over-limit': 'agentFiles.skip.overLimit',
  unreadable: 'agentFiles.skip.unreadable',
  repository: 'agentFiles.skip.repository',
  'too-many': 'agentFiles.skip.tooMany',
  'ignore-rules': 'agentFiles.skip.ignoreRules',
};

function useAgentFiles(project: T.Project) {
  return useQuery({ queryKey: ['agentFiles', project.name], queryFn: () => api.agentFiles(project.name) });
}

export function AgentFilesRow({ project }: { project: T.Project }) {
  const t = useT();
  const { data, error } = useAgentFiles(project);
  return (
    <SettingRow label={t('agentFiles.label')} description={t('agentFiles.description')}>
      <div className="flex min-w-0 flex-col gap-2" data-agent-files>
        {error && <SettingNote>{errorMessage(error)}</SettingNote>}
        {!data && !error && <SettingNote>…</SettingNote>}
        {data && (
          <>
            {data.files.length === 0 ? (
              <SettingNote>{t('agentFiles.none')}</SettingNote>
            ) : (
              <ul className="flex max-h-60 min-w-0 flex-col gap-1 overflow-y-auto" aria-label={t('agentFiles.label')}>
                {data.files.map((f) => (
                  <li key={f.path} className="flex min-w-0 items-baseline gap-3 text-caption">
                    <span className="min-w-0 flex-1 truncate font-mono text-secondary" title={f.path}>
                      {f.path}
                    </span>
                    {f.listed && <span className="shrink-0 text-subtle">{t('agentFiles.listed')}</span>}
                    <span className="w-16 shrink-0 text-right text-subtle tabular-nums">{formatBytes(f.size)}</span>
                  </li>
                ))}
              </ul>
            )}
            {data.skipped.length > 0 && (
              <ul className="flex max-h-40 min-w-0 flex-col gap-1 overflow-y-auto" aria-label={t('agentFiles.skipped')} data-agent-files-skipped>
                {data.skipped.map((f) => (
                  <li key={f.path} className="min-w-0 break-words text-caption text-amber-300">
                    <span className="font-mono">{f.path}</span>: {reasons[f.reason] ? t(reasons[f.reason]) : f.reason}
                  </li>
                ))}
              </ul>
            )}
            {!data.hasFile && <SettingNote>{t('agentFiles.noFile')}</SettingNote>}
          </>
        )}
      </div>
    </SettingRow>
  );
}

export function SendAgentFilesRow({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const { data } = useAgentFiles(project);
  const save = useMutation({
    mutationFn: (send: boolean) => api.setSendAgentFiles(project.name, send),
    onSuccess: (updated) => queryClient.setQueryData(['agentFiles', project.name], updated),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t('agentFiles.sendLabel')}
      htmlFor="project-send-files"
      description={t('agentFiles.sendDescription')}
      control={<Switch id="project-send-files" data-project-send-files checked={save.isPending ? save.variables : (data?.send ?? false)} disabled={!data || save.isPending} onCheckedChange={(on) => save.mutate(on)} />}
    />
  );
}
