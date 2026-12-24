// Every AgentBox computer this app can reach, as one list: Settings →
// Computers and the computer switcher draw it, and pick from it. A computer is
// where an AgentBox runs; how the app reaches it (its route) is a detail of
// the computer, not a kind of its own:
//
//   - this: the AgentBox on this computer, reached on it.
//   - connect: another computer of the AgentBox Connect account this one is
//     signed in to, reached through this computer's daemon, which serves its
//     API (main/connection.ts).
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
  target?: { kind: 'local' | 'hub' | 'connect'; hub?: string; environmentId?: string; environmentName?: string; machineId?: string };
  // thisName is what this computer is called (Settings → Computers → This
  // computer), when known.
  thisName?: string;
  // connect is the Connect status of the daemon the window talks to: this
  // computer's, or on a Connect computer that one's (the same account).
  connect?: Pick<ConnectStatus, 'linked' | 'machineId'>;
  connectMachines?: ConnectMachine[];
  // connectStale: that list is how it was when Connect last answered, so
  // whether one is on isn't known.
  connectStale?: boolean;
  // thisMachineId is this computer's own Connect machine, which the account
  // lists too: the "this" row stands for it. Known from this computer's
  // daemon; on a Connect computer, as it was last read here.
  thisMachineId?: string;
  hubs: { url: string; environments?: HubEnvironmentLike[] }[];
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
  const onConnect = target?.kind === 'connect' ? target.machineId : undefined;
  const self = src.thisMachineId ?? (onConnect ? undefined : src.connect?.machineId);
  const out: Computer[] = [];
  if (!src.web) {
    out.push({ key: 'this', kind: 'this', name: src.thisName || '', online: true, route: 'local', current: !remote && !onConnect });
  }
  if (src.connect?.linked) {
    for (const m of src.connectMachines ?? []) {
      // The account lists this computer too: it is the row above.
      if (m.id === self) continue;
      out.push({
        key: `connect:${m.id}`,
        kind: 'connect',
        name: m.name || m.hostname,
        online: src.connectStale ? undefined : m.connected,
        route: 'connect',
        via: m.url ? hostOf(m.url) : undefined,
        current: m.id === onConnect,
        connectId: m.id,
        approvalCode: m.approvalCode,
        lastSeen: m.lastSeen || undefined,
        hostname: m.hostname,
      });
    }
  }
  // A window on a Connect computer its list doesn't have (yet) still says
  // where it is.
  if (onConnect && !out.some((c) => c.current)) {
    out.push({ key: `connect:${onConnect}`, kind: 'connect', name: target?.environmentName || onConnect, route: 'connect', current: true, connectId: onConnect });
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

// showComputers: whether the app shows computers at all (the switcher, the
// computer headings, the "on <computer>" badges). With this computer alone
// there's nothing to tell apart, so none of it shows; a second computer (one
// of the Connect account, a hub environment, a server) brings it all back.
export function showComputers(list: Computer[]): boolean {
  return list.length > 1;
}
