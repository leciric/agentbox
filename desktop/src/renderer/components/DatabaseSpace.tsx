import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { toast } from 'sonner';
import { api, ApiError } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage, humanBytes } from '../lib/utils';
import { Button } from './ui/button';
import { SettingRow } from './ui/settings';

// DatabaseSpace is Settings → Storage and machine's row for AgentBox's own
// database: its size, how far compressing past agents' tool calls has got,
// and Reclaim space, which rebuilds it (internal/state/reclaim.go). Nothing
// is saved while that runs, so it starts only after saying so, and not at all
// without the disk space it needs.
export function DatabaseSpace() {
  const t = useT();
  const queryClient = useQueryClient();
  const [asking, setAsking] = useState(false);
  const space = useQuery({
    queryKey: ['databaseSpace'],
    queryFn: api.databaseSpace,
    refetchOnMount: 'always',
    refetchInterval: (q) => (q.state.data?.reclaiming ? 2000 : false),
  });
  const reclaim = useMutation({
    mutationFn: api.reclaimDatabase,
    onSuccess: (res) => toast.success(t('storage.database.done', { before: humanBytes(res.before), after: humanBytes(res.after) })),
    onError: (err) => {
      // The app stopped waiting; the daemon goes on, and the row says so.
      if (!(err instanceof ApiError && err.status === 504)) toast.error(errorMessage(err));
    },
    onSettled: () => {
      setAsking(false);
      void queryClient.invalidateQueries({ queryKey: ['databaseSpace'] });
      void queryClient.invalidateQueries({ queryKey: ['diskUsage'] });
    },
  });
  const db = space.data;
  const running = reclaim.isPending || !!db?.reclaiming;
  const room = !db || db.available >= db.needed;
  return (
    <SettingRow
      label={t('settings.entry.database-space.label')}
      description={t('storage.database.description')}
      control={
        <Button variant="outline" size="sm" data-reclaim-database disabled={!db || running || asking} onClick={() => setAsking(true)}>
          {running ? t('storage.database.reclaiming') : t('storage.database.reclaim')}
        </Button>
      }
    >
      <div className="grid max-w-xl gap-2 text-caption text-muted" data-database-space>
        {space.isPending ? (
          <span>{t('storage.measuring')}</span>
        ) : space.isError ? (
          <span className="text-rose-300">{errorMessage(space.error)}</span>
        ) : (
          <>
            <span className="tabular-nums">
              {t('storage.database.size', { bytes: humanBytes(space.data.bytes) })}
              {space.data.free >= 1024 ** 2 && ` ${t('storage.database.free', { free: humanBytes(space.data.free) })}`}
            </span>
            {space.data.compressed + space.data.toCompress > 0 && (
              <span className="tabular-nums">{t('storage.database.compressed', { done: space.data.compressed, total: space.data.compressed + space.data.toCompress })}</span>
            )}
          </>
        )}
        {running && <span role="status">{t('storage.database.running')}</span>}
        {asking && db && !running && (
          <div className="grid gap-2 rounded-md border border-line-faint p-3" data-reclaim-database-ask>
            <span>{t('storage.database.warning')}</span>
            <span className={room ? undefined : 'text-rose-300'}>
              {t(room ? 'storage.database.room' : 'storage.database.noRoom', { needed: humanBytes(db.needed), available: humanBytes(db.available) })}
            </span>
            {db.compressed > 0 && <span>{t('storage.database.gaps')}</span>}
            {db.toCompress > 0 && <span>{t('storage.database.early')}</span>}
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" size="sm" onClick={() => setAsking(false)}>
                {t('storage.reclaim.cancel')}
              </Button>
              <Button size="sm" data-reclaim-database-confirm disabled={!room} onClick={() => reclaim.mutate()}>
                {t('storage.database.confirm')}
              </Button>
            </div>
          </div>
        )}
      </div>
    </SettingRow>
  );
}
