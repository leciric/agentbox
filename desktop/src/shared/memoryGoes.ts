import type * as T from './api.ts';
import type { MessageKey } from './i18n/index.ts';

// memoryGoes is where the VM's used memory goes, in rows that add up to it:
// the agents' machines (the sum their rows show), the project chats outside
// any machine, AgentBox's own processes, the RAM the compressed swap takes,
// and the rest (kernel and services). None from a daemon that doesn't measure
// it yet.
export type MemoryRow = { key: 'agents' | 'leads' | 'agentbox' | 'zram' | 'kernel'; label: MessageKey; bytes: number };

export function memoryGoes(usage: T.MemoryUsage): MemoryRow[] {
  if (!usage.used) return [];
  return [
    { key: 'agents', label: 'shell.machine.memoryGoesAgents', bytes: usage.agentsUsed },
    { key: 'leads', label: 'shell.machine.memoryGoesLeads', bytes: usage.leads },
    { key: 'agentbox', label: 'shell.machine.memoryGoesAgentbox', bytes: usage.agentbox },
    ...(usage.zram ? [{ key: 'zram' as const, label: 'shell.machine.memoryGoesZram' as const, bytes: usage.zram.realBytes }] : []),
    { key: 'kernel', label: 'shell.machine.memoryGoesKernel', bytes: usage.kernel },
  ];
}
