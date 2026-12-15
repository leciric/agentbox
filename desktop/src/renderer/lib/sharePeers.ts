// What Settings → Other AgentBoxes (ShareSettings.tsx) works out about a paired AgentBox:
// what it reaches of this one's projects, how many agents it may run, whether
// it is connected, and the project picker's search and select all/none.
import type * as T from '../../shared/api.ts';

type Named = { name: string; displayName?: string };

// reached is, of the projects kept here (in their order), the names a peer
// reaches: all of them with allProjects, else those it was given that still
// exist, so a removed project doesn't count.
export function reached(peer: Pick<T.SharePeer, 'allProjects' | 'projects'>, local: Named[]): string[] {
  if (peer.allProjects) return local.map((p) => p.name);
  const given = new Set(peer.projects ?? []);
  return local.filter((p) => given.has(p.name)).map((p) => p.name);
}

// peerLimit is how many agents a peer may run here: its own limit, or the
// default (-1).
export function peerLimit(peer: Pick<T.SharePeer, 'slots'>, defaultSlots: number): number {
  return peer.slots < 0 ? defaultSlots : peer.slots;
}

export type PeerStatus = 'online' | 'seen' | 'never';

// peerStatus is connected (its event stream open here), seen once, or never.
export function peerStatus(peer: Pick<T.SharePeer, 'online' | 'lastSeen'>): PeerStatus {
  if (peer.online) return 'online';
  return peer.lastSeen ? 'seen' : 'never';
}

// matching is the projects whose name or display name holds every word of
// the query, in any case; all of them for an empty query.
export function matching<P extends Named>(projects: P[], query: string): P[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return projects;
  return projects.filter((p) => {
    const hay = `${p.name} ${p.displayName ?? ''}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
}

// choose turns the shown projects on or off in a selection, leaving the
// hidden ones as they are, and keeps the order of `order` (the projects kept
// here), so the request saves a stable list.
export function choose(selected: string[], shown: string[], on: boolean, order: string[]): string[] {
  const next = new Set(selected);
  for (const name of shown) {
    if (on) next.add(name);
    else next.delete(name);
  }
  return order.filter((name) => next.has(name));
}

// preview is the first few names, and how many more there are.
export function preview(names: string[], n = 3): { names: string[]; more: number } {
  return { names: names.slice(0, n), more: Math.max(0, names.length - n) };
}

// remoteAccessLevel is the access an AgentBox whose link was pasted here gave
// this one, as its projects said: everything from an owner from before access
// levels, and unknown ("") until it has listed a project.
export function remoteAccessLevel(remote: Pick<T.ShareRemote, 'access' | 'projects'>): string {
  if (remote.access) return remote.access;
  return remote.projects > 0 ? 'full' : '';
}
