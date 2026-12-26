import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, CircleAlert, Search, Sparkles } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { formatTokens } from '../lib/chat';
import { useT } from '../lib/i18n';
import { choiceName, claudeChoices, fullWindow, groupChoices, isRecommended, losesFullWindow, matchesQuery, searchThreshold, unavailableValue } from '../lib/modelChoices';
import { cn, errorMessage, humanBytes, parseBytes, timeAgo } from '../lib/utils';
import { JobProgress } from './JobProgress';
import { aiLabel } from './state';
import { Button } from './ui/button';
import { ModelByName } from './ModelByName';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from './ui/menu';
import { Field, Input } from './ui/input';
import { Select, SelectOption, selectTrigger } from './ui/select';
import { openSettingsSection } from './SettingsPage';
import { SettingNote, SettingRow } from './ui/settings';
import { Switch } from './ui/switch';

// Role is a section of Settings with defaults of its own: the agents a project
// creates, or its lead — the project's chat. Each has its own model and context
// window, so a lead that plans and briefs can run on something other than the
// agents doing the work.
export type Role = 'agents' | 'lead';

// roles says, for each, where its defaults are kept and what an empty model
// means: AgentBox's own default for agents, Claude Code's own for the lead,
// which is what every lead ran on before it had a setting.
const roles = {
  agents: {
    title: 'defaults.newAgent.agents.title',
    about: 'defaults.newAgent.agents.about',
    more: 'defaults.newAgent.agents.more',
    windowTitle: 'defaults.newAgent.agents.windowTitle',
    windowAbout: 'defaults.newAgent.agents.windowAbout',
    windowMore: 'defaults.newAgent.agents.windowMore',
    emptyName: 'defaults.newAgent.agents.emptyName',
    emptyDescription: 'defaults.newAgent.agents.emptyDescription',
    emptyModel: 'opus',
    model: (s: T.Settings) => s.defaultClaudeModel,
    window: (s: T.Settings) => s.defaultAgentContextWindow,
    save: (model: string, window?: string): T.UpdateSettingsRequest => ({ defaultClaudeModel: model, defaultAgentContextWindow: window }),
    saveWindow: (window: string): T.UpdateSettingsRequest => ({ defaultAgentContextWindow: window }),
  },
  lead: {
    title: 'defaults.newAgent.lead.title',
    about: 'defaults.newAgent.lead.about',
    more: 'defaults.newAgent.lead.more',
    windowTitle: 'defaults.newAgent.lead.windowTitle',
    windowAbout: 'defaults.newAgent.lead.windowAbout',
    windowMore: 'defaults.newAgent.lead.windowMore',
    emptyName: 'defaults.newAgent.lead.emptyName',
    emptyDescription: 'defaults.newAgent.lead.emptyDescription',
    emptyModel: 'default',
    model: (s: T.Settings) => s.defaultLeadModel,
    window: (s: T.Settings) => s.defaultLeadContextWindow,
    save: (model: string, window?: string): T.UpdateSettingsRequest => ({ defaultLeadModel: model, defaultLeadContextWindow: window }),
    saveWindow: (window: string): T.UpdateSettingsRequest => ({ defaultLeadContextWindow: window }),
  },
} as const;

// windowsFor are the context windows a role's default model has, smallest
// first, from the ones the daemon worked out per model. A model it has no entry
// for — one typed by name — is taken to have only the first, which is the
// daemon's own answer for a model it has never seen run.
function windowsFor(settings: T.Settings | undefined, role: Role): number[] {
  if (!settings) return [];
  const r = roles[role];
  const model = r.model(settings) || r.emptyModel;
  const all = settings.claudeContextWindows ?? {};
  return all[model] ?? all[model.replace(/\[1m\]$/, '')] ?? (all.default ?? []).slice(0, 1);
}

// DefaultModel chooses the model a role's Claude Code chats start on, for
// every project — the setting says what you want an agent to cost and be
// capable of, which doesn't change from one repository to the next, and this
// page spans them all.
//
// The choices are the ones a Claude Code adapter really advertised, remembered
// from the last chat that started or the last update of Claude Code, as the
// user changed them under "Claude models" (ClaudeModels.tsx).
export function DefaultModel({ role }: { role: Role }) {
  const t = useT();
  const r = roles[role];
  const empty = { value: '', name: t(r.emptyName), description: t(r.emptyDescription) };
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const [query, setQuery] = useState('');
  const save = useMutation({
    // A model without the 1M window takes the role's window back to the
    // compact one in the same request: the daemon refuses the pair otherwise.
    mutationFn: (model: string) => {
      const drop = settings.data && losesFullWindow(settings.data, r.window(settings.data), model || r.emptyModel);
      return api.updateSettings(r.save(model, drop ? '' : undefined));
    },
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const value = (settings.data && r.model(settings.data)) ?? '';
  const choices = claudeChoices(settings.data, value);
  const current = choices.find((c) => c.value === value);
  const missing = unavailableValue(choices, value);
  const groups = groupChoices(choices.filter((c) => matchesQuery(c, query)));
  const searchable = choices.length >= searchThreshold;
  const label = !settings.data ? t('common.loading') : value === '' ? empty.name : (current && choiceName(current)) || value;
  const marker = role === 'agents' ? { 'data-default-model': true } : { 'data-lead-model': true };

  return (
    <SettingRow
      label={t(r.title)}
      description={t(r.about)}
      details={t(r.more)}
      control={
        <Menu onOpenChange={(open) => !open && setQuery('')}>
          <MenuTrigger asChild>
            <button
              {...marker}
              disabled={save.isPending || settings.data === undefined}
              aria-label={t(r.title)}
              title={label}
              className={cn(selectTrigger, missing && 'text-amber-300')}
            >
              {missing ? <CircleAlert className="size-4 shrink-0 text-amber-400" /> : <Sparkles className="size-4 shrink-0 text-brand-300" />}
              <span className="min-w-0 flex-1 truncate">{label}</span>
              <ChevronsUpDown className="size-3.5 shrink-0 text-subtle" />
            </button>
          </MenuTrigger>
          <MenuContent align="end" className="max-h-96 w-80 overflow-y-auto">
            <MenuLabel>{t(r.title)}</MenuLabel>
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
            {matchesQuery(empty, query) && (
              <MenuItem onSelect={() => save.mutate('')} hint={value === '' ? <Check className="size-3.5 text-brand-300" /> : undefined}>
                <span className="grid">
                  <span>{empty.name}</span>
                  <span className="text-caption text-subtle">{empty.description}</span>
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
            {settings.data && !settings.data.claudeMenuKnown && (
              <div className="px-2.5 py-3 text-caption leading-relaxed text-subtle">
                {t('defaults.newAgent.onlyOwnPicks')}
              </div>
            )}
            <ModelByName onPick={(model) => save.mutate(model)} disabled={save.isPending} />
          </MenuContent>
        </Menu>
      }
    />
  );
}

// DefaultContextWindow chooses where a role's Claude Code chats compact (D91):
// the installation's compact window, set below under "Every agent", or the
// model's whole window. A default model without a 1M window, like Haiku, has
// nothing to choose, and the daemon refuses the pair anyway.
export function DefaultContextWindow({ role }: { role: Role }) {
  const t = useT();
  const r = roles[role];
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (window: string) => api.updateSettings(r.saveWindow(window)),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const windows = windowsFor(settings.data, role);
  const standard = windows[0] ?? settings.data?.claudeCompactWindow ?? 500_000;
  const hasFull = windows.includes(Number(fullWindow)) && standard !== Number(fullWindow);
  const value = (settings.data && r.window(settings.data)) || '';

  return (
    <SettingRow
      label={t(r.windowTitle)}
      description={
        <>
          {t(r.windowAbout)}
          {settings.data && !hasFull && ` ${t('defaults.newAgent.noFullWindow')}`}
        </>
      }
      details={`${t(r.windowMore)} ${t('defaults.newAgent.windowCost')}`}
      control={
        <Select
          data-default-window={role}
          aria-label={t(r.windowTitle)}
          disabled={save.isPending || settings.data === undefined}
          placeholder={t('common.loading')}
          value={value}
          onChange={(next) => save.mutate(next)}
        >
          <SelectOption value="">{t('defaults.newAgent.withDefault', { label: standard ? formatTokens(standard) : t('defaults.newAgent.wholeWindow') })}</SelectOption>
          {(hasFull || value === fullWindow) && <SelectOption value={fullWindow}>{t('defaults.newAgent.fullWindow')}</SelectOption>}
        </Select>
      }
    />
  );
}

// The remembered-menu settings: how hard a role's Claude Code chats think, and
// the permission mode the lead's chat starts in. Effort says what you want a
// chat to cost and be capable of, which doesn't change from one repository to
// the next; the mode is what you'd otherwise pick in every new lead session.
// The agents' effort can be overridden for one agent as it is created; the
// lead's two give way to a choice in the project chat's own menu, and reach
// chats that already exist the next time they start.
//
// A plain select, not the model's menu: these are short ungrouped lists with
// nothing to describe or search. They are still only the ones an adapter
// advertised (rememberChoices) — the levels differ per model, and some models
// offer none at all, so an invented one would set nothing.
const choiceSettings = {
  agentEffort: {
    label: 'defaults.newAgent.effortLabel',
    description: 'defaults.newAgent.effortDescription',
    later: 'defaults.newAgent.effortLevelsLater',
    details: 'defaults.newAgent.effortDetails',
    empty: 'defaults.newAgent.effortDefault',
    choices: (s: T.Settings) => s.claudeEffortChoices,
    value: (s: T.Settings) => s.defaultClaudeEffort,
    save: (v: string): T.UpdateSettingsRequest => ({ defaultClaudeEffort: v }),
  },
  leadEffort: {
    label: 'defaults.newAgent.lead.effortLabel',
    description: 'defaults.newAgent.lead.effortDescription',
    later: 'defaults.newAgent.effortLevelsLater',
    details: 'defaults.newAgent.lead.effortDetails',
    empty: 'defaults.newAgent.lead.emptyName',
    choices: (s: T.Settings) => s.claudeEffortChoices,
    value: (s: T.Settings) => s.defaultLeadEffort,
    save: (v: string): T.UpdateSettingsRequest => ({ defaultLeadEffort: v }),
  },
  leadMode: {
    label: 'defaults.newAgent.lead.modeLabel',
    description: 'defaults.newAgent.lead.modeDescription',
    later: 'defaults.newAgent.lead.modesLater',
    details: 'defaults.newAgent.lead.modeDetails',
    empty: 'defaults.newAgent.lead.emptyName',
    choices: (s: T.Settings) => s.claudeModeChoices,
    value: (s: T.Settings) => s.defaultLeadMode,
    save: (v: string): T.UpdateSettingsRequest => ({ defaultLeadMode: v }),
  },
} as const;

export function DefaultChoice({ setting }: { setting: keyof typeof choiceSettings }) {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const s = choiceSettings[setting];
  const save = useMutation({
    mutationFn: (value: string) => api.updateSettings(s.save(value)),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const choices = (settings.data && s.choices(settings.data)) ?? [];
  const value = (settings.data && s.value(settings.data)) ?? '';

  return (
    <SettingRow
      label={t(s.label)}
      description={
        <>
          {t(s.description)}
          {settings.data && choices.length === 0 && ` ${t(s.later)}`}
        </>
      }
      details={t(s.details)}

      control={
        <Select
          data-default-choice={setting}
          aria-label={t(s.label)}
          disabled={save.isPending || settings.data === undefined}
          value={value}
          onChange={(next) => save.mutate(next)}
        >
          <SelectOption value="">{t(s.empty)}</SelectOption>
          {choices.map((choice) => (
            <SelectOption key={choice.value} value={choice.value}>
              {choiceName(choice) || choice.value}
            </SelectOption>
          ))}
          {/* A choice this account has stopped offering keeps its place, so
              the control never shows something else as though you had picked it. */}
          {value !== '' && !choices.some((c) => c.value === value) && <SelectOption value={value}>{t('defaults.newAgent.unavailable', { value })}</SelectOption>}
        </Select>
      }
    />
  );
}

// CursorDefaults is the model, or the effort, new Cursor agents start on. The
// list is Cursor's own, as the daemon fetched it with the sign-in; "" is
// Cursor's Auto. An effort row shows only when the model has levels at all.
export function CursorDefaults({ part }: { part: 'model' | 'effort' }) {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const choices = settings.data?.cursorModelChoices ?? [];
  const model = settings.data?.defaultCursorModel ?? '';
  const effort = settings.data?.defaultCursorEffort ?? '';
  const efforts = choices.find((c) => c.value === model)?.efforts ?? [];
  const ready = settings.data?.cursorReady ?? false;
  const disabled = save.isPending || settings.data === undefined || !ready;
  const note = settings.data === undefined ? null : !ready ? t('defaults.cursor.signIn') : choices.length === 0 ? t('defaults.cursor.listLater') : null;

  if (part === 'effort' && efforts.length === 0) return null;

  return (
    <SettingRow
      label={part === 'model' ? t('defaults.cursor.modelLabel') : t('defaults.cursor.effortLabel')}
      description={part === 'model' ? t('defaults.cursor.modelDescription') : t('defaults.cursor.effortDescription')}
      control={
        part === 'model' ? (
          <Select
            data-default-cursor-model
            aria-label={t('defaults.cursor.modelLabel')}
            disabled={disabled}
            value={model}
            onChange={(next) => save.mutate({ defaultCursorModel: next })}
          >
            <SelectOption value="">{t('defaults.cursor.modelAuto')}</SelectOption>
            {choices.map((choice) => (
              <SelectOption key={choice.value} value={choice.value}>
                {choiceName(choice) || choice.value}
              </SelectOption>
            ))}
            {model !== '' && !choices.some((c) => c.value === model) && <SelectOption value={model}>{t('defaults.newAgent.unavailable', { value: model })}</SelectOption>}
          </Select>
        ) : (
          <Select
            data-default-cursor-effort
            aria-label={t('defaults.cursor.effortLabel')}
            disabled={disabled}
            value={effort}
            onChange={(next) => save.mutate({ defaultCursorEffort: next })}
          >
            <SelectOption value="">{t('defaults.cursor.effortDefault')}</SelectOption>
            {efforts.map((level) => (
              <SelectOption key={level} value={level}>
                {level}
              </SelectOption>
            ))}
          </Select>
        )
      }
    >
      {part === 'model' && note && (
        <SettingNote tone={ready ? 'muted' : 'warning'}>
          {note}
          {!ready && <AccountsLink />}
        </SettingNote>
      )}
    </SettingRow>
  );
}

// GeminiDefaults is the model new Gemini CLI agents start on: one of Gemini
// CLI's own, as the daemon remembered them; "" is Gemini CLI's Auto. Gemini CLI
// has no effort setting.
export function GeminiDefaults() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const choices = settings.data?.geminiModelChoices ?? [];
  const model = settings.data?.defaultGeminiModel ?? '';
  const ready = settings.data?.geminiReady ?? false;
  const disabled = save.isPending || settings.data === undefined || !ready;
  const note = settings.data === undefined ? null : !ready ? t('defaults.gemini.signIn') : choices.length === 0 ? t('defaults.gemini.listLater') : null;

  return (
    <SettingRow
      label={t('defaults.gemini.modelLabel')}
      description={t('defaults.gemini.modelDescription')}
      control={
        <Select data-default-gemini-model aria-label={t('defaults.gemini.modelLabel')} disabled={disabled} value={model} onChange={(next) => save.mutate({ defaultGeminiModel: next })}>
          <SelectOption value="">{t('defaults.gemini.modelAuto')}</SelectOption>
          {choices.map((choice) => (
            <SelectOption key={choice.value} value={choice.value}>
              {choiceName(choice) || choice.value}
            </SelectOption>
          ))}
          {model !== '' && !choices.some((c) => c.value === model) && <SelectOption value={model}>{t('defaults.newAgent.unavailable', { value: model })}</SelectOption>}
        </Select>
      }
    >
      {note && (
        <SettingNote tone={ready ? 'muted' : 'warning'}>
          {note}
          {!ready && <AccountsLink />}
        </SettingNote>
      )}
    </SettingRow>
  );
}

// CopilotDefaults is the model new GitHub Copilot CLI agents start on: one of
// Copilot's own, as the daemon remembered them; "" is Copilot's own default.
// Its effort is each agent's chat's.
export function CopilotDefaults() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const choices = settings.data?.copilotModelChoices ?? [];
  const model = settings.data?.defaultCopilotModel ?? '';
  const ready = settings.data?.copilotReady ?? false;
  const disabled = save.isPending || settings.data === undefined || !ready;
  const note = settings.data === undefined ? null : !ready ? t('defaults.copilot.signIn') : choices.length === 0 ? t('defaults.copilot.listLater') : null;

  return (
    <SettingRow
      label={t('defaults.copilot.modelLabel')}
      description={t('defaults.copilot.modelDescription')}
      control={
        <Select data-default-copilot-model aria-label={t('defaults.copilot.modelLabel')} disabled={disabled} value={model} onChange={(next) => save.mutate({ defaultCopilotModel: next })}>
          <SelectOption value="">{t('defaults.copilot.modelAuto')}</SelectOption>
          {choices.map((choice) => (
            <SelectOption key={choice.value} value={choice.value}>
              {choiceName(choice) || choice.value}
            </SelectOption>
          ))}
          {model !== '' && !choices.some((c) => c.value === model) && <SelectOption value={model}>{t('defaults.newAgent.unavailable', { value: model })}</SelectOption>}
        </Select>
      }
    >
      {note && <SettingNote tone={ready ? 'muted' : 'warning'}>{note}</SettingNote>}
    </SettingRow>
  );
}

// ResourceField is a labelled CommitInput.
function ResourceField({
  id,
  label,
  placeholder,
  hint,
  value,
  disabled,
  onCommit,
}: {
  id: string;
  label: string;
  placeholder: string;
  hint: string;
  value: string;
  disabled?: boolean;
  onCommit: (value: string) => void;
}) {
  return (
    <Field label={label} htmlFor={id} hint={hint}>
      <CommitInput id={id} placeholder={placeholder} value={value} disabled={disabled} onCommit={onCommit} />
    </Field>
  );
}

// CommitInput is a text box that saves what you typed when you leave it, and
// follows the stored value when that changes underneath.
function CommitInput({
  id,
  placeholder,
  value,
  disabled,
  onCommit,
}: {
  id: string;
  placeholder: string;
  value: string;
  disabled?: boolean;
  onCommit: (value: string) => void;
}) {
  const [draft, setDraft] = useState(value);
  const [edited, setEdited] = useState(false);
  // While you're typing, the box is yours; otherwise it shows what is stored.
  const shown = edited ? draft : value;
  const commit = () => {
    setEdited(false);
    if (draft.trim() !== value) onCommit(draft.trim());
  };
  return (
    <Input
      id={id}
      data-setting={id}
      disabled={disabled}
      placeholder={placeholder}
      value={shown}
      onChange={(event) => {
        setEdited(true);
        setDraft(event.target.value);
      }}
      onBlur={commit}
      onKeyDown={(event) => {
        if (event.key === 'Enter') event.currentTarget.blur();
        if (event.key === 'Escape') {
          setEdited(false);
          event.currentTarget.blur();
        }
      }}
    />
  );
}

// ResumeAfterLimit decides whether a chat carries itself on after a Claude
// usage limit. It sits with the settings above because the limit is the
// account's — every agent on it hits the same one at the same moment — but
// unlike them it applies to the agents you already have, not only to the next
// one: it is about what happens to work that is already running.
export function ResumeAfterLimit() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (resumeAfterLimit: boolean) => api.updateSettings({ resumeAfterLimit }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.resumeLabel')}
      description={t('defaults.newAgent.resumeDescription')}
      details={t('defaults.newAgent.resumeDetails')}
      control={
        <Switch
          data-resume-after-limit
          aria-label={t('defaults.newAgent.resumeLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.resumeAfterLimit ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// ContinueAfterRestart decides whether the turns AgentBox's own restart cut
// short — an update, a crash, a quit, a reboot — carry on when it starts
// again (internal/daemon/restart.go). Like ResumeAfterLimit it is about work
// already running, so it reaches every agent.
export function ContinueAfterRestart() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (continueAfterRestart: boolean) => api.updateSettings({ continueAfterRestart }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.continueLabel')}
      description={t('defaults.newAgent.continueDescription')}
      details={t('defaults.newAgent.continueDetails')}
      control={
        <Switch
          data-continue-after-restart
          aria-label={t('defaults.newAgent.continueLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.continueAfterRestart ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// FewerWorkersForMemory decides whether builds and tests start with fewer
// workers when the VM's memory is short (internal/daemon/workers.go): their
// share of the cores, no more than the memory free as they start holds at
// what one worker of their tool takes. Off, the cores alone, as before.
export function FewerWorkersForMemory() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (fewerWorkersForMemory: boolean) => api.updateSettings({ fewerWorkersForMemory }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.fewerWorkersLabel')}
      description={t('defaults.newAgent.fewerWorkersDescription')}
      details={t('defaults.newAgent.fewerWorkersDetails')}
      control={
        <Switch
          data-fewer-workers-for-memory
          aria-label={t('defaults.newAgent.fewerWorkersLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.fewerWorkersForMemory ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// SlowHeavyWriters decides whether an agent that keeps writing a lot to the
// disk is held to a steady rate (internal/daemon/diskcap.go), so AgentBox and
// the other agents get their share. Off, only the disk's weights do.
export function SlowHeavyWriters() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (slowHeavyWriters: boolean) => api.updateSettings({ slowHeavyWriters }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.slowWritersLabel')}
      description={t('defaults.newAgent.slowWritersDescription')}
      details={t('defaults.newAgent.slowWritersDetails')}
      control={
        <Switch
          data-slow-heavy-writers
          aria-label={t('defaults.newAgent.slowWritersLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.slowHeavyWriters ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// CompactIdleChats decides whether a Claude Code chat left idle past its
// prompt cache's lifetime carries on from a summary in a fresh session, rather
// than re-sending its whole context uncached with the next message
// (internal/chat/idlecompact.go). Like ResumeAfterLimit it reaches every chat
// at once: the daemon reads it again when a cache expires.
export function CompactIdleChats() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (compactIdleChats: boolean) => api.updateSettings({ compactIdleChats }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.compactIdleLabel')}
      description={t('defaults.newAgent.compactIdleDescription')}
      details={t('defaults.newAgent.compactIdleDetails')}
      control={
        <Switch
          data-compact-idle-chats
          aria-label={t('defaults.newAgent.compactIdleLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.compactIdleChats ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// leadSleepFallback is the minutes an idle chat waits when nobody chose
// (state.DefaultLeadSleep).
export const leadSleepFallback = 15;

// LeadSleep stops a chat's AI tool, a project's or an agent's, once the chat
// has sat idle a while, to give the VM its memory back; the next message,
// notice or schedule resumes the same session (internal/chat/idle.go). On by
// default: nothing changes for you but a few seconds on the first message
// after the wait.
export function LeadSleep() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const on = settings.data?.leadSleep ?? true;
  const minutes = settings.data?.leadSleepMinutes ?? leadSleepFallback;
  const [draft, setDraft] = useState(String(minutes));

  return (
    <SettingRow
      label={t('defaults.newAgent.sleepLabel')}
      description={t('defaults.newAgent.sleepDescription')}
      details={t('defaults.newAgent.sleepDetails')}
      control={
        <Switch
          data-lead-sleep
          aria-label={t('defaults.newAgent.sleepLabel')}
          disabled={save.isPending || settings.data === undefined}
          checked={on}
          onCheckedChange={(leadSleep) => save.mutate({ leadSleep })}
        />
      }
    >
      {on && (
        <div className="flex max-w-52 items-center gap-2">
          <Input
            type="number"
            min={5}
            max={1440}
            aria-label={t('defaults.newAgent.sleepMinutes')}
            data-lead-sleep-minutes
            className="font-mono text-ui"
            disabled={save.isPending || settings.data === undefined}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onBlur={() => {
              const n = Math.min(1440, Math.max(5, Number(draft) || leadSleepFallback));
              setDraft(String(n));
              if (n !== minutes) save.mutate({ leadSleepMinutes: n });
            }}
          />
          <span className="text-ui text-subtle">{minutes === leadSleepFallback ? t('defaults.newAgent.minutesDefault') : t('defaults.newAgent.minutes')}</span>
        </div>
      )}
    </SettingRow>
  );
}

// DiskFloor is the disk guard's floor: the free space AgentBox keeps on every
// disk it writes to (internal/agent/diskguard.go), the larger of a size and a
// share of the disk. At it, new agents are refused and the agents writing the
// most are paused until there's room; the top bar says when that's near.
export function DiskFloor() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => {
      queryClient.setQueryData(['settings'], next);
      void queryClient.invalidateQueries({ queryKey: ['disk'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const min = settings.data?.diskFloorMin ?? 10 * 1024 ** 3;
  const percent = settings.data?.diskFloorPercent ?? 5;
  const disabled = save.isPending || settings.isPending;
  return (
    <SettingRow
      label={t('defaults.newAgent.diskLabel')}
      description={t('defaults.newAgent.diskDescription')}
      details={t('defaults.newAgent.diskDetails')}
    >
      <div className="grid max-w-md grid-cols-2 gap-3">
        <ResourceField
          id="disk-floor-min"
          label={t('defaults.newAgent.atLeast')}
          placeholder="10GiB"
          hint={t('defaults.newAgent.atLeastHint')}
          value={min % 1024 ** 3 === 0 ? `${min / 1024 ** 3}GiB` : humanBytes(min).replace(' ', '')}
          disabled={disabled}
          onCommit={(value) => {
            if (value.trim() === '') return save.mutate({ diskFloorMin: 0 });
            const bytes = parseBytes(value);
            if (bytes === undefined) {
              toast.error(t('defaults.newAgent.sizeLike', { example: '10GiB' }));
              return;
            }
            save.mutate({ diskFloorMin: bytes });
          }}
        />
        <ResourceField
          id="disk-floor-percent"
          label={t('defaults.newAgent.share')}
          placeholder="5%"
          hint={t('defaults.newAgent.shareHint')}
          value={`${percent}%`}
          disabled={disabled}
          onCommit={(value) => {
            if (value.trim() === '') return save.mutate({ diskFloorPercent: -1 });
            const n = Number(value.replace('%', '').trim());
            if (!Number.isFinite(n) || n < 0) {
              toast.error(t('defaults.newAgent.percentLike', { example: '5%' }));
              return;
            }
            save.mutate({ diskFloorPercent: n });
          }}
        />
      </div>
    </SettingRow>
  );
}

// AgentMemoryShare is how much of AgentBox's VM one agent's machine may use
// (agent.MemoryLimit): a share of the VM's memory cap, half by default. A
// process that takes the machine past it is killed there and the agent told,
// so one runaway build can't take the daemon, Incus and the other agents
// with it. Running agents take a new share at once.
export function AgentMemoryShare() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const s = settings.data;
  const share = s?.agentMemoryShare ?? 50;
  const least = s?.minAgentMemoryShare ?? 10;
  const most = s?.maxAgentMemoryShare ?? 90;
  const fallback = s?.defaultAgentMemoryShare ?? 50;
  const disabled = save.isPending || s === undefined;
  return (
    <SettingRow
      label={t('defaults.newAgent.agentMemoryLabel')}
      description={t('defaults.newAgent.agentMemoryDescription')}
      details={t('defaults.newAgent.agentMemoryDetails')}
    >
      <div className="grid max-w-md grid-cols-2 gap-3" data-agent-memory-share>
        <ResourceField
          id="agent-memory-share"
          label={t('defaults.newAgent.agentMemoryShare')}
          placeholder={`${fallback}%`}
          hint={
            s?.vmMemory
              ? t('defaults.newAgent.agentMemoryHint', { size: humanBytes(s.agentMemoryLimit), vm: humanBytes(s.vmMemory), fallback })
              : t('defaults.newAgent.agentMemoryHintUnknown', { fallback })
          }
          value={`${share}%`}
          disabled={disabled}
          onCommit={(value) => {
            if (value.trim() === '') return save.mutate({ agentMemoryShare: 0 });
            const n = Number(value.replace('%', '').trim());
            if (!Number.isInteger(n) || n < least || n > most) {
              toast.error(t('defaults.newAgent.agentMemoryLike', { min: least, max: most }));
              return;
            }
            save.mutate({ agentMemoryShare: n });
          }}
        />
      </div>
    </SettingRow>
  );
}

// CacheHolds is what a shared cache holds and the button that empties it,
// laid out like the "Hold at most" field beside it: the size where its label
// is, the button level with its box.
function CacheHolds({
  held,
  disabled,
  onEmpty,
  ...data
}: {
  held: number;
  disabled: boolean;
  onEmpty: () => void;
  [data: `data-${string}`]: boolean;
}) {
  const t = useT();
  return (
    <div className="grid content-start gap-1.5">
      <span className="text-ui font-medium text-tertiary" {...data}>
        {t('defaults.newAgent.holds', { size: humanBytes(held) })}
      </span>
      <Button className="h-9" disabled={disabled || held === 0} onClick={onEmpty}>
        {t('defaults.newAgent.emptyIt')}
      </Button>
    </div>
  );
}

// DockerImageCache is the image cache every agent's Docker shares
// (internal/imagecache): Docker Hub's images are downloaded and stored once in
// AgentBox's VM rather than once per agent. Turning it off points agents back
// at Docker Hub alone; the cap and the disk floor bound what it holds.
export function DockerImageCache() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = settings.data?.imageCache ?? true;
  const max = settings.data?.imageCacheMaxBytes ?? 20 * 1024 ** 3;
  const held = settings.data?.imageCacheBytes ?? 0;
  const disabled = save.isPending || settings.data === undefined;
  return (
    <SettingRow
      label={t('defaults.newAgent.imageCacheLabel')}
      description={t('defaults.newAgent.imageCacheDescription')}
      details={t('defaults.newAgent.imageCacheDetails')}
      control={
        <Switch
          data-image-cache
          aria-label={t('defaults.newAgent.imageCacheLabel')}
          disabled={disabled}
          checked={on}
          onCheckedChange={(imageCache) => save.mutate({ imageCache })}
        />
      }
    >
      <div className="grid max-w-md grid-cols-2 gap-3">
        <ResourceField
          id="image-cache-max"
          label={t('defaults.newAgent.holdAtMost')}
          placeholder="20GiB"
          hint={t('defaults.newAgent.holdHint')}
          value={max % 1024 ** 3 === 0 ? `${max / 1024 ** 3}GiB` : humanBytes(max).replace(' ', '')}
          disabled={disabled}
          onCommit={(value) => {
            if (value.trim() === '') return save.mutate({ imageCacheMaxBytes: 0 });
            const bytes = parseBytes(value);
            if (bytes === undefined) {
              toast.error(t('defaults.newAgent.sizeLike', { example: '20GiB' }));
              return;
            }
            save.mutate({ imageCacheMaxBytes: bytes });
          }}
        />
        <CacheHolds held={held} disabled={disabled} onEmpty={() => save.mutate({ clearImageCache: true })} data-image-cache-size />
      </div>
    </SettingRow>
  );
}

// SharedPackageCaches are the package managers' caches every agent shares
// (internal/pkgcache): pnpm's store, npm's, Go's, pip's and uv's caches,
// Corepack and Playwright's browsers live in AgentBox's VM and outlive the
// agents, so a dependency is downloaded once. The cap and the disk floor bound
// what they hold.
export function SharedPackageCaches() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const on = settings.data?.packageCache ?? true;
  const max = settings.data?.packageCacheMaxBytes ?? 10 * 1024 ** 3;
  const held = settings.data?.packageCacheBytes ?? 0;
  const disabled = save.isPending || settings.data === undefined;
  return (
    <SettingRow
      label={t('defaults.newAgent.pkgCacheLabel')}
      description={t('defaults.newAgent.pkgCacheDescription')}
      details={t('defaults.newAgent.pkgCacheDetails')}
      control={
        <Switch
          data-package-cache
          aria-label={t('defaults.newAgent.pkgCacheLabel')}
          disabled={disabled}
          checked={on}
          onCheckedChange={(packageCache) => save.mutate({ packageCache })}
        />
      }
    >
      <div className="grid max-w-md grid-cols-2 gap-3">
        <ResourceField
          id="package-cache-max"
          label={t('defaults.newAgent.holdAtMost')}
          placeholder="10GiB"
          hint={t('defaults.newAgent.holdHint')}
          value={max % 1024 ** 3 === 0 ? `${max / 1024 ** 3}GiB` : humanBytes(max).replace(' ', '')}
          disabled={disabled}
          onCommit={(value) => {
            if (value.trim() === '') return save.mutate({ packageCacheMaxBytes: 0 });
            const bytes = parseBytes(value);
            if (bytes === undefined) {
              toast.error(t('defaults.newAgent.sizeLike', { example: '10GiB' }));
              return;
            }
            save.mutate({ packageCacheMaxBytes: bytes });
          }}
        />
        <CacheHolds held={held} disabled={disabled} onEmpty={() => save.mutate({ clearPackageCache: true })} data-package-cache-size />
      </div>
    </SettingRow>
  );
}

// LocalNodeModules is "Keep agents' node_modules in the VM": a new agent's
// node_modules on a disk of the VM rather than in its worktree, in a folder
// the VM shares, and filled from an earlier agent's install of its lockfile.
export function LocalNodeModules() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t('defaults.newAgent.localNodeModulesLabel')}
      description={t('defaults.newAgent.localNodeModulesDescription')}
      details={t('defaults.newAgent.localNodeModulesDetails')}
      control={
        <Switch
          data-local-node-modules
          aria-label={t('defaults.newAgent.localNodeModulesLabel')}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.localNodeModules ?? true}
          onCheckedChange={(localNodeModules) => save.mutate({ localNodeModules })}
        />
      }
    />
  );
}

// idleTimes are the presets offered for how long an agent may go idle before
// "auto-stop idle agents" stops it.
const idleTimes = [30 * 60, 60 * 60, 2 * 60 * 60, 4 * 60 * 60, 8 * 60 * 60];

function idleTimeWords(seconds: number): string {
  const hours = seconds / 3600;
  if (hours >= 1 && hours === Math.trunc(hours)) return `${hours}h`;
  const minutes = seconds / 60;
  return `${minutes}m`;
}

// AutoStopIdle stops a running or paused agent, keeping its worktree and
// branch, once nothing has happened on it — no chat turn, no job, no waiting
// question or credential request, no terminal input, no recording — for as
// long as the idle time below. Off by default, so an agent left alone
// overnight isn't stopped unless you asked for that.
export function AutoStopIdle() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const on = settings.data?.autoStopIdle ?? false;
  const fallback = 2 * 60 * 60;
  const idleTime = settings.data?.idleTimeSeconds ?? fallback;

  return (
    <SettingRow
      label={t('defaults.newAgent.idleLabel')}
      description={t('defaults.newAgent.idleDescription')}
      details={t('defaults.newAgent.idleDetails')}
      control={
        <Switch
          data-auto-stop-idle
          aria-label={t('defaults.newAgent.idleLabel')}
          disabled={save.isPending || settings.data === undefined}
          checked={on}
          onCheckedChange={(autoStopIdle) => save.mutate({ autoStopIdle })}
        />
      }
    >
      {on && (
        <div className="max-w-40">
          <Select
            data-idle-time
            aria-label={t('defaults.newAgent.idleTime')}
            disabled={save.isPending || settings.data === undefined}
            value={String(idleTime)}
            onChange={(next) => save.mutate({ idleTimeSeconds: Number(next) })}
          >
            {idleTimes.map((n) => (
              <SelectOption key={n} value={String(n)}>
                {n === fallback ? t('defaults.newAgent.withDefault', { label: idleTimeWords(n) }) : idleTimeWords(n)}
              </SelectOption>
            ))}
            {!idleTimes.includes(idleTime) && <SelectOption value={String(idleTime)}>{idleTimeWords(idleTime)}</SelectOption>}
          </Select>
        </div>
      )}
    </SettingRow>
  );
}

// removeStoppedDays are the presets offered for how many days an agent stays
// stopped before "remove stopped agents' machines" removes it.
const removeStoppedDays = [1, 3, 7, 14, 30];

// RemoveStopped removes the machine and worktree of an agent stopped for the
// days below, keeping it as a past agent with its branch, pull request and
// chat, when nothing would be lost: its branch pushed, its worktree clean,
// and its pull request merged or closed, or no changes at all
// (internal/daemon/removestopped.go). Off by default. Below it, on or off, is
// what it would remove now, so it can be tried, and removed at once.
export function RemoveStopped() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => {
      queryClient.setQueryData(['settings'], next);
      void queryClient.invalidateQueries({ queryKey: ['stoppedMachines', 'check'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  // Every project's, judged: it reads git and GitHub, so only on demand.
  const machines = useQuery({ queryKey: ['stoppedMachines', 'check'], queryFn: () => api.stoppedMachines('', true), staleTime: 30_000 });
  const remove = useMutation({
    mutationFn: (refs: string[]) => api.removeStopped(refs),
    onSuccess: (res) => {
      if (res.removed.length > 0) toast.success(t('defaults.newAgent.removeStoppedDone', { count: res.removed.length }));
      if (res.kept.length > 0) toast.warning(t('defaults.newAgent.removeStoppedKept', { count: res.kept.length }));
      void queryClient.invalidateQueries({ queryKey: ['stoppedMachines'] });
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  const on = settings.data?.removeStopped ?? false;
  const days = settings.data?.removeStoppedDays ?? 7;
  const all = machines.data?.machines ?? [];
  const removable = all.filter((m) => m.remove);
  const kept = all.length - removable.length;
  const bytes = removable.reduce((sum, m) => sum + (m.machine ?? 0), 0);

  return (
    <SettingRow
      label={t('defaults.newAgent.removeStoppedLabel')}
      description={t('defaults.newAgent.removeStoppedDescription', { days })}
      details={t('defaults.newAgent.removeStoppedDetails')}
      control={
        <Switch
          data-remove-stopped
          aria-label={t('defaults.newAgent.removeStoppedLabel')}
          disabled={save.isPending || settings.data === undefined}
          checked={on}
          onCheckedChange={(removeStopped) => save.mutate({ removeStopped })}
        />
      }
    >
      <div className="grid min-w-0 gap-3">
        <div className="max-w-40">
          <Select
            data-remove-stopped-days
            aria-label={t('defaults.newAgent.removeStoppedDays')}
            disabled={save.isPending || settings.data === undefined}
            value={String(days)}
            onChange={(next) => save.mutate({ removeStoppedDays: Number(next) })}
          >
            {removeStoppedDays.map((n) => (
              <SelectOption key={n} value={String(n)}>
                {n === 7 ? t('defaults.newAgent.withDefault', { label: t('defaults.newAgent.days', { count: n }) }) : t('defaults.newAgent.days', { count: n })}
              </SelectOption>
            ))}
            {!removeStoppedDays.includes(days) && <SelectOption value={String(days)}>{t('defaults.newAgent.days', { count: days })}</SelectOption>}
          </Select>
        </div>
        <div className="grid min-w-0 gap-2 rounded-lg border border-line bg-surface px-3 py-2.5" data-remove-stopped-preview aria-busy={machines.isFetching || undefined}>
          {machines.isPending ? (
            <p className="text-caption text-subtle">{t('defaults.newAgent.removeStoppedChecking')}</p>
          ) : machines.isError ? (
            <p className="text-caption text-rose-300">{errorMessage(machines.error)}</p>
          ) : (
            <>
              <p className="text-caption text-secondary" data-remove-stopped-summary>
                {removable.length > 0
                  ? t('defaults.newAgent.removeStoppedWould', { count: removable.length, size: humanBytes(bytes) })
                  : t('defaults.newAgent.removeStoppedNone')}
              </p>
              {removable.length > 0 && (
                <ul className="grid min-w-0 gap-1">
                  {removable.map((m) => (
                    <li key={m.ref} className="flex min-w-0 items-center gap-2 text-caption" data-remove-stopped-agent={m.ref}>
                      <span className="min-w-0 flex-1 truncate text-primary" title={m.branch}>
                        {m.title || m.name}
                        <span className="text-faint"> · {m.project}</span>
                      </span>
                      <span className="shrink-0 tabular-nums text-subtle">{t('defaults.newAgent.removeStoppedSince', { ago: timeAgo(m.stoppedSince) })}</span>
                      {m.machine !== undefined && <span className="w-16 shrink-0 text-right font-mono text-caption tabular-nums text-secondary">{humanBytes(m.machine)}</span>}
                    </li>
                  ))}
                </ul>
              )}
              {kept > 0 && <p className="text-caption text-faint">{t('defaults.newAgent.removeStoppedOthers', { count: kept })}</p>}
              {removable.length > 0 && (
                <div>
                  <Button size="sm" variant="secondary" data-remove-stopped-now disabled={remove.isPending} onClick={() => remove.mutate(removable.map((m) => m.ref))}>
                    {remove.isPending ? t('defaults.newAgent.removeStoppedRemoving') : t('defaults.newAgent.removeStoppedNow')}
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </SettingRow>
  );
}

// DockerPruneOnStop frees an agent's Docker space as it stops, however it's
// stopped (internal/daemon/dockerprune.go): its build cache and every image no
// container uses. Never its volumes, which hold the project's databases. On by
// default: a few stopped agents can otherwise hold tens of gigabytes of images
// nobody will run again.
export function DockerPruneOnStop() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (dockerPruneOnStop: boolean) => api.updateSettings({ dockerPruneOnStop }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.pruneLabel')}
      description={t('defaults.newAgent.pruneDescription')}
      details={t('defaults.newAgent.pruneDetails')}
      control={
        <Switch
          data-docker-prune-on-stop
          aria-label={t('defaults.newAgent.pruneLabel')}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.dockerPruneOnStop ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// leadRecheckFallback is the minutes it defaults to once you turn it on.
const leadRecheckFallback = 20;

// LeadRecheck wakes each project's chat every so often with a short status —
// agents queued, one sat idle — so it can act on it (retire what's finished,
// notice a queue that isn't moving) without you having to say anything.
// Off by default: it costs a turn only when there's something to act on, but
// it's still a turn nobody asked for until you turn it on.
export function LeadRecheck() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const on = settings.data?.leadRecheck ?? false;
  const minutes = settings.data?.leadRecheckMinutes ?? leadRecheckFallback;
  const [draft, setDraft] = useState(String(minutes));

  return (
    <SettingRow
      label={t('defaults.newAgent.recheckLabel')}
      description={t('defaults.newAgent.recheckDescription')}
      control={
        <Switch
          data-lead-recheck
          aria-label={t('defaults.newAgent.recheckLabel')}
          disabled={save.isPending || settings.data === undefined}
          checked={on}
          onCheckedChange={(leadRecheck) => save.mutate({ leadRecheck })}
        />
      }
    >
      {on && (
        <div className="flex max-w-52 items-center gap-2">
          <Input
            type="number"
            min={5}
            max={1440}
            aria-label={t('defaults.newAgent.recheckMinutes')}
            data-lead-recheck-minutes
            className="font-mono text-ui"
            disabled={save.isPending || settings.data === undefined}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onBlur={() => {
              const n = Math.min(1440, Math.max(5, Number(draft) || leadRecheckFallback));
              setDraft(String(n));
              if (n !== minutes) save.mutate({ leadRecheckMinutes: n });
            }}
          />
          <span className="text-ui text-subtle">{minutes === leadRecheckFallback ? t('defaults.newAgent.minutesDefault') : t('defaults.newAgent.minutes')}</span>
        </div>
      )}
    </SettingRow>
  );
}

// compactWindows are the points a chat can be set to compact at: Claude Code's
// own bounds (100k to 1M) at the steps worth choosing between. Codex shares
// them; OpenCode has no such setting at all (D83).
const compactWindows = [100_000, 150_000, 200_000, 300_000, 500_000, 1_000_000];

// CompactWindow is how full a Claude Code or Codex chat's context may get
// before its tool summarises it and carries on (D83) — OpenCode has nothing
// this reaches, only settings of its own relative to the model's context. It
// sits with the settings that reach every agent because it is the one that
// decides what a long piece of work costs: every step sends the whole
// conversation again, so a session left to fill a 1M window pays up to five
// times per step what one held at 500k does. Like the resume switch it
// applies to agents you already have, from each chat's next session.
export function CompactWindow() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (claudeCompactWindow: number) => api.updateSettings({ claudeCompactWindow }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const fallback = settings.data?.defaultClaudeCompactWindow ?? 500_000;
  const value = settings.data?.claudeCompactWindow ?? fallback;

  return (
    <SettingRow
      label={t('defaults.newAgent.compactLabel')}
      description={t('defaults.newAgent.compactDescription')}
      details={t('defaults.newAgent.compactDetails')}
      control={
        <Select
          data-compact-window
          aria-label={t('defaults.newAgent.compactLabel')}
          disabled={save.isPending || settings.data === undefined}
          value={String(value)}
          onChange={(next) => save.mutate(Number(next))}
        >
          {compactWindows.map((n) => (
            <SelectOption key={n} value={String(n)}>
              {n === fallback ? t('defaults.newAgent.withDefault', { label: t('defaults.newAgent.tokens', { count: formatTokens(n) }) }) : t('defaults.newAgent.tokens', { count: formatTokens(n) })}
            </SelectOption>
          ))}
          {/* A value set from the command line keeps its place, so the control
              never shows another one as though you had picked it. */}
          {value !== 0 && !compactWindows.includes(value) && <SelectOption value={String(value)}>{t('defaults.newAgent.tokens', { count: formatTokens(value) })}</SelectOption>}
          <SelectOption value="0">{t('defaults.newAgent.wholeWindow')}</SelectOption>
        </Select>
      }
    />
  );
}

// mediaRetentions are how long a removed agent's media can be kept, in the
// order they are offered. The values are api.MediaRetention's.
const mediaRetentions = [
  { value: 'immediately', label: 'defaults.newAgent.retention.immediately' },
  { value: '1d', label: 'defaults.newAgent.retention.1d' },
  { value: '7d', label: 'defaults.newAgent.retention.7d' },
  { value: '30d', label: 'defaults.newAgent.retention.30d' },
  { value: 'forever', label: 'defaults.newAgent.retention.forever' },
] as const;

// MediaRetention is how long an agent's screenshots, recordings and reports
// outlive it. It belongs to the installation rather than to a project: it is
// about this machine's disk, and every project's removed agents fill it the
// same way — more so now that finished agents are removed on their own.
// DefaultTool is the installation's AI tool: what the Home chat and each
// project's chat start on before they choose, and the New agent dialog opens
// on in a project that names none. The first run chose it; it is the same
// setting as the dialog's last pick (Settings.lastAgentPick), so picking a
// tool there moves it too. A chat that has started keeps its tool.
export function DefaultTool() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (ai: string) => api.updateSettings({ lastAgentPick: { ai, model: '', effort: '' } }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const current = settings.data?.lastAgentPick.ai;

  return (
    <SettingRow
      label={t('defaults.tool.label')}
      description={t('defaults.tool.description')}
      details={t('defaults.tool.details')}
      control={
        <Select
          data-default-tool
          aria-label={t('defaults.tool.label')}
          disabled={save.isPending || settings.data === undefined}
          value={current && defaultTools.includes(current) ? current : 'claude'}
          onChange={(next) => save.mutate(next)}
        >
          {defaultTools.map((ai) => (
            <SelectOption key={ai} value={ai}>
              {aiLabel(ai)}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

const defaultTools = ['claude', 'codex', 'opencode', 'cursor', 'gemini', 'copilot'];

export function MediaRetention() {
  const t = useT();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (mediaRetention: string) => api.updateSettings({ mediaRetention }),
    onSuccess: (next) => queryClient.setQueryData(['settings'], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <SettingRow
      label={t('defaults.newAgent.mediaLabel')}
      description={t('defaults.newAgent.mediaDescription')}
      details={t('defaults.newAgent.mediaDetails')}
      control={
        <Select
          data-media-retention
          aria-label={t('defaults.newAgent.mediaLabel')}
          disabled={save.isPending || settings.data === undefined}
          value={settings.data?.mediaRetention ?? '1d'}
          onChange={(next) => save.mutate(next)}
        >
          {mediaRetentions.map((r) => (
            <SelectOption key={r.value} value={r.value}>
              {r.value === '1d' ? t('defaults.newAgent.withDefault', { label: t(r.label) }) : t(r.label)}
            </SelectOption>
          ))}
        </Select>
      }
    />
  );
}

// OpenCodeInImage turns OpenCode on or off in the base image, which is what
// decides whether an agent can be created on it at all. It belongs here rather
// than with the Environment checks for the same reason the model does: it is a
// choice about what your agents can be, made once for every project.
//
// Turning it on is a rebuild, because the image is where the tool lives: the
// switch saves the choice and starts that build, and says so before it does.
// Agents that already exist are copies and are left alone.
export function OpenCodeInImage() {
  const t = useT();
  const queryClient = useQueryClient();
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setup });
  const [job, setJob] = useState<string | null>(null);
  const build = useMutation({
    mutationFn: (opencode: boolean) => api.buildImage({ opencode }),
    onSuccess: (started) => setJob(started.id),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const wanted = setup.data?.image.components.opencode === true;
  const installed = setup.data?.image.installed.opencode === true;

  return (
    <SettingRow
      label={t('defaults.newAgent.openCodeLabel')}
      description={t('defaults.newAgent.openCodeDescription')}
      details={t('defaults.newAgent.openCodeDetails')}
      control={
        <Switch
          data-image-opencode
          aria-label={t('defaults.newAgent.openCodeLabel')}
          disabled={build.isPending || job !== null || setup.data === undefined}
          checked={wanted}
          onCheckedChange={(next) => build.mutate(next)}
        />
      }
    >
      {wanted && !installed && job === null && (
        <SettingNote tone="warning">{t('defaults.newAgent.openCodeMissing')}</SettingNote>
      )}
      {job && <JobProgress jobId={job} onDone={() => void queryClient.invalidateQueries({ queryKey: ['setup'] })} />}
    </SettingRow>
  );
}

// AccountsLink takes a tool's "sign in under Accounts first" note to Accounts,
// rather than leaving the reader to find the section.
function AccountsLink() {
  const t = useT();
  return (
    <>
      {' '}
      <button type="button" className="font-medium text-brand-300 underline-offset-2 hover:underline" onClick={() => openSettingsSection('accounts')} data-defaults-accounts-link>
        {t('defaults.openAccounts')}
      </button>
    </>
  );
}
