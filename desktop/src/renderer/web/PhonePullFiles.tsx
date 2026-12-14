// A pull request's files on the phone's web app (#/pr/<project>/<number>/files):
// what it changes, file by file with its +/- counts, and each file's diff a
// tap away, in the desktop's diff (PullDiff, components/PullRequestModal),
// read only, so what the phone merges isn't merged blind. The daemon lets a
// phone read a pull request's files and diffs, which come from GitHub, and
// nothing else of it (lanReads in internal/daemon/lan.go). A wide line
// scrolls sideways inside its diff, never the page.
import { useQuery } from '@tanstack/react-query';
import { ChevronRight, LoaderCircle } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { kindLabels, PullDiff, statusLabels } from '../components/PullRequestModal';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { fileKind } from '../lib/pulls';
import { cn, errorMessage } from '../lib/utils';

export function PhonePullFilesScreen({ project, number, header }: { project: string; number: number; header: (title: string, subtitle: string) => ReactNode }) {
  const t = useT();
  // The pull request's title and head, from the list the phone came from.
  const pulls = useQuery({ queryKey: ['projectPullRequests', project], queryFn: () => api.projectPullRequests(project) });
  const pr = pulls.data?.pullRequests.find((p) => p.number === number);
  const ready = pulls.isSuccess || pulls.isError;
  const files = usePullFiles(project, number, pr?.headSha ?? '', ready);
  return (
    <>
      {header(pr?.title ?? t('web.phone.openPull', { number }), filesSubtitle(t, number, files.data))}
      <PullFileList project={project} number={number} headSha={pr?.headSha ?? ''} files={files} ready={ready} />
    </>
  );
}

// PhonePullFiles is the same list in the review's Changes (lib/phoneReview.ts),
// its count and +/- on top, as the screen's header has them.
export function PhonePullFiles({ project, pr }: { project: string; pr: T.PullRequest }) {
  const t = useT();
  const files = usePullFiles(project, pr.number, pr.headSha ?? '', true);
  return (
    <>
      <p className="border-b border-line-faint px-5 py-2 font-mono text-caption tabular-nums text-subtle" data-review-phone-files={pr.number}>
        {filesSubtitle(t, pr.number, files.data)}
      </p>
      <PullFileList project={project} number={pr.number} headSha={pr.headSha ?? ''} files={files} ready />
    </>
  );
}

// The files and each diff belong to a head: keyed on its SHA, and fetched
// only once the list has answered (ready), so a new head never shows the old
// patch.
function usePullFiles(project: string, number: number, headSha: string, ready: boolean) {
  return useQuery({ queryKey: ['pullFiles', project, number, headSha], queryFn: () => api.pullRequestFiles(project, number), staleTime: 30_000, enabled: ready });
}

function filesSubtitle(t: ReturnType<typeof useT>, number: number, data: T.PullRequestFiles | undefined): string {
  if (!data) return `#${number}`;
  const list = data.files ?? [];
  const additions = list.reduce((n, f) => n + f.additions, 0);
  const deletions = list.reduce((n, f) => n + f.deletions, 0);
  return `#${number} · ${t('pulls.detail.files', { count: list.length })} · +${additions} −${deletions}`;
}

function PullFileList({ project, number, headSha, files, ready }: { project: string; number: number; headSha: string; files: ReturnType<typeof usePullFiles>; ready: boolean }) {
  const t = useT();
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const list = files.data?.files ?? [];
  const toggle = (path: string) =>
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(path)) next.add(path);
      return next;
    });
  return (
    <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-3 py-3" data-phone-pull-files={number}>
      {(files.isPending || !ready) && (
        <p className="flex items-center gap-2 px-2 text-sm text-subtle">
          <LoaderCircle className="size-4 animate-spin" />
          {t('common.loading')}
        </p>
      )}
      {files.error && <p className="px-2 text-sm text-rose-300">{t('pulls.detail.filesFailed', { error: errorMessage(files.error) })}</p>}
      {files.data?.truncated && <p className="mb-2 px-2 text-caption text-subtle">{t('pulls.detail.filesTruncated', { count: list.length })}</p>}
      <ul className="flex min-w-0 flex-col gap-2">
        {list.map((file) => (
          <li key={file.path} className="min-w-0">
            <PhonePullFile key={headSha} project={project} pr={{ number, headSha }} file={file} open={open.has(file.path)} onToggle={() => toggle(file.path)} />
          </li>
        ))}
      </ul>
    </div>
  );
}

// PhonePullFile is a file's row, its name first (a phone's width cuts a long
// path from the end, which would lose it), and its diff once tapped open.
function PhonePullFile({
  project,
  pr,
  file,
  open,
  onToggle,
}: {
  project: string;
  pr: Pick<T.PullRequest, 'number' | 'headSha'>;
  file: T.PullFile;
  open: boolean;
  onToggle: () => void;
}) {
  const t = useT();
  const slash = file.path.lastIndexOf('/');
  const name = file.path.slice(slash + 1);
  const dir = slash > 0 ? file.path.slice(0, slash) : '';
  const kind = fileKind(file);
  const notes = [statusLabels[file.status] && t(statusLabels[file.status]), kind !== 'code' && t(kindLabels[kind])].filter(Boolean).join(' · ');
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-line" data-phone-pull-file={file.path} data-open={open || undefined}>
      <button type="button" onClick={onToggle} aria-expanded={open} className="flex min-h-11 w-full min-w-0 items-center gap-2 px-3 py-2 text-left active:bg-surface-raised">
        <ChevronRight className={cn('size-4 shrink-0 text-subtle transition-transform', open && 'rotate-90')} />
        <span className="min-w-0 flex-1">
          <span className="block truncate font-mono text-ui text-title">{name}</span>
          {(dir || notes || file.previousPath) && (
            <span className="block truncate text-caption text-subtle">
              {[dir, notes, file.previousPath && t('pulls.detail.renamedFrom', { path: file.previousPath })].filter(Boolean).join(' · ')}
            </span>
          )}
        </span>
        <span className="shrink-0 font-mono text-caption tabular-nums">
          <span className="text-emerald-400">+{file.additions}</span> <span className="text-rose-400">−{file.deletions}</span>
        </span>
      </button>
      {open &&
        (file.hasDiff ? (
          <PullDiff project={project} pr={pr} path={file.path} enabled />
        ) : (
          <p className="border-t border-line-faint px-3 py-2 text-caption text-subtle">{t('pulls.detail.noDiff')}</p>
        ))}
    </div>
  );
}
