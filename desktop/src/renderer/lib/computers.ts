// Every AgentBox computer this app can reach, as one list: Settings →
// Computers and the computer switcher draw it, and pick from it. A computer is
// where an AgentBox runs; how the app reaches it (its route) is a detail of
// the computer, not a kind of its own:
//
//   - this: the AgentBox on this computer, reached on it.
//   - connect: another computer of the AgentBox Connect account this one is
//     signed in to, reached at its Connect address.
//   - hub: an environment on a hub this app signed in to, reached through it.
//   - server: an AgentBox server, the AgentBox a hub runs itself
//     (agentbox-hub --agentbox), reached through that hub too.
//
// The sources (the target, Connect's machines, the hubs and their
// environments) are read by the caller; this file only merges them, so the
// list's order and merging are tested without a page.
import type { ConnectMachine, ConnectStatus } from '../../shared/api';
import type { RouteKind } from '../../shared/computers/model.ts';

export type ComputerKind = 'this' | 'connect' | 'hub' | 'server';

// The way the app reaches a computer: on it, or one of a saved computer's
// routes (shared/computers): the local network, a tunnel, AgentBox Connect,
// a hub.
export type ComputerRoute = 'local' | RouteKind;

export interface Computer {
  // key is unique in the list and stable across refreshes.
  key: string;
  kind: ComputerKind;
  name: string;
  // online is undefined when it can't be told (a hub that didn't answer).
  online?: boolean;
  route: ComputerRoute;
  // via is the host the route goes through: a Connect address or a hub.
  via?: string;
  // current: the computer this window manages.
  current: boolean;
  // The hub and environment a hub or server computer is chosen by.
  hub?: string;
  environmentId?: string;
  // The Connect machine a connect computer is opened by, and the code someone
  // has to approve on it first, while it waits for that.
  connectId?: string;
  approvalCode?: string;
  // lastSeen: when an offline computer was last seen, when known.
  lastSeen?: string;
  hostname?: string;
}

export interface HubEnvironmentLike {
  id: string;
  name: string;
  online: boolean;
  hostname?: string;
  lastSeenAt?: string;
  transport?: string;
  address?: string;
}

export interface ComputerSources {
  // web: the page is served by a hub or a daemon to a browser, which has no
  // computer of its own to manage.
  web: boolean;
  target?: { kind: 'local' | 'hub'; hub?: string; environmentId?: string; environmentName?: string };
  // thisName is what this computer is called (Settings → Computers → This
  // computer), when known.
  thisName?: string;
  connect?: Pick<ConnectStatus, 'linked' | 'machineId'>;
  connectMachines?: ConnectMachine[];
  hubs: { url: string; environments?: HubEnvironmentLike[] }[];
  // saved are the computers this app saved itself (main/computers.ts), with
  // the route each one's supervisor reaches it over while it follows one:
  // a Connect computer opened in its window moves to the local network once
  // that answers, and the list says so.
  saved?: SavedComputerLike[];
}

export interface SavedComputerLike {
  key: string;
  name: string;
  machine?: string;
  phase: string;
  route?: { kind: RouteKind; url: string };
}

export function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

// isServerEnvironment tells the AgentBox a hub runs itself from an
// environment that dials in: the hub serves it in its own process, so it has
// no hostname and no address of its own (hub/internal/hub/local.go), where an
// AgentBox on a computer always reports its hostname.
export function isServerEnvironment(env: HubEnvironmentLike): boolean {
  return !env.hostname && !env.address && !env.transport;
}

export function listComputers(src: ComputerSources): Computer[] {
  const target = src.target;
  const remote = target?.kind === 'hub';
  const out: Computer[] = [];
  if (!src.web) {
    out.push({ key: 'this', kind: 'this', name: src.thisName || '', online: true, route: 'local', current: !remote });
  }
  const savedBy = new Map((src.saved ?? []).filter((s) => s.machine).map((s) => [s.machine!, s]));
  const withSaved = (c: Computer, s: SavedComputerLike | undefined): Computer => {
    if (!s?.route) return c;
    return { ...c, online: true, route: s.route.kind, via: hostOf(s.route.url) };
  };
  if (src.connect?.linked) {
    for (const m of src.connectMachines ?? []) {
      // The account lists this computer too: it is the row above.
      if (m.id === src.connect.machineId) continue;
      const s = savedBy.get(m.id);
      savedBy.delete(m.id);
      out.push(withSaved({
        key: `connect:${m.id}`,
        kind: 'connect',
        name: m.name || m.hostname,
        online: m.connected,
        route: 'connect',
        via: m.url ? hostOf(m.url) : undefined,
        current: false,
        connectId: m.id,
        approvalCode: m.approvalCode,
        lastSeen: m.lastSeen || undefined,
        hostname: m.hostname,
      }, s));
    }
  }
  // A saved Connect computer the daemon's list doesn't have (it hasn't
  // answered, or this window is on another computer) is still listed while
  // its supervisor reaches it.
  for (const s of savedBy.values()) {
    if (!s.route || s.machine === src.connect?.machineId) continue;
    out.push(withSaved({ key: `connect:${s.machine}`, kind: 'connect', name: s.name, route: 'connect', current: false, connectId: s.machine }, s));
  }
  for (const hub of src.hubs) {
    for (const env of hub.environments ?? []) {
      out.push({
        key: `hub:${hub.url}#${env.id}`,
        kind: isServerEnvironment(env) ? 'server' : 'hub',
        name: env.name,
        online: env.online,
        route: 'hub',
        via: hostOf(hub.url),
        current: remote && target?.hub === hub.url && target.environmentId === env.id,
        hub: hub.url,
        environmentId: env.id,
        lastSeen: env.lastSeenAt,
        hostname: env.hostname,
      });
    }
  }
  // A window on an environment the hub no longer lists still says where it is.
  if (remote && !out.some((c) => c.current) && target?.hub && target.environmentId) {
    out.push({
      key: `hub:${target.hub}#${target.environmentId}`,
      kind: 'hub',
      name: target.environmentName || target.environmentId,
      route: 'hub',
      via: hostOf(target.hub),
      current: true,
      hub: target.hub,
      environmentId: target.environmentId,
    });
  }
  const rank: Record<ComputerKind, number> = { this: 0, connect: 1, server: 2, hub: 2 };
  return out
    .map((c, i) => ({ c, i }))
    .sort(
      (a, b) =>
        rank[a.c.kind] - rank[b.c.kind] ||
        Number(b.c.online === true) - Number(a.c.online === true) ||
        a.c.name.localeCompare(b.c.name) ||
        a.i - b.i,
    )
    .map(({ c }) => c);
}

export function currentComputer(list: Computer[]): Computer | undefined {
  return list.find((c) => c.current);
}
