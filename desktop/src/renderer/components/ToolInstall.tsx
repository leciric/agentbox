import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleCheck, Download, LoaderCircle, RotateCcw } from 'lucide-react';
import { createContext, useCallback, useState, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { JobProgress } from './JobProgress';
import { Button } from './ui/button';
import { Notice } from './ui/card';

// JustInstalled is true below a ToolInstall once its install has just
// succeeded in this window: a sign-in under it starts by itself then, so
// installing goes straight on to signing in.
export const JustInstalled = createContext(false);

// ToolInstall offers to install an AI tool that AgentBox's machine doesn't have
// yet (the VM, or the WSL distro on Windows: never the user's own system),
// follows the install's log, and shows its error. Its children are the tool's
// sign-in, shown all along: a stored account doesn't need the tool installed.
export function ToolInstall({ tool, children }: { tool: string; children: ReactNode }) {
  const t = useT();
  const queryClient = useQueryClient();
  const installs = useQuery({
    queryKey: ['tool-installs'],
    queryFn: api.toolInstalls,
    // Quicker while any install runs, wherever it was started.
    refetchInterval: (query) => (query.state.data?.tools.some((r) => r.job) ? 2_000 : 15_000),
  });
  const row = installs.data?.tools.find((r) => r.tool === tool);
  const [job, setJob] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<'succeeded' | 'failed' | null>(null);
  const start = useMutation({
    mutationFn: () => api.installTool(tool),
    onSuccess: (started) => {
      setOutcome(null);
      setJob(started.id);
    },
  });
  // An install started elsewhere (another window, the doctor) is followed too.
  const following = job ?? row?.job ?? null;
  const onDone = useCallback(
    (done: T.Job) => {
      setJob(done.id);
      setOutcome(done.status === 'succeeded' ? 'succeeded' : 'failed');
      for (const key of ['tool-installs', 'setup', 'chatRunners', 'doctor']) {
        void queryClient.invalidateQueries({ queryKey: [key] });
      }
    },
    [queryClient],
  );

  const name = row?.name ?? tool;
  const running = start.isPending || (following !== null && outcome === null);
  const show = row !== undefined && (!row.installed || following !== null || outcome !== null);

  return (
    <div className="grid gap-3">
      {show && (
        <div
          className="grid gap-3 rounded-xl border border-line bg-surface-faint p-3.5"
          data-tool-install={tool}
          data-status={outcome ?? (running ? 'running' : 'missing')}
        >
          {outcome === 'succeeded' ? (
            <p className="flex items-center gap-2 text-ui text-secondary">
              <CircleCheck className="size-4 text-emerald-400" />
              {t('settings.toolInstall.installed', { name })}
            </p>
          ) : (
            <>
              <div className="grid gap-1">
                <p className="text-ui font-medium text-title">{t('settings.toolInstall.missing', { name })}</p>
                <p className="text-ui text-muted">{t('settings.toolInstall.body', { name })}</p>
              </div>
              <div>
                <Button variant="primary" disabled={running} onClick={() => start.mutate()}>
                  {running ? (
                    <LoaderCircle className="animate-spin" />
                  ) : outcome === 'failed' ? (
                    <RotateCcw />
                  ) : (
                    <Download />
                  )}
                  {running
                    ? t('settings.toolInstall.installing', { name })
                    : outcome === 'failed'
                      ? t('settings.toolInstall.retry')
                      : t('settings.toolInstall.install', { name })}
                </Button>
              </div>
              {outcome === 'failed' && <Notice>{t('settings.toolInstall.failed', { name })}</Notice>}
            </>
          )}
          {following && outcome !== 'succeeded' && (
            <JobProgress key={following} jobId={following} header={false} logClassName="h-40" onDone={onDone} />
          )}
          {start.error && <Notice>{errorMessage(start.error)}</Notice>}
        </div>
      )}
      <JustInstalled.Provider value={outcome === 'succeeded'}>{children}</JustInstalled.Provider>
    </div>
  );
}
