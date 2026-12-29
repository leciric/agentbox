// ?time=1|quiet|empty|pool|terminal (quiet: measured, but no command waited): the daemon's resource-time reports for the Time view
// (components/ResourceTime.tsx): an agent's Resources panel
// (&app=agent-99&panel=resources:agent-99), the project's Settings → Time
// (&app=project&section=time) and Settings → Diagnostics
// (&settings=diagnostics). The VM's memory stall is left out, so it reads
// unknown.
import type * as T from '../../shared/api';
import { PROJECT } from './fixtures';

const min = 60_000;
const split = (model: number, compute: number, resourceWait: number, waiting: number, idle: number, unmeasured = 0): T.ResourceSplit => ({
  modelMs: model * min,
  computeMs: compute * min,
  resourceWaitMs: resourceWait * min,
  waitingMs: waiting * min,
  idleMs: idle * min,
  measuredMs: (model + compute + resourceWait + waiting + idle) * min,
  unmeasuredMs: unmeasured * min,
});
const stall = (some: number, full: number, measured: number): T.ResourceStall => ({ someMs: some * min, fullMs: full * min, measuredMs: measured * min });
const call = (agent: string, command: string, ms: number, cpu: number, disk: number, memory: number): T.ResourceCall => ({
  project: PROJECT,
  agent,
  tool: 'Bash',
  command,
  at: new Date().toISOString(),
  ms: ms * min,
  waitMs: Math.max(cpu, disk, memory) * min,
  cpuMs: cpu * min,
  diskMs: disk * min,
  memoryMs: memory * min,
});
const commands = [
  call('agent-99', 'AGENTBOX_FULL_SUITE=1 go test ./internal/daemon ./internal/chat ./internal/agent', 24, 3, 9.5, 1),
  call('agent-96', 'npm --prefix desktop run dist', 11, 4.2, 2, 0.5),
  call('agent-99', 'docker compose up -d --build', 6, 0.5, 0.8, 1.7),
];
const nothing = split(0, 0, 0, 0, 0);
const POOL = "pool agents aren't measured";
const TERMINAL = "terminal agents aren't measured";

export function resourceTimeRequest(state: string) {
  return (method: string, path: string): { status: number; body: string; contentType: string } | undefined => {
    const url = new URL(path, 'http://daemon');
    if (method !== 'GET' || !url.pathname.endsWith('/resource-time')) return undefined;
    const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), contentType: 'application/json' });
    const until = new Date().toISOString();
    const empty = state !== '1' && state !== 'quiet';
    const noCommands = empty || state === 'quiet';
    const notMeasured = state === 'pool' ? POOL : state === 'terminal' ? TERMINAL : undefined;
    const mine: T.AgentResourceTime = {
      project: PROJECT,
      agent: 'agent-99',
      notMeasured,
      split: empty ? nothing : split(96, 141, 38, 55, 210, 12),
      stalls: empty ? {} : { cpu: stall(61, 14, 540), disk: stall(72, 31, 540), memory: stall(9, 2, 540) },
    };
    if (url.pathname.startsWith('/v1/agents/')) return json({ ...mine, until, commands: noCommands ? [] : commands.filter((c) => c.agent === mine.agent) } satisfies T.AgentResourceReport);
    if (url.pathname.startsWith('/v1/projects/')) {
      const agents: T.AgentResourceTime[] = empty
        ? notMeasured
          ? [mine]
          : []
        : [
            { project: PROJECT, agent: 'agent-96', split: split(64, 80, 11, 20, 300), stalls: {} },
            mine,
            // A removed agent whose name agent-96 has now.
            { project: PROJECT, agent: 'agent-96', removed: true, split: split(30, 41, 6, 0, 55), stalls: {} },
            { project: PROJECT, agent: 'agent-12', notMeasured: POOL, split: nothing, stalls: {} },
            { project: PROJECT, agent: 'agent-42', notMeasured: TERMINAL, split: nothing, stalls: {} },
          ];
      return json({ project: PROJECT, until, split: empty ? nothing : split(160, 221, 49, 75, 510, 12), stalls: empty ? {} : mine.stalls, agents, commands: noCommands ? [] : commands } satisfies T.ProjectResourceReport);
    }
    return json({
      until,
      stalls: empty ? {} : { cpu: stall(188, 0, 1440), disk: stall(204, 77, 1440) },
      stealMs: empty ? undefined : 7 * min,
      stealMeasuredMs: empty ? undefined : 1440 * min,
      agents: empty ? nothing : split(410, 520, 96, 180, 900, 30),
      commands: noCommands ? [] : commands,
    } satisfies T.VMResourceReport);
  };
}
