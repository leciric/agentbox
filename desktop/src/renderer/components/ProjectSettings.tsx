import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Bot, Check, ChevronsUpDown, CircleAlert, FolderOpen, GitBranch, GitPullRequest, LoaderCircle, MessageSquare, Search, SlidersHorizontal, Sparkles, Users, Wrench, type LucideIcon } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { AgentModelAuto, DefaultFinishCheck } from '../../shared/api';
import { api } from '../lib/api';
import { t, useT, type MessageKey } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import { agentTools } from '../lib/projectTools';
import { drop } from '../lib/sidebar';
import { useSections } from '../lib/useSections';
import { formatTokens } from '../lib/chat';
import { choiceName, groupChoices, isRecommended, matchesQuery, searchThreshold, unavailableValue } from '../lib/modelChoices';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { ModelByName } from './ModelByName';
import { ProjectHooks } from './ProjectHooks';
import { aiLabel } from './state';
import { FolderIcon } from './v2/SidebarSections';
import { Button } from './ui/button';
import { Input } from './ui/input';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { Select, SelectOption, selectTrigger } from './ui/select';
import type { SettingEntry, SettingGroup, SettingSection } from '../lib/settingsSearch';
import { ProjectProfileRow } from './AccountProfiles';
import { GitHubAccountPicker } from './ProjectAccounts';
import { openSettingsSection, SettingGroups } from './SettingsPage';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';
import { ProjectToolCredentials } from './ToolCredential';
import { ProjectPlacement } from './Placement';
import { withoutServerGroups } from '../lib/server';
import { projectSharingGroup } from './ProjectSharing';
import { ServerNote, useServer } from './ServerOff';
import { ProjectBasePanel } from './ProjectBasePanel';
import { ProjectIcon, ProjectIconDialog } from './ProjectIcon';
import type { ProjectSection } from '../lib/tabs';

// The settings that belong to one project rather than to the whole
// installation. They're a section of Settings, under Projects, and the
// project's Settings tab draws the same groups, a section of its own each, so a
// setting looks the same and says the same whichever page it's on, and lives in
// one place only.
//
// The sections are what someone comes looking for, in their words: General
// (what the project is called and where its code is), Agents (where they run
// and what they start with), Pull requests (everything GitHub), Lead chat (how
// the chat directs the agents), Sharing (people and your own computers), and
// Advanced (what most projects never touch). Each row's label says what it
// controls and its description, one line, what it does.
//
// Each has a default every project starts on, which is how a row knows it's
// been changed. A setting a project can leave to Settings (the model, the pull
// request watch) says what Settings currently makes of it, so "the default"
// is never a promise you have to go elsewhere to read.
//
// agents, when known, are every agent on this machine (unused since the AI
// tools' accounts moved to Settings → AI accounts; kept for the callers).
// onOpenAgent opens an agent, for the base a project's machines start from,
// saved from one of them.
export type ProjectSettingsSection = { id: ProjectSection; title: string; icon: LucideIcon; groups: SettingGroup[] };

// The defaults a new project starts on (internal/state): what a row compares
// against to say it's been changed.
const defaultRollover = 80;
const defaultConsolidation = 200;
const defaultContextBudget = 4000;

export function projectSettingSections(project: T.Project, _agents?: T.Agent[], onOpenAgent?: (ref: string) => void): ProjectSettingsSection[] {
  const name = projectLabel(project);
  const rows = agentToolRows(project);
  // The project's account profile (AccountProfiles): which one it uses, and
  // any tool whose accounts it chooses itself instead.
  const accounts: SettingEntry[] = [
    {
      id: 'ai-accounts',
      description: t('accounts.profiles.projectDescription', { name }),
      essential: true,
      label: t('accounts.profiles.profile'),
      keywords: t('accounts.profiles.keywords'),
      render: () => <ProjectProfileRow project={project} />,
    },
  ];

  const general: SettingEntry[] = [
    {
      id: 'icon',
      description: t('projectSettings.iconDescription'),
      label: t('projectIcon.label'),
      keywords: t('projectSettings.iconKeywords'),
      render: () => <ProjectIconRow project={project} />,
    },
        {
          id: 'name',
          description: t('defaults.project.nameDescription', { id: project.name }),
          essential: true,
          label: t('defaults.project.nameLabel'),
          keywords: t('defaults.project.nameKeywords'),
          // Keyed on the saved name, so a save (or another client's) starts the draft over.
          render: () => <ProjectNameField key={name} project={project} />,
        },
        {
          id: 'folder',
          description: t('defaults.project.folderHelp'),
          essential: true,
          label: t('defaults.project.folder'),
          keywords: t('defaults.project.folderKeywords'),
          modified: project.section !== '',
          render: () => <FolderPicker project={project} />,
        },
    {
      id: 'repository',
      description: t('projectSettings.repositoryDescription'),
      label: t('projectSettings.repositoryLabel'),
      keywords: t('projectSettings.repositoryKeywords'),
      render: () => <RepositoryRow project={project} />,
    },
        {
          id: 'branch-prefix',
          description: t('defaults.project.prefixDescription', { example: `${project.branchPrefix}fix-login-redirect` }),
          label: t('defaults.project.prefixLabel'),
          keywords: t('defaults.project.prefixKeywords'),
          modified: project.branchPrefix !== 'agentbox/',
          // Keyed on the saved value, so a save (or another client's) starts the draft over.
          render: () => <BranchPrefixField key={project.branchPrefix} project={project} />,
        },
        {
          id: 'sync-base',
          description: t('defaults.project.syncDescription'),
          label: t('defaults.project.syncLabel'),
          keywords: t('defaults.project.syncKeywords'),
          modified: !project.syncBase,
          render: () => <SyncBaseToggle project={project} />,
        },
  ];

  return [
    {
      id: 'general',
      title: t('projectSettings.general'),
      icon: SlidersHorizontal,
      groups: [{ id: 'general', title: t('projectSettings.general'), description: t('projectSettings.generalDescription'), entries: general }],
    },
    {
      id: 'agents',
      title: t('projectSettings.agents'),
      icon: Bot,
      groups: [
        {
          id: 'agents',
          title: t('projectSettings.agents'),
          description: t('projectSettings.agentsDescription', { name }),
          entries: [
            {
              id: 'placement',
              description: t('placement.description'),
              label: t('placement.label'),
              keywords: t('settings.entry.pools.keywords'),
              modified: !!project.placement,
              render: () => <ProjectPlacement project={project} />,
            },
            {
              id: 'max-running',
              description: t('defaults.project.maxRunningDescription'),
              label: t('defaults.project.maxRunningLabel'),
              keywords: t('defaults.project.maxRunningKeywords'),
              modified: project.maxRunning !== 0,
              render: () => <MaxRunningPicker project={project} />,
            },
            {
              id: 'tool',
              description: t('defaults.project.toolDescription'),
              essential: true,
              label: t('defaults.project.toolLabel'),
              keywords: t('defaults.project.toolKeywords'),
              modified: project.agentTool !== '',
              render: () => <AgentToolPicker project={project} />,
            },
            // Each row below is a setting of the project's tool, and only the
            // rows that tool has are offered (agentToolRows).
            ...(rows.model
              ? [
                  {
                    id: 'model',
                    description: t('defaults.project.modelDescription'),
                    essential: true,
                    label: t('defaults.project.modelLabel'),
                    keywords: t('defaults.project.modelKeywords'),
                    modified: project.agentModel !== '',
                    render: () => <AgentModelPicker project={project} />,
                  },
                ]
              : []),
            ...(rows.effort
              ? [
                  {
                    id: 'effort',
                    description: t('defaults.project.effortDescription'),
                    label: t('defaults.project.effortLabel'),
                    keywords: t('defaults.project.effortKeywords'),
                    modified: project.agentEffort !== '',
                    render: () => <AgentEffortPicker project={project} />,
                  },
                ]
              : []),
            ...(rows.window
              ? [
                  {
                    id: 'context-window',
                    description: t('defaults.project.windowDescription'),
                    label: t('defaults.project.windowLabel'),
                    keywords: t('defaults.project.windowKeywords'),
                    modified: project.agentContextWindow !== '',
                    render: () => <AgentWindowPicker project={project} />,
                  },
                ]
              : []),
            ...(rows.modes.length > 0
              ? [
                  {
                    id: 'mode',
                    description: t('defaults.project.modeDescription'),
                    label: t('defaults.project.modeLabel'),
                    keywords: t('defaults.project.modeKeywords'),
                    modified: project.agentMode !== '',
                    render: () => <AgentModePicker project={project} />,
                  },
                ]
              : []),
            {
              id: 'deny-rules',
              description: t('defaults.project.denyRulesDescription'),
              label: t('defaults.project.denyRulesLabel'),
              keywords: t('defaults.project.denyRulesKeywords'),
              modified: !project.denyRules,
              render: () => <DenyRulesToggle project={project} />,
            },
            {
              id: 'full-test-suite',
              description: t('defaults.project.fullSuiteDescription'),
              label: t('defaults.project.fullSuiteLabel'),
              keywords: t('defaults.project.fullSuiteKeywords'),
              modified: project.fullTestSuite,
              render: () => <FullTestSuiteToggle project={project} />,
            },
            {
              id: 'finish-check',
              description: t('defaults.project.finishCheckDescription'),
              label: t('defaults.project.finishCheckLabel'),
              keywords: t('defaults.project.finishCheckKeywords'),
              modified: project.finishCheckSet,
              // Keyed on the saved value, so a save (or another client's) starts the draft over.
              render: () => <FinishCheckField key={`${project.finishCheckSet}\n${project.finishCheck}`} project={project} />,
            },
          ],
        },
        {
          id: 'accounts',
          title: t('defaults.project.groupAccounts'),
          description: t('defaults.project.groupAccountsDescription'),
          entries: [
            ...accounts,
            // Not a setting: what each running agent's tool is really signed in
            // with, read from the agents, folded since it's for checking up.
            {
              id: 'tool-credentials',
              description: t('project.accounts.runningOnDescription'),
              fold: t('project.accounts.runningOnLabel'),
              label: t('project.accounts.runningOnLabel'),
              keywords: t('project.accounts.runningOnKeywords'),
              modified: false,
              render: () => (
                <div className="grid min-w-0 gap-2 px-5 py-4">
                  <p className="text-caption leading-relaxed text-subtle">{t('project.accounts.runningOnDescription')}</p>
                  <ProjectToolCredentials project={project.name} />
                </div>
              ),
            },
          ],
        },
      ],
    },
    {
      id: 'pull-requests',
      title: t('projectSettings.pullRequests'),
      icon: GitPullRequest,
      groups: [
        {
          id: 'pull-requests',
          title: t('projectSettings.pullRequests'),
          description: t('projectSettings.pullRequestsDescription'),
          entries: [
            {
              id: 'github-account',
              description: t('project.accounts.githubDescription'),
              essential: true,
              label: t('defaults.project.githubAccountLabel'),
              keywords: t('defaults.project.githubAccountKeywords'),
              modified: project.githubAccount !== '',
              render: () => <GitHubAccountPicker project={project} />,
            },
            {
              id: 'commit-identity',
              description: t('defaults.project.commitDescription'),
              label: t('defaults.project.commitLabel'),
              keywords: t('defaults.project.commitKeywords'),
              modified: project.commitName !== '' || project.commitEmail !== '',
              // Keyed on the saved values, so a save (or another client's) starts the draft over.
              render: () => <CommitIdentityField key={`${project.commitName}\n${project.commitEmail}`} project={project} />,
            },
            {
              id: 'agent-prs',
              description: t('defaults.project.agentPRsDescription'),
              label: t('defaults.project.agentPRsLabel'),
              keywords: t('defaults.project.agentPRsKeywords'),
              modified: project.agentPRs,
              render: () => <AgentPRsToggle project={project} />,
            },
            {
              id: 'pr-watch',
              description: t('defaults.project.prWatchDescription'),
              label: t('defaults.project.prWatchLabel'),
              keywords: t('defaults.project.prWatchKeywords'),
              modified: project.prWatch !== '',
              render: () => <PRWatchPicker project={project} />,
            },
            {
              id: 'pick-up-issues',
              description: t('defaults.project.pickUpDescription'),
              label: t('defaults.project.pickUpLabel'),
              keywords: t('defaults.project.pickUpKeywords'),
              modified: project.pickUpIssues,
              render: () => <PickUpIssuesToggle project={project} />,
            },
            {
              id: 'pulls-tab',
              description: t('defaults.project.pullsTabDescription'),
              label: t('defaults.project.pullsTabLabel'),
              keywords: t('defaults.project.pullsTabKeywords'),
              modified: !project.pullRequests,
              render: () => <PullsTabToggle project={project} />,
            },
          ],
        },
      ],
    },
    {
      id: 'lead',
      title: t('projectSettings.lead'),
      icon: MessageSquare,
      groups: [
        {
          id: 'lead',
          title: t('projectSettings.lead'),
          description: t('projectSettings.leadDescription', { name }),
          entries: [
            {
              id: 'autonomy',
              description: t('defaults.project.autonomyDescription'),
              label: t('defaults.project.autonomyLabel'),
              keywords: t('defaults.project.autonomyKeywords'),
              modified: project.autonomy === 'on',
              render: () => <AutonomyToggle project={project} />,
            },
            {
              id: 'finish-notices',
              description: t('defaults.project.finishDescription'),
              label: t('defaults.project.finishLabel'),
              keywords: t('defaults.project.finishKeywords'),
              modified: project.finishNotices !== 'lead',
              render: () => <FinishNoticesPicker project={project} />,
            },
            {
              id: 'review-finishes',
              description: t('defaults.project.reviewDescription'),
              label: t('defaults.project.reviewLabel'),
              keywords: t('defaults.project.reviewKeywords'),
              modified: !project.reviewFinishes,
              render: () => <ReviewFinishesToggle project={project} />,
            },
            {
              id: 'review-model',
              description: t('defaults.project.reviewModelDescription'),
              label: t('defaults.project.reviewModelLabel'),
              keywords: t('defaults.project.reviewModelKeywords'),
              modified: project.reviewModel !== '',
              render: () => <ReviewModelPicker project={project} />,
            },
            {
              id: 'review-rounds',
              description: t('defaults.project.reviewRoundsDescription'),
              label: t('defaults.project.reviewRoundsLabel'),
              keywords: t('defaults.project.reviewRoundsKeywords'),
              modified: project.reviewRounds !== defaultReviewRounds,
              render: () => <ReviewRoundsPicker project={project} />,
            },
            {
              id: 'settle-sessions',
              description: t('defaults.project.settleDescription'),
              label: t('defaults.project.settleLabel'),
              keywords: t('defaults.project.settleKeywords'),
              modified: project.settleHours !== 24,
              render: () => <SettlePicker project={project} />,
            },
            {
              id: 'rollover',
              description: t('projectSettings.rolloverDescription'),
              label: t('projectSettings.rolloverLabel'),
              keywords: t('projectSettings.rolloverKeywords'),
              modified: project.rolloverThreshold !== defaultRollover,
              render: () => <RolloverPicker project={project} />,
            },
          ],
        },
      ],
    },
    {
      id: 'sharing',
      title: t('projectSettings.sharing'),
      icon: Users,
      groups: [
        // Who the project is shared with: a local project only, since a
        // remote one is somebody else's.
        ...(project.remote ? [] : [projectSharingGroup(project)]),
        {
          id: 'sync',
          title: t('projectSettings.syncGroup'),
          description: t('projectSettings.syncGroupDescription'),
          entries: [
            {
              id: 'sync',
              description: t('defaults.project.mySyncDescription'),
              label: t('defaults.project.mySyncLabel'),
              keywords: t('defaults.project.mySyncKeywords'),
              render: () => <SyncToggle project={project} />,
            },
          ],
        },
      ],
    },
    {
      id: 'advanced',
      title: t('projectSettings.advanced'),
      icon: Wrench,
      groups: [
        {
          id: 'advanced',
          title: t('projectSettings.advanced'),
          description: t('projectSettings.advancedDescription'),
          entries: [
            {
              id: 'nesting',
              description: t('defaults.project.nestingDescription'),
              label: t('defaults.project.nestingLabel'),
              keywords: t('defaults.project.nestingKeywords'),
              modified: project.nesting,
              render: () => <NestingToggle project={project} />,
            },
            // The ports an iOS project's agents may forward to the Mac, for the
            // simulator's apps: none until the user names them.
            ...(project.ios
              ? [
                  {
                    id: 'ios-ports',
                    description: t('defaults.project.iosPortsDescription'),
                    label: t('defaults.project.iosPortsLabel'),
                    keywords: t('defaults.project.iosPortsKeywords'),
                    modified: project.iosForwardPorts.length > 0,
                    render: () => <IOSPortsField key={project.iosForwardPorts.join(',')} project={project} />,
                  },
                ]
              : []),
            {
              id: 'consolidation',
              description: t('projectSettings.consolidationDescription'),
              label: t('projectSettings.consolidationLabel'),
              keywords: t('projectSettings.consolidationKeywords'),
              modified: project.consolidation !== defaultConsolidation,
              render: () => <ConsolidationPicker project={project} />,
            },
            {
              id: 'context-budget',
              description: t('projectSettings.budgetDescription'),
              label: t('projectSettings.budgetLabel'),
              keywords: t('projectSettings.budgetKeywords'),
              modified: project.contextBudget !== defaultContextBudget,
              render: () => <ContextBudgetPicker project={project} />,
            },
          ],
        },
        {
          id: 'hooks',
          title: t('defaults.project.groupHooks'),
          description: t('defaults.project.groupHooksDescription', { name }),
          entries: [
            {
              id: 'hooks',
              label: t('defaults.project.hooksLabel'),
              keywords: t('defaults.project.hooksKeywords'),
              render: () => <ProjectHooks project={project} />,
            },
          ],
        },
        // The machine image this project's agents start from, saved from one
        // of them: its cards are the base panel's own.
        {
          id: 'base',
          title: t('projectSettings.baseGroup'),
          description: t('projectSettings.baseGroupDescription'),
          cards: true,
          entries: [
            {
              id: 'base',
              label: t('projectSettings.baseGroup'),
              description: t('projectSettings.baseGroupDescription'),
              keywords: t('projectSettings.baseKeywords'),
              render: () => <ProjectBasePanel project={project} onOpenAgent={onOpenAgent ?? (() => undefined)} />,
            },
          ],
        },
      ],
    },
  ];
}

// projectSettingGroups is every group of a project's settings, in their
// sections' order: what Settings and the palette search.
export function projectSettingGroups(project: T.Project, agents?: T.Agent[], onOpenAgent?: (ref: string) => void): SettingGroup[] {
  return projectSettingSections(project, agents, onOpenAgent).flatMap((s) => s.groups);
}

// projectSection is a project's settings as a section of the Settings page.
export function projectSection(project: T.Project, agents?: T.Agent[]): SettingSection {
  return {
    id: `project:${project.name}`,
    title: projectLabel(project),
    description: t('defaults.project.sectionDescription'),
    scope: 'project',
    groups: projectSettingGroups(project, agents),
  };
}

// ProjectSettings is one section of the same groups, on the project's
// Settings tab, which lists the sections down its side.
export function ProjectSettings({ project, section, onOpenAgent }: { project: T.Project; section: ProjectSection; onOpenAgent: (ref: string) => void }) {
  useT();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  // An AgentBox server has no nesting, iOS ports or base (lib/server.ts).
  const server = useServer();
  const groups = projectSettingSections(project, agents.data, onOpenAgent).find((s) => s.id === section)?.groups ?? [];
  return (
    <div className="grid gap-8">
      {server && section === 'advanced' && <ServerNote server={server} />}
      <SettingGroups groups={server ? withoutServerGroups(groups) : groups} />
    </div>
  );
}

// projectSettingsSectionIds are the sections of a project's Settings tab that
// hold its settings, in order; the tab's other sections are places.
export const projectSettingsSectionIds: readonly ProjectSection[] = ['general', 'agents', 'pull-requests', 'lead', 'sharing', 'advanced'];

// ProjectIconRow is the project's icon, shown as the sidebar shows it, and
// the button that changes it.
function ProjectIconRow({ project }: { project: T.Project }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <SettingRow
      label={t('projectIcon.label')}
      description={t('projectSettings.iconDescription')}
      control={
        <div className="flex items-center gap-3">
          <ProjectIcon project={project} className="size-8 rounded-lg text-body" />
          <Button size="sm" variant="secondary" onClick={() => setOpen(true)} data-project-settings-icon>
            {t('projectIcon.change')}
          </Button>
          <ProjectIconDialog project={project} open={open} onOpenChange={setOpen} />
        </div>
      }
    />
  );
}

// RepositoryRow is where the project's code is: its folder, the branch new
// agents start from, and the env files they get. Not a setting (adding the
// project chose them), but what someone opening General looks for first.
function RepositoryRow({ project }: { project: T.Project }) {
  const t = useT();
  // The projects list leaves envFiles empty (scanning for them walks the whole repository): only this row asks for them.
  const detail = useQuery({ queryKey: ['project', project.name], queryFn: () => api.project(project.name) });
  const envFiles = detail.data?.envFiles ?? [];
  const line = (label: string, value: string, title?: string) => (
    <div className="grid min-w-0 grid-cols-[8rem_minmax(0,1fr)] gap-3 text-caption">
      <dt className="text-subtle">{label}</dt>
      <dd className="min-w-0 truncate font-mono text-secondary" title={title ?? value}>
        {value}
      </dd>
    </div>
  );
  return (
    <SettingRow
      label={t('projectSettings.repositoryLabel')}
      description={t('projectSettings.repositoryDescription')}
      control={
        // A server's projects are on the server, with no folder here to open.
        !project.remote && window.agentbox?.openPath ? (
          <Button size="sm" variant="secondary" onClick={() => void window.agentbox.openPath(project.root)}>
            <FolderOpen />
            {t('project.view.openFolder')}
          </Button>
        ) : undefined
      }
    >
      <dl className="grid min-w-0 gap-1.5" data-project-repository>
        {line(t('project.view.folder'), project.root)}
        {line(t('project.view.newAgentsFrom'), project.branch)}
        {line(t('project.view.envFiles'), envFiles.length > 0 ? envFiles.join(', ') : detail.isPending ? '…' : t('project.view.envNone'))}
      </dl>
    </SettingRow>
  );
}

// numberPicker is a project setting that's one of a few numbers: the choices
// offered, and the saved value among them when it's something else (set from
// the CLI).
function useNumberSetting(project: T.Project, field: 'rolloverThreshold' | 'consolidation' | 'contextBudget') {
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (value: number) => api.updateProject(project.name, { [field]: value }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return { save, value: save.isPending ? (save.variables ?? project[field]) : project[field] };
}

function NumberChoice({ id, label, value, choices, disabled, name, onChange }: { id: string; label: string; value: number; choices: number[]; disabled: boolean; name: (n: number) => string; onChange: (n: number) => void }) {
  return (
    <Select id={id} aria-label={label} value={String(value)} disabled={disabled} onChange={(v) => onChange(Number(v))}>
      {[...new Set([...choices, value])]
        .sort((a, b) => a - b)
        .map((n) => (
          <SelectOption key={n} value={String(n)}>
            {name(n)}
          </SelectOption>
        ))}
    </Select>
  );
}

// RolloverPicker is how full the lead chat's context gets before AgentBox
// carries the conversation on in a fresh session with a recap
// (`agentbox rollover`): 80% by default, or never.
function RolloverPicker({ project }: { project: T.Project }) {
  const t = useT();
  const { save, value } = useNumberSetting(project, 'rolloverThreshold');
  return (
    <SettingRow
      label={t('projectSettings.rolloverLabel')}
      description={t('projectSettings.rolloverDescription')}
      details={t('projectSettings.rolloverDetails')}
      control={
        <NumberChoice
          id="project-rollover"
          label={t('projectSettings.rolloverLabel')}
          value={value}
          choices={[0, 60, 70, 80, 90]}
          disabled={save.isPending}
          name={(n) => (n === 0 ? t('projectSettings.rolloverOff') : n === defaultRollover ? t('projectSettings.percentDefault', { n }) : t('projectSettings.percent', { n }))}
          onChange={(n) => save.mutate(n)}
        />
      }
    />
  );
}

// ConsolidationPicker is how many new events the project gathers before its
// chat distils them into memories (D76): 200 by default, or never.
function ConsolidationPicker({ project }: { project: T.Project }) {
  const t = useT();
  const { save, value } = useNumberSetting(project, 'consolidation');
  return (
    <SettingRow
      label={t('projectSettings.consolidationLabel')}
      description={t('projectSettings.consolidationDescription')}
      details={t('projectSettings.consolidationDetails')}
      control={
        <NumberChoice
          id="project-consolidation"
          label={t('projectSettings.consolidationLabel')}
          value={value}
          choices={[0, 100, 200, 500, 1000]}
          disabled={save.isPending}
          name={(n) => (n === 0 ? t('projectSettings.consolidationOff') : n === defaultConsolidation ? t('projectSettings.eventsDefault', { n }) : t('projectSettings.events', { n }))}
          onChange={(n) => save.mutate(n)}
        />
      }
    />
  );
}

// ContextBudgetPicker is how many tokens one context built from the project's
// memory may cost (D75): 4,000 by default. Memory shows what it costs.
function ContextBudgetPicker({ project }: { project: T.Project }) {
  const t = useT();
  const { save, value } = useNumberSetting(project, 'contextBudget');
  return (
    <SettingRow
      label={t('projectSettings.budgetLabel')}
      description={t('projectSettings.budgetDescription')}
      details={t('projectSettings.budgetDetails')}
      control={
        <NumberChoice
          id="project-context-budget"
          label={t('projectSettings.budgetLabel')}
          value={value}
          choices={[2000, 4000, 8000, 16000]}
          disabled={save.isPending}
          name={(n) => (n === defaultContextBudget ? t('projectSettings.tokensDefault', { tokens: formatTokens(n) }) : t('projectSettings.tokens', { tokens: formatTokens(n) }))}
          onChange={(n) => save.mutate(n)}
        />
      }
    />
  );
}

// FolderPicker is which sidebar folder (a section, D79) holds the project, the
// same move as dragging it there: it goes to the end of that folder, or of the
// projects in none.
function FolderPicker({ project }: { project: T.Project }) {
  const t = useT();
  const sec = useSections();
  const folders = sec.sections.data ?? [];
  const current = folders.find((f) => f.id === project.section);
  return (
    <SettingRow
      label={t('defaults.project.folder')}
      description={t('defaults.project.folderHelp')}
      control={
        <Select
          id="project-folder"
          aria-label={t('defaults.project.folder')}
          value={current ? current.id : ''}
          disabled={!sec.sections.data}
          onChange={(id) => sec.apply(drop(sec.lists, { kind: 'project', name: project.name }, { kind: 'list', section: id || null }), project.name)}
          data-project-folder
        >
          <SelectOption value="">{t('defaults.project.folderNone')}</SelectOption>
          {folders.map((f) => (
            <SelectOption key={f.id} value={f.id}>
              <span className="flex min-w-0 items-center gap-1.5">
                <FolderIcon color={f.color} className="size-3.5" />
                <span className="truncate">{f.name}</span>
              </span>
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// The permission modes a project can start its agents on, by kind: the one
// name every tool's menu shares (state.ModeKinds).
const modeKinds = ['standard', 'auto_review', 'full_access', 'plan'] as const;
type ModeKind = (typeof modeKinds)[number];

// agentToolRows is which of a tool's settings it really has: Codex no model or
// effort of its own, OpenCode no effort or window, Cursor no window and no
// permission modes (it never asks), Gemini CLI and Copilot a model only (a
// Copilot agent's effort is its chat's), and each its own modes. OpenCode's
// modes are agents, build and plan, of which only plan is a kind; Gemini CLI's
// autoEdit is none of the kinds, and Copilot's autopilot is full access.
function agentToolRows(project: T.Project): { model: boolean; effort: boolean; window: boolean; modes: readonly ModeKind[] } {
  switch (project.agentTool || 'claude') {
    case 'codex':
      return { model: false, effort: false, window: false, modes: ['standard', 'auto_review', 'full_access'] };
    case 'opencode':
      return { model: true, effort: false, window: false, modes: ['plan'] };
    case 'cursor':
      return { model: true, effort: true, window: false, modes: [] };
    case 'gemini':
    case 'copilot':
      return { model: true, effort: false, window: false, modes: ['standard', 'full_access', 'plan'] };
    default:
      return { model: true, effort: true, window: true, modes: modeKinds };
  }
}


// useSaveAgentDefaults saves the project's tool or one of its defaults, and
// says what changed.
function useSaveAgentDefaults(project: T.Project, describe: (updated: T.Project) => string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: T.UpdateProjectRequest) => api.updateProject(project.name, req),
    onSuccess: async (updated) => {
      toast(describe(updated));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
}

// AgentToolPicker chooses the AI tool this project's new agents run when they
// name none: in the New agent dialog, on the command line, and for the agents
// its chat creates. None is what every project did before: Claude Code in the
// dialog and on the command line, the chat's own tool for the chat's agents.
// The rows under it are that tool's, and choosing another clears them.
function AgentToolPicker({ project }: { project: T.Project }) {
  const t = useT();
  const save = useSaveAgentDefaults(project, (updated) =>
    updated.agentTool
      ? t('defaults.project.describeTool', { name: projectLabel(updated), tool: aiLabel(updated.agentTool) })
      : t('defaults.project.describeNoTool', { name: projectLabel(updated) }),
  );
  return (
    <SettingRow
      label={t('defaults.project.toolLabel')}
      description={t('defaults.project.toolDescription')}
      details={t('defaults.project.toolDetails')}
      control={
        <Select id="project-agent-tool" aria-label={t('defaults.project.toolLabel')} value={project.agentTool} disabled={save.isPending} onChange={(agentTool) => save.mutate({ agentTool })}>
          <SelectOption value="">{t('defaults.project.toolNone')}</SelectOption>
          {agentTools.map((tool) => (
            <SelectOption key={tool} value={tool}>
              {aiLabel(tool)}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// AgentEffortPicker chooses how hard this project's new agents think: Claude
// Code's levels, or the ones the Cursor model it names takes.
function AgentEffortPicker({ project }: { project: T.Project }) {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const save = useSaveAgentDefaults(project, (updated) =>
    updated.agentEffort ? t('defaults.project.describeEffort', { name: projectLabel(updated), effort: updated.agentEffort }) : t('defaults.project.describeEffortHome', { name: projectLabel(updated) }),
  );
  const cursor = project.agentTool === 'cursor';
  const cursorModel = project.agentModel || settings.data?.defaultCursorModel || '';
  const levels = cursor
    ? (settings.data?.cursorModelChoices.find((c) => c.value === cursorModel)?.efforts ?? []).map((level) => ({ value: level, name: level }))
    : (settings.data?.claudeEffortChoices ?? []);
  const home = cursor ? settings.data?.defaultCursorEffort || t('defaults.project.effortModelOwn') : settings.data?.defaultClaudeEffort || 'medium';
  const value = project.agentEffort;
  return (
    <SettingRow
      label={t('defaults.project.effortLabel')}
      description={t('defaults.project.effortDescription')}
      control={
        <Select id="project-agent-effort" aria-label={t('defaults.project.effortLabel')} value={value} disabled={save.isPending || !settings.data} onChange={(agentEffort) => save.mutate({ agentEffort })}>
          <SelectOption value="">{t('defaults.project.sameAsSettingsValue', { value: home })}</SelectOption>
          {value && !levels.some((c) => c.value === value) && <SelectOption value={value}>{value}</SelectOption>}
          {levels.map((choice) => (
            <SelectOption key={choice.value} value={choice.value}>
              {choiceName(choice) || choice.value}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// AgentWindowPicker chooses where this project's new Claude Code agents'
// chats compact (D91), from the windows the model they start on has. Stored in
// tokens, like Settings' own; a model without it gets the compact window.
function AgentWindowPicker({ project }: { project: T.Project }) {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const save = useSaveAgentDefaults(project, (updated) =>
    updated.agentContextWindow
      ? t('defaults.project.describeWindow', { name: projectLabel(updated), window: formatTokens(Number(updated.agentContextWindow)) })
      : t('defaults.project.describeWindowHome', { name: projectLabel(updated) }),
  );
  const model = (project.agentModel !== AgentModelAuto && project.agentModel) || settings.data?.defaultClaudeModel || 'opus';
  const windows = settings.data?.claudeContextWindows?.[model] ?? [];
  const value = project.agentContextWindow;
  const home = settings.data?.defaultAgentContextWindow ? formatTokens(Number(settings.data.defaultAgentContextWindow)) : formatTokens(settings.data?.claudeCompactWindow ?? 0);
  return (
    <SettingRow
      label={t('defaults.project.windowLabel')}
      description={t('defaults.project.windowDescription')}
      control={
        <Select id="project-agent-window" aria-label={t('defaults.project.windowLabel')} value={value} disabled={save.isPending || !settings.data} onChange={(agentContextWindow) => save.mutate({ agentContextWindow })}>
          <SelectOption value="">{t('defaults.project.sameAsSettingsValue', { value: home })}</SelectOption>
          {value && !windows.includes(Number(value)) && <SelectOption value={value}>{formatTokens(Number(value))}</SelectOption>}
          {windows.map((w) => (
            <SelectOption key={w} value={String(w)}>
              {formatTokens(w)}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

const modeKeys: Record<ModeKind, MessageKey> = {
  standard: 'defaults.project.modeStandard',
  auto_review: 'defaults.project.modeAutoReview',
  full_access: 'defaults.project.modeFullAccess',
  plan: 'defaults.project.modePlan',
};

// AgentModePicker chooses the permission mode this project's new agents start
// on, by kind, the name every tool's menu shares; each agent can still change
// it in its chat. None is full access for an autonomous agent, the tool's own
// default for one that asks.
function AgentModePicker({ project }: { project: T.Project }) {
  const t = useT();
  const save = useSaveAgentDefaults(project, (updated) =>
    updated.agentMode
      ? t('defaults.project.describeMode', { name: projectLabel(updated), mode: t(modeKeys[updated.agentMode as ModeKind] ?? 'defaults.project.modeNone') })
      : t('defaults.project.describeModeHome', { name: projectLabel(updated) }),
  );
  return (
    <SettingRow
      label={t('defaults.project.modeLabel')}
      description={t('defaults.project.modeDescription')}
      control={
        <Select id="project-agent-mode" aria-label={t('defaults.project.modeLabel')} value={project.agentMode} disabled={save.isPending} onChange={(agentMode) => save.mutate({ agentMode })}>
          <SelectOption value="">{t('defaults.project.modeNone')}</SelectOption>
          {agentToolRows(project).modes.map((kind) => (
            <SelectOption key={kind} value={kind}>
              {t(modeKeys[kind])}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// The empty stored value: this project follows the model chosen for new agents
// in Settings, which is what every project does until you change it.
const homeDefaultOf = () => ({ value: '', name: t('defaults.project.sameAsSettings'), description: t('defaults.project.sameAsSettingsDescription') });
// Not a model: the project's chat chooses one for each agent it creates.
const autoModelOf = () => ({ value: AgentModelAuto, name: t('defaults.project.autoName'), description: t('defaults.project.autoDescription') });

// AgentModelPicker chooses the model this project's new agents are created on.
// Agents that already exist keep the model they have.
//
// The models are the ones a Claude Code adapter really advertised, remembered
// from the last chat that started (rememberChoices in internal/chat), plus
// AgentBox's own small pinned list (Fable, chief among them — D69 in
// decisions.md), so there's something worth offering even before any chat has
// run.
function AgentModelPicker({ project }: { project: T.Project }) {
  const t = useT();
  const homeDefault = homeDefaultOf();
  const auto = autoModelOf();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const [query, setQuery] = useState('');
  const save = useMutation({
    mutationFn: (agentModel: string) => api.updateProject(project.name, { agentModel }),
    onSuccess: async (updated) => {
      toast(describeAgentModel(updated));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  // The adapter's own "default" entry is left out: it is the menu's word for
  // "no model of my own", which is what the first item here already says, and
  // the daemon refuses it as a project's model rather than store a sentinel
  // where a model is read (SetProjectAgentModel).
  const tool = project.agentTool || 'claude';
  const claude = tool === 'claude';
  const choices = (
    tool === 'opencode'
      ? settings.data?.openCodeModelChoices
      : tool === 'cursor'
        ? settings.data?.cursorModelChoices
        : tool === 'gemini'
          ? settings.data?.geminiModelChoices
          : tool === 'copilot'
            ? settings.data?.copilotModelChoices
            : (settings.data?.claudeModelChoices ?? [])
  )?.filter((c) => c.value !== 'default') ?? [];
  const value = project.agentModel;
  const picked = choices.find((c) => c.value === value);
  // "auto" is a mode rather than a model, so it is never the missing entry.
  const missing = value === AgentModelAuto ? undefined : unavailableValue(choices, value);
  const groups = groupChoices(choices.filter((c) => matchesQuery(c, query)));
  const searchable = choices.length >= searchThreshold;
  const label = !settings.data ? t('common.loading') : value === '' ? homeDefault.name : value === AgentModelAuto ? auto.name : (picked && choiceName(picked)) || value;
  // What Settings currently says, so "same as" isn't a promise you have to
  // leave the page to read.
  const home =
    tool === 'opencode'
      ? t('defaults.project.homeOpenCode')
      : tool === 'cursor'
        ? settings.data?.defaultCursorModel || t('defaults.project.homeCursor')
        : tool === 'gemini'
          ? settings.data?.defaultGeminiModel || t('defaults.project.homeCursor')
        : tool === 'copilot'
          ? settings.data?.defaultCopilotModel || t('defaults.project.homeCursor')
        : settings.data?.defaultClaudeModel || t('defaults.project.homeFallback');
  // With enforcement on, the lead creates every agent on Settings' model, so
  // this project's own choice has no effect.
  const enforced = claude && settings.data?.enforceAgentDefaults === true;
  const enforcedModel = home;

  return (
    <SettingRow
      label={t('defaults.project.modelLabel')}
      description={value === AgentModelAuto ? auto.description : t('defaults.project.modelDescription')}
      details={t('defaults.project.modelDetails')}
      control={
        <Menu onOpenChange={(open) => !open && setQuery('')}>
          <MenuTrigger asChild>
            <button
              data-project-model
              disabled={save.isPending || settings.data === undefined}
              aria-label={t('defaults.project.modelAria')}
              title={label}
              className={cn(selectTrigger, missing && 'text-amber-300')}
            >
              {missing ? <CircleAlert className="size-4 shrink-0 text-amber-400" /> : <Sparkles className="size-4 shrink-0 text-brand-300" />}
              <span className="min-w-0 flex-1 truncate">{label}</span>
              <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
            </button>
          </MenuTrigger>
          <MenuContent align="start" className="max-h-96 w-80 overflow-y-auto">
            <MenuLabel>{t('defaults.project.modelMenu')}</MenuLabel>
            {searchable && (
              <div className="mb-1 flex items-center gap-2 rounded-lg bg-surface px-2.5 py-1.5">
                <Search className="size-3.5 shrink-0 text-subtle" />
                <input
                  autoFocus
                  aria-label={t('defaults.newAgent.searchModels')}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  onKeyDown={(e) => e.stopPropagation()}
                  placeholder={t('common.search')}
                  className="w-full bg-transparent text-ui text-primary placeholder:text-faint focus:outline-none"
                />
              </div>
            )}
            {matchesQuery(homeDefault, query) && (
              <MenuItem onSelect={() => save.mutate('')} hint={value === '' ? <Check className="size-3.5 text-brand-300" /> : undefined}>
                <span className="grid">
                  <span>{homeDefault.name}</span>
                  <span className="text-caption text-subtle">{t('defaults.project.currently', { home })}</span>
                </span>
              </MenuItem>
            )}
            {claude && matchesQuery(auto, query) && (
              <MenuItem onSelect={() => save.mutate(AgentModelAuto)} hint={value === AgentModelAuto ? <Check className="size-3.5 text-brand-300" /> : undefined}>
                <span className="grid">
                  <span>{auto.name}</span>
                  <span className="text-caption text-subtle">{auto.description}</span>
                </span>
              </MenuItem>
            )}
            {/* A model this account has stopped offering keeps its place, named
                and marked, instead of the menu quietly showing something else. */}
            {missing && (
              <>
                <MenuSeparator />
                <MenuItem disabled hint={<Check className="size-3.5 text-amber-300" />}>
                  <span className="grid">
                    <span className="flex items-center gap-1.5 text-amber-200">
                      {missing}
                      <span className="shrink-0 rounded-full bg-amber-400/15 px-1.5 py-px text-caption font-medium text-amber-300">{t('defaults.newAgent.offMenu')}</span>
                    </span>
                    <span className="text-caption text-subtle">{t('defaults.newAgent.offMenuNote')}</span>
                  </span>
                </MenuItem>
              </>
            )}
            {groups.map((group, gi) => (
              <div key={group.name || gi}>
                {group.name && (
                  <>
                    <MenuSeparator />
                    <MenuLabel>{group.name}</MenuLabel>
                  </>
                )}
                {group.choices.map((choice) => (
                  <MenuItem key={choice.value} onSelect={() => save.mutate(choice.value)} hint={choice.value === value ? <Check className="size-3.5 text-brand-300" /> : undefined}>
                    <span className="grid">
                      <span className="flex items-center gap-1.5">
                        {choiceName(choice)}
                        {isRecommended(choice) && (
                          <span className="shrink-0 rounded-full bg-brand-400/15 px-1.5 py-px text-caption font-medium text-brand-300">{t('defaults.newAgent.recommended')}</span>
                        )}
                      </span>
                      {choice.description && <span className="text-caption text-subtle">{choice.description}</span>}
                    </span>
                  </MenuItem>
                ))}
              </div>
            ))}
            {choices.length === 0 && (
              <div className="px-2.5 py-3 text-caption leading-relaxed text-subtle">
                {claude ? t('defaults.project.noMenu') : t('defaults.project.noToolMenu', { tool: aiLabel(tool) })}
              </div>
            )}
            <ModelByName onPick={(model) => save.mutate(model)} disabled={save.isPending} />
          </MenuContent>
        </Menu>
      }
    >
      {enforced && (
        <SettingNote tone="warning">
          {t('defaults.project.modelEnforced', { model: enforcedModel })}{' '}
          <button type="button" data-open-models className="underline underline-offset-2 hover:text-amber-200" onClick={() => openSettingsSection('models')}>
            {t('defaults.project.modelEnforcedLink')}
          </button>
        </SettingNote>
      )}
    </SettingRow>
  );
}

// describeAgentModel says what was just chosen, in the words the setting means.
function describeAgentModel(project: T.Project): string {
  if (project.agentModel === AgentModelAuto) {
    return t('defaults.project.describeAuto', { name: projectLabel(project) });
  }
  if (project.agentModel === '') {
    return t('defaults.project.describeHome', { name: projectLabel(project) });
  }
  return t('defaults.project.describeModel', { name: projectLabel(project), model: project.agentModel });
}

// BranchPrefixField sets what this project's new agents' branches start with,
// before the slug named after its work: agentbox/ unless you change it, which in a
// repository shared with others keeps your agents' branches out of theirs.
// Empty is a real choice (the branch is the slug alone), so nothing here
// turns an empty field back into the default. The daemon checks it against
// git's rules and says what's wrong (CheckBranchPrefix in internal/gitrepo).
function BranchPrefixField({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(project.branchPrefix);
  const save = useMutation({
    mutationFn: (branchPrefix: string) => api.updateProject(project.name, { branchPrefix }),
    onSuccess: async (updated) => {
      toast(t('defaults.project.prefixToast', { name: projectLabel(updated), branch: `${updated.branchPrefix}<${t('defaults.project.theirWork')}>` }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });
  const changed = draft !== project.branchPrefix;

  return (
    <SettingRow
      label={t('defaults.project.prefixLabel')}
      htmlFor="project-branch-prefix"
      description={t.rich('defaults.project.prefixDescription', {
        code: (c) => <code className="break-all font-mono text-tertiary">{c}</code>,
        example: `${draft}fix-login-redirect`,
      })}
      details={t('defaults.project.prefixDetails')}
    >
      <form
        className="grid gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed) save.mutate(draft);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && changed && !save.isPending) {
            setDraft(project.branchPrefix);
            save.reset();
          }
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-0 flex-1 sm:max-w-sm">
            <GitBranch className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-brand-300" />
            <Input
              id="project-branch-prefix"
              data-project-branch-prefix
              className="pl-9 font-mono text-ui"
              placeholder={t('defaults.project.noPrefix')}
              spellCheck={false}
              value={draft}
              disabled={save.isPending}
              onChange={(e) => {
                setDraft(e.target.value);
                save.reset();
              }}
            />
          </div>
          {changed && (
            <>
              <Button type="submit" variant="primary" size="sm" disabled={save.isPending}>
                {save.isPending && <LoaderCircle className="animate-spin" />}
                {t('common.save')}
              </Button>
              <Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => (setDraft(project.branchPrefix), save.reset())}>
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
        {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
      </form>
    </SettingRow>
  );
}

// CommitIdentityField sets who the project's commits are by, its agents' and
// its chat's. Empty fields follow the GitHub account the project pushes with
// (GitIdentity in internal/agent), so commits are credited to the account
// that pushed them; the daemon checks what's typed (CheckCommitIdentity).
function CommitIdentityField({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [name, setName] = useState(project.commitName);
  const [email, setEmail] = useState(project.commitEmail);
  const save = useMutation({
    mutationFn: (v: { commitName: string; commitEmail: string }) => api.updateProject(project.name, v),
    onSuccess: async (updated) => {
      toast(
        updated.commitName || updated.commitEmail
          ? t('defaults.project.commitToast', { name: projectLabel(updated) })
          : t('defaults.project.commitToastAccount', { name: projectLabel(updated) }),
      );
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });
  const changed = name.trim() !== project.commitName || email.trim() !== project.commitEmail;
  const reset = () => {
    setName(project.commitName);
    setEmail(project.commitEmail);
    save.reset();
  };

  return (
    <SettingRow
      label={t('defaults.project.commitLabel')}
      htmlFor="project-commit-name"
      description={t('defaults.project.commitDescription')}
      details={t('defaults.project.commitDetails')}
    >
      <form
        className="grid gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed) save.mutate({ commitName: name.trim(), commitEmail: email.trim() });
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && changed && !save.isPending) reset();
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id="project-commit-name"
            data-project-commit-name
            className="min-w-0 flex-1 text-ui sm:max-w-48"
            aria-label={t('defaults.project.commitName')}
            placeholder={t('defaults.project.commitNamePlaceholder')}
            spellCheck={false}
            value={name}
            disabled={save.isPending}
            onChange={(e) => (setName(e.target.value), save.reset())}
          />
          <Input
            id="project-commit-email"
            data-project-commit-email
            type="email"
            className="min-w-0 flex-1 font-mono text-ui sm:max-w-64"
            aria-label={t('defaults.project.commitEmail')}
            placeholder={t('defaults.project.commitEmailPlaceholder')}
            spellCheck={false}
            value={email}
            disabled={save.isPending}
            onChange={(e) => (setEmail(e.target.value), save.reset())}
          />
          {changed && (
            <>
              <Button type="submit" variant="primary" size="sm" disabled={save.isPending}>
                {save.isPending && <LoaderCircle className="animate-spin" />}
                {t('common.save')}
              </Button>
              <Button variant="ghost" size="sm" disabled={save.isPending} onClick={reset}>
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
        {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
      </form>
    </SettingRow>
  );
}

// IOSPortsField sets the ports this project's agents may forward to the Mac's
// localhost, where an app in the iOS Simulator reaches their Metro and API
// (agentbox ios forward). Such a port is the browser's localhost too, so
// agents get none until the user names them here.
function IOSPortsField({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const saved = project.iosForwardPorts.join(', ');
  const [draft, setDraft] = useState(saved);
  const save = useMutation({
    mutationFn: (ports: number[]) => api.updateProject(project.name, { iosForwardPorts: ports }),
    onSuccess: async (updated) => {
      toast(
        updated.iosForwardPorts.length > 0
          ? t('defaults.project.iosPortsToast', { name: projectLabel(updated), ports: updated.iosForwardPorts.join(', ') })
          : t('defaults.project.iosPortsNoneToast', { name: projectLabel(updated) }),
      );
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });
  const words = draft.split(/[\s,]+/).filter(Boolean);
  const ports = words.map(Number);
  const valid = ports.every((p) => Number.isInteger(p));
  const changed = draft.trim() !== saved;

  return (
    <SettingRow
      label={t('defaults.project.iosPortsLabel')}
      htmlFor="project-ios-ports"
      description={t('defaults.project.iosPortsDescription')}
      details={t('defaults.project.iosPortsDetails')}
    >
      <form
        className="grid gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed && valid) save.mutate(ports);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && changed && !save.isPending) {
            setDraft(saved);
            save.reset();
          }
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id="project-ios-ports"
            data-project-ios-ports
            className="min-w-0 flex-1 font-mono text-ui sm:max-w-sm"
            placeholder={t('defaults.project.iosPortsPlaceholder')}
            spellCheck={false}
            value={draft}
            disabled={save.isPending}
            onChange={(e) => {
              setDraft(e.target.value);
              save.reset();
            }}
          />
          {changed && (
            <>
              <Button type="submit" variant="primary" size="sm" disabled={save.isPending || !valid}>
                {save.isPending && <LoaderCircle className="animate-spin" />}
                {t('common.save')}
              </Button>
              <Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => (setDraft(saved), save.reset())}>
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
        {!valid && <SettingNote tone="error">{t('defaults.project.iosPortsInvalid')}</SettingNote>}
        {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
      </form>
    </SettingRow>
  );
}

// ProjectNameField renames the project: only what it's called changes. Its id
// (the slug in its agents' branches, machines and URLs) stays what it was made
// with, so nothing on disk moves.
function ProjectNameField({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(projectLabel(project));
  const save = useMutation({
    mutationFn: (displayName: string) => api.updateProject(project.name, { displayName }),
    onSuccess: async (updated) => {
      toast(t('defaults.project.renamedToast', { name: projectLabel(updated) }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });
  const changed = draft.trim() !== projectLabel(project);

  return (
    <SettingRow
      label={t('defaults.project.nameLabel')}
      htmlFor="project-name"
      description={t.rich('defaults.project.nameDescription', { code: (c) => <code className="break-all font-mono text-tertiary">{c}</code>, id: project.name })}
    >
      <form
        className="grid gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed && draft.trim() !== '') save.mutate(draft.trim());
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && changed && !save.isPending) {
            setDraft(projectLabel(project));
            save.reset();
          }
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id="project-name"
            data-project-name
            className="min-w-0 flex-1 sm:max-w-sm"
            value={draft}
            disabled={save.isPending}
            onChange={(e) => {
              setDraft(e.target.value);
              save.reset();
            }}
          />
          {changed && (
            <>
              <Button type="submit" variant="primary" size="sm" disabled={save.isPending || draft.trim() === ''}>
                {save.isPending && <LoaderCircle className="animate-spin" />}
                {t('common.save')}
              </Button>
              <Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => (setDraft(projectLabel(project)), save.reset())}>
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
        {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
      </form>
    </SettingRow>
  );
}

// AutonomyToggle is how much a project's chat does without being asked. It was
// reachable only from the command line (agentbox autonomy) until this card,
// and it belongs beside the model: both say what the chat may do for you.
function AutonomyToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const acts = project.autonomy === 'on';
  const save = useMutation({
    mutationFn: (autonomy: string) => api.updateProject(project.name, { autonomy }),
    onSuccess: async (updated) => {
      toast(
        updated.autonomy === 'on'
          ? t('defaults.project.autonomyOnToast', { name: updated.name })
          : t('defaults.project.autonomyOffToast', { name: updated.name }),
      );
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.autonomyLabel')}
      htmlFor="project-autonomy"
      description={t('defaults.project.autonomyDescription')}
      details={t('defaults.project.autonomyDetails')}
      control={
        <Switch
          id="project-autonomy"
          data-project-autonomy
          checked={acts}
          disabled={save.isPending}
          onCheckedChange={(on) => save.mutate(on ? 'on' : 'ask')}
        />
      }
    />
  );
}

// AgentPRsToggle lets this project's agents push their own branch and open
// their own pull request when they finish, and tells the lead to stop doing it
// for them. Off by default: a push publishes, with the user's GitHub token.
function AgentPRsToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (agentPRs: boolean) => api.updateProject(project.name, { agentPRs }),
    onSuccess: async (updated) => {
      toast(updated.agentPRs ? t('defaults.project.agentPRsOnToast', { name: updated.name }) : t('defaults.project.agentPRsOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.agentPRsLabel')}
      htmlFor="project-agent-prs"
      description={project.noRemote ? t('defaults.project.agentPRsNoRemote') : t('defaults.project.agentPRsDescription')}
      details={t('defaults.project.agentPRsDetails')}
      control={
        <Switch
          id="project-agent-prs"
          data-project-agent-prs
          // With no remote there's nowhere to push: the brief ignores the
          // setting until there is one, so the switch says so by being off.
          disabled={project.noRemote}
          checked={project.noRemote ? false : save.isPending ? save.variables : project.agentPRs}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    />
  );
}

// PickUpIssuesToggle has the project hand its open GitHub issues labelled
// agentbox to new agents by itself (daemon/issues.go); the Issues view has the
// same switch.
function PickUpIssuesToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (pickUpIssues: boolean) => api.updateProject(project.name, { pickUpIssues }),
    onSuccess: async (updated) => {
      toast(updated.pickUpIssues ? t('defaults.project.pickUpOnToast', { name: updated.name }) : t('defaults.project.pickUpOffToast', { name: updated.name }));
      await Promise.all([queryClient.invalidateQueries({ queryKey: ['projects'] }), queryClient.invalidateQueries({ queryKey: ['issues', project.name] })]);
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t('defaults.project.pickUpLabel')}
      htmlFor="project-pick-up-issues"
      description={t('defaults.project.pickUpDescription')}
      details={t('defaults.project.pickUpDetails')}
      control={
        <Switch id="project-pick-up-issues" data-project-pick-up-issues checked={project.pickUpIssues} disabled={save.isPending} onCheckedChange={(on) => save.mutate(on)} />
      }
    />
  );
}

// FinishCheckField sets the command every new agent of the project must pass
// before it may finish (internal/daemon/finishcheck.go): a check on its goal,
// run in its worktree after each turn that ends its task. Until the project
// sets one it follows the repository's scripts/check.sh; empty turns it off.
function FinishCheckField({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(project.finishCheck);
  const save = useMutation({
    mutationFn: (v: T.UpdateProjectRequest) => api.updateProject(project.name, v),
    onSuccess: async (updated) => {
      const name = projectLabel(updated);
      toast(updated.finishCheck ? t('defaults.project.finishCheckToast', { name, command: updated.finishCheck }) : t('defaults.project.finishCheckOffToast', { name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });
  const changed = draft.trim() !== project.finishCheck;
  const reset = () => {
    setDraft(project.finishCheck);
    save.reset();
  };

  return (
    <SettingRow
      label={t('defaults.project.finishCheckLabel')}
      htmlFor="project-finish-check"
      description={t('defaults.project.finishCheckDescription')}
      details={t('defaults.project.finishCheckDetails')}
    >
      <form
        className="grid gap-1.5"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed) save.mutate({ finishCheck: draft.trim() });
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && changed && !save.isPending) reset();
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id="project-finish-check"
            data-project-finish-check
            className="min-w-0 flex-1 font-mono text-ui sm:max-w-80"
            placeholder={t('defaults.project.finishCheckPlaceholder')}
            spellCheck={false}
            value={draft}
            disabled={save.isPending}
            onChange={(e) => (setDraft(e.target.value), save.reset())}
          />
          {changed && (
            <>
              <Button type="submit" variant="primary" size="sm" disabled={save.isPending}>
                {save.isPending && <LoaderCircle className="animate-spin" />}
                {t('common.save')}
              </Button>
              <Button variant="ghost" size="sm" disabled={save.isPending} onClick={reset}>
                {t('common.cancel')}
              </Button>
            </>
          )}
        </div>
        {!project.finishCheckSet && project.finishCheck !== '' && <SettingNote>{t('defaults.project.finishCheckFromRepo', { file: project.finishCheck })}</SettingNote>}
        {!project.finishCheckSet && project.finishCheck === '' && (
          <SettingNote>{t('defaults.project.finishCheckHint', { file: DefaultFinishCheck })}</SettingNote>
        )}
        {project.finishCheckSet && !changed && (
          <SettingNote>
            <button
              type="button"
              data-finish-check-default
              className="underline underline-offset-2"
              disabled={save.isPending}
              onClick={() => save.mutate({ finishCheckDefault: true })}
            >
              {t('defaults.project.finishCheckUseDefault', { file: DefaultFinishCheck })}
            </button>
          </SettingNote>
        )}
        {save.error && <SettingNote tone="error">{errorMessage(save.error)}</SettingNote>}
      </form>
    </SettingRow>
  );
}

// FullTestSuiteToggle lets this project's agents run a whole test suite while
// Settings → Experimental blocks them (internal/cli/fullsuite.go): the one
// setting decides for every project, and this only matters while it's on.
function FullTestSuiteToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const save = useMutation({
    mutationFn: (fullTestSuite: boolean) => api.updateProject(project.name, { fullTestSuite }),
    onSuccess: async (updated) => {
      toast(updated.fullTestSuite ? t('defaults.project.fullSuiteOnToast', { name: updated.name }) : t('defaults.project.fullSuiteOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const blocking = settings.data?.blockFullSuite ?? false;

  return (
    <SettingRow
      label={t('defaults.project.fullSuiteLabel')}
      htmlFor="project-full-test-suite"
      description={t('defaults.project.fullSuiteDescription')}
      details={t('defaults.project.fullSuiteDetails')}
      control={
        <Switch
          id="project-full-test-suite"
          data-project-full-test-suite
          checked={project.fullTestSuite}
          disabled={save.isPending}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    >
      {settings.data && !blocking && (
        <SettingNote>
          {t('defaults.project.fullSuiteInactive')}{' '}
          <button type="button" data-open-experimental className="underline underline-offset-2" onClick={() => openSettingsSection('experimental')}>
            {t('defaults.project.fullSuiteOpenExperimental')}
          </button>
        </SettingNote>
      )}
    </SettingRow>
  );
}

// PullsTabToggle turns the lead's Pull requests tab on or off for this
// project, and with it the minute's poll of GitHub that keeps its counts
// (RightPanel's LeadSwitch). On by default.
function PullsTabToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (pullRequests: boolean) => api.updateProject(project.name, { pullRequests }),
    onSuccess: async (updated) => {
      toast(updated.pullRequests ? t('defaults.project.pullsTabOnToast', { name: updated.name }) : t('defaults.project.pullsTabOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.pullsTabLabel')}
      htmlFor="project-pulls-tab"
      description={t('defaults.project.pullsTabDescription')}
      details={t('defaults.project.pullsTabDetails')}
      control={
        <Switch
          id="project-pulls-tab"
          data-project-pulls-tab
          checked={save.isPending ? save.variables : project.pullRequests}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    />
  );
}

// SyncBaseToggle keeps the project's base branch (main) up to date with its
// remote: the daemon fetches every few minutes and before it creates an
// agent, and fast-forwards the local branch when it is strictly behind. On by
// default, since an agent made from a stale main starts without what was
// merged since.
// settleChoices are the idle times SettlePicker offers, in hours; 0 is never.
const settleChoices = [1, 4, 24, 72, 168, 0];

// SettlePicker chooses how long one of the project's chat sessions waits
// idle, its agents' pull requests all merged or closed, before it settles
// into History by itself (daemon/sessionsettle.go), or that it never does.
function SettlePicker({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (settleHours: number) => api.updateProject(project.name, { settleHours }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const value = save.isPending ? save.variables : project.settleHours;
  return (
    <SettingRow
      label={t('defaults.project.settleLabel')}
      description={t('defaults.project.settleDescription')}
      details={t('defaults.project.settleDetails')}
      control={
        <Select id="project-settle" data-project-settle aria-label={t('defaults.project.settleLabel')} value={String(value)} disabled={save.isPending} onChange={(v) => save.mutate(Number(v))}>
          {[...new Set([...settleChoices, value])].map((hours) => (
            <SelectOption key={hours} value={String(hours)}>
              {hours === 0 ? t('defaults.project.settleNever') : t('defaults.project.settleAfter', { hours })}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// ReviewFinishesToggle turns on or off the review of an agent's work before
// the project's chat hears it finished (internal/daemon/finishreview.go): a
// cheaper model reads its task, diff, pull request and media, and what it
// finds goes back to the agent once. On by default.
function ReviewFinishesToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (reviewFinishes: boolean) => api.updateProject(project.name, { reviewFinishes }),
    onSuccess: async (updated) => {
      toast(updated.reviewFinishes ? t('defaults.project.reviewOnToast', { name: updated.name }) : t('defaults.project.reviewOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = save.isPending ? save.variables : project.reviewFinishes;

  return (
    <SettingRow
      label={t('defaults.project.reviewLabel')}
      htmlFor="project-review-finishes"
      description={t('defaults.project.reviewDescription')}
      details={t('defaults.project.reviewDetails')}
      control={<Switch id="project-review-finishes" data-project-review-finishes checked={on} onCheckedChange={(next) => save.mutate(next)} />}
    />
  );
}

// The finish review's reviewer (internal/daemon/finishreview.go): the
// models a project may pick for it ("" is the review's own default, Sonnet
// on Claude Code), and how many times it sends work back, 2 by default.
const reviewModels = ['', 'sonnet', 'opus', 'haiku'];
const defaultReviewRounds = 2;
const reviewRoundChoices = [0, 1, 2, 3, 4, 5];

// useReviewerSave saves a project's reviewer settings.
function useReviewerSave(project: T.Project) {
  const t = useT();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: Pick<T.UpdateProjectRequest, 'reviewModel' | 'reviewRounds'>) => api.updateProject(project.name, req),
    onSuccess: async (updated) => {
      toast(t('defaults.project.reviewerToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
}

// ReviewModelPicker picks the model the finish review runs on.
function ReviewModelPicker({ project }: { project: T.Project }) {
  const t = useT();
  const save = useReviewerSave(project);
  const value = save.isPending && save.variables.reviewModel !== undefined ? save.variables.reviewModel : project.reviewModel;
  return (
    <SettingRow
      label={t('defaults.project.reviewModelLabel')}
      description={t('defaults.project.reviewModelDescription')}
      details={t('defaults.project.reviewModelDetails')}
      control={
        <Select id="project-review-model" data-project-review-model aria-label={t('defaults.project.reviewModelLabel')} value={value} disabled={save.isPending || !project.reviewFinishes} onChange={(v) => save.mutate({ reviewModel: v })}>
          {[...new Set([...reviewModels, value])].map((model) => (
            <SelectOption key={model} value={model}>
              {model === '' ? t('defaults.project.reviewModelDefault') : model}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// ReviewRoundsPicker picks how many times the finish review sends work back.
function ReviewRoundsPicker({ project }: { project: T.Project }) {
  const t = useT();
  const save = useReviewerSave(project);
  const value = save.isPending && save.variables.reviewRounds !== undefined ? save.variables.reviewRounds : project.reviewRounds;
  return (
    <SettingRow
      label={t('defaults.project.reviewRoundsLabel')}
      description={t('defaults.project.reviewRoundsDescription')}
      details={t('defaults.project.reviewRoundsDetails')}
      control={
        <Select id="project-review-rounds" data-project-review-rounds aria-label={t('defaults.project.reviewRoundsLabel')} value={String(value)} disabled={save.isPending || !project.reviewFinishes} onChange={(v) => save.mutate({ reviewRounds: Number(v) })}>
          {reviewRoundChoices.map((n) => (
            <SelectOption key={n} value={String(n)}>
              {n === 0 ? t('defaults.project.reviewRoundsNever') : t('defaults.project.reviewRoundsCount', { count: n })}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// DenyRulesToggle turns on or off the deny rules AgentBox writes into each
// Claude Code agent's settings.json (internal/agent/denyrules.go): no
// commands that throw away work, no merging pull requests, no reading .env
// files. On by default.
function DenyRulesToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (denyRules: boolean) => api.updateProject(project.name, { denyRules }),
    onSuccess: async (updated) => {
      toast(updated.denyRules ? t('defaults.project.denyRulesOnToast', { name: updated.name }) : t('defaults.project.denyRulesOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = save.isPending ? save.variables : project.denyRules;

  return (
    <SettingRow
      label={t('defaults.project.denyRulesLabel')}
      htmlFor="project-deny-rules"
      description={t('defaults.project.denyRulesDescription')}
      details={t('defaults.project.denyRulesDetails')}
      control={<Switch id="project-deny-rules" data-project-deny-rules checked={on} onCheckedChange={(next) => save.mutate(next)} />}
    />
  );
}

function SyncBaseToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (syncBase: boolean) => api.updateProject(project.name, { syncBase }),
    onSuccess: async (updated) => {
      toast(updated.syncBase ? t('defaults.project.syncOnToast', { name: updated.name }) : t('defaults.project.syncOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.syncLabel')}
      htmlFor="project-sync-base"
      description={t('defaults.project.syncDescription')}
      details={t('defaults.project.syncDetails')}
      control={
        <Switch
          id="project-sync-base"
          data-project-sync-base
          checked={save.isPending ? save.variables : project.syncBase}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    />
  );
}

// NestingToggle turns nesting on for this project's agents: a real Incus
// daemon of their own, inside their own container, for testing AgentBox
// features that touch agent machines (image builds, devices, networking) for real.
// Off by default, and only offered once the base image is built with Incus,
// since that's what it needs to nest.
function NestingToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setup });
  const hasIncus = setup.data?.image.components.incus === true;
  const save = useMutation({
    mutationFn: (nesting: boolean) => api.updateProject(project.name, { nesting }),
    onSuccess: async (updated) => {
      toast(updated.nesting ? t('defaults.project.nestingOnToast', { name: updated.name }) : t('defaults.project.nestingOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.nestingLabel')}
      htmlFor="project-nesting"
      description={hasIncus || project.nesting ? t('defaults.project.nestingDescription') : t('defaults.project.nestingNeedsIncus')}
      details={t('defaults.project.nestingDetails')}
      control={
        <Switch
          id="project-nesting"
          data-project-nesting
          checked={save.isPending ? save.variables : project.nesting}
          disabled={!hasIncus && !project.nesting}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    />
  );
}

// SyncToggle is the project's "Sync with my computers" (internal/daemon/
// projectsync.go): the project's settings, notes, memory, chats and agents'
// records kept in step with the user's other Connect computers. Once on, it
// says which computer owns the settings and how each other one last answered.
// The daemon sends the project event when this changes; the query is also
// asked again every 15 seconds so "last synced" stays fresh.
function SyncToggle({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const key = ['projectSync', project.name];
  const q = useQuery({ queryKey: key, queryFn: () => api.projectSync(project.name), refetchInterval: 15_000 });
  const sync = q.data;
  const save = useMutation({
    mutationFn: (enabled: boolean) => api.setProjectSync(project.name, enabled),
    onSuccess: (updated) => {
      queryClient.setQueryData(key, updated);
      toast(updated.enabled ? t('defaults.project.mySyncOnToast', { name: project.name }) : t('defaults.project.mySyncOffToast', { name: project.name }));
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const linked = sync?.linked === true;

  return (
    <SettingRow
      label={t('defaults.project.mySyncLabel')}
      htmlFor="project-sync"
      description={t('defaults.project.mySyncDescription')}
      details={t('defaults.project.mySyncDetails')}
      control={
        <Switch
          id="project-sync"
          data-project-sync
          checked={save.isPending ? save.variables : (sync?.enabled ?? false)}
          disabled={!sync || (!linked && !sync.enabled)}
          onCheckedChange={(on) => save.mutate(on)}
        />
      }
    >
      {sync && !linked && <SettingNote>{t('defaults.project.mySyncNotLinked')}</SettingNote>}
      {sync?.enabled && (
        <div className="flex min-w-0 flex-col gap-2" data-project-sync-state>
          <SettingNote>{sync.ownerHere ? t('defaults.project.mySyncOwnerHere') : sync.owner ? t('defaults.project.mySyncOwnerThere', { name: sync.owner.name }) : null}</SettingNote>
          {sync.computers.length === 0 ? (
            <SettingNote>{t('defaults.project.mySyncNone')}</SettingNote>
          ) : (
            <ul className="flex min-w-0 flex-col gap-1.5" aria-label={t('defaults.project.mySyncComputers')}>
              {sync.computers.map((c) => (
                <li key={c.id} className="flex min-w-0 flex-col text-caption" data-project-sync-computer={c.id}>
                  <span className="min-w-0 truncate font-medium text-primary">{c.name}</span>
                  <span className="min-w-0 truncate text-subtle">{c.lastSynced ? t('defaults.project.mySyncLast', { when: timeAgo(c.lastSynced) }) : t('defaults.project.mySyncNever')}</span>
                  {c.error && <span className="min-w-0 break-words text-red-400">{c.error}</span>}
                  {c.approvalCode && <span className="min-w-0 break-words text-amber-300">{t('defaults.project.mySyncApprove', { code: c.approvalCode, name: c.name })}</span>}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </SettingRow>
  );
}

// PRWatchPicker overrides Settings' "Watch agents' pull requests" for this
// project, or follows it (the empty value). The daemon says what that comes
// to, so following it can say whether it's on.
function PRWatchPicker({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const pick = useMutation({
    mutationFn: (prWatch: string) => api.updateProject(project.name, { prWatch }),
    onSuccess: async (updated) => {
      toast(updated.prWatching ? t('defaults.project.prWatchOnToast', { name: updated.name }) : t('defaults.project.prWatchOffToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.prWatchLabel')}
      description={t('defaults.project.prWatchDescription')}
      details={t('defaults.project.prWatchDetails')}
    >
      <Select
        data-project-pr-watch
        aria-label={t('defaults.project.prWatchLabel')}
        disabled={pick.isPending}
        className="sm:max-w-sm"
        value={project.prWatch}
        onChange={(value) => pick.mutate(value)}
      >
        <SelectOption value="">{settings.data ? t('defaults.project.asInSettingsState', { on: settings.data.prWatch ? 'yes' : 'no' }) : t('defaults.project.asInSettings')}</SelectOption>
        <SelectOption value="on">{t('defaults.project.onForProject')}</SelectOption>
        <SelectOption value="off">{t('defaults.project.offForProject')}</SelectOption>
      </Select>
    </SettingRow>
  );
}

// MaxRunningPicker overrides Settings' "Agents running at once" for this
// project, or follows it (0). Beyond it new agents wait in a queue.
function MaxRunningPicker({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const pick = useMutation({
    mutationFn: (maxRunning: number) => api.updateProject(project.name, { maxRunning }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.project.maxRunningLabel')}
      description={settings.data?.agentQueue === false ? t('defaults.project.maxRunningOff') : t('defaults.project.maxRunningDescription')}
      details={t('defaults.project.maxRunningDetails')}
    >
      <Select
        data-project-max-running
        aria-label={t('defaults.project.maxRunningLabel')}
        disabled={pick.isPending}
        className="sm:max-w-sm"
        value={String(project.maxRunning)}
        onChange={(value) => pick.mutate(Number(value))}
      >
        <SelectOption value="0">{t('defaults.project.maxRunningFollow', { n: settings.data?.maxRunning ?? project.maxRunningNow })}</SelectOption>
        {Array.from({ length: 64 }, (_, i) => (
          <SelectOption key={i + 1} value={String(i + 1)}>
            {i + 1}
          </SelectOption>
        ))}
      </Select>
    </SettingRow>
  );
}

// FinishNoticesPicker chooses what a finishing agent does to this project's
// chat. Telling the chat costs it a full turn every time, even when the agent
// needed nothing decided, so a project can ask for the finish to be recorded
// and nothing more — the chat still reads it the next time you write. "lead"
// leaves the choice to the agent that finished, made when it was created (New
// agent's "When it finishes"); one that chose nothing still wakes the chat.
//
// Questions are deliberately not part of this: an agent that asks is blocked
// until somebody answers, so its question always wakes the chat.
function FinishNoticesPicker({ project }: { project: T.Project }) {
  const t = useT();
  const queryClient = useQueryClient();
  const pick = useMutation({
    mutationFn: (finishNotices: string) => api.updateProject(project.name, { finishNotices }),
    onSuccess: async (updated) => {
      const toastKeys: Record<string, MessageKey> = {
        off: 'defaults.project.finishOffToast',
        lead: 'defaults.project.finishLeadToast',
      };
      toast(t(toastKeys[updated.finishNotices] ?? 'defaults.project.finishChatToast', { name: updated.name }));
      await queryClient.invalidateQueries({ queryKey: ['projects'] });
    },
  });

  return (
    <SettingRow
      label={t('defaults.project.finishLabel')}
      description={t('defaults.project.finishDescription')}
      details={t('defaults.project.finishDetails')}
    >
      <Select
        data-finish-notices
        aria-label={t('defaults.project.finishLabel')}
        disabled={pick.isPending}
        className="sm:max-w-sm"
        value={project.finishNotices}
        onChange={(value) => pick.mutate(value)}
      >
        <SelectOption value="lead">{t('defaults.project.finishLead')}</SelectOption>
        <SelectOption value="chat">{t('defaults.project.finishChat')}</SelectOption>
        <SelectOption value="off">{t('defaults.project.finishOff')}</SelectOption>
      </Select>
      {pick.error && <SettingNote tone="error">{errorMessage(pick.error)}</SettingNote>}
    </SettingRow>
  );
}
