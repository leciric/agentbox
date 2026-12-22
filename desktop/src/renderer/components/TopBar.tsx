import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, ChevronRight, Gauge, Menu as MenuIcon, Search as SearchIcon, TriangleAlert } from 'lucide-react';
import type { View } from '../App';
import { api } from '../lib/api';
import { displayName } from '../lib/agentName';
import { useShownAgent } from '../lib/useShownAgent';
import { BusyMarks } from './BusyMarks';
import { useConnection } from '../lib/events';
import type { MachineState } from '../lib/firstRun';
import { useMachineRun } from '../lib/machineRun';
import { useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import * as T from '../../shared/api';
import { limitTone, windowLeft, windowNow } from '../lib/tokens';
import { noLimits, pickMeter } from '../lib/usageMeter';
import { useNow } from '../lib/useNow';
import { ProjectCrumb, TopEndSlot, TopSlot } from './v2/ProjectHeader';
import { cn, onMac, shortcut, timeAgo, timeUntil } from '../lib/utils';
import { ToolMark } from './state';
import { Tip } from './ui/tooltip';
import { DiskGuardPill } from './DiskGuardPill';
import { openSettingsSection } from './SettingsPage';
import { ImageBuildChip } from './ImageBuildChip';
import { MachineChip } from './SetupProgress';
import { MachineStatus } from './MachineStatus';
import { RunningDialogHost } from './RunningProcesses';
import { ServerChip, useServer } from './ServerOff';
import { useCurrentSession } from './ProjectChatPanel';
import { Popover, PopoverClose, PopoverContent, PopoverTrigger } from './ui/popover';

const backToLeadKeys = onMac ? '⌥←' : 'Alt+←';

export function TopBar({
  view,
  onSelect,
  onOpenNav,
  navDocksAtXl,
  onSearch,
  machine,
  cockpit,
}: {
  view: View;
  onSelect: (view: View) => void;
  // onOpenNav opens the sidebar's drawer, in a window too narrow for it to
  // sit beside the page (App); a page with no sidebar has no onOpenNav.
  onOpenNav?: () => void;
  // navDocksAtXl: the sidebar is a drawer up to xl, not lg, because the
  // right-hand panel sits beside the page (App).
  navDocksAtXl?: boolean;
  // onSearch opens the search palette; without it there's no search button.
  onSearch?: () => void;
  // machine is AgentBox's machine being made in the background, after the
  // first run, whose own rail shows it until then.
  machine?: MachineState;
  // cockpit is cockpit mode's button, while Settings → Experimental offers
  // it: on while the cockpit is open; toggle goes in, or back out.
  cockpit?: { on: boolean; toggle: () => void };
}) {
  const t = useT();
  // While the machine is being made there's no daemon to reconnect to: the
  // machine's own indicator (MachineChip, or the first run's rail) says how
  // it's going instead of MachineStatus.
  const run = useMachineRun();
  const connection = useConnection();
  const making = run.state !== 'idle' && connection.state !== 'connected';
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const server = useServer();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setup, refetchInterval: 15_000 });

  // The project is named once, by its icon, in the top bar's breadcrumb.
  const crumbProject = (view.kind === 'project' || view.kind === 'agent') ? projects.data?.find((p) => p.name === (view.kind === 'project' ? view.project : view.ref.split('/')[0])) : undefined;
  const { agent: crumbAgent } = useShownAgent(view.kind === 'agent' ? view.ref : undefined);
  const crumbThen = view.kind === 'project' ? T.LeadName : view.kind === 'agent' ? crumbAgent?.title || (crumbAgent ? displayName(crumbAgent) : view.ref.split('/')[1]) : '';

  const crumbs: { label: string; mono?: boolean; view?: View }[] = [];
  switch (view.kind) {
    // Home is one place, the Home chat and its Status tab: one name.
    case 'home':
    case 'homeChat':
      crumbs.push({ label: t('shell.nav.home') });
      break;
    case 'media':
      crumbs.push({ label: t('shell.nav.media') });
      break;
    case 'settings':
      crumbs.push({ label: t('common.settings') });
      break;
    case 'project':
      crumbs.push({ label: projectLabel(view.project, projects.data) });
      break;
    case 'group':
      crumbs.push({ label: t('group.crumb') });
      break;
    case 'office':
      crumbs.push({ label: t('office.title') });
      break;
    case 'cockpit':
      crumbs.push({ label: t('cockpit.title') });
      break;
    case 'work':
      if (view.project) crumbs.push({ label: projectLabel(view.project, projects.data), view: { kind: 'project', project: view.project } });
      crumbs.push({ label: t('work.title') });
      break;
    case 'pastAgents':
      crumbs.push({ label: t('work.title'), view: { kind: 'work' } });
      crumbs.push({ label: view.ref.split('/')[1], mono: true });
      break;
    case 'agent': {
      const [project, name] = view.ref.split('/');
      const agent = crumbAgent;
      crumbs.push({ label: projectLabel(project, projects.data), view: { kind: 'project', project } }, { label: agent?.title || name, mono: !agent?.title });
    }
  }

  return (
    // In a narrow window the controls wrap onto a second row rather than
    // run off the edge: the breadcrumb takes what's left of the first, and
    // gives way to them only below 8rem.
    <header className="flex min-h-14 shrink-0 flex-wrap items-center gap-x-2 gap-y-1.5 border-b border-line-faint px-3 py-2 md:gap-x-4 md:px-5" data-top-bar>
      {onOpenNav && (
        <button
          aria-label={t('shell.top.openMenu')}
          className={cn('-ml-1 rounded-lg p-2 text-muted transition hover:bg-surface-raised hover:text-primary', navDocksAtXl ? 'xl:hidden' : 'lg:hidden')}
          onClick={onOpenNav}
          data-open-nav
        >
          <MenuIcon className="size-5" />
        </button>
      )}
      <nav className="flex min-w-32 grow basis-0 items-center gap-1.5 text-ui" aria-label={t('shell.top.breadcrumb')}>
        {/* In an agent's chat, the way back to its lead's: ←, Alt+← (App), or the project's name. */}
        {crumbProject && (view.kind === 'agent' || (view.kind === 'project' && view.from === 'office')) && (
          <Tip label={`${view.from === 'office' ? t('office.back') : t('v2.header.backToLead')} (${backToLeadKeys})`}>
            <button
              type="button"
              aria-label={view.from === 'office' ? t('office.back') : t('v2.header.backToLead')}
              onClick={() => onSelect(view.from === 'office' ? { kind: 'office' } : { kind: 'project', project: crumbProject.name })}
              className="-ml-1 shrink-0 rounded-md p-1 text-muted transition hover:bg-surface-raised hover:text-primary"
              data-back-to-lead
            >
              <ArrowLeft className="size-4" />
            </button>
          </Tip>
        )}
        {/* Opened from the Office: it heads the breadcrumb, as where ← goes. */}
        {crumbProject && (view.kind === 'agent' || view.kind === 'project') && view.from === 'office' && (
          <span className="flex shrink-0 items-center gap-1.5">
            <button className="-mx-1 rounded-md px-1 text-muted transition hover:bg-surface-raised hover:text-primary" onClick={() => onSelect({ kind: 'office' })} data-crumb-office>
              {t('office.title')}
            </button>
            <ChevronRight className="size-3.5 shrink-0 text-faint" />
          </span>
        )}
        {crumbProject ? (
          <ProjectCrumb project={crumbProject} then={crumbThen} agent={view.kind === 'agent' ? view.ref.split('/')[1] : undefined} onProject={view.kind === 'agent' ? () => onSelect({ kind: 'project', project: crumbProject.name }) : undefined} />
        ) : crumbs.map((crumb, i) => (
          <span key={i} className="flex min-w-0 items-center gap-1.5">
            {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-faint" />}
            {crumb.view ? (
              <button className="-mx-1 truncate rounded-md px-1 text-muted transition hover:bg-surface-raised hover:text-primary" onClick={() => onSelect(crumb.view!)}>
                {crumb.label}
              </button>
            ) : (
              <span className={cn('truncate font-medium text-primary', crumb.mono && 'font-mono text-ui')}>{crumb.label}</span>
            )}
          </span>
        ))}
      </nav>

      <div className="ml-auto flex min-w-0 items-center gap-2">
        <TopSlot />
        {cockpit && <CockpitButton on={cockpit.on} onClick={cockpit.toggle} />}
        {onSearch && <SearchButton onClick={onSearch} />}
        {setup.data && !setup.data.ready && view.kind !== 'settings' && (
          <button
            className="flex items-center gap-1.5 rounded-full bg-amber-400/10 px-2.5 py-1 text-xs font-medium text-amber-200 transition hover:bg-amber-400/15"
            // Setup's next step, not whichever section Settings was left at.
            onClick={() => openSettingsSection('setup')}
          >
            <TriangleAlert className="size-3.5" />
            <span className="hidden sm:inline">{t('shell.home.finishSetup')}</span>
          </button>
        )}
        {machine && <MachineChip machine={machine} />}
        {/* An AgentBox server has no base image, VM or disk of its own to
            show: the pool it runs agents on stands in for them. */}
        {!server && <ImageBuildChip />}
        {!server && <DiskGuardPill onSelect={onSelect} />}
        <ClaudeUsage view={view} agents={agents.data ?? []} />
        <BusyMarks />
        {server ? <ServerChip server={server} /> : !making && <MachineStatus agents={agents.data ?? []} project={crumbProject?.name} onSelect={onSelect} />}
        {/* The sidebar's Running opens it too, on a server as on a VM. */}
        <RunningDialogHost onSelect={onSelect} />
        {/* No inbox: what needs you is where it's answered, the lead chat's
            cards and the sidebar's rows, and review is the sidebar's. In its
            place, the page's ⋯ and Panel, at the far right. */}
        <TopEndSlot />
      </div>
    </header>
  );
}

// ClaudeUsage is how much of a Claude account's limits is used (D85): its
// five-hour window and its week, the limits every agent on the account
// shares, in Claude's own colour so it isn't taken for one of the machine's
// meters. The account is the one what's open spends — the agent's, the
// project's, or on Home the machine's default (pickMeter) — and the popover
// names it above every account's readings. A reading is what the last chat
// on that account was told, so the popover says when that was, and a window
// that has reset since shows no number rather than one that describes a
// window that is over. Its countdowns tick every minute: the query's refetch
// leaves them alone while the reading is unchanged.
// CockpitButton goes into cockpit mode, and pressed, back out of it (as Escape
// does) to where it was entered from.
function CockpitButton({ on, onClick }: { on: boolean; onClick: () => void }) {
  const t = useT();
  return (
    <Tip label={on ? t('cockpit.leave') : t('cockpit.enter')}>
      <button
        type="button"
        aria-pressed={on}
        aria-label={t('cockpit.button')}
        onClick={onClick}
        className={cn(
          'flex h-8 shrink-0 items-center gap-1.5 rounded-lg border px-2.5 text-ui transition',
          on ? 'border-brand-400/60 bg-brand-500/15 text-title' : 'border-line-strong text-muted hover:bg-surface-raised hover:text-primary',
        )}
        data-cockpit-button
      >
        <Gauge className="size-4" />
        <span className="hidden sm:inline">{t('cockpit.button')}</span>
      </button>
    </Tip>
  );
}

// The search palette's way in for the pointer, with its shortcut on it.
function SearchButton({ onClick }: { onClick: () => void }) {
  const t = useT();
  return (
    <button
      type="button"
      className="flex items-center gap-2 rounded-full py-1 pl-2.5 pr-2.5 bg-surface-raised text-muted transition hover:bg-surface-strong hover:text-primary md:pr-1.5"
      aria-label={t('search.open')}
      title={t('search.open')}
      data-search-button
      onClick={onClick}
    >
      <SearchIcon className="size-3.5" />
      <span className="hidden text-caption md:inline">{t('common.search')}</span>
      <kbd className="hidden whitespace-nowrap rounded-md bg-surface-raised px-1.5 font-mono text-caption text-subtle md:inline">{shortcut('K')}</kbd>
    </button>
  );
}

function ClaudeUsage({ view, agents }: { view: View; agents: T.Agent[] }) {
  const t = useT();
  const clock = useNow(60_000);
  const limits = useQuery({ queryKey: ['claudeLimits'], queryFn: api.claudeLimits, refetchInterval: 30_000 });
  const codexLimits = useQuery({ queryKey: ['codexLimits'], queryFn: api.codexLimits, refetchInterval: 30_000 });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const agent = view.kind === 'agent' ? agents.find((a) => a.ref === view.ref) : undefined;
  const projectName = view.kind === 'project' ? view.project : view.kind === 'agent' ? view.ref.split('/')[0] : undefined;
  const project = projectName ? projects.data?.find((p) => p.name === projectName) : undefined;
  // On a project's page, or Home, its chat's own tool and account: what the
  // composer chose spends there (RunnerPicker).
  const session = useCurrentSession(view.kind === 'project' ? project?.name : undefined);
  const chatOf = view.kind === 'project' ? session?.ref : view.kind === 'home' || view.kind === 'homeChat' ? `${T.HomeProject}/${T.LeadName}` : undefined;
  const runners = useQuery({ queryKey: ['chatRunners', chatOf], queryFn: () => api.chatRunners(chatOf!), enabled: !!chatOf, refetchInterval: 30_000 });
  const pick = pickMeter({ limits: limits.data ?? [], codexLimits: codexLimits.data ?? [], project, agent, lead: chatOf ? runners.data : undefined });
  const account = pick.reading;
  const five = account?.windows.find((w) => w.name === 'five_hour') ?? account?.windows[0];
  const week = account?.windows.find((w) => w.name === 'seven_day');
  const codex = pick.tool === 'codex';
  // A tool with no usage to show says so, quietly, so a missing meter isn't
  // taken for a broken one. Claude with no reading stays hidden.
  if ((!account || !five) && (noLimits(pick.tool) || codex)) {
    return (
      <button
        type="button"
        className="hidden items-center gap-1.5 rounded-full py-1 pl-2 pr-2.5 text-caption text-faint ring-1 ring-inset ring-line transition hover:bg-surface-raised hover:text-muted sm:flex"
        title={`${t('shell.top.noLimitsHint', { tool: toolName(pick.tool) })} ${t('shell.top.allAccountsHint')}`}
        data-usage-quiet={pick.tool}
        onClick={() => openSettingsSection('accounts')}
      >
        <ToolMark ai={pick.tool} className="!size-3.5" />
        {codex ? t('shell.top.noReading', { tool: toolName(pick.tool) }) : t('shell.top.noLimits')}
      </button>
    );
  }
  if (!account || !five) return null;
  const fiveNow = windowNow(five, clock);
  const weekNow = week ? windowNow(week, clock) : null;
  const fiveLeft = fiveNow === null ? null : windowLeft(five.resetsAt, clock);
  const tone = limitTone(Math.max(fiveNow ?? 0, weekNow ?? 0));
  const percent = (now: number | null) => (now === null ? '—' : `${Math.round(Math.max(0, Math.min(1, now)) * 100)}%`);
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className={cn(
            'hidden items-center gap-1.5 rounded-full py-1 pl-2 pr-2.5 transition sm:flex bg-surface-raised',
            tone === 'high' ? 'bg-rose-400/10 ring-rose-400/40 hover:bg-rose-400/15' : codex ? 'bg-surface-raised ring-line hover:bg-surface-strong' : 'bg-claude/10 ring-claude/30 hover:bg-claude/15',
          )}
          aria-label={t(codex ? 'shell.top.codexLabel' : 'shell.top.claudeLabel', {
            account: account.account,
            five: percent(fiveNow),
            left: fiveLeft ?? timeUntil(five.resetsAt, clock),
            week: week ? percent(weekNow) : 'none',
          })}
          data-claude-meter={fiveNow === null ? 'reset' : Math.round(fiveNow * 100)}
          data-claude-account={account.account}
        >
          {codex ? <ToolMark ai="codex" className="!size-3.5" /> : <ClaudeMark />}
          <span className="text-caption font-medium text-primary">{account.account && account.account !== 'default' ? account.account : toolName(pick.tool)}</span>
          <span className="text-caption text-muted">{fiveLeft ?? t('shell.top.fiveHourShort')}</span>
          <span className={cn('font-mono text-caption font-semibold tabular-nums', limitText(fiveNow))}>{percent(fiveNow)}</span>
          {week && (
            <span className="hidden items-center gap-1.5 md:flex">
              <span className="text-caption text-muted">{t('shell.top.weekShort')}</span>
              <span className={cn('font-mono text-caption tabular-nums', limitText(weekNow))}>{percent(weekNow)}</span>
            </span>
          )}
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-80">
        <div className="grid gap-3" data-claude-popover>
          <div className="grid gap-0.5">
            <span className="flex items-center gap-2 text-ui font-medium text-primary">
              {codex ? <ToolMark ai="codex" className="!size-4" /> : <ClaudeMark className="size-4" />}
              {t(codex ? 'shell.top.codexTitle' : 'shell.top.claudeTitle', { account: account.account })}
            </span>
            <span className="text-caption text-muted">{t(codex ? 'shell.top.codexWhose' : 'shell.top.claudeWhose', { whose: pick.whose })}</span>
          </div>
          {account.windows.map((w) => (
            <LimitRow key={w.name} window={w} clock={clock} bar={codex ? 'bg-brand-500' : undefined} />
          ))}
          {fiveNow !== null && fiveNow > 0.85 && (
            <span className="rounded-lg bg-rose-400/10 px-2.5 py-2 text-caption leading-relaxed text-rose-200 ring-1 ring-inset ring-rose-400/25">
              {t(codex ? 'shell.top.codexAtLimit' : 'shell.top.claudeAtLimit', { left: fiveLeft ?? timeUntil(five.resetsAt, clock) })}
            </span>
          )}
          <OtherAccounts limits={(codex ? codexLimits.data : limits.data) ?? []} shown={account.account} clock={clock} />
          <div className="flex items-center justify-between gap-3 text-caption">
            <span className="text-faint">{t('shell.top.asOf', { ago: timeAgo(account.at) })}</span>
            <PopoverClose asChild>
              <button type="button" className="shrink-0 text-muted underline underline-offset-2 hover:text-primary" data-open-account-usage onClick={() => openSettingsSection('accounts')}>
                {t('shell.top.allAccounts')}
              </button>
            </PopoverClose>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function toolName(tool: string): string {
  return tool === 'codex' ? 'Codex' : tool === 'opencode' ? 'OpenCode' : tool === 'cursor' ? 'Cursor' : tool === 'gemini' ? 'Gemini CLI' : tool === 'copilot' ? 'Copilot' : 'Claude';
}

function limitText(now: number | null): string {
  const tone = limitTone(now);
  return tone === 'high' ? 'text-rose-300' : tone === 'warn' ? 'text-amber-300' : 'text-secondary';
}

// LimitRow is one of an account's limits: how much is used, and when it
// starts again. The composer's AI tool picker shows them too.
export function LimitRow({ window: w, clock, bar = 'bg-claude' }: { window: T.ClaudeLimitWindow; clock: number; bar?: string }) {
  const t = useT();
  const now = windowNow(w, clock);
  const percent = now === null ? 0 : Math.max(0, Math.min(1, now)) * 100;
  const tone = limitTone(now);
  return (
    <div className="grid gap-1" data-limit={w.name}>
      <div className="flex items-baseline justify-between gap-3 text-caption">
        <span className="text-secondary">{w.label}</span>
        <span className="font-mono text-caption tabular-nums">
          {now === null ? (
            <span className="text-faint">{t('shell.top.resetAgo', { ago: timeAgo(w.resetsAt) })}</span>
          ) : (
            <>
              <span className={cn('font-semibold', limitText(now))}>{t('shell.top.percentUsed', { percent: Math.round(percent) })}</span>
              <span className="text-faint"> · {t('shell.top.resetsIn', { left: (w.name === 'five_hour' && windowLeft(w.resetsAt, clock)) || timeUntil(w.resetsAt, clock) })}</span>
            </>
          )}
        </span>
      </div>
      <span className="block h-1.5 overflow-hidden rounded-full bg-surface-strong">
        {now !== null && (
          <span
            className={cn('block h-full rounded-full', tone === 'high' ? 'bg-rose-400' : tone === 'warn' ? 'bg-amber-400' : bar)}
            style={{ width: `${Math.max(percent, 2)}%` }}
          />
        )}
      </span>
    </div>
  );
}

// OtherAccounts is every other account's latest reading, one line each.
function OtherAccounts({ limits, shown, clock }: { limits: T.ClaudeLimit[]; shown: string; clock: number }) {
  const t = useT();
  const others = limits.filter((l) => l.account !== shown);
  if (others.length === 0) return null;
  return (
    <div className="grid gap-1 border-t border-line-faint pt-2.5 text-caption">
      <span className="font-medium text-secondary">{t('shell.top.otherAccounts')}</span>
      {others.map((l) => (
        <span key={l.account} className="flex min-w-0 items-center justify-between gap-3 text-muted">
          <span className="min-w-0 truncate">
            {l.account}
            {l.default ? ` (${t('common.default').toLowerCase()})` : ''}
          </span>
          <span className="shrink-0 font-mono tabular-nums text-faint">
            {l.windows
              .filter((w) => w.name === 'five_hour' || w.name === 'seven_day')
              .map((w) => {
                const now = windowNow(w, clock);
                return `${w.name === 'five_hour' ? t('shell.top.fiveHourShort') : t('shell.top.weekShort')} ${now === null ? '—' : `${Math.round(now * 100)}%`}`;
              })
              .join(' · ')}
          </span>
        </span>
      ))}
    </div>
  );
}

// ClaudeMark is a small starburst in Claude's colour, so the Claude item is
// told apart from the machine's by colour and shape before it's read.
function ClaudeMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={cn('size-3.5 shrink-0 text-claude', className)} aria-hidden>
      {Array.from({ length: 8 }, (_, i) => (
        <rect key={i} x="11" y="2" width="2" height="9" rx="1" fill="currentColor" transform={`rotate(${i * 45} 12 12)`} />
      ))}
    </svg>
  );
}
