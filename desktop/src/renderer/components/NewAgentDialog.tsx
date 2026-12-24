import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, LoaderCircle, MessageSquare, Split, SquareTerminal } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { projectLabel } from '../lib/projectName';
import { branchSlug, branchSlugPattern, maxBranchSlugLen } from '../lib/branch';
import { formatTokens } from '../lib/chat';
import { openFanOut } from '../lib/groups';
import { projectAgentDefaults, startingPick } from '../lib/agentPick';
import { choiceName, claudeChoices } from '../lib/modelChoices';
import { places, projectPlace, requestPlace } from '../lib/placement';
import { useT, type MessageKey } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { budgetOK, emptyGoal, GoalFields, specOf, type GoalDraft } from './GoalEditor';
import { JobProgress } from './JobProgress';
import { PlacementPicker, useComputers } from './Placement';
import { useServer } from './ServerOff';
import { AIIcon, aiLabel } from './state';
import { Button } from './ui/button';
import { Code, Notice } from './ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog';
import { Field, Input, Label } from './ui/input';
import { Select, SelectOption } from './ui/select';
import { Switch } from './ui/switch';

interface Form {
  project: string;
  title: string;
  name: string;
  // The branch's slug, after the project's prefix. Made from the title until
  // you edit it; after that it is yours.
  branch: string;
  branchTouched: boolean;
  ai: string;
  iface: 'chat' | 'cli'; // how you use the AI tool
  autonomous: boolean;
  // "" is the model and effort new agents start on, not a chosen empty value:
  // the request leaves the field out entirely, so the fallback applies.
  model: string;
  effort: string;
  // Where its chat compacts, in tokens (D91); "" is the installation's compact
  // window. Only offered when the model has more than one.
  contextWindow: string;
  from: string;
  clean: boolean;
  claudeAccount: string; // "" is the project's account
  githubAccount: string; // "" is the project's account
  // What this agent does to the project's chat when it finishes: "" follows
  // the project's own setting, "chat" wakes it and "off" only records the
  // finish. Only matters when the project's setting is "lead".
  notify: '' | 'chat' | 'off';
  // Where its machine runs (lib/placement.ts): "" is the project's.
  placement: string;
}

const emptyForm: Form = {
  project: '',
  title: '',
  name: '',
  branch: '',
  branchTouched: false,
  ai: 'claude',
  iface: 'chat',
  autonomous: true,
  model: '',
  effort: '',
  contextWindow: '',
  from: '',
  clean: false,
  claudeAccount: '',
  githubAccount: '',
  notify: '',
  placement: '',
};

// A label or hint that is a brand's name is shown as it is; the rest are keys.
const tools: { ai: string; label?: string; labelKey?: MessageKey; hint?: string; hintKey?: MessageKey }[] = [
  { ai: 'claude', label: 'Claude Code', hint: 'Anthropic' },
  { ai: 'codex', label: 'Codex', hint: 'OpenAI' },
  { ai: 'opencode', label: 'OpenCode', hintKey: 'project.newAgent.tool.openSource' },
  { ai: 'cursor', label: 'Cursor', hintKey: 'project.newAgent.tool.cursor' },
  { ai: 'gemini', label: 'Gemini CLI', hint: 'Google' },
  { ai: 'copilot', label: 'Copilot CLI', hint: 'GitHub' },
  { ai: 'none', labelKey: 'project.newAgent.tool.shellOnly', hintKey: 'project.newAgent.tool.noAI' },
];

const interfaces = [
  { value: 'chat', label: 'project.newAgent.interface.chat', icon: MessageSquare },
  { value: 'cli', label: 'project.newAgent.interface.terminal', icon: SquareTerminal },
] as const;

// NewAgentDialog creates an agent and follows the create job. project is the
// preselected project ("" for none); null closes the dialog.
export function NewAgentDialog({
  project,
  onClose,
  onCreated,
}: {
  project: string | null;
  onClose: () => void;
  onCreated: (ref: string) => void;
}) {
  const t = useT();
  const open = project !== null;
  const queryClient = useQueryClient();
  const [form, setForm] = useState<Form>(emptyForm);
  const [advanced, setAdvanced] = useState(false);
  // Its goal (GoalEditor.tsx): optional, and folded until opened.
  const [goalOpen, setGoalOpen] = useState(false);
  const [goal, setGoal] = useState<GoalDraft>(emptyGoal);
  const [job, setJob] = useState<T.Job | null>(null);
  const [finished, setFinished] = useState<T.Job | null>(null);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: open });
  const auth = useQuery({ queryKey: ['auth'], queryFn: api.auth, enabled: open });
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings, enabled: open });
  // An AgentBox server has no base image, nor a project's base (lib/server.ts).
  const server = useServer();
  const image = useQuery({ queryKey: ['image'], queryFn: api.image, enabled: open && !server });
  // Only for the tools that are optional in the base image: an image built
  // without OpenCode can't run an OpenCode agent, whatever logins there are.
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setup, enabled: open && form.ai === 'opencode' });
  const base = useQuery({ queryKey: ['base', form.project], queryFn: () => api.base(form.project), enabled: open && form.project !== '' && !server });
  const selected = projects.data?.find((p) => p.name === form.project);
  // Where it can run: offered once there is another place to choose (Settings → Places).
  const pools = useQuery({ queryKey: ['pools'], queryFn: api.pools, enabled: open });
  const computers = useComputers(selected?.name, open && !server);
  const placeOptions = places(selected, pools.data ?? [], server, computers);
  const allowedAccounts = selected?.claudeAccounts ?? [];
  const accounts = (auth.data?.claudeAccounts ?? []).filter((a) => allowedAccounts.length === 0 || allowedAccounts.includes(a.name));
  const defaultAccount = accounts.find((a) => a.default)?.name ?? 'none';
  const githubAccounts = auth.data?.githubAccounts ?? [];
  const defaultGitHubAccount = githubAccounts.find((a) => a.default)?.name ?? 'none';
  // The Claude Code menus, exactly as an adapter advertised them for this
  // account; AgentBox composes neither, so before any chat has run there is
  // only the fallback to offer.
  const modelChoices = claudeChoices(settings.data, form.model);
  const effortChoices = settings.data?.claudeEffortChoices ?? [];
  // OpenCode's models are its own provider/model ids, remembered the same way:
  // from a chat that has run, or from `opencode models` against AgentBox's own
  // login. Its agents have no effort — that is a Claude Code setting.
  const openCodeModels = settings.data?.openCodeModelChoices ?? [];
  // Cursor's own model ids, and the effort levels each one takes (most take
  // none). With no model picked, the one Settings names decides the levels.
  const cursorModels = settings.data?.cursorModelChoices ?? [];
  // Gemini CLI's model ids, with "" for its own Auto; it has no effort.
  const geminiModels = settings.data?.geminiModelChoices ?? [];
  // GitHub Copilot CLI's, the same way: "" is its own default.
  const copilotModels = settings.data?.copilotModelChoices ?? [];
  // Codex's catalog, each model with the reasoning efforts it takes, as
  // Cursor's: "" is the model Codex's own configuration names.
  const codexModels = settings.data?.codexModelChoices ?? [];
  // What the project names for agents on the tool picked, which the daemon
  // applies to whatever is left on its default (Project.agentTool).
  const projectDefaults = selected ? projectAgentDefaults(selected, form.ai) : { model: '', effort: '', window: '' };
  const cursorModel = form.model || projectDefaults.model || settings.data?.defaultCursorModel || '';
  const cursorEfforts = cursorModels.find((c) => c.value === cursorModel)?.efforts ?? [];
  const cursorEffort = cursorEfforts.includes(form.effort) ? form.effort : '';
  // Codex's levels are its model's: with none picked (its own default), every
  // level any of its models takes, since which one it runs isn't known here.
  const codexModel = form.model || projectDefaults.model;
  const codexEfforts = codexModel
    ? (codexModels.find((c) => c.value === codexModel)?.efforts ?? [])
    : [...new Set(codexModels.flatMap((c) => c.efforts ?? []))];
  const codexEffort = codexEfforts.includes(form.effort) ? form.effort : '';
  // Cursor has no command-line interface to work with: only its chat.
  const iface = form.ai === 'cursor' ? 'chat' : form.iface;
  const fallbackModel = settingLabel(claudeChoices(settings.data, projectDefaults.model, settings.data?.defaultClaudeModel ?? ''), projectDefaults.model || settings.data?.defaultClaudeModel || '', 'opus');
  // The windows the model it will run on has: the one picked, else the
  // project's, else the installation's default. "Default" is the window new
  // agents start with in Settings when that model has it, else the first, the
  // installation's compact window — what the daemon gives an agent nobody
  // chose a window for (claudeChatDefaults).
  const runsOn = form.model || projectDefaults.model || settings.data?.defaultClaudeModel || 'opus';
  const contextWindows = settings.data?.claudeContextWindows?.[runsOn] ?? [];
  const contextWindow = contextWindows.includes(Number(form.contextWindow)) ? form.contextWindow : '';
  const settingsWindow = Number(projectDefaults.window || settings.data?.defaultAgentContextWindow || 0);
  const defaultWindow = contextWindows.includes(settingsWindow) ? settingsWindow : contextWindows[0];
  const fallbackEffort = settingLabel(effortChoices, projectDefaults.effort || settings.data?.defaultClaudeEffort || '', 'medium');

  const create = useMutation({
    mutationFn: () =>
      api.createAgent({
        project: form.project,
        title: form.title.trim() || undefined,
        name: form.name.trim() || undefined,
        branch: form.branch.trim() || undefined,
        ai: form.ai,
        interface: form.ai === 'none' ? undefined : iface,
        // Sent either way: false is a choice, and leaving it out would mean
        // "whatever new agents do", which isn't what the switch was set to.
        autonomous: form.autonomous,
        // Left out when nothing was picked, so the model and effort new agents
        // start on apply. "" would be a choice of no model at all, and is refused.
        model: form.ai !== 'none' ? form.model || undefined : undefined,
        effort:
          form.ai === 'claude'
            ? form.effort || undefined
            : form.ai === 'cursor'
              ? cursorEffort || undefined
              : form.ai === 'codex'
                ? codexEffort || undefined
                : undefined,
        contextWindow: form.ai === 'claude' ? contextWindow || undefined : undefined,
        from: form.from.trim() || undefined,
        clean: form.clean || undefined,
        claudeAccount: form.ai === 'claude' ? form.claudeAccount || undefined : undefined,
        githubAccount: form.githubAccount || undefined,
        finishNotice: form.notify || undefined,
        goal: form.ai !== 'none' && goalOpen ? specOf(goal) : undefined,
        // On a server, only a placement still offered: one picked before the
        // server was known (local, say) would be refused.
        ...requestPlace(server && !placeOptions.some((o) => o.value === form.placement) ? '' : form.placement),
      }),
    onSuccess: (started) => {
      // Made on another computer, picked here or the project's default
      // (T.Job.machine): its job is that computer's, with nothing to follow
      // here, and the agent shows in the project once it is there.
      const elsewhere = started.machine ? `machine:${started.machine}` : form.placement.startsWith('machine:') ? form.placement : undefined;
      if (elsewhere) {
        toast(t('project.newAgent.madeElsewhere', { place: placeOptions.find((o) => o.value === elsewhere)?.name ?? elsewhere.replace(/^machine:(connect:)?/, '') }));
        onClose();
        void queryClient.invalidateQueries({ queryKey: ['agents'] });
        void queryClient.invalidateQueries({ queryKey: ['fleet', form.project] });
      } else {
        setJob(started);
      }
      // The next agent starts where this one did, in a project that names
      // no tool of its own (startingPick).
      const model = form.ai === 'none' || form.ai === 'codex' ? '' : form.model;
      const effort = form.ai === 'claude' ? form.effort : form.ai === 'cursor' ? cursorEffort : '';
      void api.updateSettings({ lastAgentPick: { ai: form.ai, model, effort } }).then((updated) => queryClient.setQueryData(['settings'], updated), () => undefined);
    },
  });
  const cancel = useMutation({ mutationFn: (id: string) => api.cancelJob(id) });

  const startedFor = useRef('');
  useEffect(() => {
    if (!open) return;
    startedFor.current = '';
    setForm({ ...emptyForm, project: project ?? '' });
    setAdvanced(false);
    setGoalOpen(false);
    setGoal(emptyGoal);
    setJob(null);
    setFinished(null);
    create.reset();
    cancel.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, project]);

  // The tool, model and effort the form starts on: the project's tool, else
  // the last pick, else Claude Code. Applied once for each project the form is
  // on, as soon as both are known, so a pick made afterwards is kept. After the
  // reset above, so that it starts over each time the dialog opens.
  const lastPick = settings.data?.lastAgentPick;
  useEffect(() => {
    if (!open || !selected || !settings.isFetched || startedFor.current === selected.name) return;
    startedFor.current = selected.name;
    setForm((f) => ({ ...f, ...startingPick(selected, lastPick) }));
  }, [open, selected, settings.isFetched, lastPick]);

  const firstProject = projects.data?.[0]?.name;
  useEffect(() => {
    if (open && form.project === '' && firstProject) setForm((f) => ({ ...f, project: firstProject }));
  }, [open, form.project, firstProject]);

  const onDone = useCallback(
    async (done: T.Job) => {
      setFinished(done);
      if (done.status !== 'succeeded') return;
      const agent = done.result as T.Agent;
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
      onClose();
      onCreated(agent.ref);
    },
    [onClose, onCreated, queryClient],
  );

  const set = <K extends keyof Form>(key: K, value: Form[K]) => setForm((f) => ({ ...f, [key]: value }));
  const needsLogin =
    (form.ai === 'claude' && auth.data?.claude === false) ||
    (form.ai === 'codex' && auth.data?.codex === false) ||
    (form.ai === 'opencode' && auth.data?.opencode === false) ||
    (form.ai === 'cursor' && auth.data?.cursor === false) ||
    (form.ai === 'gemini' && auth.data?.gemini === false) ||
    (form.ai === 'copilot' && auth.data?.copilot === false);
  // An AI tool that is optional in the base image is no use until the image
  // has it: saying so here is the same answer the daemon would give, before
  // the form is filled in rather than after it is sent.
  const missingFromImage = form.ai === 'opencode' && setup.data?.image.installed.opencode === false;

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{job ? (form.title.trim() ? t('project.newAgent.creatingTitled', { title: form.title.trim() }) : t('project.newAgent.creating')) : t('project.newAgent.title')}</DialogTitle>
          <DialogDescription>
            {job ? t('project.newAgent.keepsRunning') : server ? t('project.newAgent.descriptionServer', { pool: server.pool }) : t('project.newAgent.description')}
          </DialogDescription>
        </DialogHeader>

        {job ? (
          <>
            <JobProgress jobId={job.id} onDone={(done) => void onDone(done)} />
            {cancel.error && <Notice>{errorMessage(cancel.error)}</Notice>}
            <DialogFooter>
              {finished ? (
                <Button onClick={onClose}>{t('common.close')}</Button>
              ) : (
                <>
                  <Button variant="ghost" disabled={cancel.isPending} onClick={() => cancel.mutate(job.id)}>
                    {cancel.isPending && <LoaderCircle className="animate-spin" />}
                    {t('project.newAgent.cancelRollback')}
                  </Button>
                  <Button onClick={onClose}>{t('project.newAgent.keepInBackground')}</Button>
                </>
              )}
            </DialogFooter>
          </>
        ) : (
          <form
            className="grid gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              create.mutate();
            }}
          >
            <Field label={t('project.newAgent.workLabel')} htmlFor="agent-title" hint={t('project.newAgent.workHint')}>
              <Input
                id="agent-title"
                autoFocus
                maxLength={80}
                placeholder={t('project.newAgent.workPlaceholder')}
                value={form.title}
                onChange={(event) => {
                  const title = event.target.value;
                  setForm((f) => ({ ...f, title, branch: f.branchTouched ? f.branch : branchSlug(title) }));
                }}
              />
            </Field>

            <Field
              label={t('project.newAgent.branchLabel')}
              htmlFor="agent-branch"
              hint={t('project.newAgent.branchHint')}
            >
              <div className="flex min-w-0 items-center gap-1.5">
                {selected?.branchPrefix && <span className="shrink-0 font-mono text-ui text-subtle">{selected.branchPrefix}</span>}
                <Input
                  id="agent-branch"
                  className="min-w-0 font-mono text-ui"
                  maxLength={maxBranchSlugLen}
                  pattern={branchSlugPattern}
                  title={t('project.newAgent.branchPattern')}
                  placeholder="agent-NN"
                  value={form.branch}
                  onChange={(event) => setForm((f) => ({ ...f, branch: event.target.value, branchTouched: true }))}
                />
              </div>
            </Field>

            <Field label={t('project.newAgent.projectLabel')} htmlFor="agent-project">
              <Select id="agent-project" value={form.project} onChange={(value) => setForm((f) => ({ ...f, project: value, placement: '' }))}>
                {projects.data?.map((p) => (
                  <SelectOption key={p.name} value={p.name}>
                    {projectLabel(p)}
                  </SelectOption>
                ))}
              </Select>
            </Field>

            {placeOptions.length > 1 && (
              <Field
                label={t('placement.agentLabel')}
                htmlFor="agent-placement"
                hint={selected && !selected.githubRepo ? t('placement.needsGitHub') : t('placement.projectDefault') + ': ' + (placeOptions.find((o) => o.value === projectPlace(selected))?.name ?? '')}
              >
                <PlacementPicker id="agent-placement" label={t('placement.agentLabel')} value={form.placement || projectPlace(selected)} options={placeOptions} onChange={(value) => set('placement', value)} />
              </Field>
            )}

            <div className="grid gap-1.5">
              <Label>{t('project.newAgent.aiTool')}</Label>
              <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={t('project.newAgent.aiTool')}>
                {tools.map((tool) => (
                  <button
                    key={tool.ai}
                    type="button"
                    role="radio"
                    aria-checked={form.ai === tool.ai}
                    data-ai={tool.ai}
                    // A model and effort are one tool's names: another tool's would be refused, or run on something else.
                    onClick={() => setForm((f) => (f.ai === tool.ai ? f : { ...f, ai: tool.ai, model: '', effort: '', contextWindow: '' }))}
                    className={cn(
                      'flex items-center gap-2.5 rounded-xl border border-line bg-surface-faint px-3 py-2.5 text-left transition hover:border-line-vivid hover:bg-surface',
                      form.ai === tool.ai && 'border-brand-400/50 bg-brand-500/10',
                    )}
                  >
                    <AIIcon ai={tool.ai} className={cn('size-4 text-subtle', form.ai === tool.ai && 'text-brand-300')} />
                    <span className="grid">
                      <span className="text-ui font-medium text-primary">{tool.labelKey ? t(tool.labelKey) : tool.label}</span>
                      <span className="text-caption text-subtle">{tool.hintKey ? t(tool.hintKey) : tool.hint}</span>
                    </span>
                  </button>
                ))}
              </div>
            </div>

            {form.ai !== 'none' && (
              <div className="grid gap-1.5">
                <Label>{t('project.newAgent.workWith')}</Label>
                <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={t('project.newAgent.interfaceAria')}>
                  {interfaces.map((option) => (
                    <button
                      key={option.value}
                      type="button"
                      role="radio"
                      aria-checked={iface === option.value}
                      disabled={form.ai === 'cursor' && option.value === 'cli'}
                      data-interface={option.value}
                      onClick={() => form.ai !== 'cursor' && set('iface', option.value)}
                      className={cn(
                        'flex items-center gap-2.5 rounded-xl border border-line bg-surface-faint px-3 py-2.5 text-left transition hover:border-line-vivid hover:bg-surface',
                        iface === option.value && 'border-brand-400/50 bg-brand-500/10',
                        form.ai === 'cursor' && option.value === 'cli' && 'cursor-not-allowed opacity-50 hover:border-line hover:bg-surface-faint',
                      )}
                    >
                      <option.icon className={cn('size-4 shrink-0 text-subtle', iface === option.value && 'text-brand-300')} />
                      <span className="grid">
                        <span className="text-ui font-medium text-primary">{t(option.label)}</span>
                        <span className="text-caption text-subtle">
                          {option.value === 'chat'
                            ? t('project.newAgent.chatHint')
                            : form.ai === 'cursor'
                              ? t('project.newAgent.cursorNoCli')
                            : t('project.newAgent.cliHint', { tool: aiLabel(form.ai) })}
                        </span>
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            )}

            {form.ai !== 'none' && (
              <>
                <button
                  type="button"
                  className="-mt-1 flex items-center gap-1.5 justify-self-start text-ui text-muted hover:text-primary"
                  aria-expanded={goalOpen}
                  onClick={() => setGoalOpen((v) => !v)}
                  data-new-agent-goal
                >
                  <ChevronRight className={cn('size-3.5 transition-transform', goalOpen && 'rotate-90')} />
                  {t('goal.edit.newAgent')}
                  <span className="text-caption text-faint">{t('goal.edit.newAgentHint')}</span>
                </button>
                {goalOpen && (
                  <div className="-mt-2 animate-slide-up rounded-xl border border-line bg-surface-faint p-4">
                    <GoalFields value={goal} onChange={setGoal} />
                  </div>
                )}
              </>
            )}

            <button
              type="button"
              className="-mt-1 flex items-center gap-1.5 justify-self-start text-ui text-muted hover:text-primary"
              aria-expanded={advanced}
              onClick={() => setAdvanced((v) => !v)}
            >
              <ChevronRight className={cn('size-3.5 transition-transform', advanced && 'rotate-90')} />
              {t('project.newAgent.moreOptions')}
            </button>
            {advanced && (
              <div className="-mt-2 grid animate-slide-up gap-4 rounded-xl border border-line bg-surface-faint p-4">
                <div className="grid grid-cols-2 gap-4">
                  <Field label={t('project.newAgent.nameLabel')} htmlFor="agent-name" hint={t('project.newAgent.nameHint')}>
                    <Input id="agent-name" className="font-mono text-ui" placeholder="agent-NN" value={form.name} onChange={(event) => set('name', event.target.value)} />
                  </Field>
                  <Field label={t('project.newAgent.fromLabel')} htmlFor="agent-from" hint={selected ? t('project.newAgent.fromHint', { branch: selected.branch }) : undefined}>
                    <Input id="agent-from" className="font-mono text-ui" placeholder={selected?.branch ?? 'main'} value={form.from} onChange={(event) => set('from', event.target.value)} />
                  </Field>
                </div>
                {form.ai === 'opencode' && (
                  <Field
                    label={t('project.newAgent.modelLabel')}
                    htmlFor="agent-opencode-model"
                    hint={openCodeModels.length ? t('project.newAgent.openCodeModelHint') : t('project.newAgent.openCodeLoginHint')}
                  >
                    <Select id="agent-opencode-model" value={form.model} onChange={(value) => set('model', value)}>
                      <SelectOption value="">
                        {projectDefaults.model ? t('project.newAgent.defaultOption', { value: settingLabel(openCodeModels, projectDefaults.model, '') }) : t('project.newAgent.openCodeDefault')}
                      </SelectOption>
                      {openCodeModels.map((choice) => (
                        <SelectOption key={choice.value} value={choice.value}>
                          {choiceName(choice) || choice.value}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                {form.ai === 'cursor' && (
                  <div className="grid grid-cols-2 gap-4">
                    <Field label={t('project.newAgent.modelLabel')} htmlFor="agent-cursor-model" hint={t('project.newAgent.cursorModelHint')}>
                      <Select id="agent-cursor-model" value={form.model} onChange={(value) => setForm((f) => ({ ...f, model: value, effort: '' }))}>
                        <SelectOption value="">
                          {projectDefaults.model ? t('project.newAgent.defaultOption', { value: settingLabel(cursorModels, projectDefaults.model, '') }) : t('project.newAgent.cursorDefault')}
                        </SelectOption>
                        {cursorModels.map((choice) => (
                          <SelectOption key={choice.value} value={choice.value}>
                            {choiceName(choice) || choice.value}
                          </SelectOption>
                        ))}
                      </Select>
                    </Field>
                    {cursorEfforts.length > 0 && (
                      <Field label={t('project.newAgent.effortLabel')} htmlFor="agent-cursor-effort" hint={t('project.newAgent.effortHint')}>
                        <Select id="agent-cursor-effort" value={cursorEffort} onChange={(value) => set('effort', value)}>
                          <SelectOption value="">{t('project.newAgent.cursorEffortDefault')}</SelectOption>
                          {cursorEfforts.map((level) => (
                            <SelectOption key={level} value={level}>
                              {level}
                            </SelectOption>
                          ))}
                        </Select>
                      </Field>
                    )}
                  </div>
                )}
                {form.ai === 'codex' && (
                  <div className="grid grid-cols-2 gap-4">
                    <Field label={t('project.newAgent.modelLabel')} htmlFor="agent-codex-model" hint={t('project.newAgent.codexModelHint')}>
                      <Select id="agent-codex-model" value={form.model} onChange={(value) => setForm((f) => ({ ...f, model: value, effort: '' }))}>
                        <SelectOption value="">
                          {projectDefaults.model ? t('project.newAgent.defaultOption', { value: settingLabel(codexModels, projectDefaults.model, '') }) : t('project.newAgent.codexDefault')}
                        </SelectOption>
                        {codexModels.map((choice) => (
                          <SelectOption key={choice.value} value={choice.value}>
                            {choiceName(choice) || choice.value}
                          </SelectOption>
                        ))}
                      </Select>
                    </Field>
                    {codexEfforts.length > 0 && (
                      <Field label={t('project.newAgent.effortLabel')} htmlFor="agent-codex-effort" hint={t('project.newAgent.effortHint')}>
                        <Select id="agent-codex-effort" value={codexEffort} onChange={(value) => set('effort', value)}>
                          <SelectOption value="">{t('project.newAgent.cursorEffortDefault')}</SelectOption>
                          {codexEfforts.map((level) => (
                            <SelectOption key={level} value={level}>
                              {level}
                            </SelectOption>
                          ))}
                        </Select>
                      </Field>
                    )}
                  </div>
                )}
                {form.ai === 'gemini' && (
                  <Field label={t('project.newAgent.modelLabel')} htmlFor="agent-gemini-model" hint={t('project.newAgent.geminiModelHint')}>
                    <Select id="agent-gemini-model" value={form.model} onChange={(value) => set('model', value)}>
                      <SelectOption value="">
                        {projectDefaults.model ? t('project.newAgent.defaultOption', { value: settingLabel(geminiModels, projectDefaults.model, '') }) : t('project.newAgent.geminiDefault')}
                      </SelectOption>
                      {geminiModels.map((choice) => (
                        <SelectOption key={choice.value} value={choice.value}>
                          {choiceName(choice) || choice.value}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                {form.ai === 'copilot' && (
                  <Field label={t('project.newAgent.modelLabel')} htmlFor="agent-copilot-model" hint={t('project.newAgent.copilotModelHint')}>
                    <Select id="agent-copilot-model" value={form.model} onChange={(value) => set('model', value)}>
                      <SelectOption value="">
                        {projectDefaults.model ? t('project.newAgent.defaultOption', { value: settingLabel(copilotModels, projectDefaults.model, '') }) : t('project.newAgent.copilotDefault')}
                      </SelectOption>
                      {copilotModels.map((choice) => (
                        <SelectOption key={choice.value} value={choice.value}>
                          {choiceName(choice) || choice.value}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                {form.ai === 'claude' && (
                  <div className="grid grid-cols-2 gap-4">
                    <Field
                      label={t('project.newAgent.modelLabel')}
                      htmlFor="agent-model"
                      hint={t('project.newAgent.claudeModelHint')}
                    >
                      <Select id="agent-model" value={form.model} onChange={(value) => set('model', value)}>
                        <SelectOption value="">{t('project.newAgent.defaultOption', { value: fallbackModel })}</SelectOption>
                        {modelChoices.map((choice) => (
                          <SelectOption key={choice.value} value={choice.value}>
                            {choiceName(choice) || choice.value}
                          </SelectOption>
                        ))}
                      </Select>
                    </Field>
                    <Field label={t('project.newAgent.effortLabel')} htmlFor="agent-effort" hint={t('project.newAgent.effortHint')}>
                      <Select id="agent-effort" value={form.effort} onChange={(value) => set('effort', value)}>
                        <SelectOption value="">{t('project.newAgent.defaultOption', { value: fallbackEffort })}</SelectOption>
                        {effortChoices.map((choice) => (
                          <SelectOption key={choice.value} value={choice.value}>
                            {choiceName(choice) || choice.value}
                          </SelectOption>
                        ))}
                      </Select>
                    </Field>
                  </div>
                )}
                {form.ai === 'claude' && contextWindows.length > 1 && (
                  <Field
                    label={t('project.newAgent.windowLabel')}
                    htmlFor="agent-context-window"
                    hint={t('project.newAgent.windowHint')}
                  >
                    <Select id="agent-context-window" value={contextWindow} onChange={(value) => set('contextWindow', value)}>
                      <SelectOption value="">{t('project.newAgent.defaultOption', { value: formatTokens(defaultWindow) })}</SelectOption>
                      {contextWindows.slice(1).map((n) => (
                        <SelectOption key={n} value={String(n)}>
                          {t('project.newAgent.windowWhole', { size: formatTokens(n) })}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                {form.ai === 'claude' && accounts.length > 1 && (
                  <Field
                    label={t('project.newAgent.claudeAccountLabel')}
                    htmlFor="agent-claude-account"
                    hint={
                      selected?.claudeAccount
                        ? t('project.newAgent.accountUses', { project: selected.name, account: selected.claudeAccount })
                        : t(server ? 'project.newAgent.accountDefaultServer' : 'project.newAgent.accountDefault', { account: defaultAccount })
                    }
                  >
                    <Select id="agent-claude-account" value={form.claudeAccount} onChange={(value) => set('claudeAccount', value)}>
                      <SelectOption value="">{selected?.claudeAccount ? t('project.newAgent.projectsAccount', { account: selected.claudeAccount }) : t('project.newAgent.defaultOption', { value: defaultAccount })}</SelectOption>
                      {accounts.map((account) => (
                        <SelectOption key={account.name} value={account.name}>
                          {account.name}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                {githubAccounts.length > 1 && (
                  <Field
                    label={t('project.newAgent.githubAccountLabel')}
                    htmlFor="agent-github-account"
                    hint={
                      selected?.githubAccount
                        ? t('project.newAgent.accountUses', { project: selected.name, account: selected.githubAccount })
                        : t(server ? 'project.newAgent.accountDefaultServer' : 'project.newAgent.accountDefault', { account: defaultGitHubAccount })
                    }
                  >
                    <Select id="agent-github-account" value={form.githubAccount} onChange={(value) => set('githubAccount', value)}>
                      <SelectOption value="">{selected?.githubAccount ? t('project.newAgent.projectsAccount', { account: selected.githubAccount }) : t('project.newAgent.defaultOption', { value: defaultGitHubAccount })}</SelectOption>
                      {githubAccounts.map((account) => (
                        <SelectOption key={account.name} value={account.name}>
                          {account.name}
                        </SelectOption>
                      ))}
                    </Select>
                  </Field>
                )}
                <Field
                  label={t('project.newAgent.finishLabel')}
                  htmlFor="agent-notify"
                  hint={t('project.newAgent.finishHint')}
                >
                  <Select id="agent-notify" value={form.notify} onChange={(value) => set('notify', value as Form['notify'])}>
                    <SelectOption value="">{t('project.newAgent.finishProject')}</SelectOption>
                    <SelectOption value="chat">{t('project.newAgent.finishWake')}</SelectOption>
                    <SelectOption value="off">{t('project.newAgent.finishRecord')}</SelectOption>
                  </Select>
                </Field>
                <SwitchRow
                  id="agent-autonomous"
                  label={t('project.newAgent.autonomousLabel')}
                  hint={t('project.newAgent.autonomousHint')}
                  checked={form.autonomous}
                  disabled={form.ai === 'none'}
                  onChange={(value) => set('autonomous', value)}
                />
                {base.data && (
                  <SwitchRow
                    id="agent-clean"
                    label={t('project.newAgent.cleanLabel')}
                    hint={t('project.newAgent.cleanHint', { from: base.data.savedFrom })}
                    checked={form.clean}
                    onChange={(value) => set('clean', value)}
                  />
                )}
              </div>
            )}

            {needsLogin && (
              <Notice tone="warning">
                {t.rich('project.newAgent.needsLogin', { tool: aiLabel(form.ai), code: (c) => <Code>{c}</Code>, command: `agentbox auth ${form.ai}` })}
              </Notice>
            )}
            {missingFromImage && (
              <Notice tone="warning">
                {t.rich('project.newAgent.noOpenCode', { code: (c) => <Code>{c}</Code> })}
              </Notice>
            )}
            {image.data?.ready === false && (
              <Notice tone="info">
                {image.data.build === 'building' ? t('project.newAgent.imageBuilding') : t('project.newAgent.noImage')}
              </Notice>
            )}
            {create.error && <Notice>{errorMessage(create.error)}</Notice>}

            <DialogFooter>
              {/* The same work on several agents at once, to compare. */}
              <Button
                variant="ghost"
                className="mr-auto px-2 text-brand-200"
                disabled={!form.project}
                onClick={() => {
                  const seed = { project: form.project, title: form.title.trim() };
                  onClose();
                  openFanOut(seed);
                }}
                data-new-agent-fan-out
              >
                <Split />
                {t('group.newAgent.compare')}
              </Button>
              <Button variant="ghost" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" variant="primary" disabled={!form.project || create.isPending || (goalOpen && !budgetOK(goal))}>
                {create.isPending && <LoaderCircle className="animate-spin" />}
                {t('project.newAgent.create')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

// settingLabel names what an unchosen model or effort falls back to: the one
// set for new agents on the overview, or AgentBox's own default when none is
// set. A value the account no longer offers is still named, rather than shown
// as though nothing were set.
function settingLabel(choices: T.ChatOptionChoice[], value: string, own: string): string {
  if (!value) return own;
  const choice = choices.find((c) => c.value === value);
  return (choice && choiceName(choice)) || value;
}

function SwitchRow({
  id,
  label,
  hint,
  checked,
  disabled,
  onChange,
}: {
  id: string;
  label: string;
  hint: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <div className="flex items-start gap-3">
      <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} className="mt-0.5" />
      <div className="grid gap-0.5">
        <Label htmlFor={id}>{label}</Label>
        <p className="text-xs text-subtle">{hint}</p>
      </div>
    </div>
  );
}
