// Where an agent's machine runs (T.Agent.placement, T.Project.placement):
// this machine, or a pool — a Kubernetes cluster's pods, handed out by a hub
// (Settings → Agents → Pools). The daemon stores "" for this machine and
// "pool:<name>" for a pool; a request may say "local" for this machine, which
// is what the pickers send, so that a new agent's "this machine" isn't read
// as "the project's".
//
// A place is a kind and a value, so that another kind of place (another
// machine of a hub account, say) is one more kind here and one more group in
// the pickers, not a new picker.
import type * as T from '../../shared/api';
import { t } from '../../shared/i18n/index.ts';

export const localPlacement = 'local';
const poolPrefix = 'pool:';

export type PlaceKind = 'local' | 'pool';

export interface Place {
  kind: PlaceKind;
  // What a request sends: "local", or "pool:<name>".
  value: string;
  name: string;
  detail: string;
  // Why it can't be picked for this project, when it can't.
  unavailable?: string;
}

// poolOf is the pool a placement names; undefined for this machine.
export function poolOf(placement: string | undefined): string | undefined {
  return placement?.startsWith(poolPrefix) ? placement.slice(poolPrefix.length) : undefined;
}

// onPool says an agent's machine is a pool's pod: it has no snapshots,
// checkpoints, GPU or Android, which are Incus's.
export function onPool(agent: Pick<T.Agent, 'placement'> | undefined): boolean {
  return poolOf(agent?.placement) !== undefined;
}

// placementValue is a stored placement as the pickers' value: "" is "local".
export function placementValue(placement: string | undefined): string {
  return placement ? placement : localPlacement;
}

// hubHost is a hub's URL without its scheme, as a place's detail shows it.
export function hubHost(hub: string): string {
  return hub.replace(/^https?:\/\//, '').replace(/\/+$/, '');
}

// places is everything a project's agents can run on: this machine, then the
// pools that serve the project (T.Pool.projects), each unavailable with its
// reason where the project can't use it. A placement saved for a pool since
// disconnected, or that stopped serving the project, is kept, so the picker
// still says where the project's agents go.
export function places(project: Pick<T.Project, 'name' | 'githubRepo' | 'placement'> | undefined, pools: T.Pool[]): Place[] {
  const out: Place[] = [{ kind: 'local', value: localPlacement, name: t('placement.local'), detail: t('placement.localDetail') }];
  const needsGitHub = project && !project.githubRepo ? t('placement.needsGitHubShort') : undefined;
  const saved = poolOf(project?.placement);
  for (const pool of pools) {
    if (project && !(pool.projects ?? []).includes(project.name)) {
      if (pool.name === saved) {
        out.push({ kind: 'pool', value: poolPrefix + pool.name, name: t('placement.pool', { name: pool.name }), detail: t('placement.poolDetail', { hub: hubHost(pool.hub) }), unavailable: t('placement.notServed') });
      }
      continue;
    }
    out.push({ kind: 'pool', value: poolPrefix + pool.name, name: t('placement.pool', { name: pool.name }), detail: t('placement.poolDetail', { hub: hubHost(pool.hub) }), unavailable: needsGitHub });
  }
  if (saved && !pools.some((p) => p.name === saved)) {
    out.push({ kind: 'pool', value: poolPrefix + saved, name: t('placement.pool', { name: saved }), detail: '', unavailable: needsGitHub });
  }
  return out;
}

// poolQueueLabel says where a pool agent waiting for a runner is: its place
// in the pool's queue, then, once the pool has waited a while for a machine,
// that it waits for one in the cluster. Undefined while it isn't queued.
export function poolQueueLabel(agent: Pick<T.Agent, 'poolQueue'>): string | undefined {
  const q = agent.poolQueue;
  if (!q) return undefined;
  if (q.waiting) return t('agent.status.poolWaiting');
  return t('agent.status.poolQueued', { position: q.position ?? 0 });
}
