// A project's open GitHub issues on the phone (#/issues/<project>), read
// only: which wait and which an agent has, with the way to that agent and its
// pull request. Handing one to an agent is done on the computer.
import { useQuery } from '@tanstack/react-query';
import { Bot, CircleDot, ExternalLink, GitPullRequest, MessageSquare } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import { errorPastLastRead, LastRead } from '../components/LastRead';
import { filterIssues } from '../components/IssuesPanel';
import { EmptyState, Notice } from '../components/ui/card';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { labelStyle } from '../lib/pulls';
import { projectLabel } from '../lib/projectName';
import { useNow } from '../lib/useNow';
import { errorMessage, githubErrorSentence, timeAgo } from '../lib/utils';
import type { Nav } from './nav';
import { Chip, Chips } from './PhoneMedia';
import { Missing } from './PhoneHeader';

const filters = ['all', 'waiting', 'handed'] as const;

export function PhoneIssuesScreen({ project, header, onOpen }: { project: string; header: (subtitle: string) => ReactNode; onOpen: Nav['open'] }) {
  const t = useT();
  const now = useNow(60_000);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const issues = useQuery({ queryKey: ['issues', project], queryFn: () => api.projectIssues(project), refetchInterval: 60_000 });
  const [filter, setFilter] = useState<(typeof filters)[number]>('all');
  const data = issues.data;
  const shown = filterIssues(data?.issues ?? [], filter);
  const readError = data && errorPastLastRead(data);
  return (
    <>
      {header(data?.github || projectLabel(project, projects.data))}
      {!data ? (
        <Missing loading={issues.isPending} message={errorMessage(issues.error)} />
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto" data-phone-issues={project}>
          {data.issues.length > 0 && (
            <div className="sticky top-0 z-10 border-b border-line-faint bg-overlay/90 py-2 backdrop-blur">
              <Chips label={t('issues.title')}>
                {filters.map((f) => (
                  <Chip key={f} on={filter === f} count={filterIssues(data.issues, f).length} onClick={() => setFilter(f)}>
                    {t(`issues.filter.${f}`)}
                  </Chip>
                ))}
              </Chips>
            </div>
          )}
          <div className="grid grid-cols-[minmax(0,1fr)] gap-2 px-3 py-3">
            {readError && <Notice>{githubErrorSentence(readError)}</Notice>}
            <LastRead of={data} source="GitHub" />
            {data.issues.length === 0 && !data.githubError && (
              <EmptyState icon={CircleDot} title={t(data.github ? 'issues.none.title' : 'issues.noRepo.title')} />
            )}
            {data.issues.length > 0 && shown.length === 0 && <p className="px-1 text-ui text-subtle">{t('issues.noMatch')}</p>}
            {shown.map((issue) => (
              <Issue key={issue.number} project={project} issue={issue} now={now} onOpen={onOpen} />
            ))}
          </div>
        </div>
      )}
    </>
  );
}

function Issue({ project, issue, now, onOpen }: { project: string; issue: T.Issue; now: number; onOpen: Nav['open'] }) {
  const t = useT();
  const h = issue.handed;
  const link = 'flex min-h-11 min-w-0 items-center gap-2 rounded-xl px-2 text-left text-ui text-secondary active:bg-surface-raised';
  return (
    <article className="grid min-w-0 grid-cols-[minmax(0,1fr)] rounded-2xl border border-line p-1.5" data-phone-issue={issue.number}>
      <a href={issue.url} target="_blank" rel="noreferrer" className="flex min-h-11 min-w-0 items-start gap-2 rounded-xl px-2 py-1.5 active:bg-surface-raised">
        <CircleDot className="mt-0.5 size-4 shrink-0 text-emerald-400" />
        <span className="grid min-w-0 flex-1 gap-1">
          <span className="break-words text-body font-medium text-primary">{issue.title}</span>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-caption tabular-nums text-subtle">
            #{issue.number}
            {issue.author && <span className="max-w-40 truncate">{issue.author}</span>}
            {issue.updatedAt && <span>{timeAgo(issue.updatedAt, now)}</span>}
            {!!issue.comments && (
              <span className="flex items-center gap-1">
                <MessageSquare className="size-3" />
                {issue.comments}
              </span>
            )}
            {issue.labels?.map((l) => (
              <span key={l.name} className="max-w-40 truncate rounded-full bg-surface-raised px-1.5 text-caption leading-[18px]" style={labelStyle(l.color)}>
                {l.name}
              </span>
            ))}
          </span>
        </span>
        <ExternalLink className="mt-1 size-3.5 shrink-0 text-faint" />
      </a>
      {h?.agent &&
        (h.retired ? (
          <p className="px-2 py-1.5 text-caption text-subtle">{t('issues.retired', { name: h.agentTitle || h.agent })}</p>
        ) : (
          <button type="button" onClick={() => onOpen({ kind: 'agent', ref: `${project}/${h.agent}` })} className={link} data-phone-issue-agent={h.agent}>
            <Bot className="size-4 shrink-0 text-subtle" />
            <span className="min-w-0 truncate">{t('issues.with', { name: h.agentTitle || h.agent })}</span>
          </button>
        ))}
      {h && !h.agent && !h.retired && <p className="px-2 py-1.5 text-caption text-subtle">{t('issues.starting')}</p>}
      {h?.pullRequest && (
        <button type="button" onClick={() => onOpen({ kind: 'pullFiles', project, pr: h.pullRequest!.number })} className={link}>
          <GitPullRequest className="size-4 shrink-0 text-subtle" />
          {t('issues.pullRequest', { number: h.pullRequest.number })}
        </button>
      )}
    </article>
  );
}
