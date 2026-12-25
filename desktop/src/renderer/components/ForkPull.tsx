import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { GitFork, LoaderCircle, ShieldAlert, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { errorMessage } from '../lib/utils';
import { PeopleList } from './PeopleList';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { SettingNote, SettingRow } from './ui/settings';
import { Tip } from './ui/tooltip';

// A pull request from a fork is a stranger's code and text until the user says
// otherwise (internal/daemon/forkpulls.go): what is shown beside one, and
// where the user allows it.

const trustLabels: Record<string, MessageKey> = {
  [T.ForkUntrusted]: 'pulls.fork.untrusted',
  [T.ForkAllowed]: 'pulls.fork.allowed',
  [T.ForkAuthor]: 'pulls.fork.author',
  [T.ForkOwn]: 'pulls.fork.own',
};

// ForkBadge says in a word that a pull request is from a fork, and whether the
// user trusts it.
export function ForkBadge({ pr }: { pr: T.PullRequest }) {
  const t = useT();
  if (!pr.from) return null;
  const trusted = pr.from.trust !== T.ForkUntrusted;
  return (
    <Tip label={t(trusted ? 'pulls.fork.trustedTip' : 'pulls.fork.untrustedTip', { repo: pr.from.repo || t('pulls.fork.someFork') })}>
      <span data-pull-fork={pr.from.trust}>
        <Badge variant={trusted || pr.state !== 'open' ? 'default' : 'warning'}>
          <GitFork className="size-3" />
          {t(trustLabels[pr.from.trust] ?? 'pulls.fork.untrusted')}
        </Badge>
      </span>
    </Tip>
  );
}

// ForkTrust is whose fork a pull request is from, what an agent made for it
// goes without, and the user's two ways to allow it: this one as it is, or
// everything its author opens.
export function ForkTrust({ project, pr }: { project: string; pr: T.PullRequest }) {
  const t = useT();
  const queryClient = useQueryClient();
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['pull', project] });
    void queryClient.invalidateQueries({ queryKey: ['pulls', project] });
    void queryClient.invalidateQueries({ queryKey: ['forkAuthors', project] });
  };
  const options = { onSuccess: refresh, onError: (err: unknown) => void toast.error(errorMessage(err)) };
  const allow = useMutation({ mutationFn: () => api.allowForkPull(project, pr.number, pr.headSha ?? ''), ...options });
  const disallow = useMutation({ mutationFn: () => api.disallowForkPull(project, pr.number), ...options });
  const always = useMutation({ mutationFn: () => api.addForkAuthor(project, pr.author ?? ''), ...options });
  const from = pr.from;
  if (!from || pr.state !== 'open') return null;
  const untrusted = from.trust === T.ForkUntrusted;
  const busy = allow.isPending || disallow.isPending || always.isPending;
  // The author's list trusts a fork of their own, on GitHub, alone.
  const theirs = !!from.authorId && from.authorId === from.ownerId;
  const Icon = untrusted ? ShieldAlert : ShieldCheck;
  return (
    <div className="flex min-w-0 flex-wrap items-start gap-x-3 gap-y-2 rounded-lg border border-line-faint bg-surface px-3 py-2.5 text-caption" data-fork-trust={from.trust}>
      <Icon className={untrusted ? 'mt-0.5 size-4 shrink-0 text-amber-400' : 'mt-0.5 size-4 shrink-0 text-emerald-400'} />
      <div className="grid min-w-0 flex-1 basis-64 gap-0.5">
        <p className="min-w-0 font-medium text-primary [overflow-wrap:anywhere]">
          {t(from.trust === T.ForkOwn ? 'pulls.fork.fromYou' : 'pulls.fork.from', { repo: from.repo || t('pulls.fork.someFork'), author: pr.author || '?', id: from.authorId || '?' })}
        </p>
        <p className="min-w-0 text-muted">
          {t(
            from.moved
              ? 'pulls.fork.movedBody'
              : untrusted
                ? 'pulls.fork.untrustedBody'
                : from.trust === T.ForkAllowed
                  ? 'pulls.fork.allowedBody'
                  : 'pulls.fork.trustedBody',
            { sha: (pr.headSha ?? '').slice(0, 7) },
          )}
        </p>
      </div>
      {untrusted && (
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="secondary" disabled={busy || !pr.headSha} onClick={() => allow.mutate()} data-fork-allow>
            {allow.isPending && <LoaderCircle className="animate-spin" />}
            {t('pulls.fork.allowOnce')}
          </Button>
          {theirs && pr.author && (
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => always.mutate()} data-fork-always>
              {always.isPending && <LoaderCircle className="animate-spin" />}
              {t('pulls.fork.allowAlways', { author: pr.author })}
            </Button>
          )}
        </div>
      )}
      {from.trust === T.ForkAllowed && (
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => disallow.mutate()} data-fork-disallow>
          {t('pulls.fork.disallow')}
        </Button>
      )}
    </div>
  );
}

// ForkAuthors is whose pull requests, from forks of their own, a project always
// allows: a list like the one of who may steer, and apart from it.
export function ForkAuthors({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const key = ['forkAuthors', project.name];
  const authors = useQuery({ queryKey: key, queryFn: () => api.forkAuthors(project.name) });
  const saved = (now: T.ForkAuthors) => {
    queryClient.setQueryData(key, now);
    void queryClient.invalidateQueries({ queryKey: ['pull', project.name] });
  };
  const add = useMutation({ mutationFn: (who: string) => api.addForkAuthor(project.name, who), onSuccess: saved });
  const remove = useMutation({ mutationFn: (id: number) => api.removeForkAuthor(project.name, id), onSuccess: saved, onError: (err) => void toast.error(errorMessage(err)) });
  const now = authors.data;
  return (
    <SettingRow label={t('pulls.fork.settingLabel')} description={t('pulls.fork.settingDescription')} details={t('pulls.fork.settingDetails')} data-project-fork-authors>
      <div className="grid gap-2">
        {authors.error && <SettingNote tone="error">{errorMessage(authors.error)}</SettingNote>}
        {now?.problem && <SettingNote>{now.problem}</SettingNote>}
        {now && !now.problem && (
          <PeopleList
            people={now.users}
            label={t('pulls.fork.people')}
            nobody={t('pulls.fork.nobody')}
            adding={add.isPending}
            removing={remove.isPending}
            onAdd={(who) => add.mutateAsync(who)}
            onEdit={add.reset}
            onRemove={(id) => remove.mutate(id)}
          />
        )}
        {add.error && <SettingNote tone="error">{errorMessage(add.error)}</SettingNote>}
      </div>
    </SettingRow>
  );
}

// UntrustedBadge is on an agent made for a pull request from a fork the user
// hadn't allowed: why it has none of the project's access.
export function UntrustedBadge({ pull }: { pull: T.UntrustedPull }) {
  const t = useT();
  return (
    <Tip label={t('agent.untrusted.tip', { number: pull.number, repo: pull.repo || t('pulls.fork.someFork'), author: pull.author || '?' })}>
      <span className="shrink-0" data-agent-untrusted={pull.number}>
        <Badge variant="warning">
          <ShieldAlert className="size-3" />
          {t('agent.untrusted.label')}
        </Badge>
      </span>
    </Tip>
  );
}
