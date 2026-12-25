import { TriangleAlert } from 'lucide-react';
import type * as T from '../../shared/api';
import { useT } from '../lib/i18n';
import { cn, timeAgo } from '../lib/utils';

// StuckBadge says an idle agent's worktree was left in the middle of a
// rebase, merge or cherry-pick (Agent.stuck), beside its pull request's chip,
// where a conflict shows; its tooltip says since when.
export function StuckBadge({ stuck, className }: { stuck?: T.AgentStuck; className?: string }) {
  const t = useT();
  if (!stuck) return null;
  return (
    <span
      title={t('agent.stuck.tip', { op: stuck.git, when: timeAgo(stuck.since) })}
      className={cn('inline-flex shrink-0 items-center gap-1 rounded bg-amber-400/15 px-1 text-caption font-medium leading-4 text-amber-300', className)}
      data-stuck={stuck.git}
    >
      <TriangleAlert className="size-2.5" aria-hidden />
      {t('agent.stuck', { op: stuck.git })}
    </span>
  );
}
