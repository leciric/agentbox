import type * as T from '../../shared/api';
import { t } from '../../shared/i18n/index.ts';
import { chatLabel, machineHold, onHold } from './agentStatus.ts';
import type { AgentSt } from './leadFirst.ts';

// doingNow is the row's second line: the question it waits on you for, its
// permission request, its tool call or what it's writing while its turn
// runs, else what it last reported. tone colours what needs you,
// and what is out of reach.
export function doingNow(agent: T.Agent, st: AgentSt, last: T.ChatItem | undefined, question: string | undefined, report: string | undefined): { text?: string; tone?: 'needs' | 'error' | 'away' } {
  // Its pool can't be reached: its chat and last report are from before.
  if (agent.unreachable) {
    const away = chatLabel(agent).text;
    return question ? { text: `${away} · ${question}`, tone: 'needs' } : { text: away, tone: 'away' };
  }
  if (question) return { text: question, tone: 'needs' };
  if (agent.chat === 'waiting') return { text: t('v2.tag.approval'), tone: 'needs' };
  if (agent.chat === 'running' && last) {
    if (last.tool) return { text: last.tool.command ? t('panel.list.running', { command: last.tool.command }) : last.tool.title };
    if (last.kind === 'assistant' && last.text) return { text: last.text.split('\n').find((l) => l.trim())?.trim() };
  }
  if (st === 'error') return { text: chatLabel(agent).text, tone: 'error' };
  // On hold, for memory with its place in line or after sitting idle: what
  // it is doing now, before what it last reported.
  const hold = machineHold(agent) ?? onHold(agent);
  if (hold) return { text: hold.text };
  return { text: report };
}
