// The models the phone offers for a new agent, among those of the AI tool the
// project's agents run (Claude Code when it names none): the phone sends the
// model alone, and the daemon picks the tool from it and the project
// (defaultTool in internal/daemon/handlers.go).
import type * as T from '../../shared/api.ts';
import { claudeChoices } from '../lib/modelChoices.ts';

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
