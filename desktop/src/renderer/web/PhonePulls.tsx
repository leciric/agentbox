// A project's open pull requests on the phone, its PRs tab, and an agent's
// own, its PR tab. Any phone reads them; merging one takes the "merge" scope
// (turned on in the app on the computer) and confirming it here: the daemon
// refuses a phone's merge that doesn't say so.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, FileDiff, GitFork } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import { LastRead } from '../components/LastRead';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { prChecksText } from '../lib/agentStatus';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import type { Nav } from './nav';
import { PhonePullFiles } from './PhonePullFiles';

// useOpenPulls is a project's open pull requests.
export function useOpenPulls(project: string, enabled: boolean) {
  const pulls = useQuery({ queryKey: ['projectPullRequests', project], queryFn: () => api.projectPullRequests(project), enabled });
  return { ...pulls, open: (pulls.data?.pullRequests ?? []).filter((pr) => pr.state === 'open') };
}

export const checksTone = (checks: string) => (checks === 'failing' ? 'text-rose-300' : checks === 'passing' ? 'text-emerald-300' : 'text-subtle');

// useMerge is merging one of a project's pull requests: ask opens the dialog
// that confirms it, which the screen draws.
function useMerge(project: string) {
  const t = useT();
  const queryClient = useQueryClient();
  const pulls = useOpenPulls(project, true);
  const [merging, setMerging] = useState<T.PullRequest | null>(null);
  const method = pulls.data?.mergeMethods?.[0] ?? 'merge';
  // The dialog closes and the row leaves the moment the merge is confirmed;
  // if GitHub refuses, the row comes back and a toast says why.
  const key = ['projectPullRequests', project];
  const withState = (number: number, state: string) =>
    queryClient.setQueryData<T.ProjectPullRequests>(key, (d) => d && { ...d, pullRequests: d.pullRequests.map((p) => (p.number === number ? { ...p, state } : p)) });
  const merge = useMutation({
    mutationFn: ({ number, headSha }: { number: number; headSha?: string }) => api.mergePullRequest(project, number, method, true, headSha),
    onMutate: async ({ number }) => {
      await queryClient.cancelQueries({ queryKey: key });
      withState(number, 'merged');
    },
    onSuccess: (_pr, { number }) => toast.success(t('web.phone.merged', { number })),
    onError: (err, { number }) => {
      withState(number, 'open');
      toast.error(t('memory.pulls.mergeFailed', { error: errorMessage(err) }));
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: key });
      void queryClient.invalidateQueries({ queryKey: ['fleet', project] });
    },
  });
  const dialog = (
    <ConfirmDialog
      open={merging !== null}
      onOpenChange={(o) => !o && setMerging(null)}
      title={merging ? t('web.phone.mergeTitle', { number: merging.number, base: merging.baseBranch || '—' }) : ''}
      description={
        merging && (
          <>
            {merging.title}
            {(merging.checks === 'failing' || merging.checks === 'pending') && (
              <span className={cn('mt-2 block font-medium', merging.checks === 'failing' ? 'text-rose-300' : 'text-amber-300')} data-phone-merge-warning={merging.checks}>
                {t(merging.checks === 'failing' ? 'web.phone.mergeFailing' : 'web.phone.mergePending')}
              </span>
            )}
          </>
        )
      }
      confirmLabel={t('web.phone.merge')}
      confirmDisabled={!pulls.data || pulls.data.stale}
      destructive
      onConfirm={async () => {
        if (merging && pulls.data && !pulls.data.stale) merge.mutate({ number: merging.number, headSha: merging.headSha });
      }}
    />
  );
  return { pulls, ask: setMerging, dialog };
}

function MergeButton({ pr, stale, onClick }: { pr: T.PullRequest; stale?: boolean; onClick: () => void }) {
  const t = useT();
  return (
    <button type="button" disabled={pr.draft || stale} title={stale ? t('review.mergeBlocked.stale') : undefined} onClick={onClick} className="min-h-11 shrink-0 rounded-full bg-brand-500/20 px-4 text-body font-medium text-brand-200 active:bg-brand-500/30 disabled:opacity-40" data-phone-merge>
      {t('web.phone.merge')}
    </button>
  );
}

// PullDetails is a pull request's title, and its number, base, checks and agent,
// and that it is from a fork the user hasn't allowed.
function PullDetails({ pr, agent }: { pr: T.PullRequest; agent?: boolean }) {
  const t = useT();
  return (
    <>
      <p className="line-clamp-2 break-words text-body font-medium text-primary">{pr.title}</p>
      <p className="flex min-w-0 items-center gap-1 text-caption text-subtle">
        <span className="truncate">
          #{pr.number}
          {pr.baseBranch && ` → ${pr.baseBranch}`}
          {pr.state === 'merged' ? (
            <span className="text-violet-300"> · {t('v2.card.prMerged')}</span>
          ) : pr.state === 'closed' ? (
            ` · ${t('v2.card.prClosed')}`
          ) : (
            pr.checks && (
              <>
                {' · '}
                <span className={checksTone(pr.checks)}>{prChecksText(pr.checks)}</span>
              </>
            )
          )}
          {pr.draft && ` · ${t('web.phone.draft')}`}
          {agent && pr.agent && ` · ${pr.agent}`}
        </span>
        {agent && pr.agent && <ChevronRight className="size-3.5 shrink-0 text-faint" />}
      </p>
      {/* A stranger's, which only the desktop app allows. */}
      {pr.state === 'open' && pr.from?.trust === T.ForkUntrusted && (
        <p className="flex items-center gap-1 text-caption font-medium text-amber-300" data-phone-pull-fork>
          <GitFork className="size-3.5 shrink-0" />
          {t('pulls.fork.untrusted')}
        </p>
      )}
    </>
  );
}

export function ProjectPulls({ project, highlight, merge, onOpen }: { project: string; highlight?: number; merge: boolean; onOpen: Nav['open'] }) {
  const t = useT();
  const { pulls, ask, dialog } = useMerge(project);
  const open = pulls.open;
  // A pull request pointed out (#/pr/<project>/<number>), in view once the
  // list is.
  const loaded = !!pulls.data;
  useEffect(() => {
    if (loaded && highlight) document.querySelector(`[data-phone-pull="${highlight}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [loaded, highlight]);
  return (
    <>
      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3" data-phone-pulls>
        {pulls.isPending && <p className="px-2 text-sm text-subtle">{t('common.loading')}</p>}
        {pulls.error && <p className="px-2 text-sm text-rose-300">{errorMessage(pulls.error)}</p>}
        <LastRead of={pulls.data} source="GitHub" className="mb-2" />
        {pulls.data && open.length === 0 && <p className="px-2 text-sm text-subtle">{t('web.phone.noPulls')}</p>}
        <ul className="grid gap-2">
          {open.map((pr) => (
            <li
              key={pr.number}
              className={cn('flex min-w-0 items-center gap-2 rounded-2xl border border-line py-1.5 pl-1.5 pr-3', pr.number === highlight && 'border-brand-400/60 bg-brand-500/10')}
              data-phone-pull={pr.number}
            >
              {/* The pull request's agent, a tap away: what it did, and what
                  it says about it, before merging. */}
              {pr.agent ? (
                <button
                  type="button"
                  className="min-w-0 flex-1 rounded-xl px-1.5 py-1 text-left active:bg-surface-raised"
                  aria-label={t('web.phone.openAgent', { agent: pr.agent })}
                  onClick={() => onOpen({ kind: 'agent', ref: `${project}/${pr.agent}` })}
                  data-phone-pull-agent
                >
                  <PullDetails pr={pr} agent />
                </button>
              ) : (
                <div className="min-w-0 flex-1 px-1.5 py-1">
                  <PullDetails pr={pr} />
                </div>
              )}
              {/* What it changes, file by file, before merging it. */}
              <button
                type="button"
                aria-label={t('web.phone.pullChanges', { number: pr.number })}
                onClick={() => onOpen({ kind: 'pullFiles', project, pr: pr.number })}
                className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised"
                data-phone-pull-changes={pr.number}
              >
                <FileDiff className="size-5" />
              </button>
              {merge && <MergeButton pr={pr} stale={pulls.data?.stale} onClick={() => ask(pr)} />}
            </li>
          ))}
        </ul>
      </div>
      {dialog}
    </>
  );
}

// AgentPull is an agent's own pull request: what it is, Merge while it is
// open, and what it changes on GitHub.
export function AgentPull({ project, pr: known, merge }: { project: string; pr: T.PullRequest; merge: boolean }) {
  const { pulls, ask, dialog } = useMerge(project);
  // The project's list has it as it is now, and its head, which a merge names.
  const pr = pulls.data?.pullRequests.find((p) => p.number === known.number) ?? known;
  return (
    <>
      <div className="flex min-w-0 items-center gap-3 border-b border-line-faint px-4 py-2.5" data-phone-agent-pull={pr.number}>
        <div className="min-w-0 flex-1">
          <PullDetails pr={pr} />
        </div>
        {merge && pr.state === 'open' && <MergeButton pr={pr} stale={!pulls.data || pulls.data.stale} onClick={() => ask(pr)} />}
      </div>
      <LastRead of={pulls.data} source="GitHub" className="mx-4 my-2" />
      <PhonePullFiles project={project} pr={pr} />
      {dialog}
    </>
  );
}
