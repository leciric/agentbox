import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { errorMessage } from '../lib/utils';
import { SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// AutoApproveSetting has AgentBox answer Claude Code's own permission
// requests while a chat is on bypass permissions, and says which chats and
// projects it covers (internal/chat/autoapprove.go). What is left out is
// stored, so a new project is included. Experimental, off unless turned on
// (Settings.autoApproveBypass).
export function AutoApproveSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const on = settings.data?.autoApproveBypass ?? false;
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: on });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const disabled = save.isPending || settings.data === undefined;
  const excluded = settings.data?.autoApproveExcluded ?? [];
  const include = (name: string, included: boolean) =>
    save.mutate({ autoApproveExcluded: included ? excluded.filter((n) => n !== name) : [...excluded, name] });
  return (
    <SettingRow
      label={t('settings.entry.auto-approve-bypass.label')}
      htmlFor="auto-approve-bypass"
      description={t('settings.autoApprove.description')}
      details={t('settings.autoApprove.details')}
      control={
        <Switch
          id="auto-approve-bypass"
          data-auto-approve
          aria-label={t('settings.entry.auto-approve-bypass.label')}
          disabled={disabled}
          checked={on}
          onCheckedChange={(next) => save.mutate({ autoApproveBypass: next })}
        />
      }
    >
      {on && (
        <div className="grid gap-4 @lg:grid-cols-2" data-auto-approve-scope>
          <Group label={t('settings.autoApprove.chats')}>
            <Check label={t('settings.autoApprove.agents')} checked={settings.data?.autoApproveAgents ?? true} disabled={disabled} onChange={(next) => save.mutate({ autoApproveAgents: next })} />
            <Check
              label={t('settings.autoApprove.leads')}
              note={t('settings.autoApprove.leadsNote')}
              checked={settings.data?.autoApproveLeads ?? false}
              disabled={disabled}
              onChange={(next) => save.mutate({ autoApproveLeads: next })}
            />
          </Group>
          <Group label={t('settings.autoApprove.projects')} note={projects.data?.length === 0 ? t('settings.autoApprove.noProjects') : t('settings.autoApprove.projectsNote')}>
            {projects.data?.map((p) => (
              <Check key={p.name} label={projectLabel(p)} checked={!excluded.includes(p.name)} disabled={disabled} onChange={(next) => include(p.name, next)} />
            ))}
          </Group>
        </div>
      )}
    </SettingRow>
  );
}

function Group({ label, note, children }: { label: string; note?: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="min-w-0">
      <div id={id} className="text-caption text-subtle">
        {label}
      </div>
      <div className="mt-1.5 grid max-h-64 gap-1.5 overflow-y-auto">{children}</div>
      {note && <p className="mt-1.5 text-caption text-subtle">{note}</p>}
    </div>
  );
}

function Check({ label, note, checked, disabled, onChange }: { label: string; note?: string; checked: boolean; disabled: boolean; onChange: (checked: boolean) => void }) {
  return (
    <label className="flex min-w-0 items-start gap-2 text-ui text-primary">
      <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-brand-400" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      <span className="min-w-0">
        <span className="block truncate">{label}</span>
        {note && <span className="block text-caption leading-relaxed text-subtle">{note}</span>}
      </span>
    </label>
  );
}
