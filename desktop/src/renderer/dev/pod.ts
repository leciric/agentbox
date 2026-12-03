// The pool agent fixtures (?pod=1): agent-99 as a pool agent, its machine a
// runner pod on a cluster's node. Its Resources panel, its row in What's
// running and in Settings → Diagnostics show the pod's figures, against its
// request (0.1 CPU, 2 GiB) and, with no limit, the node's allocatable, as
// internal/daemon's toAPIPod gives them.
import type * as T from '../../shared/api';
import { PROJECT } from './fixtures';

const MiB = 1024 ** 2;
const GiB = 1024 ** 3;
const REF = `${PROJECT}/agent-99`;

export function podOf(at = new Date()): T.PodResources {
  return {
    at: at.toISOString(),
    pod: 'agentbox-pool-runner-7x9kq-2fwzl',
    node: 'aks-agentboxsp-31415926-vmss000004',
    cpuRequest: 0.1,
    cpuLimit: 3.86,
    cpuLimited: false,
    memoryRequest: 2 * GiB,
    memoryLimit: 27.4 * GiB,
    memoryLimited: false,
    cpu: 143,
    memory: 3.1 * GiB,
    processes: 61,
    memoryPeak: 4.6 * GiB,
    workspace: 812 * MiB,
    docker: 2.4 * GiB,
    top: [
      { pid: 412, name: 'node', command: 'node node_modules/.bin/vitest run --pool=threads', cpu: 118, memory: 1.2 * GiB },
      { pid: 233, name: 'claude', command: 'claude --output-format stream-json --verbose', cpu: 6, memory: 540 * MiB },
      { pid: 301, name: 'dockerd', command: 'dockerd --host=unix:///var/run/docker.sock', cpu: 3, memory: 310 * MiB },
      { pid: 518, name: 'postgres', command: 'postgres -D /var/lib/postgresql/data', cpu: 1, memory: 180 * MiB },
      { pid: 77, name: 'agentbox', command: 'agentbox runner', cpu: 0.4, memory: 42 * MiB },
    ],
  };
}

// The last ten minutes, every two seconds: a test run that started at minute six.
function points(now: number): T.AgentResourcePoint[] {
  const out: T.AgentResourcePoint[] = [];
  for (let i = 299; i >= 0; i--) {
    const busy = i < 120;
    const wave = Math.sin(i / 7) * 0.5 + 0.5;
    out.push({
      at: new Date(now - i * 2000).toISOString(),
      cpu: busy ? 90 + wave * 70 : 4 + wave * 6,
      memory: (busy ? 2.6 + wave * 0.6 : 1.4 + wave * 0.1) * GiB,
      swap: 0,
      diskRead: busy ? wave * 6 * MiB : 0,
      diskWrite: busy ? wave * 3 * MiB : 20 * 1024,
    });
  }
  return out;
}

function samples(now: number): T.AgentResourceSample[] {
  const out: T.AgentResourceSample[] = [];
  for (let i = 119; i >= 0; i--) {
    const busy = i < 20;
    const wave = Math.sin(i / 5) * 0.5 + 0.5;
    out.push({
      at: new Date(now - i * 30_000).toISOString(),
      state: 'running',
      cpu: busy ? 100 + wave * 60 : 5 + wave * 8,
      memory: (busy ? 2.8 + wave * 0.4 : 1.4 + wave * 0.2) * GiB,
      processes: 61,
      diskRead: 0,
      diskWrite: 0,
    });
  }
  return out;
}

function json(status: number, body: unknown) {
  return { status, body: JSON.stringify(body), contentType: 'application/json' };
}

// podRequests answers agent-99's resources and the diagnostics' history; the
// Running view's routes come from dev/running.ts, with agent-99 made a pod.
export function podRequest(method: string, path: string): { status: number; body: string; contentType: string } | undefined {
  if (method !== 'GET') return undefined;
  const now = Date.now();
  if (path === `/v1/agents/${encodeURIComponent(PROJECT)}/agent-99/resources` || path === `/v1/agents/${PROJECT}/agent-99/resources`) {
    return json(200, { ref: REF, intervalSeconds: 2, windowSeconds: 600, sampling: true, points: points(now), pod: podOf() } satisfies T.AgentResourceHistory);
  }
  if (path.startsWith('/v1/diagnostics/resources')) {
    const vm: T.VMResourceSample[] = samples(now).map((s) => ({ at: s.at, cpu: 18, cores: 8, memUsed: 9 * GiB, memTotal: 16 * GiB, diskRead: 0, diskWrite: 0 }));
    return json(200, { since: new Date(now - 3600_000).toISOString(), intervalSeconds: 30, vm, agents: [{ ref: REF, samples: samples(now), pod: podOf() }] } satisfies T.DiagnosticsResources);
  }
  return undefined;
}

// asPod makes agent-99's Running entry its pod's.
export function asPod(a: T.AgentProcesses): T.AgentProcesses {
  if (a.ref !== REF) return a;
  const pod = podOf();
  return { ...a, trees: [], pod, memory: pod.memory, cpu: pod.cpu, processes: pod.processes, killable: 0 };
}

// packageCacheRequest answers Diagnostics' package-cache card, which nothing
// else in the preview did, so Settings → Diagnostics crashed on its parts.
export function packageCacheRequest(method: string, path: string): { status: number; body: string; contentType: string } | undefined {
  if (method !== 'GET' || path !== '/v1/diagnostics/package-cache') return undefined;
  return json(200, { on: true, bytes: 3.1 * GiB, maxBytes: 20 * GiB, parts: [{ name: 'go/build', bytes: 1.9 * GiB }, { name: 'npm', bytes: 1.2 * GiB }] } satisfies T.DiagnosticsPackageCache);
}
