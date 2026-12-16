import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { diskCategoryLabel, diskItemLabel } from '../lib/diskUsage';
import { useT } from '../lib/i18n';
import { errorMessage, humanBytes, timeAgo } from '../lib/utils';
import { Button } from './ui/button';
import { SettingRow } from './ui/settings';

// StorageUsage is Settings → Storage and machine's breakdown of what AgentBox
// takes on disk, measured while it's on screen (the daemon walks worktrees
// and asks Incus about every machine, so not on a poll), and in a VM the
// last trim, with a button that trims now. Free space lists what can go
// without losing work (internal/daemon/worktreereclaim.go) and deletes it once
// confirmed.
export function StorageUsage({ inVM }: { inVM: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const usage = useQuery({ queryKey: ['diskUsage'], queryFn: api.diskUsage, refetchOnMount: 'always' });
  const trim = useMutation({
    mutationFn: api.trimDisk,
    onSuccess: (res) => {
      if (res.error) toast.error(t('storage.trimFailed', { error: res.error }));
      else toast.success(t('storage.trimDone', { bytes: humanBytes(res.bytes) }));
      void queryClient.invalidateQueries({ queryKey: ['diskUsage'] });
      void queryClient.invalidateQueries({ queryKey: ['usage'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const [freeing, setFreeing] = useState(false);
  const last = usage.data?.trim;
  return (
    <SettingRow
      label={t('settings.entry.disk-usage.label')}
      description={t('storage.description')}
      details={inVM ? t('storage.trimNote') : undefined}
      control={
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" data-free-space disabled={freeing} onClick={() => setFreeing(true)}>
            {t('storage.freeSpace')}
          </Button>
          <Button variant="outline" size="sm" disabled={usage.isFetching} onClick={() => void usage.refetch()}>
            {usage.isFetching ? t('storage.measuring') : t('storage.measure')}
          </Button>
          {inVM && (
            <Button variant="outline" size="sm" data-trim-disk disabled={trim.isPending} onClick={() => trim.mutate()}>
              {trim.isPending ? t('storage.trimming') : t('storage.trimNow')}
            </Button>
          )}
        </div>
      }
    >
      <div className="grid max-w-xl gap-3" data-storage-usage>
        {freeing && <FreeSpace onClose={() => setFreeing(false)} />}
        {usage.isPending ? (
          <span className="text-caption text-muted">{t('storage.measuring')}</span>
        ) : usage.isError ? (
          <span className="text-caption text-rose-300">{errorMessage(usage.error)}</span>
        ) : (
          <>
            {(usage.data.categories ?? [])
              .filter((cat) => cat.bytes > 0)
              .map((cat) => (
                <details key={cat.kind || cat.label} className="group grid gap-1">
                  <summary className="flex cursor-pointer items-center justify-between gap-3 text-ui text-secondary">
                    <span className="min-w-0 truncate font-medium">{diskCategoryLabel(cat)}</span>
                    <span className="flex shrink-0 items-center gap-3">
                      <Share bytes={cat.bytes} total={usage.data.total} />
                      <span className="w-20 text-right font-mono tabular-nums text-tertiary">{humanBytes(cat.bytes)}</span>
                    </span>
                  </summary>
                  {cat.items && cat.items.length > 0 && (
                    <div className="mt-1 grid gap-0.5 border-l border-line-faint pl-2.5">
                      {cat.items.map((item) => (
                        <div key={item.label} className="flex items-center justify-between gap-3 text-caption text-muted">
                          <span className="min-w-0 truncate">
                            {diskItemLabel(item)}
                            {!!item.buildOutput && <span className="text-faint" data-build-output> · {t('storage.buildOutput', { bytes: humanBytes(item.buildOutput) })}</span>}
                          </span>
                          <span className="shrink-0 font-mono tabular-nums text-faint">{humanBytes(item.bytes)}</span>
                        </div>
                      ))}
                    </div>
                  )}
                </details>
              ))}
            <div className="flex items-center justify-between border-t border-line-faint pt-2 text-ui font-medium text-primary">
              <span>{t('storage.total')}</span>
              <span className="font-mono tabular-nums">{humanBytes(usage.data.total)}</span>
            </div>
            {inVM && (
              <span className="text-caption text-muted" data-last-trim>
                {last ? t('storage.lastTrim', { when: timeAgo(last.at), bytes: humanBytes(last.bytes) }) : t('storage.notTrimmedYet')}
              </span>
            )}
          </>
        )}
      </div>
    </SettingRow>
  );
}

// Share is a category's part of the total, as a bar.
function Share({ bytes, total }: { bytes: number; total: number }) {
  const pct = total > 0 ? Math.max(2, Math.round((bytes / total) * 100)) : 0;
  return (
    <span className="hidden h-1.5 w-24 overflow-hidden rounded-full bg-line sm:block" aria-hidden>
      <span className="block h-full rounded-full bg-brand-400" style={{ width: `${pct}%` }} />
    </span>
  );
}

const reclaimKinds = ['agentless', 'build-output', 'snapshot'] as const;

// FreeSpace is what Free space would delete, by kind, and the button that
// deletes it: nothing goes before that click.
function FreeSpace({ onClose }: { onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const plan = useQuery({ queryKey: ['reclaimPlan'], queryFn: api.reclaimPlan, refetchOnMount: 'always', gcTime: 0 });
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const items = plan.data?.items ?? [];
  const reclaim = useMutation({
    mutationFn: () => api.reclaim({ ids: items.map((it) => it.id) }),
    onSuccess: (res) => {
      const bytes = humanBytes(res.bytes);
      const failed = res.failed?.length ?? 0;
      if (failed > 0) toast.warning(t('storage.reclaim.partial', { bytes, count: failed }), { description: res.failed?.join('\n') });
      else toast.success(t('storage.reclaim.done', { bytes }));
      void queryClient.invalidateQueries({ queryKey: ['diskUsage'] });
      onClose();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const hint = (kind: (typeof reclaimKinds)[number]) => {
    switch (kind) {
      case 'agentless':
        return t('storage.reclaim.kind.agentlessHint');
      case 'snapshot':
        return t('storage.reclaim.kind.snapshotHint', { days: settings.data?.restoreSnapshotDays ?? 30 });
      default:
        return t('storage.reclaim.kind.buildOutputHint');
    }
  };
  const title = (kind: (typeof reclaimKinds)[number]) =>
    kind === 'agentless' ? t('storage.reclaim.kind.agentless') : kind === 'snapshot' ? t('storage.reclaim.kind.snapshot') : t('storage.reclaim.kind.buildOutput');
  const itemLabel = (it: T.ReclaimItem) => {
    switch (it.kind) {
      case 'agentless':
        return `${it.project}/${it.path?.split('/').pop() ?? ''}`;
      case 'snapshot':
        return `${it.project}/${it.agent}${it.at ? ` · ${t('storage.reclaim.removed', { when: timeAgo(it.at) })}` : ''}`;
      default:
        return `${it.project}/${it.agent} · ${it.path}`;
    }
  };
  return (
    <div className="grid gap-2 rounded-md border border-line-faint p-3" data-free-space-plan>
      {plan.isPending ? (
        <span className="text-caption text-muted">{t('storage.reclaim.checking')}</span>
      ) : plan.isError ? (
        <span className="text-caption text-rose-300">{errorMessage(plan.error)}</span>
      ) : (
        <>
          <span className="text-caption text-muted">{items.length > 0 ? t('storage.reclaim.intro') : t('storage.reclaim.nothing')}</span>
          {reclaimKinds.map((kind) => {
            const group = items.filter((it) => it.kind === kind);
            if (group.length === 0) return null;
            const bytes = group.reduce((n, it) => n + it.bytes, 0);
            return (
              <details key={kind} className="grid gap-1" data-reclaim-kind={kind}>
                <summary className="flex cursor-pointer items-center justify-between gap-3 text-ui text-secondary">
                  <span className="min-w-0 truncate font-medium">
                    {title(kind)} ({group.length})
                  </span>
                  {kind !== 'snapshot' && <span className="w-20 shrink-0 text-right font-mono tabular-nums text-tertiary">{humanBytes(bytes)}</span>}
                </summary>
                <span className="text-caption text-muted">{hint(kind)}</span>
                <div className="mt-1 grid gap-0.5 border-l border-line-faint pl-2.5">
                  {group.map((it) => (
                    <div key={it.id} className="flex items-center justify-between gap-3 text-caption text-muted">
                      <span className="min-w-0 truncate">{itemLabel(it)}</span>
                      {kind !== 'snapshot' && <span className="shrink-0 font-mono tabular-nums text-faint">{humanBytes(it.bytes)}</span>}
                    </div>
                  ))}
                </div>
              </details>
            );
          })}
          {(plan.data?.kept?.length ?? 0) > 0 && (
            <span className="text-caption text-muted" data-reclaim-kept title={plan.data?.kept?.map((k) => k.path).join('\n')}>
              {t('storage.reclaim.kept', { count: plan.data?.kept?.length ?? 0 })}
            </span>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" size="sm" onClick={onClose} disabled={reclaim.isPending}>
              {t('storage.reclaim.cancel')}
            </Button>
            {items.length > 0 && (
              <Button variant="destructive" size="sm" data-free-space-confirm disabled={reclaim.isPending} onClick={() => reclaim.mutate()}>
                {reclaim.isPending ? t('storage.reclaim.deleting') : t('storage.reclaim.confirm', { count: items.length, bytes: humanBytes(plan.data?.bytes ?? 0) })}
              </Button>
            )}
          </div>
        </>
      )}
    </div>
  );
}
