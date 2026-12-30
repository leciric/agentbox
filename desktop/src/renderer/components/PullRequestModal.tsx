import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import {
  ChevronRight,
  CircleCheck,
  CircleDashed,
  CircleMinus,
  CircleX,
  ExternalLink,
  FileDiff,
  FileText,
  Folder,
  FolderOpen,
  FolderTree,
  List,
  GitMerge,
  GitPullRequest,
  LoaderCircle,
  User,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type Dispatch, type ReactNode, type SetStateAction } from 'react';
import * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import {
  fileKind,
  fileTree,
  firstToReview,
  initiallyOpen,
  isGitHubImage,
  labelHex,
  languageOfPath,
  nextToLoad,
  parsePatch,
  treeOrder,
  withEdits,
  type FileKind,
  type LabelEdit,
  type TreeNode,
} from '../lib/pulls';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { LastRead } from './LastRead';
import { DiffTable, useHighlighted } from './DiffTable';
import { ForkTrust } from './ForkPull';
import { LabelRemoveButton } from './LabelRemoveButton';
import { Markdown } from './chat/Markdown';
import { Badge, type BadgeVariant } from './ui/badge';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Dialog, DialogContent, DialogTitle, fullWhenNarrow } from './ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './ui/tabs';

const stateLabels: Record<string, MessageKey> = { open: 'memory.pulls.state.open', merged: 'memory.pulls.state.merged', closed: 'memory.pulls.state.closed' };
export const stateVariants: Record<string, BadgeVariant> = { open: 'info', merged: 'success', closed: 'default' };
const checksLabels: Record<string, MessageKey> = {
  passing: 'memory.pulls.checks.passing',
  failing: 'memory.pulls.checks.failing',
  pending: 'memory.pulls.checks.pending',
};
export const checksVariants: Record<string, BadgeVariant> = { passing: 'success', failing: 'danger', pending: 'warning' };
export const statusLabels: Record<string, MessageKey> = {
  added: 'pulls.detail.status.added',
  removed: 'pulls.detail.status.removed',
  renamed: 'pulls.detail.status.renamed',
  copied: 'pulls.detail.status.copied',
};
export const kindLabels: Record<Exclude<FileKind, 'code'>, MessageKey> = {
  generated: 'pulls.detail.kind.generated',
  lockfile: 'pulls.detail.kind.lockfile',
  golden: 'pulls.detail.kind.golden',
  binary: 'pulls.detail.kind.binary',
  large: 'pulls.detail.kind.large',
  renamed: 'pulls.detail.kind.renamed',
};

// The view's two reads, kept as long as the daemon keeps them
// (pullDetailTTL): what was read when the pointer reached the row is what the
// click shows, with nothing read again.
const pullStale = 30_000;
export const pullDetailQuery = (project: string, number: number) => ({
  queryKey: ['pull', project, number],
  queryFn: () => api.pullRequestDetail(project, number),
  staleTime: pullStale,
  // Merge waits for GitHub to answer again (lastRetry, lastreads.go).
  refetchInterval: (query: { state: { data?: T.PullRequestDetail } }) => (query.state.data?.stale ? 30_000 : false),
});
const pullFilesQuery = (project: string, number: number) => ({
  queryKey: ['pullFiles', project, number],
  queryFn: () => api.pullRequestFiles(project, number),
  staleTime: pullStale,
});

// prefetchPull starts both reads of a pull request the user is about to open,
// side by side.
export function prefetchPull(queryClient: QueryClient, project: string, number: number) {
  void queryClient.prefetchQuery(pullDetailQuery(project, number));
  void queryClient.prefetchQuery(pullFilesQuery(project, number));
}

// usePrefetchPull is prefetchPull for a row: on focus at once, on hover once
// the pointer has stayed a moment, so sweeping across the list reads nothing.
export function usePrefetchPull(project: string) {
  const queryClient = useQueryClient();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  return useCallback(
    (number: number) => ({
      onFocus: () => prefetchPull(queryClient, project, number),
      onMouseEnter: () => {
        clearTimeout(timer.current);
        timer.current = setTimeout(() => prefetchPull(queryClient, project, number), 120);
      },
      onMouseLeave: () => clearTimeout(timer.current),
    }),
    [queryClient, project],
  );
}

// PullRequestModal is one pull request, read so the user never has to open
// GitHub for it: what it is, who opened it and where it merges, its checks
// and labels, its description as GitHub renders it — pictures included, read
// through the daemon with the project's account — and, on a tab of their own,
// its files. Those are read beside the description, and shown as a tree
// to review one file at a time, or as one list of every diff, loaded one after
// another. Its actions are the row's: merge, and GitHub itself for
// anything else.
export function PullRequestModal({
  project,
  pr,
  onClose,
  canMerge,
  mergeBlocked,
  mergeRunning,
  mergeError,
  onMerge,
  edits,
  onToggleLabel,
  onOpenAgent,
}: {
  project: string;
  pr: T.PullRequest | null;
  onClose: () => void;
  canMerge: boolean;
  mergeBlocked?: string;
  mergeRunning: boolean;
  mergeError?: string;
  onMerge: () => void;
  edits: readonly LabelEdit[];
  onToggleLabel: (label: T.Label, on: boolean) => void;
  onOpenAgent?: () => void;
}) {
  return (
    <Dialog open={pr !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className={cn('flex h-[88vh] max-w-6xl flex-col gap-0 overflow-hidden p-0', fullWhenNarrow)} data-pull-detail={pr?.number}>
        {pr && (
          <PullRequestView
            project={project}
            pr={pr}
            canMerge={canMerge}
            mergeBlocked={mergeBlocked}
            mergeRunning={mergeRunning}
            mergeError={mergeError}
            onMerge={onMerge}
            edits={edits}
            onToggleLabel={onToggleLabel}
            onOpenAgent={onOpenAgent}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

// MergeBlocked is why Merge is greyed out, beside it, as the review's footer says it.
export function MergeBlocked({ reason }: { reason: string }) {
  return (
    <span className="min-w-0 truncate text-caption text-amber-200 [:root[data-appearance=light]_&]:text-amber-700" title={reason} data-merge-blocked>
      {reason}
    </span>
  );
}

// PullRequestView is what the modal shows, also used on its own: as the last
// slide of "Ready to review" (inline, inside a dialog that has its own title).
export function PullRequestView({
  project,
  pr: listed,
  canMerge,
  mergeBlocked,
  mergeRunning,
  mergeError,
  onMerge,
  edits,
  onToggleLabel,
  onOpenAgent,
  inline = false,
  bare = false,
  view,
}: {
  inline?: boolean;
  // view, set, picks the description or the files from outside, as the
  // review's own tabs do, and leaves this view's tabs out.
  view?: 'description' | 'files';
  // bare leaves the footer out, for the review, whose bar below the slide
  // has Merge and Open on GitHub (ReviewCarousel).
  bare?: boolean;
  project: string;
  pr: T.PullRequest;
  canMerge: boolean;
  mergeBlocked?: string;
  mergeRunning: boolean;
  mergeError?: string;
  onMerge: () => void;
  edits: readonly LabelEdit[];
  onToggleLabel: (label: T.Label, on: boolean) => void;
  onOpenAgent?: () => void;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const detail = useQuery(pullDetailQuery(project, listed.number));
  // The files are read beside the description rather than once their tab
  // opens, so the tab has them when it does.
  useEffect(() => prefetchPull(queryClient, project, listed.number), [queryClient, project, listed.number]);
  const [picked, setTab] = useState<'description' | 'files'>('description');
  const tab = view ?? picked;
  // Where the review is outlives the Files tab, which unmounts whenever the
  // Description tab is shown.
  const [files, setFiles] = useState<FilesState>(() => ({ open: null, loaded: new Set(), folded: new Set() }));
  // What the list had shows at once; what's read fresh replaces it.
  const pr: T.PullRequest = detail.data ?? listed;
  // Nor is one merged by a description and checks read a while ago.
  const blocked = mergeBlocked ?? (detail.data?.stale ? t('review.mergeBlocked.stale') : undefined);
  const imageSrc = useCallback((src: string) => (isGitHubImage(src) ? api.pullImageUrl(project, src) : undefined), [project]);
  const into = pr.state === 'merged' ? 'pulls.detail.intoMerged' : pr.state === 'closed' ? 'pulls.detail.intoClosed' : 'pulls.detail.into';

  return (
    <>
      <Tabs value={tab} onValueChange={(v) => setTab(v as typeof tab)} className="flex min-h-0 flex-1 flex-col">
        {/* The review's Changes tab is the files alone. */}
        <header className={cn('grid gap-2 border-b border-line-faint px-6 pb-3 pt-5', !inline && 'pr-14', bare && view === 'files' && 'hidden')}>
          {/* In the review the top of the modal says all this (PrState in ReadyToReview). */}
          {!bare && (
            <>
            {/* Inline, the dialog around it already has a title. */}
            {(() => {
              const Title = inline ? 'h2' : DialogTitle;
              return (
                <Title className="flex min-w-0 items-start gap-2 text-[17px] font-semibold leading-snug tracking-tight text-title">
                  <GitPullRequest className="mt-1 size-4 shrink-0 text-subtle" />
                  <span className="min-w-0 break-words">
                    {pr.title} <span className="font-normal text-subtle">#{pr.number}</span>
                  </span>
                </Title>
              );
            })()}
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-caption text-muted">
              {pr.draft ? (
                <Badge>{t('memory.pulls.draft')}</Badge>
              ) : (
                <Badge variant={stateVariants[pr.state] ?? 'default'}>{stateLabels[pr.state] ? t(stateLabels[pr.state]) : pr.state}</Badge>
              )}
              <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                {t.rich(into, {
                  author: (
                    <span className="inline-flex items-center gap-1.5 font-medium text-secondary">
                      {pr.authorAvatar ? <img src={pr.authorAvatar} alt="" className="size-4 rounded-full" /> : <User className="size-3.5" />}
                      {pr.author || '?'}
                    </span>
                  ),
                  head: <code className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-micro text-tertiary">{pr.headBranch}</code>,
                  base: <code className="rounded bg-surface-raised px-1.5 py-0.5 font-mono text-micro text-tertiary">{pr.baseBranch}</code>,
                })}
              </span>
              {pr.updatedAt && <span className="text-faint">· {timeAgo(pr.updatedAt)}</span>}
              {onOpenAgent && (
                <button type="button" onClick={onOpenAgent} className="font-medium text-brand-300 hover:underline">
                  {t('memory.pulls.agentOf', { name: pr.agent ?? listed.agent ?? '' })}
                </button>
              )}
            </div>
            </>
          )}
          <div className="flex flex-wrap items-center gap-1.5">
            {!bare && pr.checks && (
              <Badge variant={checksVariants[pr.checks] ?? 'default'}>
                {t('memory.pulls.checks', { state: checksLabels[pr.checks] ? t(checksLabels[pr.checks]) : pr.checks })}
              </Badge>
            )}
            {!bare && listed.conflict && <Badge variant="danger">{t('memory.pulls.conflicts')}</Badge>}
            {listed.review === 'changes_requested' && <Badge variant="warning">{t('memory.pulls.changesRequested')}</Badge>}
            {withEdits(detail.data?.labels, pr.number, edits).map((label) => (
              <LabelChip key={label.name} label={label} onRemove={() => onToggleLabel(label, false)} />
            ))}
          </div>
          <LastRead of={detail.data} source="GitHub" />
          {!bare && <ForkTrust project={project} pr={pr} />}
          <TabsList className={cn('mt-1 justify-self-start', view && 'hidden')}>
            <TabsTrigger value="description">{t('pulls.detail.tab.description')}</TabsTrigger>
            <TabsTrigger value="files" data-pull-files-tab>
              <FileDiff />
              {t('pulls.detail.tab.files')}
              {detail.data && <span className="rounded-full bg-surface-raised px-1.5 text-micro text-subtle">{detail.data.changedFiles}</span>}
            </TabsTrigger>
          </TabsList>
        </header>

        <TabsContent value="description" className="overflow-y-auto px-6 py-5" data-pull-body>
          <div className="mx-auto max-w-4xl">
            {detail.error && <Notice className="mb-4">{t('pulls.detail.unavailable', { error: errorMessage(detail.error) })}</Notice>}
            {detail.data ? (
              detail.data.body.trim() ? (
                <Markdown text={detail.data.body} imageSrc={imageSrc} className="text-[13.5px]" />
              ) : (
                <p className="text-ui italic text-subtle">{t('pulls.detail.noDescription')}</p>
              )
            ) : (
              !detail.error && <p className="text-ui text-subtle">{t('common.loading')}</p>
            )}

            {detail.data && detail.data.checkRuns.length > 0 && <Checks runs={detail.data.checkRuns} />}
          </div>
        </TabsContent>

        {/* Radix mounts a tab's content only while it's shown, so the files are
          first read when this tab is first opened. */}
        <TabsContent value="files" className="flex flex-col">
          <Files project={project} pr={pr} state={files} setState={setFiles} />
        </TabsContent>
      </Tabs>

      {!bare && (
        <footer className="flex flex-wrap items-center gap-2 border-t border-line-faint px-6 py-3">
          {mergeError && <Notice className="w-full">{t('memory.pulls.mergeFailed', { error: mergeError })}</Notice>}
          <Button variant="ghost" size="sm" className="ml-auto" onClick={() => void window.agentbox.openExternal(pr.url)}>
            <ExternalLink className="size-3.5" />
            {t('pulls.detail.openOnGitHub')}
          </Button>
          {canMerge && (
            <>
              {blocked && <MergeBlocked reason={blocked} />}
              <Button size="sm" disabled={mergeRunning || !!blocked} title={blocked} onClick={onMerge} data-merge-running={mergeRunning || undefined}>
                {mergeRunning ? <LoaderCircle className="size-3.5 animate-spin" /> : <GitMerge className="size-3.5" />}
                {t('memory.pulls.merge')}
              </Button>
            </>
          )}
        </footer>
      )}
    </>
  );
}

// LabelChip is a label in its GitHub colour, as a dot, so it reads in either
// theme.
function LabelChip({ label, onRemove }: { label: T.Label; onRemove: () => void }) {
  return (
    <span
      title={label.description || undefined}
      className="group inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-micro font-medium text-secondary bg-surface-raised"
      data-pull-label={label.name}
    >
      <span className="size-2 rounded-full" style={{ backgroundColor: labelHex(label.color) }} />
      {label.name}
      <LabelRemoveButton name={label.name} onRemove={onRemove} />
    </span>
  );
}

function checkState(run: T.PullCheck): { icon: ReactNode; label: MessageKey } {
  if (run.status !== 'completed') {
    return run.status === 'queued'
      ? { icon: <CircleDashed className="size-3.5 text-amber-400" />, label: 'pulls.detail.check.queued' }
      : { icon: <LoaderCircle className="size-3.5 animate-spin text-amber-400" />, label: 'pulls.detail.check.running' };
  }
  switch (run.conclusion) {
    case 'success':
      return { icon: <CircleCheck className="size-3.5 text-emerald-400" />, label: 'pulls.detail.check.success' };
    case 'failure':
      return { icon: <CircleX className="size-3.5 text-rose-400" />, label: 'pulls.detail.check.failure' };
    case 'timed_out':
      return { icon: <CircleX className="size-3.5 text-rose-400" />, label: 'pulls.detail.check.timedOut' };
    case 'cancelled':
      return { icon: <CircleX className="size-3.5 text-subtle" />, label: 'pulls.detail.check.cancelled' };
    case 'action_required':
      return { icon: <CircleX className="size-3.5 text-amber-400" />, label: 'pulls.detail.check.actionRequired' };
    case 'skipped':
      return { icon: <CircleMinus className="size-3.5 text-subtle" />, label: 'pulls.detail.check.skipped' };
    default:
      return { icon: <CircleMinus className="size-3.5 text-subtle" />, label: 'pulls.detail.check.neutral' };
  }
}

function Checks({ runs }: { runs: T.PullCheck[] }) {
  const t = useT();
  return (
    <section className="mt-6" data-pull-checks>
      <h3 className="mb-2 text-caption font-medium text-subtle">{t('pulls.detail.checks')}</h3>
      <ul className="overflow-hidden rounded-xl border border-line-faint">
        {runs.map((run, i) => {
          const state = checkState(run);
          return (
            <li key={`${run.name}-${i}`} className="flex min-w-0 items-center gap-2 border-b border-line-faint px-3 py-1.5 text-caption last:border-b-0">
              {state.icon}
              <span className="min-w-0 flex-1 truncate text-secondary">{run.name}</span>
              <span className="shrink-0 text-faint">{t(state.label)}</span>
              {run.url && (
                <button
                  type="button"
                  aria-label={t('pulls.detail.openOnGitHub')}
                  className="shrink-0 rounded p-0.5 text-faint hover:text-brand-300"
                  onClick={() => void window.agentbox.openExternal(run.url!)}
                >
                  <ExternalLink className="size-3.5" />
                </button>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

// FilesState is where a review of the files is: which are open in the list,
// which diffs have loaded, the one picked in the tree, and the tree's folded
// folders.
type FilesState = { open: ReadonlySet<string> | null; loaded: ReadonlySet<string>; selected?: string; folded: ReadonlySet<string> };

type FilesView = 'tree' | 'list';
const filesViewKey = 'agentbox.pulls.filesView';

// useFilesView is how the files are shown, kept across pull requests and
// restarts: a tree to pick a file from, as a review goes, unless the user
// chose the list of every diff.
function useFilesView(): [FilesView, (view: FilesView) => void] {
  const [view, set] = useState<FilesView>(() => (localStorage.getItem(filesViewKey) === 'list' ? 'list' : 'tree'));
  return [
    view,
    useCallback((next: FilesView) => {
      localStorage.setItem(filesViewKey, next);
      set(next);
    }, []),
  ];
}

const toggled = (set: ReadonlySet<string> | null, key: string) => {
  const next = new Set(set);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  return next;
};

function Files({ project, pr, state, setState }: { project: string; pr: T.PullRequest; state: FilesState; setState: Dispatch<SetStateAction<FilesState>> }) {
  const t = useT();
  const [view, setView] = useFilesView();
  const query = useQuery(pullFilesQuery(project, pr.number));
  const files = query.data;
  // The first few small files start open in the list, once they're known.
  useEffect(() => {
    if (files && state.open === null) setState((s) => ({ ...s, open: initiallyOpen(files.files) }));
  }, [files, state.open, setState]);
  const onLoaded = useCallback((path: string) => setState((s) => (s.loaded.has(path) ? s : { ...s, loaded: new Set(s.loaded).add(path) })), [setState]);

  const additions = files?.files.reduce((n, f) => n + f.additions, 0) ?? 0;
  const deletions = files?.files.reduce((n, f) => n + f.deletions, 0) ?? 0;
  return (
    <section className="flex min-h-0 flex-1 flex-col" data-pull-files data-view={view}>
      <div className="flex items-center gap-2 border-b border-line-faint px-6 py-2">
        <h3 className="flex items-center gap-2 text-caption font-medium text-subtle">
          {files ? t('pulls.detail.files', { count: files.files.length }) : !query.error && t('common.loading')}
          {files && (
            <span className="font-mono normal-case tracking-normal">
              <span className="text-emerald-400">+{additions}</span> <span className="text-rose-400">−{deletions}</span>
            </span>
          )}
        </h3>
        <div role="radiogroup" aria-label={t('pulls.detail.view')} className="ml-auto flex items-center gap-0.5 rounded-lg border border-line p-0.5">
          {(
            [
              ['tree', FolderTree, 'pulls.detail.view.tree'],
              ['list', List, 'pulls.detail.view.list'],
            ] as const
          ).map(([v, Icon, label]) => (
            <button
              key={v}
              type="button"
              role="radio"
              aria-checked={view === v}
              data-files-view={v}
              onClick={() => setView(v)}
              className={cn(
                'flex h-6 items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted transition-colors hover:text-primary',
                view === v && 'bg-surface-strong text-title',
              )}
            >
              <Icon className="size-3.5" />
              {t(label)}
            </button>
          ))}
        </div>
      </div>
      {query.error && <Notice className="mx-6 mt-3">{t('pulls.detail.filesFailed', { error: errorMessage(query.error) })}</Notice>}
      {files?.truncated && <p className="px-6 pt-2 text-caption text-subtle">{t('pulls.detail.filesTruncated', { count: files.files.length })}</p>}
      {files &&
        (view === 'tree' ? (
          <FilesTree project={project} pr={pr} files={files.files} state={state} setState={setState} onLoaded={onLoaded} />
        ) : (
          <FilesList project={project} pr={pr} files={files.files} state={state} setState={setState} onLoaded={onLoaded} />
        ))}
    </section>
  );
}

type FilesViewProps = {
  project: string;
  pr: T.PullRequest;
  files: T.PullFile[];
  state: FilesState;
  setState: Dispatch<SetStateAction<FilesState>>;
  onLoaded: (path: string) => void;
};

// FilesList is every file, one under the other, the open ones' diffs loading
// one at a time.
function FilesList({ project, pr, files, state, setState, onLoaded }: FilesViewProps) {
  const next = state.open ? nextToLoad(files, state.open, state.loaded) : undefined;
  return (
    // The scrolling and the grid are two boxes: a grid of a fixed height packs
    // its rows, which hide their overflow, down to nothing when they don't fit.
    <div className="min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <div className="grid gap-2">
        {files.map((f) => (
          <FileRow
            key={f.path}
            project={project}
            pr={pr}
            file={f}
            open={state.open?.has(f.path) ?? false}
            mayLoad={state.loaded.has(f.path) || f.path === next}
            onLoaded={onLoaded}
            onToggle={() => setState((s) => ({ ...s, open: toggled(s.open, f.path) }))}
          />
        ))}
      </div>
    </div>
  );
}

// FilesTree is the files as folders on the left, and the diff of the one
// picked on the right: a review goes file by file, and only that file's diff
// is read. The arrow keys move through the files.
function FilesTree({ project, pr, files, state, setState, onLoaded }: FilesViewProps) {
  const t = useT();
  const tree = fileTree(files);
  const order = treeOrder(tree);
  const selected = files.find((f) => f.path === state.selected) ?? firstToReview(files);
  const select = (path: string) => setState((s) => ({ ...s, selected: path }));
  const diffPane = useRef<HTMLDivElement>(null);
  // In braces: an effect's return is its cleanup, and Chromium's scrollTo
  // returns a promise now.
  useEffect(() => {
    diffPane.current?.scrollTo({ top: 0 });
  }, [selected?.path]);

  return (
    <div className="flex min-h-0 flex-1">
      <nav
        className="w-72 shrink-0 overflow-y-auto border-r border-line-faint py-2"
        data-pull-tree
        onKeyDown={(event) => {
          if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
          event.preventDefault();
          const i = order.findIndex((f) => f.path === selected?.path);
          const to = order[Math.min(order.length - 1, Math.max(0, i + (event.key === 'ArrowDown' ? 1 : -1)))];
          if (to) {
            select(to.path);
            event.currentTarget.querySelector<HTMLElement>(`[data-tree-file="${CSS.escape(to.path)}"]`)?.focus();
          }
        }}
      >
        <TreeLevel
          nodes={tree}
          depth={0}
          selected={selected?.path}
          folded={state.folded}
          onSelect={select}
          onFold={(path) => setState((s) => ({ ...s, folded: toggled(s.folded, path) }))}
        />
      </nav>
      <div ref={diffPane} className="min-w-0 flex-1 overflow-y-auto p-4">
        {selected ? (
          <SelectedFile key={selected.path} project={project} pr={pr} file={selected} onLoaded={onLoaded} />
        ) : (
          <p className="text-ui text-subtle">{t('pulls.detail.pickFile')}</p>
        )}
      </div>
    </div>
  );
}

const statusTints: Record<string, string> = { added: 'text-emerald-400', removed: 'text-rose-400', renamed: 'text-sky-400' };

function TreeLevel({
  nodes,
  depth,
  selected,
  folded,
  onSelect,
  onFold,
}: {
  nodes: TreeNode<T.PullFile>[];
  depth: number;
  selected?: string;
  folded: ReadonlySet<string>;
  onSelect: (path: string) => void;
  onFold: (path: string) => void;
}) {
  const indent = { paddingLeft: `${0.75 + depth * 0.85}rem` };
  return (
    <ul>
      {nodes.map((node) =>
        node.kind === 'dir' ? (
          <li key={`d:${node.path}`}>
            <button
              type="button"
              style={indent}
              onClick={() => onFold(node.path)}
              className="flex w-full min-w-0 items-center gap-1.5 py-1 pr-3 text-left text-caption text-muted hover:bg-surface-raised hover:text-primary"
              title={node.path}
            >
              <ChevronRight className={cn('size-3 shrink-0 transition-transform', !folded.has(node.path) && 'rotate-90')} />
              {folded.has(node.path) ? <Folder className="size-3.5 shrink-0" /> : <FolderOpen className="size-3.5 shrink-0" />}
              <span className="min-w-0 truncate">{node.name}</span>
            </button>
            {!folded.has(node.path) && (
              <TreeLevel nodes={node.children} depth={depth + 1} selected={selected} folded={folded} onSelect={onSelect} onFold={onFold} />
            )}
          </li>
        ) : (
          <li key={`f:${node.file.path}`}>
            <button
              type="button"
              style={{ paddingLeft: `${0.75 + depth * 0.85 + 1.125}rem` }}
              onClick={() => onSelect(node.file.path)}
              data-tree-file={node.file.path}
              aria-current={node.file.path === selected || undefined}
              className={cn(
                'flex w-full min-w-0 items-center gap-1.5 py-1 pr-3 text-left text-caption text-secondary hover:bg-surface-raised',
                node.file.path === selected && 'bg-surface-strong text-title',
              )}
              title={node.file.path}
            >
              <FileText className={cn('size-3.5 shrink-0', statusTints[node.file.status] ?? 'text-subtle')} />
              <span className={cn('min-w-0 truncate', node.file.status === 'removed' && 'line-through decoration-rose-400/60')}>{node.name}</span>
            </button>
          </li>
        ),
      )}
    </ul>
  );
}

// SelectedFile is the file picked in the tree, its diff read at once.
function SelectedFile({ project, pr, file, onLoaded }: { project: string; pr: T.PullRequest; file: T.PullFile; onLoaded: (path: string) => void }) {
  const t = useT();
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-line-faint" data-pull-file={file.path} data-open>
      <div className="flex w-full min-w-0 items-center gap-2 bg-surface-raised/40 px-3 py-2 text-caption">
        <FileSummary file={file} />
      </div>
      {file.hasDiff ? (
        <PullDiff project={project} pr={pr} path={file.path} enabled onLoaded={onLoaded} />
      ) : (
        <p className="px-3 py-2 text-caption text-subtle">{t('pulls.detail.noDiff')}</p>
      )}
    </div>
  );
}

// FileSummary is what a file's header says: its path, what happened to it, and
// how much.
function FileSummary({ file }: { file: T.PullFile }) {
  const t = useT();
  const kind = fileKind(file);
  return (
    <>
      <span className="min-w-0 truncate font-mono text-secondary" title={file.path}>
        {file.path}
      </span>
      {file.previousPath && (
        <span className="hidden min-w-0 truncate font-mono text-faint sm:inline">{t('pulls.detail.renamedFrom', { path: file.previousPath })}</span>
      )}
      {statusLabels[file.status] && <span className="shrink-0 text-faint">{t(statusLabels[file.status])}</span>}
      {kind !== 'code' && <span className="shrink-0 rounded bg-surface-raised px-1.5 text-micro text-subtle">{t(kindLabels[kind])}</span>}
      <span className="ml-auto shrink-0 font-mono text-micro">
        <span className="text-emerald-400">+{file.additions}</span> <span className="text-rose-400">−{file.deletions}</span>
      </span>
    </>
  );
}

function FileRow({
  project,
  pr,
  file,
  open,
  mayLoad,
  onLoaded,
  onToggle,
}: {
  project: string;
  pr: T.PullRequest;
  file: T.PullFile;
  open: boolean;
  mayLoad: boolean;
  onLoaded: (path: string) => void;
  onToggle: () => void;
}) {
  const t = useT();
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-line-faint" data-pull-file={file.path} data-open={open || undefined}>
      <button
        type="button"
        onClick={onToggle}
        className="flex w-full min-w-0 items-center gap-2 bg-surface-raised/40 px-3 py-2 text-left text-caption hover:bg-surface-raised"
      >
        <ChevronRight className={cn('size-3.5 shrink-0 text-subtle transition-transform', open && 'rotate-90')} />
        <FileSummary file={file} />
      </button>
      {open &&
        (file.hasDiff ? (
          <PullDiff project={project} pr={pr} path={file.path} enabled={mayLoad} onLoaded={onLoaded} />
        ) : (
          <p className="px-3 py-2 text-caption text-subtle">{t('pulls.detail.noDiff')}</p>
        ))}
    </div>
  );
}

// PullDiff is one file's diff, read when its turn comes (nextToLoad) and
// highlighted as its language; wide lines scroll inside it, not the page
// (the phone's pull request screen shows it too, web/PhoneApp.tsx).
export function PullDiff({
  project,
  pr,
  path,
  enabled,
  onLoaded,
}: {
  project: string;
  pr: Pick<T.PullRequest, 'number' | 'headSha'>;
  path: string;
  enabled: boolean;
  onLoaded?: (path: string) => void;
}) {
  const t = useT();
  const diff = useQuery({
    queryKey: ['pullDiff', project, pr.number, pr.headSha, path],
    queryFn: () => api.pullFileDiff(project, pr.number, path),
    // A head's diff never changes; one read under no known head (the phone's
    // list didn't have the pull request) is read again when opened again.
    staleTime: pr.headSha ? Infinity : 0,
    enabled,
  });
  const done = diff.isSuccess || diff.isError;
  useEffect(() => {
    if (done) onLoaded?.(path);
  }, [done, onLoaded, path]);
  const lines = diff.data ? parsePatch(diff.data.patch) : null;
  const tokens = useHighlighted(lines, languageOfPath(path));
  if (diff.error) return <p className="px-3 py-2 text-caption text-rose-400">{t('pulls.detail.diffFailed', { error: errorMessage(diff.error) })}</p>;
  if (!lines) return <p className="px-3 py-2 text-caption text-subtle">{t('common.loading')}</p>;
  return (
    <div className="overflow-x-auto border-t border-line-faint bg-well" data-pull-diff={path}>
      <DiffTable path={path} lines={lines} tokens={tokens} />
    </div>
  );
}
