import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as TooltipPrimitive from '@radix-ui/react-tooltip';
import { AppWindow, ArrowRightLeft, CircleX, CodeXml, GitBranch, GitPullRequest, History, Info, ListX, Monitor, MessagesSquare, Moon, Pause, Play, Square, SquareTerminal } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import * as T from '../../shared/api';
import type { View } from '../App';
import { canOpenDesktop, lifecycleActions, type LifecycleAction } from '../lib/agentActions';
import { asRemote, displayName, offline } from '../lib/agentName';
import { onPool } from '../lib/placement';
import { useServer } from './ServerOff';
import { api, type AgentAction } from '../lib/api';
import { useT, type MessageKey } from '../lib/i18n';
import { countFeature, type AppFeature } from '../lib/usageStats';
import { AgentInfoCard } from './AgentInfoCard';
import { DesktopPeek, useDesk } from './v2/DesktopPeek';
import { ErrorBoundary } from './ErrorBoundary';
import { DestroyAgentDialog } from './DestroyAgentDialog';
import { MoveAgentDialog } from './MoveAgentDialog';
import { RemoveRemoteDialog } from './RemoveRemoteDialog';
import { usePools } from './Placement';
import { errorMessage } from '../lib/utils';
import { openInEditor, useEditor } from '../lib/editor';
import { openReplay } from '../lib/replay';
import { openPanelOn } from '../lib/rightPanel';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuMore, ContextMenuSeparator, ContextMenuTrigger } from './ui/context-menu';
import { Dialog, DialogContent, DialogTitle } from './ui/dialog';
import { canOpenWindows, openWindow } from '../lib/windows';

// The actions an agent already offers, wherever it's listed: the rail, the
// all-agents list, and a project's fleet. One component, so an agent has the
// same menu everywhere it appears, and every action goes through exactly the
// API call its own view already uses (AgentView.tsx, FleetPanel.tsx). active
// says the agent's own view is the one open, which destroying it has to leave.
//
// Hovering children shows the same info the "Info" item opens, as a tooltip
// (infoSide says which way it opens). The tooltip's own trigger is nested
// inside ContextMenuTrigger's asChild slot, both wrapping children directly,
// so a real right-click and a real hover each reach the same DOM node: a
// plain component in between (like this file's own Tip) would swallow
// ContextMenuTrigger's cloned props instead of forwarding them to children.
//
// The menu is kept short: Open chat goes (a click on the row opens
// it), and Stop, Continue on another machine, Info (the hover card's) and
// Copy branch go under More.
export function AgentContextMenu({
  agent,
  pr,
  active,
  infoSide = 'right',
  onSelect,
  children,
}: {
  agent: T.Agent;
  pr?: T.PullRequest;
  active?: boolean;
  infoSide?: 'top' | 'bottom' | 'left' | 'right';
  onSelect: (view: View) => void;
  children: ReactNode;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const [destroying, setDestroying] = useState(false);
  const [showingInfo, setShowingInfo] = useState(false);
  const [moving, setMoving] = useState(false);
  const [removing, setRemoving] = useState(false);

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ['agents'] });
    await queryClient.invalidateQueries({ queryKey: ['fleet', agent.project] });
  };

  const action = useMutation({
    mutationFn: (name: AgentAction) => api.agentAction(agent.ref, name),
    onSuccess: () => void invalidate(),
    onError: (err) => toast.error(String(err)),
  });

  const retire = useMutation({
    mutationFn: () => api.retire(agent.project, { how: 'stop', agents: [agent.name] }),
    onSuccess: async (result) => {
      const freed = result.retired.length;
      toast(
        freed > 0 ? t('agent.menu.stopped', { name: agent.title || displayName(agent) }) : t('agent.menu.notFree', { name: agent.title || displayName(agent) }),
        { description: freed > 0 ? t('agent.menu.stoppedNote') : result.skipped[0]?.reason },
      );
      await invalidate();
    },
    onError: (err) => toast.error(String(err)),
  });

  // Each item counts itself for the usage stats as it runs.
  const counted = (feature: AppFeature, run: () => void) => () => {
    countFeature(feature);
    run();
  };

  // The code editor its worktree opens in (lib/editor.ts), when one is found.
  const editor = useEditor();
  // Mounted from another Connect computer (lib/agentName.ts): its paths are
  // that one's, and while it's offline nothing can change it.
  const mounted = !!agent.computer;
  const away = offline(agent);
  const remote = asRemote(agent);
  const actions = away ? [] : lifecycleActions(agent.state, onPool(agent));
  // Somewhere else to continue: a pool for an agent here, this machine for
  // one on a pool. Only an agent that has its machine moves.
  const pools = usePools();
  // An AgentBox server has nowhere else: one pool, and no machine of its own.
  const server = useServer();
  const canMove = !server && !mounted && agent.state !== 'initializing' && agent.state !== 'incomplete' && agent.state !== 'missing' && (onPool(agent) || (pools.data?.length ?? 0) > 0);
  // Pause, Resume and Start are in the menu, and Stop under More: Retire,
  // beside it, stops the agent and frees its machine too.
  const shown = actions.filter((a) => a !== 'stop');
  const lifecycleIcon = { pause: Pause, resume: Play, start: Play, stop: Square };
  const lifecycleLabel: Record<LifecycleAction, MessageKey> = { pause: 'agent.action.pause', resume: 'agent.action.resume', start: 'common.start', stop: 'common.stop' };

  const info = (
    <ContextMenuItem icon={Info} onSelect={counted(T.FeatureMenuInfo, () => setShowingInfo(true))}>
      {t('agent.menu.info')}
    </ContextMenuItem>
  );
  const copyBranch = (
    <ContextMenuItem
      icon={GitBranch}
      onSelect={counted(T.FeatureMenuCopyBranch, () => {
        window.agentbox.copyText(agent.branch);
        toast(t('agent.menu.copiedBranch'));
      })}
    >
      {t('agent.menu.copyBranch')}
    </ContextMenuItem>
  );
  const openPr = pr && (
    <ContextMenuItem icon={GitPullRequest} onSelect={counted(T.FeatureMenuOpenPullRequest, () => void window.agentbox.openExternal(pr.url))}>
      {t('agent.menu.openPr', { number: pr.number })}
    </ContextMenuItem>
  );
  const stop = (
    <ContextMenuItem icon={Square} onSelect={counted(T.FeatureMenuLifecycle, () => action.mutate('stop'))}>
      {t('common.stop')}
    </ContextMenuItem>
  );

  return (
    <>
      <ContextMenu>
        <TooltipPrimitive.Root>
          <ContextMenuTrigger asChild>
            <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
          </ContextMenuTrigger>
          <TooltipPrimitive.Portal>
            <TooltipPrimitive.Content side={infoSide} sideOffset={6} className="z-[60] max-w-none animate-fade-in rounded-lg border border-line-strong bg-overlay p-3 text-xs text-secondary shadow-pop backdrop-blur">
              <ErrorBoundary>
                {/* The card leads with the agent's computer: its desktop, live or as last seen. */}
                <div className="grid w-64 gap-3">
                  <AgentPeek agent={agent} />
                  <AgentInfoCard agent={agent} pr={pr} />
                </div>
              </ErrorBoundary>
            </TooltipPrimitive.Content>
          </TooltipPrimitive.Portal>
        </TooltipPrimitive.Root>
        <ContextMenuContent>
          {canOpenWindows() && (
            <ContextMenuItem icon={AppWindow} onSelect={() => openWindow({ kind: 'agent', ref: agent.ref, tab: 'chat' })} data-agent-new-window>
              {t('window.openInNew')}
            </ContextMenuItem>
          )}
          <ContextMenuItem icon={SquareTerminal} onSelect={counted(T.FeatureMenuOpenTerminal, () => onSelect({ kind: 'agent', ref: agent.ref, tab: 'terminal' }))}>
            {t('agent.menu.openTerminal')}
          </ContextMenuItem>
          <ContextMenuItem
            icon={Monitor}
            disabled={!canOpenDesktop(agent.state)}
            hint={canOpenDesktop(agent.state) ? undefined : t('agent.menu.openDesktopOff')}
            onSelect={() => {
              openPanelOn(agent.ref, 'desktop', agent.ref);
              onSelect({ kind: 'agent', ref: agent.ref, tab: 'chat' });
            }}
          >
            {t('agent.menu.openDesktop')}
          </ContextMenuItem>
          {editor && !mounted && (
            <ContextMenuItem icon={CodeXml} onSelect={() => void openInEditor(editor, agent)}>
              {t('agent.view.openInEditor', { editor: editor.name })}
            </ContextMenuItem>
          )}
          <ContextMenuItem icon={History} onSelect={counted(T.FeatureMenuReplay, () => openReplay({ ref: agent.ref, title: agent.title || displayName(agent), past: false }))} data-menu-replay>
            {t('agent.menu.replay')}
          </ContextMenuItem>
          {openPr}
          <ContextMenuSeparator />
          {shown.map((name) => (
            <ContextMenuItem key={name} icon={lifecycleIcon[name]} onSelect={counted(T.FeatureMenuLifecycle, () => action.mutate(name))}>
              {t(lifecycleLabel[name])}
            </ContextMenuItem>
          ))}
          {!away && (
            <ContextMenuItem icon={Moon} onSelect={counted(T.FeatureMenuRetire, () => retire.mutate())}>
              {t('agent.menu.retire')}
            </ContextMenuItem>
          )}
          {!mounted && <HandOver agent={agent} />}
          <ContextMenuMore label={t('common.more')}>
            {actions.includes('stop') && stop}
            {canMove && (
              <ContextMenuItem icon={ArrowRightLeft} onSelect={counted(T.FeatureMenuMove, () => setMoving(true))} data-menu-move>
                {t('agent.menu.move')}
              </ContextMenuItem>
            )}
            {info}
            {copyBranch}
          </ContextMenuMore>
          {(remote || !away) && <ContextMenuSeparator />}
          {remote && (
            <ContextMenuItem icon={ListX} onSelect={() => setRemoving(true)} data-menu-remove-remote>
              {t('agent.removeRemote.menu')}
            </ContextMenuItem>
          )}
          {!away && (
            <ContextMenuItem icon={CircleX} destructive onSelect={counted(T.FeatureMenuDestroy, () => setDestroying(true))}>
              {t('agent.view.destroy')}
            </ContextMenuItem>
          )}
        </ContextMenuContent>
      </ContextMenu>

      <DestroyAgentDialog
        agent={agent}
        open={destroying}
        onOpenChange={setDestroying}
        onDestroyed={() => active && onSelect({ kind: 'project', project: agent.project })}
      />

      {remote && <RemoveRemoteDialog project={agent.project} agent={remote} open={removing} onOpenChange={setRemoving} onRemoved={() => active && onSelect({ kind: 'project', project: agent.project })} />}

      {canMove && <MoveAgentDialog agent={agent} open={moving} onOpenChange={setMoving} />}

      <Dialog open={showingInfo} onOpenChange={setShowingInfo}>
        <DialogContent className="max-w-sm">
          <DialogTitle className="sr-only">{t('agent.menu.infoTitle', { name: agent.title || displayName(agent) })}</DialogTitle>
          <ErrorBoundary>
                <AgentInfoCard agent={agent} pr={pr} />
              </ErrorBoundary>
        </DialogContent>
      </Dialog>
    </>
  );
}

function AgentPeek({ agent }: { agent: T.Agent }) {
  return <DesktopPeek agent={agent} desk={useDesk(agent)} />;
}

// HandOver moves an agent to another session of its project's chat, whose
// notices it goes to from then on, or to none: once the chat has more than
// one session, or the agent belongs to one.
function HandOver({ agent }: { agent: T.Agent }) {
  const t = useT();
  const queryClient = useQueryClient();
  const sessions = useQuery({ queryKey: ['leadSessions', agent.project], queryFn: () => api.leadSessions(agent.project) });
  const move = useMutation({
    mutationFn: (session: string) => api.handOverAgent(agent.ref, session),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      void queryClient.invalidateQueries({ queryKey: ['leadSessions', agent.project] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const list = (sessions.data ?? []).filter((s) => s.id !== agent.leadSession);
  if (list.length === 0 || ((sessions.data?.length ?? 0) < 2 && !agent.leadSession)) return null;
  return (
    <ContextMenuMore icon={MessagesSquare} label={t('sessions.handOver')}>
      {list.map((s) => (
        <ContextMenuItem key={s.id} onSelect={() => move.mutate(s.id)} data-hand-to={s.id}>
          <span className="min-w-0 truncate">{s.topic}</span>
        </ContextMenuItem>
      ))}
      {agent.leadSession && (
        <>
          <ContextMenuSeparator />
          <ContextMenuItem onSelect={() => move.mutate('')} data-hand-to="">
            {t('sessions.noSession')}
          </ContextMenuItem>
        </>
      )}
    </ContextMenuMore>
  );
}
