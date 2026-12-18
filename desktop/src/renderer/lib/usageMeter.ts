import type * as T from '../../shared/api';
import { t } from '../../shared/i18n/index.ts';
import { projectLabel } from './projectName.ts';

// MeterPick is what the top bar's usage meter shows: the AI tool, and the
// account whose limits it spends, with the reading AgentBox has for it.
// reading is missing when nothing is known about that account's usage, and
// the meter is then hidden rather than showing some other account's.
export interface MeterPick {
  tool: string;
  reading?: T.ClaudeLimit;
  // whose is how the tooltip says why this account: "agentbox's account",
  // t('vm.usageMeter.defaultAccount').
  whose: string;
}

// pickMeter chooses the usage the top bar shows for what is open (D85).
//
// - An agent spends its own account (the one whose token it holds, or the
//   machine's default when it has none), on its own AI tool. An agent with no
//   AI tool spends nothing, and gets its project's.
// - A project spends its own Claude account, else the machine's default: its
//   chat runs Claude Code, and so do its new agents unless told otherwise.
// - With no project (Home, Jobs, Settings), the machine's default account.
// - A project's chat, or the Home chat, switched to another tool or account in
//   its composer (lead, from GET …/chat/runners) spends that one instead.
//
// Claude and Codex accounts have readings: claude-agent-acp relays Anthropic's
// limits on usage_update, and the daemon reads Codex's off codex-acp's /status
// after a Codex chat's turn. OpenCode, Cursor, Gemini CLI and Copilot report none (noLimits), so
// their pick has no reading and the meter says so rather than vanishing. A
// Codex account that hasn't had a turn since the daemon started has none yet
// either.
export function pickMeter({ limits, codexLimits = [], project, agent, lead }: { limits: T.ClaudeLimit[]; codexLimits?: T.ClaudeLimit[]; project?: T.Project; agent?: T.Agent; lead?: T.LeadRunners }): MeterPick {
  const byAccount = (name: string, whose: string): MeterPick => {
    const reading = name ? limits.find((l) => l.account === name) : limits.find((l) => l.default);
    return { tool: 'claude', reading, whose: name ? whose : t('vm.usageMeter.defaultAccount') };
  };
  const codex = (name: string, whose: string): MeterPick => {
    const reading = name ? codexLimits.find((l) => l.account === name) : codexLimits.find((l) => l.default);
    return { tool: 'codex', reading, whose: name ? whose : t('vm.usageMeter.defaultAccount') };
  };
  if (agent && agent.ai !== 'none' && agent.ai !== '') {
    const whose = t('vm.usageMeter.accountOf', { name: agent.title || agent.name });
    if (agent.ai === 'codex') return codex(agent.codexAccount ?? '', whose);
    if (agent.ai !== 'claude') return { tool: agent.ai, whose };
    return byAccount(agent.claudeAccount, whose);
  }
  const whose = project ? t('vm.usageMeter.accountOf', { name: projectLabel(project) }) : '';
  if (lead?.tool === 'codex') return codex(lead.toolAccounts?.codex || project?.codexAccount || '', whose);
  if (lead && lead.tool !== 'claude') return { tool: lead.tool, whose };
  if (lead?.account) return byAccount(lead.account, whose || t('vm.usageMeter.accountOf', { name: t('chat.home.agentTitle') }));
  if (project) return byAccount(project.claudeAccount, whose);
  return byAccount('', '');
}

// noLimits is whether a tool has no source of usage limits at all, so the
// meter shows a quiet "no usage limits reported" for it instead of nothing.
export function noLimits(tool: string): boolean {
  return tool === 'opencode' || tool === 'cursor' || tool === 'gemini' || tool === 'copilot';
}

// projectLimits is the readings a project's Tokens tab shows: the account it
// spends — its own, else the machine's default — first, then any other account
// one of its Claude Code agents holds. Every other account is left out, the
// default too when nothing of the project's uses it: its readings say nothing
// about what this project is spending against.
export function projectLimits({ limits, project, agents }: { limits: T.ClaudeLimit[]; project: T.Project; agents: T.Agent[] }): T.ClaudeLimit[] {
  const resolve = (name: string) => (name ? limits.find((l) => l.account === name) : limits.find((l) => l.default));
  const out: T.ClaudeLimit[] = [];
  const add = (reading?: T.ClaudeLimit) => {
    if (reading && !out.includes(reading)) out.push(reading);
  };
  add(resolve(project.claudeAccount));
  for (const a of agents) {
    if (a.project === project.name && a.ai === 'claude') add(resolve(a.claudeAccount));
  }
  return out;
}

// AccountUsage is what Settings → AI accounts says about one stored account's
// limits: its reading, none yet (a Claude or Codex account no chat has
// reported for since the daemon started), or none at all (a tool that
// reports no limits).
export type AccountUsage = { kind: 'reading'; reading: T.ClaudeLimit } | { kind: 'notYet' } | { kind: 'none' };

// accountUsage finds one account's reading in what the top bar's meter reads
// (GET /v1/limits, and ?tool=codex): readings are keyed by account name, one
// per account, so every stored account is matched by its own name.
export function accountUsage({ tool, account, limits, codexLimits }: { tool: string; account: string; limits: T.ClaudeLimit[]; codexLimits: T.ClaudeLimit[] }): AccountUsage {
  const readings = tool === 'claude' ? limits : tool === 'codex' ? codexLimits : undefined;
  if (!readings) return { kind: 'none' };
  const reading = readings.find((l) => l.account === account);
  return reading && reading.windows.length > 0 ? { kind: 'reading', reading } : { kind: 'notYet' };
}
