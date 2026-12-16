import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { Select, SelectOption } from './ui/select';
import { SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

const waits = [10 * 60, 30 * 60, 60 * 60, 2 * 60 * 60, 4 * 60 * 60, 24 * 60 * 60];
// state.DefaultAutoCleanupIdle.
const defaultWait = 60 * 60;

function waitWords(seconds: number): string {
  if (seconds >= 86400 && seconds % 86400 === 0) return `${seconds / 86400}d`;
  if (seconds >= 3600 && seconds % 3600 === 0) return `${seconds / 3600}h`;
  return `${Math.round(seconds / 60)}m`;
}

// AutoCleanup is "clean up finished agents", on until somebody turns it off
// (internal/daemon/cleanup.go): an agent whose branch or pull request was
// merged, or that finished having changed nothing, is removed once it has been
// idle the wait — never one with uncommitted or unpushed work, or still
// working. Each removal is a step in its timeline, and Past agents can restore
// it.
export function AutoCleanup() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = settings.data?.autoCleanup ?? false;
  const value = settings.data?.autoCleanupIdleSeconds ?? defaultWait;
  const disabled = save.isPending || settings.data === undefined;
  const label = t('settings.autoCleanup.after');
  return (
    <SettingRow
      label={t('settings.entry.auto-cleanup.label')}
      description={t('settings.autoCleanup.description')}
      details={t('settings.autoCleanup.details')}
      control={
        <Switch
          data-auto-cleanup
          aria-label={t('settings.entry.auto-cleanup.label')}
          disabled={disabled}
          checked={on}
          onCheckedChange={(autoCleanup) => save.mutate({ autoCleanup })}
        />
      }
    >
      {on && (
        <label className="flex min-w-0 flex-col gap-1 text-xs text-subtle">
          {label}
          <div className="max-w-40">
            <Select aria-label={label} disabled={disabled} value={String(value)} onChange={(next) => save.mutate({ autoCleanupIdleSeconds: Number(next) })} data-auto-cleanup-wait>
              {waits.map((n) => (
                <SelectOption key={n} value={String(n)}>
                  {n === defaultWait ? t('defaults.newAgent.withDefault', { label: waitWords(n) }) : waitWords(n)}
                </SelectOption>
              ))}
              {!waits.includes(value) && <SelectOption value={String(value)}>{waitWords(value)}</SelectOption>}
            </Select>
          </div>
        </label>
      )}
    </SettingRow>
  );
}

const snapshotDays = [7, 14, 30, 90, 365, 0];
// state.DefaultRestoreSnapshotDays.
const defaultSnapshotDays = 30;

// RestoreSnapshots is how long a removed agent's restore snapshot (its
// worktree's files as a commit, internal/agent/restore.go's keptRef) is kept
// before the daemon deletes it (internal/daemon/worktreereclaim.go); 0 keeps
// them for good.
export function RestoreSnapshots() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const value = settings.data?.restoreSnapshotDays ?? defaultSnapshotDays;
  const label = t('settings.entry.restore-snapshots.label');
  const words = (n: number) => (n === 0 ? t('settings.restoreSnapshots.forever') : t('settings.restoreSnapshots.days', { count: n }));
  return (
    <SettingRow
      label={label}
      description={t('settings.restoreSnapshots.description')}
      control={
        <div className="max-w-40">
          <Select
            aria-label={label}
            disabled={save.isPending || settings.data === undefined}
            value={String(value)}
            onChange={(next) => save.mutate({ restoreSnapshotDays: Number(next) })}
            data-restore-snapshot-days
          >
            {snapshotDays.map((n) => (
              <SelectOption key={n} value={String(n)}>
                {n === defaultSnapshotDays ? t('defaults.newAgent.withDefault', { label: words(n) }) : words(n)}
              </SelectOption>
            ))}
            {!snapshotDays.includes(value) && <SelectOption value={String(value)}>{words(value)}</SelectOption>}
          </Select>
        </div>
      }
    />
  );
}
