// A project's agents on the phone, as the desktop's right-hand panel lists
// them (components/v2/AgentList.tsx): by state, what needs you first, the
// idle folded, and the archived ones after them (PhoneArchived.tsx); each with its monitor acting its state out, what it asks or
// does, and its pull request and changes. Those to review are in the review's
// order, riskiest or newest first, each with why. A tap opens the agent, its ⋯ what
// can be done to it (PhoneAgentActions.tsx).
import { useQuery } from '@tanstack/react-query';
import { GitPullRequest } from 'lucide-react';
import { useState } from 'react';
import type * as T from '../../shared/api';
import { monitorScreen } from '../../shared/monitor';
import { ReviewOrderSwitch, RiskReason } from '../components/ReviewOrder';
import { StuckBadge } from '../components/StuckBadge';
import { AgentMonitor } from '../components/v2/AgentMonitor';
import { useProjectReview } from '../components/v2/ReviewV2';
import { groupRows, type PanelGroup } from '../lib/agentCounts';
import { isAsking } from '../lib/agentStatus';
import { api } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { sortRows, type Row } from '../lib/leadFirst';
import { usePhoneReview } from '../lib/phoneReview';
import { inQueueOrder } from '../lib/reviewQueue';
import type { AgentCounts } from '../lib/useAgentCounts';
import { cn } from '../lib/utils';
import type { Nav } from './nav';
import { AgentActionsButton } from './PhoneAgentActions';
import { NewPill, StatusLine, type Chats } from './PhoneChats';
import { ArchivedGroup } from './PhoneArchived';
import { Fold } from './PhoneFold';
import { checksTone } from './PhonePulls';

const groupLabel: Record<PanelGroup, MessageKey> = {
  needs: 'panel.group.needs',
  error: 'panel.group.error',
  review: 'panel.group.review',
  working: 'panel.group.working',
  idle: 'panel.group.idle',
};

export function PhoneAgents({ project, chats, counts, control, onOpen }: { project: string; chats: Chats; counts: AgentCounts; control: boolean; onOpen: Nav['open'] }) {
  const t = useT();
  const fleet = useQuery({ queryKey: ['fleet', project], queryFn: () => api.fleet(project), refetchInterval: 30_000 });
  const questions = useQuery({ queryKey: ['questions', project], queryFn: () => api.questions(project) }).data;
  const [idleOpen, setIdleOpen] = useState(false);
  const mayAnswer = usePhoneReview()?.verdicts ?? false;
  const review = useProjectReview(project).data;
  const waiting = new Map((review?.items ?? []).map((i) => [i.ref, i]));
  const groups = groupRows(sortRows(counts.rows.filter((r) => r.agent.project === project)));
  const fleetOf = new Map((fleet.data?.agents ?? []).map((a) => [a.ref, a]));
  // The question it waits on you for, in its words.
  const question = (ref: string) => (Array.isArray(questions) ? questions : []).find((q) => isAsking([q], ref))?.question;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-6 pt-1" data-phone-agents={project}>
      {groups.length === 0 && <p className="px-6 py-16 text-center text-sm text-subtle">{t(counts.loaded ? 'web.phone.noAgents' : 'common.loading')}</p>}
      {groups.map(({ group, rows: unordered }) => {
        const rows = group === 'review' ? inQueueOrder(unordered, (r) => r.agent.ref, review?.items ?? []) : unordered;
        // Idle folds, unless there is nothing else to see.
        const folded = group === 'idle' && groups.length > 1 && !idleOpen;
        return (
          <section key={group} className="grid min-w-0 grid-cols-[minmax(0,1fr)] pt-1" data-phone-agent-group={group}>
            {group === 'idle' && groups.length > 1 ? (
              <Fold name={t(groupLabel[group])} folded={folded} summary={String(rows.length)} onToggle={() => setIdleOpen(folded)} data-phone-fold="idle" />
            ) : (
              <h2 className={cn('flex min-h-9 items-center gap-1.5 px-2.5 text-caption font-medium', group === 'needs' ? 'text-amber-300' : group === 'error' ? 'text-rose-300' : 'text-subtle')}>
                {t(groupLabel[group])}
                <span className="font-normal tabular-nums text-faint">{rows.length}</span>
                {group === 'review' && mayAnswer && <ReviewOrderSwitch order={review?.order} className="ml-auto min-h-9 text-caption" />}
              </h2>
            )}
            {!folded && rows.map((r) => <AgentRow key={r.agent.ref} row={r} chats={chats} fleet={fleetOf.get(r.agent.ref)} question={question(r.agent.ref)} risk={group === 'review' ? waiting.get(r.agent.ref)?.risk : undefined} control={control} onOpen={onOpen} />)}
          </section>
        );
      })}
      <ArchivedGroup project={project} onOpen={onOpen} />
    </div>
  );
}

function AgentRow({ row: { agent, st }, chats, fleet, question, risk, control, onOpen }: { row: Row; chats: Chats; fleet?: T.FleetAgent; question?: string; risk?: T.ReviewRisk; control: boolean; onOpen: Nav['open'] }) {
  const entry = chats.of(agent.ref);
  const pr = fleet?.pr;
  const changes = fleet?.changes && fleet.changes.files > 0 ? fleet.changes : undefined;
  return (
    <div className={cn('flex min-w-0 items-center rounded-2xl', st === 'needs' && 'bg-amber-500/10')} data-phone-agent={agent.ref} data-phone-st={st}>
      <button type="button" onClick={() => onOpen({ kind: 'agent', ref: agent.ref })} className="flex min-h-14 min-w-0 flex-1 items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised" data-phone-row data-phone-unread={entry?.unread || undefined}>
        {/* Smaller than beside the desktop's chat: the width is the title's. */}
        <span className="shrink-0 [zoom:0.6]">
          <AgentMonitor ai={agent.ai} screen={monitorScreen(st, { running: agent.state === 'running', unreachable: agent.unreachable })} />
        </span>
        <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
          <span className="flex min-w-0 items-center gap-2">
            <span className={cn('min-w-0 flex-1 truncate text-heading', entry?.unread ? 'font-semibold text-title' : 'font-medium text-primary')}>{agent.title || agent.name}</span>
            {entry?.unread && <NewPill />}
          </span>
          {question ? <span className="line-clamp-2 break-words text-caption text-amber-300">{question}</span> : entry && <StatusLine status={entry.status} className="text-caption" />}
          <RiskReason risk={risk} className="text-caption" />
          <span className="flex min-w-0 items-center gap-2 truncate text-caption tabular-nums text-faint">
            {agent.title && <span className="truncate">{agent.name}</span>}
            <StuckBadge stuck={agent.stuck} />
            {pr && (
              <span className="flex shrink-0 items-center gap-1" data-phone-agent-pr={pr.number}>
                <GitPullRequest className={cn('size-3', pr.state === 'merged' ? 'text-violet-300' : checksTone(pr.checks))} />#{pr.number}
              </span>
            )}
            {changes && (
              <span className="shrink-0">
                <span className="text-emerald-300/80">+{changes.insertions}</span> <span className="text-rose-300/80">−{changes.deletions}</span>
              </span>
            )}
          </span>
        </span>
      </button>
      {control && <AgentActionsButton agent={agent} />}
    </div>
  );
}
