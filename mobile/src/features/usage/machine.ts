// The VM's memory and CPU as the Usage screen shows them, as the paired
// phone's web page does (desktop/src/renderer/web/PhoneUsage.tsx's
// MachineCard), apart from the screen so it can be tested.
import type * as T from '../../shared/api.ts';

// loadTone is how full a meter is: from three quarters it warns.
export const loadTone = (share: number): 'ok' | 'warn' | 'high' => (share >= 0.9 ? 'high' : share >= 0.75 ? 'warn' : 'ok');

// barWidth is a meter's fill: never quite nothing, never past its end.
export const barWidth = (share: number): `${number}%` => `${Math.max(Math.min(Number.isFinite(share) ? share : 0, 1) * 100, 2)}%`;

export interface MachineAgent {
  ref: string;
  title: string;
  paused: boolean;
  memory: number;
  // Its share of the VM's CPU, undefined until measured.
  cpu: number | undefined;
}

// machineAgents is each running agent's memory and CPU, the most memory first.
export function machineAgents(memory: T.MemoryUsage, cpu: T.CPUUsage | undefined): MachineAgent[] {
  const load = new Map((cpu?.agents ?? []).map((a) => [a.ref, a.cpu]));
  return memory.agents
    .filter((a) => a.memory > 0)
    .sort((a, b) => b.memory - a.memory)
    .map((a) => ({ ref: a.ref, title: a.title || a.ref.split('/')[1] || a.ref, paused: a.state === 'paused', memory: a.memory, cpu: load.get(a.ref) }));
}
