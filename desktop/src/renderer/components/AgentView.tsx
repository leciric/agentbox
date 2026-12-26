import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowLeft,
  Box,
  Camera,
  ChevronDown,
  CircleX,
  Cloud,
  CodeXml,
  Copy,
  Ellipsis,
  GitBranch,
  GitPullRequest,
  KeyRound,
  LoaderCircle,
  Network,
  Pause,
  Pencil,
  Play,
  Plug,
  Settings,
  Smartphone,
  Square,
  SquareTerminal,
} from 'lucide-react';
import { useEffect, useRef, useState, type ComponentType, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { LeadName } from '../../shared/api';
import type { View } from '../App';
import { lifecycleActions, usesChat, type LifecycleAction } from '../lib/agentActions';
import { poolOf } from '../lib/placement';
import { PoolWait } from './Placement';
import { awaiting, chatLabel, prState, statusTip, type StatusTone } from '../lib/agentStatus';
import { api, isLeadName, type AgentAction } from '../lib/api';
import { composeIn } from '../lib/drafts';
import { openInEditor, useEditor } from '../lib/editor';
import { displayName, offline } from '../lib/agentName';
import { useShownAgent } from '../lib/useShownAgent';
import { UntrustedBadge } from './ForkPull';
import { OnComputerBadge } from './OnComputerBadge';
import { useChatOpenAt } from '../lib/reveal';
import { useAgentPr, useAgentReview, type Wake } from './v2/ReviewV2';
import { useT, type MessageKey } from '../lib/i18n';
import { agentPlace, type AgentPlaceName, type AgentSection, type AgentTab } from '../lib/tabs';
import { agentTabFeatures, countFeature } from '../lib/usageStats';
import { cn, errorMessage } from '../lib/utils';
import { AndroidTab } from './AndroidTab';
import { BrowserTab } from './BrowserTab';
import { ChatTab, useChatMenu } from './chat/ChatTab';
import { ConnectorsTab } from './ConnectorsTab';
import { DestroyAgentDialog } from './DestroyAgentDialog';
import { MediaView } from './media/MediaView';
import { OverviewTab } from './OverviewTab';
import { SecretsTab } from './SecretsTab';
import { SettingsSections, type SettingsSection } from './SettingsSections';
import { SnapshotsTab } from './SnapshotsTab';
import { AgentInfoCard } from './AgentInfoCard';
import { LiveAgentAvatar, StatusDot } from './state';
import { TerminalTab } from './TerminalTab';
import { Button } from './ui/button';
import { Notice } from './ui/card';
import { Badge, type BadgeVariant } from './ui/badge';
import { Menu, MenuContent, MenuItem, MenuMore, MenuSeparator, MenuTrigger } from './ui/menu';
import { Popover, PopoverContent, PopoverTrigger } from './ui/popover';
import { Tabs, TabsContent } from './ui/tabs';
import { Tip } from './ui/tooltip';
import { PanelButton } from './v2/PanelButton';
import { AgentMachineBar } from './v2/AgentMachineBar';
import { GoalBar, GoalDialog, GoalIcon } from './GoalEditor';

// An agent's Settings tab: what it says about the agent's machine, code and AI
// tool (OverviewTab), and the secrets and connectors only it gets.
const agentSettingsSections = (t: ReturnType<typeof useT>): SettingsSection<AgentSection>[] => [
  { id: 'machine', title: t('agent.section.machine'), icon: Box },
  { id: 'code', title: t('agent.section.code'), icon: GitBranch },
  { id: 'ai', title: t('agent.section.ai'), icon: SquareTerminal },
  { id: 'secrets', title: t('agent.section.secrets'), icon: KeyRound },
  { id: 'connectors', title: t('agent.section.connectors'), icon: Plug },
];

const placeLabel: Record<string, MessageKey> = {
  settings: 'agent.tab.settings',
  snapshots: 'agent.tab.snapshots',
  android: 'agent.tab.android',
  terminal: 'agent.tab.terminal',
  browser: 'agent.tab.desktop',
  media: 'agent.tab.media',
};

export function AgentView({
  agentRef,
  tab,
  onTab,
  onSelect,
  chatCard,
}: {
  agentRef: string;
  tab?: AgentPlaceName; // a tab or a section of Settings (lib/tabs.ts); unset opens the agent's first tab
  onTab: (tab: AgentPlaceName) => void;
  onSelect: (view: View) => void;
  // Over the chat's composer: the review card (v2/ReviewV2.tsx).
  chatCard?: (agent: T.Agent, wake?: Wake) => ReactNode;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  // A message of this chat the search palette opened.
  const [refProject, refName] = agentRef.split('/');
  const openAt = useChatOpenAt(refProject, refName);
  const { agent } = useShownAgent(agentRef);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // A pool's machine is a pod, with none of Incus's snapshots, GPU or Android.
  const pool = poolOf(agent?.placement);
  const android = useQuery({ queryKey: ['android', agentRef], queryFn: () => api.android(agentRef), enabled: agent?.state === 'running' && !pool });
  // Only Android projects get the tab, unless an emulator was started anyway.
  const hasAndroid = !pool && (projects.data?.some((p) => p.name === agent?.project && p.android) || android.data?.running === true);
  // v2's ⋯ names Snapshots and Android by what they start until there is something in them.
  const snapshots = useQuery({ queryKey: ['snapshots', agentRef], queryFn: () => api.snapshots(agentRef), enabled: !!agent && !pool });
  // Its pull request, the one its review card and its row in the panel name too.
  const pr = useAgentPr({ ref: agentRef, project: refProject });
  // The code editor its worktree opens in (lib/editor.ts), when one is found.
  const editor = useEditor();
  const chatMenu = useChatMenu(agent && usesChat(agent) ? agent : undefined);
  const [destroying, setDestroying] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [editingGoal, setEditingGoal] = useState(false);
  // A tab opened on purpose, by its tab, a link or the agent's menu; the one
  // an agent opens on by itself isn't counted.
  useEffect(() => countFeature(tab && agentTabFeatures[tab]), [tab, agentRef]);
  // The daemon is told this agent is the one shown, now and while it stays
  // open (its word lasts 90 seconds): its builds go first while memory is
  // short, and one On hold after sitting idle starts again.
  const isLead = isLeadName(refName);
  useEffect(() => {
    if (!agentRef || isLead) return;
    const say = () => void api.viewAgent(agentRef).catch(() => {});
    say();
    const every = window.setInterval(() => {
      if (document.visibilityState === 'visible') say();
    }, 45_000);
    return () => window.clearInterval(every);
  }, [agentRef, isLead]);

  const replace = (updated: T.Agent) =>
    queryClient.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === updated.ref ? updated : a)));
  const action = useMutation({ mutationFn: (name: AgentAction) => api.agentAction(agentRef, name), onSuccess: replace });
  const rename = useMutation({
    mutationFn: (title: string) => api.updateAgent(agentRef, { title }),
    onSuccess: (updated) => {
      replace(updated);
      toast(updated.title ? t('agent.view.titled', { title: updated.title }) : t('agent.view.titleCleared'));
    },
  });

  const run = (name: AgentAction) => action.mutate(name);
  const busy = action.isPending;
  // An agent you use through the chat opens on it; one you use from the terminal has no Chat tab.
  const chatty = !!agent && usesChat(agent);
  const place = agentPlace(tab);
  const active: AgentTab = !place.tab || (place.tab === 'chat' && !chatty) ? (chatty ? 'chat' : 'terminal') : place.tab;
  // An agent mounted from another Connect computer (lib/agentName.ts) works as
  // one of this computer's through its daemon, but its paths are that
  // computer's: no copying them, no editor here. While that computer is
  // offline it's its last synced state, read-only.
  const mounted = !!agent?.computer;
  const away = offline(agent);
  const actions = away ? [] : lifecycleActions(agent?.state ?? '', !!pool);
  const editorHere = mounted ? undefined : editor;
  const primary = actions.find((name) => lifecycleButton[name].primary);
  // The chat's New chat is the header's icon, and its ⋯ has the agent's own
  // items, five or so, with the copies and Reload tools under More.
  const copies = agent && !mounted && (
    <>
      {agent.ip && (
        <MenuItem
          icon={Network}
          hint={<span className="font-mono">{agent.ip}</span>}
          onSelect={() => {
            window.agentbox.copyText(agent.ip);
            toast(t('agent.view.copiedIp'));
          }}
        >
          {t('agent.view.copyIp')}
        </MenuItem>
      )}
      <MenuItem
        icon={Copy}
        onSelect={() => {
          window.agentbox.copyText(agent.worktree);
          toast(t('agent.view.copiedWorktree'));
        }}
      >
        {t('agent.view.copyWorktree')}
      </MenuItem>
      <MenuItem
        icon={SquareTerminal}
        onSelect={() => {
          window.agentbox.copyText(`agentbox shell ${agent.ref}`);
          toast(t('common.copied'), { description: `agentbox shell ${agent.ref}` });
        }}
      >
        {t('agent.view.copyShell')}
      </MenuItem>
    </>
  );
  const menuItems = agent && (
    <>
      {actions
        .filter((name) => name !== primary)
        .map((name) => (
          <MenuItem key={name} icon={lifecycleButton[name].icon} disabled={busy} onSelect={() => run(name)}>
            {t(lifecycleButton[name].label)}
          </MenuItem>
        ))}
      {!away && (
        <MenuItem icon={Pencil} onSelect={() => setEditingTitle(true)}>
          {t('agent.view.editTitle')}
        </MenuItem>
      )}
      {!away && usesChat(agent) && (
        <MenuItem icon={GoalIcon} onSelect={() => setEditingGoal(true)} data-agent-menu-goal>
          {t(agent.goal && agent.goal.status === 'active' ? 'goal.menu.edit' : 'goal.menu.set')}
        </MenuItem>
      )}
      {editorHere && (
        <MenuItem icon={CodeXml} onSelect={() => void openInEditor(editorHere, agent)} data-agent-menu-editor>
          {t('agent.view.openInEditor', { editor: editorHere.name })}
        </MenuItem>
      )}
      <MenuItem icon={Settings} onSelect={() => onTab('machine')}>
        {t('agent.tab.settings')}
      </MenuItem>
      {!pool && (
        <MenuItem icon={Camera} onSelect={() => onTab('snapshots')}>
          {t((snapshots.data?.length ?? 0) > 0 ? 'agent.tab.snapshots' : 'agent.view.openSnapshots')}
        </MenuItem>
      )}
      {hasAndroid && (
        <MenuItem icon={Smartphone} onSelect={() => onTab('android')}>
          {t(android.data?.running ? 'agent.tab.android' : 'agent.view.openAndroid')}
        </MenuItem>
      )}
      {(copies || (chatMenu && active === 'chat')) && (
        <MenuMore label={t('common.more')}>
          {copies}
          {chatMenu && active === 'chat' && chatMenu.reload}
        </MenuMore>
      )}
      {!away && (
        <>
          <MenuSeparator />
          <MenuItem icon={CircleX} destructive onSelect={() => setDestroying(true)}>
            {t('agent.view.destroy')}
          </MenuItem>
        </>
      )}
    </>
  );

  if (!agent) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-subtle">
        <LoaderCircle className="mr-2 size-4 animate-spin" />
        {t('agent.view.loading', { ref: agentRef })}
      </div>
    );
  }

  // Media's empty state asks the lead, in its chat, to have this agent record its work.
  const askLead = () => {
    composeIn(`${agent.project}/${LeadName}`, t('agent.mediaTab.askText', { agent: displayName(agent) }));
    onSelect({ kind: 'project', project: agent.project });
  };
  const error = action.error ?? rename.error;

  // The header has the agent's title, its state as one badge, which opens its
  // details (the machine's IP and resources, its AI tool and accounts), and
  // its pull request or else its branch. Of the lifecycle actions only one
  // that brings it back stays in view; the rest are in the ⋯ menu, with the
  // chat's own while the chat is open.

  return (
    <div className={'flex h-full flex-col bg-chat'}>
      {/* The title and its chips wrap among themselves; the buttons stay on the
          first row, at the right, however narrow the column gets. */}
      <div className="flex shrink-0 items-start gap-x-3 px-4 py-2.5 md:px-6">
        <LiveAgentAvatar agent={agent} />
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-2 self-center">
          {/* The top bar's breadcrumb names it once (its h1): here only while
              it's renamed, from the ⋯. */}
          {editingTitle && <AgentTitle agent={agent} editing={editingTitle} onEditing={setEditingTitle} onSave={(title) => rename.mutate(title)} />}
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <StatusDetails agent={agent} pr={pr} />
            {agent.computer && <OnComputerBadge computer={agent.computer} className="py-0.5 text-caption" />}
            {agent.untrusted && <UntrustedBadge pull={agent.untrusted} />}
            {pool && (
              <Chip icon={Cloud} label={t('agent.pool.chipTip', { pool })} data-agent-pool={pool}>
                {t('agent.pool.chip', { pool })}
              </Chip>
            )}
            {pr ? (
              <Chip icon={GitPullRequest} mono label={pr.title} onClick={() => void window.agentbox.openExternal(pr.url)}>
                #{pr.number} {prState(pr)}
              </Chip>
            ) : (
              <Chip icon={GitBranch} mono label={t('agent.view.branch')}>
                {agent.branch}
              </Chip>
            )}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5 self-center">
          {busy && <LoaderCircle className="size-4 animate-spin text-subtle" />}
          {primary && (
            <Button size="sm" variant="primary" disabled={busy} onClick={() => run(primary)}>
              <Play />
              {t(lifecycleButton[primary].label)}
            </Button>
          )}
          {active === 'chat' && !away && chatMenu?.buttons}
          {editorHere && (
            <Tip label={t('agent.view.openInEditor', { editor: editorHere.name })}>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t('agent.view.openInEditor', { editor: editorHere.name })}
                onClick={() => void openInEditor(editorHere, agent)}
                data-agent-open-editor
              >
                <CodeXml />
              </Button>
            </Tip>
          )}
          <Menu>
            <MenuTrigger asChild>
              <Button size="icon-sm" variant="ghost" aria-label={t('agent.view.moreActions')} data-agent-menu>
                <Ellipsis />
              </Button>
            </MenuTrigger>
            <MenuContent>{menuItems}</MenuContent>
          </Menu>
          <PanelButton project={agent.project} chat={agent.ref} />
        </div>
      </div>
      {error && (
        <div className="px-4 pb-3 md:px-6">
          <Notice>{errorMessage(error)}</Notice>
        </div>
      )}
      {away && agent.computer && (
        <div className="px-4 pb-3 md:px-6" data-agent-computer-offline>
          <Notice tone="warning">{t('agent.computerOffline', { computer: agent.computer.name || agent.computer.id })}</Notice>
        </div>
      )}
      <GoalBar agent={agent} onEdit={() => setEditingGoal(true)} />
      <GoalDialog agent={agent} open={editingGoal} onClose={() => setEditingGoal(false)} />
      <AgentMachineBar agent={agent} />
      <PoolWait agent={agent} />

      <Tabs value={active} onValueChange={(value) => onTab(value as AgentTab)} className="flex min-h-0 flex-1 flex-col">
        {chatty && active !== 'chat' && (
          <div className="flex shrink-0 items-center gap-2 px-4 pb-2 md:px-6">
            <Button size="sm" variant="ghost" onClick={() => onTab('chat')}>
              <ArrowLeft />
              {t('agent.view.backToChat')}
            </Button>
            <span className="text-sm text-subtle">{t(placeLabel[active])}</span>
          </div>
        )}
        <div className={cn('flex min-h-0 flex-1 flex-col overflow-hidden', active !== 'chat' && 'mx-2 mb-2 rounded-2xl border border-line bg-sunken shadow-[0_30px_80px_-40px_var(--ab-shadow-deep)] md:mx-6 md:mb-6')}>
          {chatty && (
            <TabsContent value="chat" className="flex flex-col">
              <ChatTab agent={agent} starting={busy} onStart={() => run(agent.state === 'paused' ? 'resume' : 'start')} onOpenAgent={(ref) => onSelect({ kind: 'agent', ref })} openAt={openAt} aboveComposer={chatCard && ((wake) => chatCard(agent, wake))} offlineNote={away ? t('agent.computerOfflineNote') : undefined} />
            </TabsContent>
          )}
          <TabsContent value="terminal" className="flex flex-col">
            <TerminalTab agent={agent} starting={busy} onStart={() => run(agent.state === 'paused' ? 'resume' : 'start')} />
          </TabsContent>
          <TabsContent value="browser" className="flex flex-col">
            <BrowserTab agent={agent} onOpenMedia={() => onTab('media')} />
          </TabsContent>
          <TabsContent value="android" className="flex flex-col">
            <AndroidTab agent={agent} onOpenMedia={() => onTab('media')} onSetup={() => onSelect({ kind: 'settings' })} />
          </TabsContent>
          <TabsContent value="media" className="flex flex-col">
            <MediaView key={agent.ref} agent={agent} onSelect={onSelect} onAskLead={askLead} />
          </TabsContent>
          <TabsContent value="settings" className="flex flex-col">
            <SettingsSections label={t('agent.view.settingsOf', { name: agent.title || displayName(agent) })} sections={agentSettingsSections(t)} value={place.section} onValueChange={onTab}>
              {(place.section === 'machine' || place.section === 'code' || place.section === 'ai') && <OverviewTab agent={agent} section={place.section} />}
              {place.section === 'secrets' && <SecretsTab target={agent.ref} />}
              {place.section === 'connectors' && <ConnectorsTab target={agent.ref} />}
            </SettingsSections>
          </TabsContent>
          <TabsContent value="snapshots">
            {pool ? (
              <div className="p-5">
                <Notice tone="info">{t('agent.pool.noSnapshots')}</Notice>
              </div>
            ) : (
              <SnapshotsTab agent={agent} onOpenAgent={(ref) => onSelect({ kind: 'agent', ref })} />
            )}
          </TabsContent>
        </div>
      </Tabs>

      {chatMenu?.dialogs}
      <DestroyAgentDialog
        agent={agent}
        open={destroying}
        onOpenChange={setDestroying}
        onDestroyed={() => onSelect({ kind: 'project', project: agent.project })}
      />
    </div>
  );
}


// The header's button for each lifecycle action lifecycleActions allows; the
// one that brings the agent back is the primary.
const lifecycleButton: Record<LifecycleAction, { icon: ComponentType; label: MessageKey; primary?: boolean }> = {
  pause: { icon: Pause, label: 'agent.action.pause' },
  resume: { icon: Play, label: 'agent.action.resume', primary: true },
  start: { icon: Play, label: 'common.start', primary: true },
  stop: { icon: Square, label: 'common.stop' },
};

function AgentTitle({ agent, editing, onEditing, onSave }: { agent: T.Agent; editing: boolean; onEditing: (editing: boolean) => void; onSave: (title: string) => void }) {
  const t = useT();
  const [value, setValue] = useState(agent.title);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!editing) return;
    setValue(agent.title);
    requestAnimationFrame(() => input.current?.select());
  }, [editing, agent.title]);

  const finish = (save: boolean) => {
    if (save && value.trim() !== agent.title) onSave(value);
    onEditing(false);
  };

  if (editing) {
    return (
      <input
        ref={input}
        aria-label={t('agent.view.agentTitle')}
        value={value}
        maxLength={80}
        placeholder={t('agent.view.titlePlaceholder', { name: displayName(agent) })}
        onChange={(event) => setValue(event.target.value)}
        onBlur={() => finish(true)}
        onKeyDown={(event) => {
          if (event.key === 'Enter') finish(true);
          if (event.key === 'Escape') finish(false);
        }}
        className="w-full max-w-64 rounded-lg border border-brand-400/40 bg-well px-2 py-0.5 text-heading font-semibold tracking-tight text-title outline-none ring-2 ring-brand-400/20 placeholder:text-faint"
      />
    );
  }
  return (
    <button className="group flex min-w-24 max-w-64 shrink items-center gap-1.5 text-left" onClick={() => onEditing(true)} aria-label={t('agent.view.editTitleLabel')}>
      <span className="truncate text-heading font-semibold tracking-tight text-title">{agent.title || displayName(agent)}</span>
      {!agent.title && <span className="hidden shrink-0 text-xs text-faint opacity-0 transition group-hover:opacity-100 sm:inline">{t('agent.view.addTitle')}</span>}
      <Pencil className="size-3.5 shrink-0 text-faint opacity-0 transition group-hover:opacity-100" />
    </button>
  );
}

function Chip({
  icon: Icon,
  mono,
  label,
  onClick,
  children,
  ...data
}: {
  icon: ComponentType<{ className?: string }>;
  mono?: boolean;
  label: string;
  onClick?: () => void;
  children: ReactNode;
  [attr: `data-${string}`]: string | undefined;
}) {
  const className = cn(
    'inline-flex max-w-[280px] items-center gap-1.5 rounded-md border border-line bg-surface-faint px-2 py-0.5 text-caption text-muted',
    mono && 'font-mono text-caption',
    onClick && 'transition hover:bg-surface-raised hover:text-secondary',
  );
  const content = (
    <>
      <Icon className="size-3 shrink-0 text-subtle" />
      <span className="truncate">{children}</span>
    </>
  );
  return (
    <Tip label={label}>
      {onClick ? (
        <button className={className} onClick={onClick} {...data}>
          {content}
        </button>
      ) : (
        <span className={className} {...data}>
          {content}
        </span>
      )}
    </Tip>
  );
}

const toneVariant: Record<StatusTone, BadgeVariant> = { urgent: 'warning', error: 'danger', warning: 'warning', live: 'info', muted: 'default' };

// StatusDetails is the agent's state in one badge, in the words the rail uses
// (lib/agentStatus.ts chatLabel), which opens the rest of what there is to
// know about it: the machine, its IP and resources, its AI tool and accounts.
function StatusDetails({ agent, pr }: { agent: T.Agent; pr?: T.PullRequest }) {
  const t = useT();
  // The review card says "Ready to review" for an agent that finished and
  // waits on a look, even while it keeps background work going (which chatLabel
  // calls Awaiting): the header says the same.
  const review = useAgentReview(agent.ref).data;
  const ready = !!review && !review.verdict && awaiting(agent);
  const status = ready ? { text: t('v2.card.ready'), tone: 'live' as const } : chatLabel(agent);
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className="rounded-full outline-none" aria-label={t('agent.view.details')} title={statusTip(agent) ?? t('agent.view.details')} data-agent-status={status.tone}>
          <Badge variant={toneVariant[status.tone]} className="cursor-pointer gap-1 transition hover:brightness-125">
            <StatusDot state={agent.state} className="size-1.5" />
            {status.text}
            <ChevronDown className="size-3 opacity-70" />
          </Badge>
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-auto p-3" data-agent-details>
        <AgentInfoCard agent={agent} pr={pr} />
      </PopoverContent>
    </Popover>
  );
}
