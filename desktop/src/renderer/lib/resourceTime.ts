// The arithmetic of the Time view (components/ResourceTime.tsx), which shows
// the resource-time reports: internal/api/resources.go defines every number.
import type * as T from '../../shared/api.ts';

export const ranges = [
  { id: '24h', ms: 24 * 3_600_000 },
  { id: '7d', ms: 7 * 24 * 3_600_000 },
  { id: '30d', ms: 30 * 24 * 3_600_000 },
] as const;
export type Range = (typeof ranges)[number]['id'];

export const sinceFor = (range: Range, now = Date.now()) => new Date(now - ranges.find((r) => r.id === range)!.ms).toISOString();

export const splitKeys = ['model', 'compute', 'resourceWait', 'waiting', 'idle'] as const;
export type SplitKey = (typeof splitKeys)[number];
export type Part = { key: SplitKey; ms: number; percent: number };

// parts is the measured time's five parts, their whole percentages adding up
// to exactly 100 (largest remainder), or none when nothing was measured.
// Unmeasured time is in none of them.
export function parts(split: T.ResourceSplit): Part[] {
  const ms = splitKeys.map((key) => Math.max(0, split[`${key}Ms`]));
  const total = ms.reduce((a, b) => a + b, 0);
  if (total === 0) return [];
  const exact = ms.map((v) => (v / total) * 100);
  const percent = exact.map(Math.floor);
  const short = 100 - percent.reduce((a, b) => a + b, 0);
  const order = [...exact.keys()].sort((a, b) => exact[b] - percent[b] - (exact[a] - percent[a]));
  for (const i of order.slice(0, short)) percent[i]++;
  return splitKeys.map((key, i) => ({ key, ms: ms[i], percent: percent[i] }));
}

// percentText says a share that rounds to nothing as such, rather than as 0.
export function percentText(ms: number, percent: number): string {
  return ms > 0 && percent === 0 ? '<1%' : `${percent}%`;
}

export const resources = ['cpu', 'disk', 'memory'] as const;
export type Resource = (typeof resources)[number];

type Share = { ms: number; percent: string };
// A stall that is missing is unknown, not zero: null. fullUnknown is the VM's
// CPU: the kernel always reports a whole machine's CPU full stall as 0.
export type StallRow = { resource: Resource; full: Share | null; some: Share | null };

export function stallRows(stalls: T.ResourceStalls, vm = false): StallRow[] {
  return resources.map((resource) => {
    const s = stalls[resource];
    if (!s || s.measuredMs <= 0) return { resource, full: null, some: null };
    const share = (ms: number) => ({ ms, percent: percentText(ms, Math.round((ms / s.measuredMs) * 100)) });
    return { resource, full: vm && resource === 'cpu' ? null : share(s.fullMs), some: share(s.someMs) };
  });
}

// waitedOn is the resource a tool call waited for longest, or none.
export function waitedOn(call: T.ResourceCall): Resource | undefined {
  const ms: [Resource, number][] = [['cpu', call.cpuMs], ['disk', call.diskMs], ['memory', call.memoryMs]];
  const [resource, most] = ms.reduce((a, b) => (b[1] > a[1] ? b : a));
  return most > 0 ? resource : undefined;
}

export const waited = (calls: T.ResourceCall[]) => calls.filter((c) => c.waitMs > 0);

export function hasData(split: T.ResourceSplit, stalls: T.ResourceStalls, calls: T.ResourceCall[], steal?: number): boolean {
  return split.measuredMs > 0 || split.unmeasuredMs > 0 || calls.length > 0 || steal !== undefined || resources.some((r) => !!stalls[r]);
}

// byWait orders a project's agents by resource wait, the unmeasured ones last.
export function byWait(agents: T.AgentResourceTime[]): T.AgentResourceTime[] {
  return [...agents].sort(
    (a, b) =>
      Number(!!a.notMeasured && a.split.measuredMs === 0) - Number(!!b.notMeasured && b.split.measuredMs === 0) ||
      b.split.resourceWaitMs - a.split.resourceWaitMs ||
      a.agent.localeCompare(b.agent),
  );
}

export type AgentRow = { key: string; name: string; open?: string; time: T.AgentResourceTime };

// agentRows are byWait's, named, and with what each opens. A removed agent
// opens nothing and takes no live agent's title: its name may be another's by
// now, so the key tells two of one name apart.
export function agentRows(agents: T.AgentResourceTime[], live: Pick<T.Agent, 'ref' | 'title'>[]): AgentRow[] {
  return byWait(agents).map((time, i) => {
    const ref = `${time.project}/${time.agent}`;
    const found = time.removed ? undefined : live.find((a) => a.ref === ref);
    return { key: `${ref}#${i}`, name: found?.title || time.agent, open: found?.ref, time };
  });
}

// The daemon says why an agent isn't measured in English (internal/daemon,
// resourcetime.go); the known reasons are said in the app's language.
const reasonKeys = {
  "pool agents aren't measured": 'time.reason.pool',
  "terminal agents aren't measured": 'time.reason.terminal',
} as const;

// reasonText is a not-measured reason as it is shown: an unknown one as it arrives.
export function reasonText(reason: string, t: (key: (typeof reasonKeys)[keyof typeof reasonKeys]) => string): string {
  return Object.hasOwn(reasonKeys, reason) ? t(reasonKeys[reason as keyof typeof reasonKeys]) : reason;
}

// humanTime is a duration in at most two units: "45 s", "3 h 20 min".
export function humanTime(ms: number): string {
  if (ms <= 0) return '0 s';
  if (ms < 1000) return '<1 s';
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const min = Math.round(s / 60);
  if (min < 60) return s % 60 && s < 600 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${min} min`;
  if (min < 24 * 60) return min % 60 ? `${Math.floor(min / 60)} h ${min % 60} min` : `${min / 60} h`;
  const h = Math.round(min / 60);
  return h % 24 ? `${Math.floor(h / 24)} d ${h % 24} h` : `${h / 24} d`;
}
