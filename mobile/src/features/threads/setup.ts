// What runs a chat, as the composer's pickers show it: the AI tool and
// account, the model and context
// window, and the reasoning effort. The tool's menus arrive with the session
// (ChatSession.options, over ACP); a lead's tools and accounts from
// GET …/chat/runners. After the desktop's SessionOptions and SetupChip
// (desktop/src/renderer/components/chat/Composer.tsx), RunnerPicker.tsx and
// lib/leadRunner.ts and lib/modelChoices.ts, which the phone can't import:
// Metro only watches desktop/src/shared.
import * as T from '../../shared/api.ts';
import { t } from '../../shared/i18n.ts';

export interface Pickers {
  model?: T.ChatOption;
  contextWindow?: T.ChatOption;
  effort?: T.ChatOption;
  // Whether the chat plans first, a toggle rather than a menu
  // (internal/chat/plan.go); none for a tool that has no plan mode.
  plan?: T.ChatOption;
}

// pickers finds the session's model, context window and effort menus, and its
// plan toggle.
export function pickers(session?: T.ChatSession): Pickers {
  const find = (category: string) => session?.options.find((o) => o.category === category && o.type === 'select');
  return { model: find('model'), contextWindow: find('context_window'), effort: find('thought_level'), plan: session?.options.find((o) => o.id === T.ChatOptionPlan && o.type === 'boolean') };
}

export const planning = (p: Pickers): boolean => p.plan?.value === 'true';

// choiceName is a choice's name without the "(recommended)" the row's badge
// says instead.
export const choiceName = (choice: T.ChatOptionChoice) => choice.name.replace(/\s*\(recommended\)$/i, '');

export const isRecommended = (choice: T.ChatOptionChoice) => choice.value === 'default' || /\brecommended\b/i.test(choice.name);

// valueName is what a menu's chip reads: its choice's name, or the value
// itself when the tool no longer offers it.
export function valueName(option: T.ChatOption): string {
  const c = option.choices.find((x) => x.value === option.value);
  return c ? choiceName(c) : option.value;
}

export function aiLabel(tool: string): string {
  return { claude: 'Claude Code', codex: 'Codex', opencode: 'OpenCode', cursor: 'Cursor' }[tool] ?? tool;
}

// setupText is the setup chip: "Claude Code · Opus · 200k".
export function setupText(tool: string, p: Pickers): string {
  return [aiLabel(tool), p.model && valueName(p.model), p.contextWindow && valueName(p.contextWindow)].filter(Boolean).join(' · ');
}

// RunnerChoice is one row of a lead's tool and account picker.
export interface RunnerChoice {
  tool: string;
  account: string; // '' for OpenCode, whose accounts are the project's
  name: string;
  ready: boolean;
  note?: string;
  current: boolean;
}

// runnerChoices lists the rows: each tool in the daemon's order, and a tool
// with several accounts once per account, so the account is chosen in the
// same tap. A tool that isn't signed in stays on the list, disabled, saying
// how to sign in, or that the agent's machine hasn't it. As
// lib/leadRunner.ts's runnerChoices.
export function runnerChoices(runners: T.LeadRunners): RunnerChoice[] {
  const target = runners.nextTool || runners.tool;
  const out: RunnerChoice[] = [];
  for (const r of runners.runners ?? []) {
    const opencode = r.tool === 'opencode' && r.ready ? runners.toolAccounts?.opencode : undefined;
    const note = r.missing
      ? t('chat.runner.notInMachine', { tool: r.name })
      : !r.ready
        ? t('chat.runner.notSignedIn', { tool: r.name })
        : !r.installed
          ? t('chat.runner.installs')
          : opencode || undefined;
    const accounts = r.accounts ?? [];
    const on = r.tool === 'claude' ? runners.account : runners.toolAccounts?.[r.tool];
    if (accounts.length > 1) {
      for (const a of accounts) out.push({ tool: r.tool, account: a.name, name: r.name, ready: r.ready, note, current: target === r.tool && on === a.name });
      continue;
    }
    out.push({ tool: r.tool, account: accounts[0]?.name ?? '', name: r.name, ready: r.ready, note, current: target === r.tool });
  }
  return out;
}
