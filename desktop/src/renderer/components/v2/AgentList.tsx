// The right-hand panel opens on its project's agents, beside the lead's

// chat, as the old agent rail had them, in one narrow column of rows (AgentLine): its
// name, then why it's where it is, in its state's colour, then what it runs
// on and has made. Each row leads with a tiny monitor (AgentMonitor) acting
// out its state, its AI tool's mark on the screen; an agent using its desktop
// has it there, small and live. The rows are grouped by state, read where every count is
// (lib/useAgentCounts.ts): needs you, failed, ready to review, working, and
// idle, which folds; Past agents is at its foot. Those ready to review are in
// the review's order, riskiest or newest first, each with why (ReviewOrder.tsx). The repository, the lead's
// checkout, is the panel's other tab, Files (RightPanel's LeadSwitch).
//
// A row opens the agent's chat, with its Desktop in the panel; the panel's
// back arrow there comes back to the lead and this list. Folded (AgentStrip),
// the list is a strip of tiny monitors with each agent's initials and state.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { PlaceBadge } from '../PlaceBadge';
import * as TooltipPrimitive from '@radix-ui/react-tooltip';
import { type ReactNode, useCallback, useEffect, useMemo, useState } from 'react';
import { Archive, ArrowRightLeft, ChevronRight, ChevronsLeft, HardDrive, Laptop, ListX, Plus, Server, ShieldAlert, TriangleAlert } from 'lucide-react';
import type * as T from '../../../shared/api';
import type { View } from '../../App';
import { api } from '../../lib/api';
import { avatarMood, chatLabel, isAsking, machineHold, onHold, rank, settled, statusTip } from '../../lib/agentStatus';
import { groupRows, tileLabels, type PanelGroup } from '../../lib/agentCounts';
import { chatKey, peekThread } from '../../lib/chat';
import { choiceName } from '../../lib/modelChoices';
import { heavy } from '../../lib/terminalTail';
import { humanTokens } from '../../lib/tokens';
import { useT, type MessageKey } from '../../lib/i18n';
import { awaitsApproval, type AgentSt } from '../../lib/leadFirst';
import { pastAgentsKey } from '../../lib/pastAgents';
import { projectLabel } from '../../lib/projectName';
import { awayAgents, displayName, withoutMounted } from '../../lib/agentName';
import { ErrorBoundary } from '../ErrorBoundary';
import { OnComputerBadge } from '../OnComputerBadge';
import { useAgentCounts } from '../../lib/useAgentCounts';
import { useAgentSession } from '../chat/sessionColor';
import { isUnread, pickSession, sessionColor, useChosenSession, useSeenAt } from '../../lib/sessions';
import { SessionStatusMark } from '../chat/SessionStatusMark';
import { cn, humanBytes, timeAgo } from '../../lib/utils';
import { AgentContextMenu } from '../AgentContextMenu';
import { ContinueHereDialog } from '../ContinueHereDialog';
import { RemoveRemoteDialog } from '../RemoveRemoteDialog';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuSeparator, ContextMenuTrigger } from '../ui/context-menu';
import { Skeleton, skeletonWidths } from '../ui/skeleton';
import { PrChip } from '../PrChip';
import { StuckBadge } from '../StuckBadge';
import { LiveDesktop } from '../pip/LiveDesktop';
import { useInUse } from '../pip/inUse';
import { Tip } from '../ui/tooltip';
import { GoalChip } from '../GoalChip';
import { AdversarialChip } from '../AdversarialReview';
import { latestAdversarial } from '../../lib/review';
import { inQueueOrder } from '../../lib/reviewQueue';
import { riskText } from '../../../shared/reviewRisk';
import { ReviewOrderSwitch, RiskReason } from '../ReviewOrder';
import { useProjectReview } from './ReviewV2';
import { FrozenBadge } from '../FrozenBadge';
import { monitorScreen, typingPace } from '../../../shared/monitor';
import { AgentMonitor } from './AgentMonitor';
import { useServer } from '../ServerOff';

const groupLabel: Record<PanelGroup, MessageKey> = {
  needs: 'panel.group.needs',
  error: 'panel.group.error',
  review: 'panel.group.review',
  working: 'panel.group.working',
  idle: 'panel.group.idle',
};

// stTone is a state's colour on a row's second line and its tile: colour
// only for what needs you, as StMark has it.
export const stTone = (st: AgentSt) => (st === 'needs' ? 'font-medium text-amber-300' : st === 'error' ? 'font-medium text-rose-300' : st === 'done' ? 'text-subtle' : 'text-secondary');

// useListAgents is the rail's reading of the project's agents, with each
// one's state from the counts everyone reads, and the ones using their desktops.
function useListAgents(project: string) {
  const rail = useRailAgents(project);
  const counts = useAgentCounts();
  const live = new Set(useInUse(project).map((a) => a.ref));
  const st = (agent: T.Agent): AgentSt => counts.st(agent.ref) ?? 'done';
  // What each running machine uses, as the rail showed it, read every few
  // seconds while the list is on screen.
  const cpu = useQuery({ queryKey: ['cpuUsage'], queryFn: api.cpuUsage, refetchInterval: 5_000 });
  const memory = useQuery({ queryKey: ['memoryUsage'], queryFn: api.memoryUsage, refetchInterval: 5_000 });
  const usage = new Map<string, { cpu?: number; memory?: number }>();
  for (const a of cpu.data?.agents ?? []) usage.set(a.ref, { cpu: a.cpu });
  for (const a of memory.data?.agents ?? []) usage.set(a.ref, { ...usage.get(a.ref), memory: a.memory });
  // Every agent of the project, in the rail's order, grouped by state; those
  // ready to review in the review's.
  const review = useProjectReview(project).data;
  const waiting = review?.items ?? [];
  const risks = new Map(waiting.map((i) => [i.ref, i.risk]));
  const groups = groupRows(rail.mine.map((agent) => ({ agent, st: st(agent) }))).map((g) => (g.group === 'review' ? { ...g, rows: inQueueOrder(g.rows, (r) => r.agent.ref, waiting) } : g));
  return { rail, live, st, usage, groups, risks, reviewOrder: review?.order, hostMemory: memory.data?.hostTotal };
}

// useSeenRows is which of the list's rows (or the strip's tiles) are on
// screen: watch is a row's ref callback, and seen the refs of the rows an
// IntersectionObserver last saw. A monitor off screen doesn't animate.
function useSeenRows() {
  const [seen, setSeen] = useState<ReadonlySet<string>>(() => new Set());
  const observer = useMemo(
    () =>
      typeof IntersectionObserver === 'undefined'
        ? undefined
        : new IntersectionObserver((entries) =>
            setSeen((prev) => {
              const next = new Set(prev);
              for (const e of entries) {
                const { listAgent, stripAgent } = (e.target as HTMLElement).dataset;
                const ref = listAgent ?? stripAgent;
                if (ref && e.isIntersecting) next.add(ref);
                else if (ref) next.delete(ref);
              }
              return next;
            }),
          ),
    [],
  );
  useEffect(() => () => observer?.disconnect(), [observer]);
  const watch = useCallback(
    (el: HTMLElement | null) => {
      if (!el || !observer) return;
      observer.observe(el);
      return () => observer.unobserve(el);
    },
    [observer],
  );
  return { seen, watch };
}

export function AgentList({ project, chat, onSelect, onNewAgent }: { project: string; chat: string; onSelect: (view: View) => void; onNewAgent: (project: string) => void }) {
  const t = useT();
  const { rail, live, usage, groups, risks, reviewOrder, hostMemory } = useListAgents(project);
  const { seen, watch } = useSeenRows();
  const past = useQuery({ queryKey: [...pastAgentsKey, 'panel', project], queryFn: () => api.archivedAgents({ project, limit: 50 }), staleTime: 30_000 });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const name = projectLabel(project, projects.data);
  // Another AgentBox's project: what it lists is for its people to tidy.
  const mirrored = !!projects.data?.find((p) => p.name === project)?.remote;

  // Each row is kept apart (RowGuard): one agent whose data a row can't
  // take shows as its title alone, never as the whole list failing.
  const row = ({ agent, st }: { agent: T.Agent; st: AgentSt }) => (
    <RowGuard key={agent.ref} title={agent.title || displayName(agent)} onOpen={() => onSelect({ kind: 'agent', ref: agent.ref })}>
      <AgentLine
        agent={agent}
        st={st}
        active={chat === agent.ref}
        live={live.has(agent.ref)}
        pr={rail.prs.get(agent.ref)}
        fleet={rail.fleetOf.get(agent.ref)}
        at={rail.lastReport.get(agent.ref)}
        report={rail.lastSummary.get(agent.ref)}
        adversarial={latestAdversarial(rail.events, agent.ref)}
        risk={st === 'review' ? risks.get(agent.ref) : undefined}
        question={rail.question(agent.ref)}
        usage={agent.state === 'running' ? usage.get(agent.ref) : undefined}
        hostMemory={hostMemory}
        disk={rail.disk.get(agent.ref)}
        seen={seen.has(agent.ref)}
        watch={watch}
        onOpen={onSelect}
      />
    </RowGuard>
  );

  // With several sessions the list is a block per session, the shown one's
  // first, each headed by its colour and topic and grouped by state inside;
  // the agents no open session owns come last, unheaded.
  const sessions = useQuery({ queryKey: ['leadSessions', project], queryFn: () => api.leadSessions(project) });
  const sessionList = sessions.data ?? [];
  const shown = pickSession(sessionList, useChosenSession(project));
  const seenSessions = useSeenAt();
  const blocks = sessionList.length >= 2 && shown ? [shown, ...sessionList.filter((x) => x.id !== shown.id)] : [];
  const only = (own: (a: T.Agent) => boolean) => groups.map((g) => ({ group: g.group, rows: g.rows.filter((r) => own(r.agent)) })).filter((g) => g.rows.length > 0);

  const renderGroups = (gs: typeof groups) =>
    gs.map(({ group, rows }) => {
        // Idle folds, as Finished did, unless the chat beside it is one of its.
        const folds = group === 'idle';
        const open = !folds || rail.showFinished || rows.some((r) => r.agent.ref === chat);
        const disk = folds ? rows.reduce((n, r) => n + (rail.disk.get(r.agent.ref) ?? 0), 0) : 0;
        const head = (
          <>
            {folds && <ChevronRight className={cn('size-3.5 shrink-0 transition-transform', open && 'rotate-90')} />}
            <span className="min-w-0 truncate">{t(groupLabel[group])}</span>
            <span className="tabular-nums text-faint">{rows.length}</span>
            {disk > 0 && (
              <span className="ml-auto inline-flex shrink-0 items-center gap-1 tabular-nums text-faint" title={t('agent.rail.stoppedTip')} data-list-disk>
                <HardDrive className="size-3" />
                {humanBytes(disk)}
              </span>
            )}
          </>
        );
        return (
          <section key={group} className="pt-1.5" data-list-group={group}>
            {folds ? (
              <button type="button" aria-expanded={open} onClick={() => rail.setShowFinished(!open)} className="flex h-7 w-full min-w-0 items-center gap-1.5 rounded-md px-2 text-left text-caption text-muted hover:bg-surface hover:text-primary" data-list-group-toggle>
                {head}
              </button>
            ) : (
              <h3 className="flex h-7 min-w-0 items-center gap-1.5 px-2 text-caption font-normal text-muted">
                {head}
                {group === 'review' && <ReviewOrderSwitch order={reviewOrder} className="-mr-1 ml-auto h-6 px-1.5 text-caption" />}
              </h3>
            )}
            {open && <div className="flex flex-col gap-px">{rows.map(row)}</div>}
          </section>
        );
    });

  // A block with something waiting on you goes above the blocks that only
  // work, whichever session is shown; otherwise the order stays (stable).
  const needsYou = (rows: typeof groups) => rows.some((g) => g.group === 'needs');
  const entries: { needs: boolean; node: React.ReactNode }[] = blocks.flatMap((sn) => {
    const rows = only((a) => a.leadSession === sn.id);
    if (rows.length === 0) return [];
    return [
      {
        needs: needsYou(rows),
        node: (
          <div key={sn.id} className="pt-2" data-session-color={sessionColor(sessionList, sn)} data-list-session={sn.id}>
            <div className="flex h-6 min-w-0 items-center gap-1.5 px-2 text-caption font-medium text-secondary">
              <span aria-hidden className="size-2 shrink-0 rounded-full" style={{ backgroundColor: 'var(--session)' }} />
              <span className="min-w-0 truncate">{sn.topic}</span>
              <SessionStatusMark session={sn} unread={sn.id !== shown?.id && isUnread(sn, seenSessions[sn.ref])} />
              <span className="tabular-nums font-normal text-faint">{rows.reduce((n, g) => n + g.rows.length, 0)}</span>
            </div>
            {renderGroups(rows)}
          </div>
        ),
      },
    ];
  });
  const others = blocks.length > 0 ? only((a) => !sessionList.some((x) => x.id === a.leadSession)) : [];
  if (others.length > 0) {
    entries.push({
      needs: needsYou(others),
      node: (
        <div key="other" className="pt-2" data-list-session="">
          <div className="flex h-6 min-w-0 items-center gap-1.5 px-2 text-caption font-medium text-secondary">
            <span className="min-w-0 truncate">{t('panel.session.other')}</span>
            <span className="tabular-nums font-normal text-faint">{others.reduce((n, g) => n + g.rows.length, 0)}</span>
          </div>
          {renderGroups(others)}
        </div>
      ),
    });
  }
  const ordered = entries.toSorted((x, y) => Number(y.needs) - Number(x.needs));

  return (
    <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-1.5 pb-3 pt-1" data-panel-list={project}>
      {!rail.loaded && <RailSkeleton />}
      {blocks.length === 0 && renderGroups(groups)}
      {ordered.map((x) => x.node)}
      {rail.remote.length > 0 && (
        <section className="pt-1.5" data-list-group="remote">
          <h3 className="flex h-7 min-w-0 items-center gap-1.5 px-2 text-caption font-normal text-muted">
            <span className="min-w-0 truncate">{t('panel.group.remote')}</span>
            <span className="tabular-nums text-faint">{rail.remote.length}</span>
          </h3>
          <div className="flex flex-col gap-px">
            {[...rail.remoteMoving, ...rail.remoteDone].map((a) => (
              <RowGuard key={`${a.machineId}/${a.name}`} title={a.title || a.name}>
                <RemoteLine project={project} agent={a} removable={!mirrored} />
              </RowGuard>
            ))}
          </div>
        </section>
      )}
      {rail.loaded && rail.mine.length === 0 && rail.remote.length === 0 && <RailEmpty project={name} onNewAgent={() => onNewAgent(project)} />}

      {/* The agents on computers that are off are there too (AwayAgents). */}
      {((past.data?.length ?? 0) > 0 || rail.away > 0) && (
        <button
          type="button"
          onClick={() => onSelect({ kind: 'work', project })}
          className="mt-1.5 flex w-full items-center gap-1.5 rounded-lg px-2 py-1.5 text-left text-caption text-subtle transition hover:bg-surface hover:text-primary"
          data-list-past
        >
          <Archive className="size-3.5 shrink-0" />
          {t('pastAgents.title')}
          {(past.data?.length ?? 0) > 0 && <span className="tabular-nums text-faint">· {past.data!.length >= 50 ? '50+' : past.data!.length}</span>}
          {rail.away > 0 && (
            <span className="min-w-0 truncate text-faint" data-list-away={rail.away}>
              · {t('panel.list.away', { count: rail.away })}
            </span>
          )}
        </button>
      )}
    </div>
  );
}

// shortAgo is timeAgo in a few characters, for a narrow row: "4m", "2h".
function shortAgo(t: ReturnType<typeof useT>, iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 45) return t('panel.list.agoNow');
  if (s < 3600) return t('panel.list.agoMinutes', { n: Math.max(1, Math.round(s / 60)) });
  if (s < 86400) return t('panel.list.agoHours', { n: Math.round(s / 3600) });
  return t('panel.list.agoDays', { n: Math.round(s / 86400) });
}

// heldOff is an agent On hold whose machine isn't running (T.Agent.hold).
const heldOff = (agent: T.Agent) => !!agent.hold && agent.state !== 'running' && agent.state !== 'paused';

// memShort is memory in a few characters: "1.4G", "820M".
const memShort = (n: number) => (n >= 1024 ** 3 ? `${(n / 1024 ** 3).toFixed(1)}G` : `${Math.round(n / 1024 ** 2)}M`);

// doingNow is the row's second line: the question it waits on you for, its
// permission request, its tool call or what it's writing while its turn
// runs, else what it last reported. tone colours what needs you.
function doingNow(t: ReturnType<typeof useT>, agent: T.Agent, st: AgentSt, last: T.ChatItem | undefined, question: string | undefined, report: string | undefined): { text?: string; tone?: 'needs' | 'error' } {
  if (question) return { text: question, tone: 'needs' };
  if (agent.chat === 'waiting') return { text: t('v2.tag.approval'), tone: 'needs' };
  if (agent.chat === 'running' && last) {
    if (last.tool) return { text: last.tool.command ? t('panel.list.running', { command: last.tool.command }) : last.tool.title };
    if (last.kind === 'assistant' && last.text) return { text: last.text.split('\n').find((l) => l.trim())?.trim() };
  }
  if (st === 'error') return { text: chatLabel(agent).text, tone: 'error' };
  // On hold, for memory with its place in line or after sitting idle: what
  // it is doing now, before what it last reported.
  const hold = machineHold(agent) ?? onHold(agent);
  if (hold) return { text: hold.text };
  return { text: report };
}

// SlotPreview is the live desktop on a row's monitor shown large beside the
// list after a short hover. While the pointer is on the monitor, it is the
// only tip: the row's own (its title=) is on the rest of the row.
function SlotPreview({ children, preview }: { children: ReactNode; preview: ReactNode }) {
  return (
    <TooltipPrimitive.Root delayDuration={350}>
      <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content side="left" align="start" sideOffset={14} collisionPadding={8} className="z-[60] w-[480px] max-w-[calc(100vw-16px)] animate-fade-in overflow-hidden rounded-lg border border-line-strong bg-terminal shadow-pop" data-list-preview>
          {preview}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  );
}

// AgentLine is one agent: its monitor (AgentMonitor), then its lines. The
// monitor acts out its state (monitorScreen), typing faster the more tool
// calls its chat made lately (typingPace), and holds its desktop, small and
// live, while it uses it; hovered, that shows large (SlotPreview). Beside it: its name, its number and the time since it last
// did anything; why it's where it is (doingNow, else its state) in its
// state's colour; and, small, its pull request, its machine's CPU and memory
// (amber when heavy), its disk, its changes and its model, the last to go
// when the row is too narrow. The rest (its status, how much of its context
// it used) is in the row's tooltip. A click opens its chat (with its Desktop
// in the panel); a right-click, its menu (AgentContextMenu). Its chat's
// latest items and session are read as the phone's list reads them
// (peekThread), kept current by the chat's events.
function AgentLine({ agent, st, active, live, pr, fleet, at, report, adversarial, risk, question, usage, hostMemory, disk, seen, watch, onOpen }: { agent: T.Agent; st: AgentSt; active: boolean; live: boolean; pr?: T.PullRequest; fleet?: T.FleetAgent; at?: string; report?: string; adversarial?: T.AdversarialReview; risk?: T.ReviewRisk; question?: string; usage?: { cpu?: number; memory?: number }; hostMemory?: number; disk?: number; seen: boolean; watch: (el: HTMLElement | null) => void; onOpen: (view: View) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const thread = useQuery({ queryKey: chatKey(agent.ref), queryFn: () => peekThread(queryClient, agent.ref), staleTime: 30_000 });
  const session = thread.data?.session;
  const title = agent.title || displayName(agent);
  const number = /^agent-(\d+)$/.exec(displayName(agent))?.[1];
  const now = doingNow(t, agent, st, thread.data?.items?.at(-1), question, report);
  // With nothing more to say, the row says its state.
  const reason = now.text || (st === 'review' ? t('panel.group.review') : chatLabel(agent).text);
  const load = usage && (usage.cpu !== undefined || usage.memory !== undefined) ? usage : undefined;
  const loadTip = load && t('panel.list.usage', { cpu: (load.cpu ?? 0).toFixed(1), memory: load.memory ? memShort(load.memory) : '–' });
  const modelOption = session?.options?.find((o) => o.category === 'model' && o.type === 'select');
  const modelChoice = modelOption?.choices.find((c) => c.value === modelOption.value);
  const model = modelOption && (modelChoice ? choiceName(modelChoice) : modelOption.value);
  const context = session?.contextSize ? t('panel.list.contextTip', { percent: Math.round(((session.contextUsed ?? 0) / session.contextSize) * 100), size: humanTokens(session.contextSize).replace(/\.0(?=[KMB])/, '') }) : undefined;
  const owner = useAgentSession(agent);
  const changes = fleet?.changes && fleet.changes.files > 0 ? fleet.changes : undefined;
  const when = fleet?.lastActive ?? at;
  const why = riskText(t, risk, true);
  const tip = [title, why && t('review.risk.hint', { why }), owner && t('sessions.owner', { topic: owner.session.topic }), statusTip(agent), pr && `#${pr.number} ${pr.title}`, live && t('panel.list.desktopLive'), loadTip, model, context, changes && `+${changes.insertions} −${changes.deletions} · ${t('panel.list.files', { count: changes.files })}`, disk !== undefined && `${t('agent.rail.machineDisk')}: ${humanBytes(disk)}`].filter(Boolean).join('\n');
  // On hold, its machine stopped: its screen is off, whatever group it is in.
  const screen = heldOff(agent) ? 'idle' : monitorScreen(st, { live, running: agent.state === 'running' });
  const pace = typingPace((thread.data?.items ?? []).filter((it) => it.tool).map((it) => it.createdAt));
  const monitor = (
    <span className="block shrink-0 pt-0.5" data-list-slot data-list-screen={screen}>
      <AgentMonitor ai={agent.ai} screen={screen} pace={pace} paused={!seen} desktop={<LiveDesktop agent={agent} small />} />
    </span>
  );
  return (
    <AgentContextMenu agent={agent} pr={pr} active={active} onSelect={onOpen}>
      {/* The row's button lies over it rather than around it: its PR chip and
          goal are controls of their own, raised above the button, not nested
          in it, which a screen reader takes as one control. */}
      <div
        ref={watch}
        className={cn('group relative flex w-full min-w-0 items-start gap-2.5 rounded-lg px-2 py-1.5 text-left transition-colors', active ? 'bg-surface-strong' : 'hover:bg-surface')}
        data-list-agent={agent.ref}
        data-list-st={st}
        data-list-live={live || undefined}
      >
        <button
          type="button"
          onClick={(e) => {
            if (e.button !== 0 || e.ctrlKey) return;
            onOpen({ kind: 'agent', ref: agent.ref });
          }}
          aria-current={active ? 'true' : undefined}
          aria-label={`${title}: ${reason}`}
          title={tip}
          className="absolute inset-0 z-0 rounded-lg outline-none"
        />
        {screen === 'desktop' ? <SlotPreview preview={<LiveDesktop agent={agent} />}>{monitor}</SlotPreview> : monitor}
        <span className="flex min-w-0 flex-1 flex-col self-stretch">
          <span className="flex min-w-0 items-center gap-1.5 leading-[18px]">
            <span className={cn('min-w-0 flex-1 truncate text-ui font-medium', active ? 'text-title' : st === 'done' ? 'text-subtle' : 'text-primary', !agent.title && 'font-mono text-caption')}>{title}</span>
            <FrozenBadge agent={agent} />
            <PlaceBadge agent={agent} />
            {agent.goal && (
              <span className="relative z-10 flex">
                <GoalChip goal={agent.goal} ai={agent.ai} compact />
              </span>
            )}
            {number && (
              <span className="shrink-0 text-caption tabular-nums text-faint" data-list-number>
                #{number}
              </span>
            )}
            {when && (
              <span className="shrink-0 text-caption tabular-nums text-faint" title={timeAgo(when)}>
                {shortAgo(t, when)}
              </span>
            )}
          </span>
          <span className={cn('flex min-w-0 items-center gap-1 text-caption leading-4', now.tone === 'needs' ? stTone('needs') : now.tone === 'error' ? stTone('error') : stTone(st))} data-list-now>
            {st === 'needs' && awaitsApproval(agent) && <ShieldAlert className="size-3 shrink-0" />}
            <span className="min-w-0 truncate">{reason}</span>
          </span>
          <RiskReason risk={risk} className="text-caption leading-4" />
          {agent.overlaps?.map((o) => {
            const text = t('agent.overlap', { agent: o.agent, files: o.files.join(', ') });
            return (
              <span key={o.agent} className="flex min-w-0 items-center gap-1 text-caption leading-4 text-amber-400" title={text} data-list-overlap>
                <TriangleAlert className="size-3 shrink-0" />
                <span className="min-w-0 truncate">{text}</span>
              </span>
            );
          })}
          <span className="mt-1 flex min-w-0 items-center gap-1.5 overflow-x-clip whitespace-nowrap text-micro leading-4 text-faint empty:hidden" data-list-meta>
            {agent.computer && <OnComputerBadge computer={agent.computer} />}
            {agent.stuck && (
              <span className="relative z-10 flex">
                <StuckBadge stuck={agent.stuck} />
              </span>
            )}
            {pr && (
              <span className="relative z-10 flex">
                <PrChip pr={pr} dataAttr="data-list-pr" />
              </span>
            )}
            {adversarial && (
              <span className="relative z-10 flex" data-list-adversarial>
                <AdversarialChip review={adversarial} />
              </span>
            )}
            {load && (
              <span className={cn('shrink-0 rounded font-mono tabular-nums', heavy(load, hostMemory) ? 'bg-amber-400/15 px-1 font-medium text-amber-300' : 'text-secondary')} data-list-usage data-list-heavy={heavy(load, hostMemory) || undefined}>
                {[load.cpu !== undefined && `${Math.round(load.cpu)}%`, load.memory && memShort(load.memory)].filter(Boolean).join(' · ')}
              </span>
            )}
            {disk !== undefined && (
              <span className="shrink-0 font-mono tabular-nums text-secondary" data-list-disk>
                {humanBytes(disk)}
              </span>
            )}
            {changes && (
              <span className="min-w-0 truncate tabular-nums" data-list-changes>
                <span className="text-emerald-300/80">+{changes.insertions}</span> <span className="text-rose-300/80">−{changes.deletions}</span>
              </span>
            )}
            {model && <span className="shrink-0">{model}</span>}
          </span>
        </span>
      </div>
    </AgentContextMenu>
  );
}

// RemoteLine is an agent the project's lead runs on another computer: one of
// the hub account's, or a paired AgentBox's, which is yours when you are that
// AgentBox (T.RemoteAgent.here). The daemon keeps what its notices last said,
// not the agent, so the row opens nothing here: the project's chat directs
// it, and its tooltip says what it last reported.
// One of the user's other computers' agents in a synced project (synced) can
// be carried on here: "Continue here" (ContinueHereDialog). Any is removed
// from this computer's lists by its right-click menu (RemoveRemoteDialog).
function RemoteLine({ project, agent: a, removable }: { project: string; agent: T.RemoteAgent; removable: boolean }) {
  const t = useT();
  const [continuing, setContinuing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const status: Record<string, MessageKey> = {
    creating: 'panel.remote.creating',
    working: 'panel.remote.working',
    asking: 'panel.remote.asking',
    done: 'panel.remote.done',
    failed: 'panel.remote.failed',
    retired: 'panel.remote.retired',
  };
  const where = a.here ? t('panel.remote.mine') : t('panel.remote.on', { machine: a.machine });
  const tone: AgentSt = a.status === 'asking' ? 'needs' : a.status === 'failed' ? 'error' : a.status === 'creating' || a.status === 'working' ? 'working' : 'done';
  const row = (
    <Tip side="left" className="max-w-72" label={[a.title || a.name, a.summary, a.prUrl].filter(Boolean).join('\n')}>
      <div
        className="flex w-full min-w-0 items-start gap-2.5 rounded-lg px-2 py-1.5"
        data-remote-agent={`${a.name}@${a.machine}`}
        data-remote-here={a.here || undefined}
        data-remote-synced={a.synced || undefined}
      >
        <span className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-line-faint bg-surface text-subtle">
          {a.here ? <Laptop className="size-4" /> : <Server className="size-4" />}
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 items-center gap-1.5 leading-[18px]">
            <span className="min-w-0 flex-1 truncate text-ui font-medium text-primary">{a.title || a.name}</span>
            <span className="shrink-0 text-caption tabular-nums text-faint" title={timeAgo(a.updatedAt)}>
              {shortAgo(t, a.updatedAt)}
            </span>
          </span>
          <span className={cn('min-w-0 truncate text-caption leading-4', stTone(tone))} data-remote-status={a.status}>
            {status[a.status] ? t(status[a.status]) : a.status}
          </span>
          <span className="mt-1 flex min-w-0 items-center gap-1.5 text-micro leading-4 text-faint">
            <span className={cn('min-w-0 truncate rounded px-1', a.here ? 'bg-brand-500/15 text-brand-200' : 'bg-surface-raised text-subtle')} data-remote-machine>
              {a.synced ? t('panel.remote.synced', { machine: a.machine }) : where}
            </span>
            <span className="shrink-0 font-mono">{a.name}</span>
            {a.synced && !a.here && (
              <button
                type="button"
                className="ml-auto shrink-0 rounded px-1 text-micro font-medium text-brand-200 hover:bg-surface-raised"
                onClick={() => setContinuing(true)}
                data-continue-here-open={a.name}
              >
                {t('agent.continueHere.button')}
              </button>
            )}
          </span>
        </span>
      </div>
    </Tip>
  );
  return (
    <>
      {removable ? (
        <ContextMenu>
          <ContextMenuTrigger asChild>
            <div>{row}</div>
          </ContextMenuTrigger>
          <ContextMenuContent>
            {a.synced && !a.here && (
              <>
                <ContextMenuItem icon={ArrowRightLeft} onSelect={() => setContinuing(true)}>
                  {t('agent.continueHere.button')}
                </ContextMenuItem>
                <ContextMenuSeparator />
              </>
            )}
            <ContextMenuItem icon={ListX} onSelect={() => setRemoving(true)} data-menu-remove-remote>
              {t('agent.removeRemote.menu')}
            </ContextMenuItem>
          </ContextMenuContent>
        </ContextMenu>
      ) : (
        row
      )}
      {removing && <RemoveRemoteDialog project={project} agent={a} open={removing} onOpenChange={setRemoving} />}
      {continuing && <ContinueHereDialog project={project} agent={a} open={continuing} onOpenChange={setContinuing} />}
    </>
  );
}

// stName is each state's name, for a tile's tooltip.
const stName: Record<AgentSt, MessageKey> = { needs: 'v2.st.needs', error: 'v2.st.error', review: 'v2.st.review', working: 'v2.st.working', done: 'v2.st.done' };

// AgentStrip is the list folded, as it is beside a narrow chat: a strip of
// tiny monitors (AgentMonitor tiny) in the list's order, each acting out the
// agent's state round its initials, or its number where two share them
// (lib/agentCounts.ts tileLabels), so agents on the same AI tool aren't a
// column of the same icon. A click opens the agent's chat; the arrow on top
// unfolds the list.
export function AgentStrip({ project, chat, onSelect, onUnfold }: { project: string; chat: string; onSelect: (view: View) => void; onUnfold: () => void }) {
  const t = useT();
  const { live, groups } = useListAgents(project);
  const { seen, watch } = useSeenRows();
  const rows = groups.flatMap((g) => g.rows);
  const labels = tileLabels(rows.map((r) => r.agent));
  return (
    <div className="flex min-h-0 w-full flex-col items-center gap-1 overflow-y-auto overflow-x-hidden py-1.5" data-panel-strip={project}>
      <Tip label={t('panel.list.unfold')} side="left">
        <button type="button" aria-label={t('panel.list.unfold')} onClick={onUnfold} className="mb-1 rounded-md p-1.5 text-subtle transition hover:bg-surface-strong hover:text-primary" data-panel-unfold>
          <ChevronsLeft className="size-4" />
        </button>
      </Tip>
      {rows.map(({ agent, st }) => {
        const label = `${agent.title || agent.name} · ${t(stName[st])}`;
        const screen = heldOff(agent) ? 'idle' : monitorScreen(st, { live: live.has(agent.ref), running: agent.state === 'running' });
        return (
          <Tip key={agent.ref} label={label} side="left">
            <button
              ref={watch}
              type="button"
              aria-label={label}
              onClick={() => onSelect({ kind: 'agent', ref: agent.ref })}
              className={cn('group relative rounded-lg px-0.5 pb-0.5 pt-1.5 transition hover:bg-surface-strong', chat === agent.ref && 'bg-surface-strong')}
              data-strip-agent={agent.ref}
              data-strip-st={st}
            >
              <AgentMonitor ai={agent.ai} screen={screen} tiny label={labels.get(agent.ref)} paused={!seen.has(agent.ref)} />
            </button>
          </Tip>
        );
      })}
    </div>
  );
}

// ——— What was the agent rail's ———

// useRailAgents is what the panel list reads of a project's agents: its
// agents in order, those still at something and the finished ones, each one's
// pull request, when it last reported and what, whether it asks you
// something, each one's fleet entry (its changes, last activity) and its
// question.
function useRailAgents(project: string | null) {
  const enabled = project !== null;
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled });
  // Pull requests come from the fleet, which already carries one per agent,
  // matched against the repository list the daemon keeps (D54). ['agents'] is
  // every project's agents and would have to read GitHub per project to say
  // the same thing. It polls slowly: what moves in between arrives as an
  // event.
  const fleet = useQuery({
    queryKey: ['fleet', project],
    queryFn: () => api.fleet(project as string),
    enabled,
    refetchInterval: 30_000,
  });
  // When each agent last reported, for the time on its row, and whether it
  // has a question waiting on you, for its avatar.
  const events = useQuery({ queryKey: ['agentEvents', project], queryFn: () => api.agentEvents(project as string), enabled });
  const questions = useQuery({ queryKey: ['questions', project], queryFn: () => api.questions(project as string), enabled });
  // The lead's own state, for its avatar: whether it's mid-turn or asking.
  const lead = useQuery({ queryKey: ['projectChat', project], queryFn: () => api.projectChat(project as string), enabled });
  const [showFinished, setShowFinished] = useShowFinished();

  // The events arrive newest first, so the first one seen is each agent's last.
  // Freeing its Docker space on stop is the daemon's doing, not a report.
  const lastReport = new Map<string, string>();
  // Nor is the adversarial review of its work (AdversarialChip shows it).
  for (const ev of events.data ?? []) if (ev.kind !== 'docker_pruned' && ev.kind !== 'adversarial_review' && !lastReport.has(ev.ref)) lastReport.set(ev.ref, ev.at);
  // And what the latest one with words said, for v2's list.
  const lastSummary = new Map<string, string>();
  for (const ev of events.data ?? []) if (ev.summary && !lastSummary.has(ev.ref)) lastSummary.set(ev.ref, ev.summary);
  const asking = (agent: T.Agent) => isAsking(questions.data, agent.ref);
  // What needs you first, a pending question included (rank takes it in).
  const mine = (agents.data ?? []).filter((a) => a.project === project).toSorted((a, b) => rank(a, asking(a)) - rank(b, asking(b)));
  // An agent with a question waiting on you stays on top, whatever its chat is doing.
  const moving = mine.filter((a) => !settled(a) || asking(a));
  const finished = mine.filter((a) => settled(a) && !asking(a));
  // The finished ones whose machine is stopped but still on disk, 5–12 GB
  // each, are never folded away with the rest (StoppedSection), and say how
  // much they hold: measuring a stopped volume is one Incus query each, so
  // it is read only when there are some, and slowly.
  const stopped = finished.filter((a) => a.state === 'stopped');
  const done = finished.filter((a) => a.state !== 'stopped');
  const server = useServer();
  const machines = useQuery({
    queryKey: ['stoppedMachines', project],
    queryFn: () => api.stoppedMachines(project as string, false),
    // An AgentBox server keeps no stopped machines (lib/server.ts).
    enabled: enabled && stopped.length > 0 && !server,
    refetchInterval: 60_000,
  });
  const disk = new Map((machines.data?.machines ?? []).map((m) => [m.ref, m.machine]));
  const prs = new Map((fleet.data?.agents ?? []).map((a) => [a.ref, a.pr]));
  const fleetOf = new Map((fleet.data?.agents ?? []).map((a) => [a.ref, a]));
  const mood = (agent: T.Agent) => avatarMood(agent, asking(agent));
  // The question it waits on you for, in its words.
  const question = (ref: string) => (questions.data ?? []).find((q) => q.ref === ref && isAsking([q], ref))?.question;
  // The agents the lead runs on other machines of the hub account, as their
  // notices last described them: the daemon keeps those, not the agents.
  // They sit among the rest: still at something with the moving ones,
  // finished, failed or retired with the finished.
  // Those of a Connect computer that come as mounted agents too (their
  // computer's agents, in this project) are rows of their own.
  const remote = withoutMounted(fleet.data?.remote ?? [], agents.data ?? [], project ?? '');
  const away = awayAgents(fleet.data).length;
  const remoteMoving = remote.filter((a) => ['creating', 'working', 'asking'].includes(a.status));
  const remoteDone = remote.filter((a) => !remoteMoving.includes(a));
  return { agents, loaded: !!agents.data, lead, mine, moving, finished, stopped, done, disk, prs, fleetOf, lastReport, lastSummary, events: events.data, asking, question, mood, showFinished, setShowFinished, remote, away, remoteMoving, remoteDone };
}

// RowGuard is one row of the list, which, should it fail to render, is its
// title alone (and still opens its chat, when it has one) rather than taking
// the list down with it: another computer's agents come as it last synced
// them, in whatever shape that daemon had.
function RowGuard({ title, onOpen, children }: { title: string; onOpen?: () => void; children: React.ReactNode }) {
  const t = useT();
  const fallback = (
    <button
      type="button"
      disabled={!onOpen}
      onClick={onOpen}
      className="flex w-full min-w-0 flex-col rounded-lg px-2 py-1.5 text-left transition-colors enabled:hover:bg-surface"
      data-list-row-failed
    >
      <span className="w-full truncate text-ui font-medium text-primary">{title}</span>
      <span className="w-full truncate text-caption text-subtle">{t('panel.list.rowFailed')}</span>
    </button>
  );
  return <ErrorBoundary fallback={fallback}>{children}</ErrorBoundary>;
}

// RailSkeleton is rows where the agents will be until the first list
// arrives: "No agents yet" would be a guess.
function RailSkeleton() {
  return (
    <div aria-busy data-rail-loading>
      {skeletonWidths.slice(0, 3).map((width) => (
        <div key={width} className="flex items-center gap-2.5 px-2.5 py-2 xl:py-2.5">
          <Skeleton className="size-10 shrink-0 rounded-xl" />
          <span className="grid min-w-0 flex-1 gap-1.5">
            <Skeleton className={cn('h-3.5', width)} />
            <Skeleton className="h-2.5 w-1/3" />
          </span>
        </div>
      ))}
    </div>
  );
}

// RailEmpty is a project with no agents, and the button to start one.
function RailEmpty({ project, onNewAgent }: { project: string; onNewAgent: () => void }) {
  const t = useT();
  return (
    <div className="mt-2 grid justify-items-center gap-2 px-2 py-8 text-center">
      <p className="text-ui leading-relaxed text-subtle">{t('agent.rail.empty', { project })}</p>
      <button className="flex items-center gap-1.5 rounded-lg border border-line-faint px-2.5 py-1.5 text-ui text-tertiary transition hover:bg-surface-raised" onClick={onNewAgent}>
        <Plus className="size-3.5" />
        {t('agent.rail.newAgent')}
      </button>
    </div>
  );
}

// Whether the Finished section is open, kept in this browser like the fold.
// Closed until somebody opens it.
const finishedKey = 'agentbox.rail.finished';

function useShowFinished(): [boolean, (open: boolean) => void] {
  const [open, set] = useState(() => localStorage.getItem(finishedKey) === '1');
  return [
    open,
    (next: boolean) => {
      localStorage.setItem(finishedKey, next ? '1' : '0');
      set(next);
    },
  ];
}
