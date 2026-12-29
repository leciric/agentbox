import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FolderGit2, LoaderCircle, Lock, RefreshCw, X } from 'lucide-react';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import { api, ApiError } from '../lib/api';
import { formatList, useT } from '../lib/i18n';
import { linkOf, looksLikeLink, missingRepos, moveActive, projectOf, startsLink } from '../lib/repoPicker';
import { cn, errorMessage, githubErrorSentence, timeAgo } from '../lib/utils';
import { Badge } from './ui/badge';
import { Notice } from './ui/card';
import { Input } from './ui/input';

const debounceMs = 180;
// How soon a search is asked again while the daemon still reads the account's
// repositories. Longer than the main process answers the same read from its
// last answer (sharedReadMs in main/windows.ts), which would be the old one.
const readingMs = 1_100;

// RepoPicker is the one field a repository to clone is named in: a link, or
// text to find one of a GitHub account's repositories by, listed under it.
// Picking one hands it to onPick, which puts its link in the field. The Add
// project dialog and the first run share it.
//
// The daemon does the matching, over every repository the account reaches
// (GET /v1/github/repos/search). One too old for that, or that won't, leaves a
// field for a link.
export function RepoPicker({
  id,
  value,
  onChange,
  onPick,
  signedIn,
  account,
  projects,
  onSignIn,
  disabled,
  listClassName = 'max-h-64',
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  onPick: (repo: T.GitHubRepo) => void;
  // Whether there is a GitHub account to search with; undefined until known.
  signedIn: boolean | undefined;
  // The stored account to search with, "" for the default one.
  account: string;
  projects: readonly T.Project[];
  onSignIn: () => void;
  disabled?: boolean;
  listClassName?: string;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const text = value.trim();
  const [asked, setAsked] = useState(text);
  const [open, setOpen] = useState(true);
  const [moved, setMoved] = useState<number>();
  const [refreshing, setRefreshing] = useState(false);
  const list = useRef<HTMLUListElement>(null);
  const field = useRef<HTMLInputElement>(null);

  const searching = !!signedIn && !startsLink(text);
  useEffect(() => {
    if (!searching) return;
    const timer = setTimeout(() => setAsked(text), text ? debounceMs : 0);
    return () => clearTimeout(timer);
  }, [text, searching]);

  const search = useQuery({
    queryKey: ['githubRepoSearch', account, asked],
    queryFn: () => api.searchGitHubRepos(account, asked),
    enabled: searching && !disabled,
    retry: false,
    refetchInterval: (query) => (query.state.data?.reading ? readingMs : false),
    // The last answer stays while the next is asked for, but never another
    // account's.
    placeholderData: (last, query) => (query?.queryKey[1] === account ? last : undefined),
  });
  const refresh = async () => {
    setRefreshing(true);
    // The other searches are asked again when they are next shown; this one
    // has its answer, and is asked again while the daemon reads.
    await queryClient.invalidateQueries({ queryKey: ['githubRepoSearch', account], refetchType: 'none' });
    await api.searchGitHubRepos(account, asked, true).then(
      (fresh) => queryClient.setQueryData(['githubRepoSearch', account, asked], fresh),
      (err: unknown) => toast.error(errorMessage(err)),
    );
    setRefreshing(false);
  };

  // A daemon from before the search has no such route: the field takes a link.
  const unsupported = search.error instanceof ApiError && search.error.status === 404 && !search.data;
  const listed = searching && open && !disabled && !unsupported;
  const data = search.data;
  const repos = data?.repos ?? [];
  const settled = asked === text && !search.isPlaceholderData;
  // A search starts on its best match, so Enter takes it; the recent ones
  // start on none.
  const active = Math.min(moved ?? (text && settled ? 0 : -1), repos.length - 1);
  const optionId = (index: number) => `${id}-repo-${index}`;

  // Another account's list is shown even when the last one's was closed.
  useEffect(() => setOpen(true), [account]);
  // Another list starts from its top.
  useEffect(() => setMoved(undefined), [text, account]);
  useEffect(() => {
    if (active >= 0) list.current?.children[active]?.scrollIntoView({ block: 'nearest' });
  }, [active]);

  const pick = (repo: T.GitHubRepo) => {
    onPick(repo);
    setOpen(false);
    field.current?.focus();
  };
  const onKeyDown = (event: React.KeyboardEvent) => {
    if (!searching || unsupported || event.nativeEvent.isComposing) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (!open) setOpen(true);
      else setMoved(moveActive(active, event.key === 'ArrowDown' ? 1 : -1, repos.length));
    } else if (event.key === 'Enter') {
      // A name isn't a link to submit: Enter picks, or does nothing.
      event.preventDefault();
      if (listed && settled && repos[active]) pick(repos[active]);
    } else if (event.key === 'Escape' && listed) {
      event.stopPropagation();
      setOpen(false);
    }
  };

  const link = (onClick: () => void) => (c: ReactNode) => (
    <button type="button" className="font-medium text-brand-300 hover:underline" onClick={onClick}>
      {c}
    </button>
  );
  const missing = data && missingRepos(data);
  const reading = !!data?.reading || refreshing;

  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2" data-repo-picker>
      <div className="relative">
        <Input
          ref={field}
          id={id}
          autoFocus
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
          className={cn('pr-9', startsLink(text) && 'font-mono text-ui')}
          placeholder={signedIn && !unsupported ? t('project.repos.placeholder') : 'https://github.com/owner/repo'}
          {...(signedIn && !unsupported
            ? {
                role: 'combobox',
                'aria-autocomplete': 'list' as const,
                'aria-expanded': listed,
                'aria-controls': listed && repos.length > 0 ? `${id}-repos` : undefined,
                'aria-activedescendant': listed && active >= 0 ? optionId(active) : undefined,
              }
            : {})}
          value={value}
          onChange={(event) => {
            onChange(event.target.value);
            setOpen(true);
          }}
          onClick={() => setOpen(true)}
          onKeyDown={onKeyDown}
        />
        {value && !disabled && (
          <button
            type="button"
            className="absolute right-2 top-1/2 -translate-y-1/2 rounded-md p-1 text-subtle transition-colors hover:text-primary"
            aria-label={t('project.repos.clear')}
            onClick={() => {
              onChange('');
              setOpen(true);
              field.current?.focus();
            }}
          >
            <X className="size-3.5" />
          </button>
        )}
      </div>

      {signedIn && looksLikeLink(linkOf(text)) && <p className="text-xs text-subtle" data-repos-url>{t('project.repos.fromURL')}</p>}

      {(signedIn === false || data?.error?.kind === T.GitHubNoAccount) && <p className="text-xs text-subtle" data-repos-sign-in>{t.rich('project.repos.signIn', { link: link(onSignIn) })}</p>}

      {listed && (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2">
          <div className="flex min-w-0 items-center gap-2 text-xs text-subtle">
            <p className="min-w-0 flex-1 truncate" role="status" data-repos-status>
              {!data
                ? search.isError ? '' : t('project.repos.loading')
                : reading
                  ? t('project.repos.reading', { count: data.read })
                  : text
                    ? t('project.repos.matches', { count: data.matches, shown: repos.length, all: String(repos.length === data.matches) })
                    : t('project.repos.recent', { count: data.read })}
            </p>
            {(reading || search.isFetching) && <LoaderCircle className="size-3.5 shrink-0 animate-spin" aria-hidden />}
            <button
              type="button"
              className="shrink-0 rounded-md p-1 transition-colors hover:text-primary disabled:opacity-50"
              aria-label={t('project.repos.refresh')}
              title={t('project.repos.refresh')}
              disabled={reading}
              onClick={() => void refresh()}
            >
              <RefreshCw className="size-3.5" />
            </button>
          </div>

          {search.isError && !data && <Notice tone="info">{t('project.repos.failed', { message: errorMessage(search.error) })}</Notice>}
          {data?.error && data.error.kind !== T.GitHubNoAccount && (
            <Notice tone="info">
              {githubErrorSentence(data.error)}{' '}
              {data.error.kind === T.GitHubBadToken ? t.rich('project.repos.signInAgain', { link: link(onSignIn) }) : t('project.repos.orLink')}
            </Notice>
          )}

          {repos.length > 0 && (
            <ul
              ref={list}
              id={`${id}-repos`}
              role="listbox"
              aria-label={t('project.repos.list')}
              className={cn('grid grid-cols-[minmax(0,1fr)] gap-0.5 overflow-y-auto rounded-lg border border-line-faint p-1 transition-opacity', !settled && 'opacity-60', listClassName)}
            >
              {repos.map((repo, index) => (
                <RepoOption
                  key={repo.fullName}
                  id={optionId(index)}
                  repo={repo}
                  project={projectOf(repo, projects)}
                  active={index === active}
                  onPick={() => pick(repo)}
                />
              ))}
            </ul>
          )}
          {data && repos.length === 0 && !data.error && !data.reading && settled && (
            <p className="text-ui text-subtle" data-repos-none>
              {text ? t('project.repos.noMatch', { query: text }) : t('project.repos.none')}
            </p>
          )}
          {data?.truncated && <p className="text-xs text-subtle">{t('project.repos.truncated', { count: data.read })}</p>}
          {data && missing && settled && <MissingNote why={missing} search={data} link={link} />}
        </div>
      )}
    </div>
  );
}

// MissingNote is why a repository may not be in the list, and where on GitHub
// that is put right.
function MissingNote({ why, search, link }: { why: 'sso' | 'app' | 'token'; search: T.GitHubRepoSearch; link: (onClick: () => void) => (c: ReactNode) => ReactNode }) {
  const t = useT();
  const open = (url: string) => link(() => void window.agentbox.openExternal(url));
  const orgs = search.ssoOrgs ?? [];
  return (
    <p className="text-xs text-subtle" data-repos-missing={why}>
      {why === 'sso'
        ? t.rich('project.repos.missingSSO', {
            orgs: formatList([...orgs, ...(search.ssoUnnamed ? [t('project.repos.moreOrgs', { count: search.ssoUnnamed })] : [])]),
            link: open(orgs[0] ? `https://github.com/orgs/${encodeURIComponent(orgs[0])}/sso` : 'https://github.com/settings/organizations'),
          })
        : why === 'token'
          ? t.rich('project.repos.missingToken', { link: open('https://github.com/settings/personal-access-tokens') })
          : t.rich('project.repos.missingApp', { link: open(search.accessUrl ?? 'https://github.com/settings/applications') })}
    </p>
  );
}

function RepoOption({ id, repo, project, active, onPick }: { id: string; repo: T.GitHubRepo; project?: T.Project; active: boolean; onPick: () => void }) {
  const t = useT();
  const Icon = repo.private ? Lock : FolderGit2;
  return (
    <li
      id={id}
      role="option"
      aria-selected={active}
      data-repo={repo.fullName}
      // The field keeps the focus, and with it the arrows.
      onMouseDown={(event) => event.preventDefault()}
      onClick={onPick}
      className={cn('flex min-w-0 cursor-pointer items-start gap-2.5 rounded-md px-2.5 py-1.5', active ? 'bg-brand-500/10' : 'hover:bg-surface')}
    >
      <Icon className="mt-0.5 size-4 shrink-0 text-subtle" aria-label={repo.private ? t('project.repos.private') : undefined} />
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="truncate text-ui font-medium text-primary">{repo.fullName}</span>
        {repo.description && <span className="truncate text-xs text-muted">{repo.description}</span>}
      </span>
      <span className="flex shrink-0 flex-wrap items-center justify-end gap-1.5 text-xs text-faint">
        {project && <Badge>{t('project.repos.added')}</Badge>}
        {repo.archived ? <Badge>{t('project.repos.archived')}</Badge> : repo.readOnly && <Badge>{t('project.repos.readOnly')}</Badge>}
        {repo.pushedAt && timeAgo(repo.pushedAt)}
      </span>
    </li>
  );
}
