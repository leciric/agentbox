// The models the phone offers for a new agent, among those of the AI tool the
// project's agents run (Claude Code when it names none): the phone sends the
// model alone, and the daemon picks the tool from it and the project
// (defaultTool in internal/daemon/handlers.go). For the paired phone's web page
// and the phone app.
import type * as T from './api.ts';

// claudeChoices is the Claude model menu, plus any of the models in use that
// the user has hidden from it: hiding is about what menus offer, so what runs
// on a hidden model keeps its name and its tick.
export function claudeChoices(settings: T.Settings | undefined, ...inUse: string[]): T.ChatOptionChoice[] {
  const menu = settings?.claudeModelChoices ?? [];
  const hidden = (settings?.claudeModels ?? []).filter((m) => m.hidden && inUse.includes(m.value) && !menu.some((c) => c.value === m.value));
  return [...menu, ...hidden.map(({ value, name, description }) => ({ value, name, description }))];
}

export function agentModels(project: Pick<T.Project, 'agentTool'> | undefined, settings: T.Settings | undefined, inUse = ''): T.ChatOptionChoice[] {
  const menus: Record<string, T.ChatOptionChoice[] | undefined> = {
    claude: claudeChoices(settings, inUse),
    codex: settings?.codexModelChoices,
    opencode: settings?.openCodeModelChoices,
    cursor: settings?.cursorModelChoices,
    gemini: settings?.geminiModelChoices,
    copilot: settings?.copilotModelChoices,
  };
  // A tool's own default isn't a model to name: the project's, which no
  // choice at all means, comes first in the picker.
  const offered = (menus[project?.agentTool || 'claude'] ?? []).filter((c) => c.value && c.value !== 'default');
  // One already chosen stays in the picker, whatever the tool offers now.
  return inUse && !offered.some((c) => c.value === inUse) ? [...offered, { value: inUse, name: inUse }] : offered;
}
