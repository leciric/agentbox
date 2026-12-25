// Where an agent's machine runs (T.Agent.placement, T.Project.placement):
// this machine, or a pool — a Kubernetes cluster's pods, handed out by a hub
// (Settings → General → Pools). The daemon stores "" for this machine and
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
// Another computer of the account is a machine, not a placement: the create
// request takes it as `machine`, "connect:<ConnectMachine.id>" (the daemon's
// connectOriginPrefix). The picker's value is "machine:connect:<id>".
const machinePrefix = 'machine:';
const computerPrefix = machinePrefix + 'connect:';

// 'agentbox' is another AgentBox paired with this one: only a move goes there
// (MoveAgentDialog), and the agent is that AgentBox's from then on.
export type PlaceKind = 'local' | 'computer' | 'pool' | 'agentbox';

export interface Place {
  kind: PlaceKind;
  // What a request sends: "local", "pool:<name>", or "agentbox:<id>".
  value: string;
  name: string;
  detail: string;
  // Why it can't be picked for this project, when it can't.
  unavailable?: string;
  // The hub a pool is behind, by host: the pickers list a kind's places
  // under each of its groups, so that several hubs connected at once read
  // as such.
  group?: string;
}

// poolOf is the pool a placement names; undefined for this machine.
export function poolOf(placement: string | undefined): string | undefined {
  return placement?.startsWith(poolPrefix) ? placement.slice(poolPrefix.length) : undefined;
}

// requestPlace splits a picker's value into what a create request takes: a
// placement ("local", "pool:<name>") or, for another computer, its machine
// ("connect:<id>", T.CreateAgentRequest.machine).
export function requestPlace(value: string): Pick<T.CreateAgentRequest, 'placement' | 'machine'> {
  if (value.startsWith('machine:')) return { machine: value.slice('machine:'.length) };
  return value ? { placement: value } : {};
}

// computerOf is the id of the Connect computer a placement names; undefined
// for anything else.
export function computerOf(placement: string | undefined): string | undefined {
  return placement?.startsWith(computerPrefix) ? placement.slice(computerPrefix.length) : undefined;
}

// computerPlaces are the user's other computers among a project's machines
// (GET /v1/projects/{project}/machines) as places: those on AgentBox Connect,
// whose ids are already "connect:<id>", and those of a hub account. One that is
// off, that couldn't be asked, or a Connect one that doesn't have the project —
// the daemon clones it only on a hub's — is listed greyed with the reason.
export function computerPlaces(machines: T.Machine[]): Place[] {
  return machines
    .filter((m) => m.from === 'connect' || m.from === 'hub')
    .map((m) => {
      const unavailable = !m.online ? t('placement.computerOffline') : m.error ? m.error : m.from === 'connect' && !m.hasProject ? t('placement.computerNoProject') : undefined;
      return { kind: 'computer', value: machinePrefix + m.id, name: m.name || m.hostname || m.id, detail: t(m.from === 'hub' ? 'placement.hubComputerDetail' : 'placement.computerDetail'), unavailable };
    });
}

// defaultPlaceOf is where a project's new agents go by default, as the pickers'
// value. T.Project.placement leaves out another computer.
export function defaultPlaceOf(project: Pick<T.Project, 'places'> | undefined): string {
  return project?.places.default || localPlacement;
}

// withDefault is a picker's options with the project's default among them: a
// computer that isn't listed (yet, or any more) still shows as another
// computer, rather than the picker saying this one.
export function withDefault(options: Place[], project: Pick<T.Project, 'places'> | undefined): Place[] {
  const value = defaultPlaceOf(project);
  if (!value.startsWith(machinePrefix) || options.some((o) => o.value === value)) return options;
  return [...options.slice(0, 1), { kind: 'computer', value, name: t('placement.otherComputer'), detail: '' }, ...options.slice(1)];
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

// poolTraits is what a hub's pool's machines are, as short tags: the
// architecture, Kata or runc, Spot, the node size. None when the hub didn't
// say (T.Pool.info).
export function poolTraits(info: T.PoolInfo | undefined): string[] {
  if (!info) return [];
  const out: string[] = [];
  if (info.arch) out.push(info.arch === 'amd64' ? t('pools.trait.x86') : info.arch === 'arm64' ? t('pools.trait.arm') : info.arch);
  if (info.isolation === 'kata') out.push(t('pools.trait.kata'));
  else if (info.isolation === 'runc') out.push(t('pools.trait.runc'));
  if (info.spot) out.push(t('pools.trait.spot'));
  if (info.nodeSize) out.push(info.nodeSize);
  return out;
}

// poolLoad is how busy a hub's pool is now: running, out of its most when it
// has one, and queued.
export function poolLoad(info: T.PoolInfo | undefined): string | undefined {
  if (!info) return undefined;
  return info.maxRunners ? t('pools.loadMax', { running: info.running, max: info.maxRunners, queued: info.queued }) : t('pools.load', { running: info.running, queued: info.queued });
}

// poolDetail is a pool's line in a picker: its traits and load, or, when
// its hub didn't say, that it is a pod behind its hub.
export function poolDetail(pool: Pick<T.Pool, 'hub' | 'info'>): string {
  const parts = [...poolTraits(pool.info)];
  const load = poolLoad(pool.info);
  if (load) parts.push(load);
  return parts.length ? parts.join(' · ') : t('placement.poolDetail', { hub: hubHost(pool.hub) });
}

// places is everything a project's agents can run on: this machine, then the
// pools that serve the project (T.Pool.projects), each unavailable with its
// reason where the project can't use it. A placement saved for a pool since
// disconnected, or that stopped serving the project, is kept, so the picker
// still says where the project's agents go.
//
// The project's own setting passes everyPool: choosing a pool there is what
// lets the project onto it (the daemon grants it in the same save), so every
// connected pool is offered, and only a missing GitHub origin greys one out.
//
// computers are the user's other computers (computerPlaces), offered where an
// agent is created. A project's default may be one: withDefault adds it.
//
// On an AgentBox server (T.VersionInfo.server) there is one place, its pool:
// it has no machine of its own for agents, and refuses any other pool.
export function places(project: Pick<T.Project, 'name' | 'githubRepo' | 'placement'> | undefined, pools: T.Pool[], everyPool = false, server?: T.ServerInfo, computers: Place[] = []): Place[] {
  if (server) {
    return [{ kind: 'pool', value: poolPrefix + server.pool, name: t('placement.pool', { name: server.pool }), detail: server.hub ? t('placement.poolDetail', { hub: hubHost(server.hub) }) : '' }];
  }
  const out: Place[] = [{ kind: 'local', value: localPlacement, name: t('placement.local'), detail: t('placement.localDetail') }];
  const needsGitHub = project && !project.githubRepo ? t('placement.needsGitHubShort') : undefined;
  out.push(...computers);
  const saved = poolOf(project?.placement);
  // By hub, in the order the hubs first appear, so each hub's pools sit
  // together under it.
  const host = (p: T.Pool) => hubHost(p.hub).toLowerCase();
  const hubs = [...new Set(pools.map(host))];
  const byHub = [...pools].sort((a, b) => hubs.indexOf(host(a)) - hubs.indexOf(host(b)));
  for (const pool of byHub) {
    const place = { kind: 'pool' as const, value: poolPrefix + pool.name, name: t('placement.pool', { name: pool.name }), detail: poolDetail(pool), group: host(pool) };
    if (project && !everyPool && !(pool.projects ?? []).includes(project.name)) {
      if (pool.name === saved) out.push({ ...place, unavailable: t('placement.notServed') });
      continue;
    }
    out.push({ ...place, unavailable: needsGitHub });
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

// RunsOn is where an agent's machine runs, as its panel says it: this
// machine, or a pool with its runner pod and node and how far it got.
export interface RunsOn {
  kind: PlaceKind;
  pool?: string;
  // queued (with its place in line), waiting (for a machine in the cluster),
  // running (a runner pod took it), or stopped (no pod).
  state: 'queued' | 'waiting' | 'starting' | 'running' | 'stopped' | 'other' | 'local';
  // The state in words.
  label: string;
  pod?: string;
  node?: string;
}

export function runsOn(agent: Pick<T.Agent, 'placement' | 'poolQueue' | 'poolRunner' | 'state' | 'unreachable'>): RunsOn {
  const pool = poolOf(agent.placement);
  if (!pool) return { kind: 'local', state: 'local', label: t('agent.runsOn.local') };
  const q = agent.poolQueue;
  if (q) return { kind: 'pool', pool, state: q.waiting ? 'waiting' : 'queued', label: poolQueueLabel(agent)! };
  const r = agent.poolRunner;
  const at = (state: RunsOn['state'], label: string, withPod = true): RunsOn => ({ kind: 'pool', pool, state, label, ...(withPod && r ? { pod: r.pod, node: r.node || undefined } : {}) });
  if (agent.unreachable) return at('other', t('agent.runsOn.unreachable'));
  switch (agent.state) {
    case 'running':
      // A daemon that just started knows the pod once it asks the hub.
      return at('running', t(r ? 'agent.runsOn.running' : 'agent.runsOn.runningNoRunner'));
    case 'initializing':
    case 'queued':
    case 'starting':
      return r ? at('starting', t('agent.runsOn.starting')) : at('queued', t('agent.runsOn.placing'));
    case 'stopped':
    case 'missing':
      return at('stopped', t('agent.runsOn.stopped'), false);
    case 'paused':
      return at('other', t('agent.runsOn.paused'));
    case 'incomplete':
      return at('other', t('agent.runsOn.incomplete'), false);
  }
  return at('other', t('agent.runsOn.unknown', { state: agent.state }));
}

// poolsByHub groups pools by the hub they are behind, by host, in the order
// each hub first appears: Settings → Pools lists them so.
export function poolsByHub(pools: T.Pool[]): { hub: string; host: string; pools: T.Pool[] }[] {
  const out = new Map<string, { hub: string; host: string; pools: T.Pool[] }>();
  for (const pool of pools) {
    const host = hubHost(pool.hub).toLowerCase();
    const row = out.get(host) ?? { hub: pool.hub, host: hubHost(pool.hub), pools: [] };
    row.pools.push(pool);
    out.set(host, row);
  }
  return [...out.values()];
}

// poolsOnHub is the pools connected through hub, by name: a hub signed in to
// for its pool alone has no AgentBox to manage, and the environment switcher
// says so rather than list it as one.
export function poolsOnHub(hub: string, pools: T.Pool[] | undefined): string[] {
  const host = hubHost(hub);
  return (pools ?? []).filter((p) => hubHost(p.hub) === host).map((p) => p.name);
}

// poolUsers is who uses a pool, as its card in Settings lists them: the
// projects with access to it (T.Pool.projects, which choosing it as a
// placement grants), and any whose placement names it without, sorted by
// name. inUse says the project's new agents go there; one with access only
// was given it before, or has since moved its default elsewhere.
export function poolUsers(pool: T.Pool, projects: Pick<T.Project, 'name' | 'placement'>[]): { name: string; inUse: boolean }[] {
  const names = new Set(pool.projects ?? []);
  for (const p of projects) if (poolOf(p.placement) === pool.name) names.add(p.name);
  return [...names].sort((a, b) => a.localeCompare(b)).map((name) => ({ name, inUse: poolOf(projects.find((p) => p.name === name)?.placement) === pool.name }));
}

// projectUsesPools says whether a project's agent lists mark each agent as
// local or on a pool: once its new agents go to a pool, a pool serves it, or
// one of its agents is on one. A project with none looks as it always did.
export function projectUsesPools(project: string, projects: T.Project[] | undefined, pools: T.Pool[] | undefined, agents: Pick<T.Agent, 'project' | 'placement'>[] | undefined): boolean {
  if (poolOf(projects?.find((p) => p.name === project)?.placement)) return true;
  if ((Array.isArray(pools) ? pools : []).some((p) => (p.projects ?? []).includes(project))) return true;
  return (agents ?? []).some((a) => a.project === project && !!poolOf(a.placement));
}

// agentboxPlaces are the AgentBoxes this one pasted the link of (T.ShareRemote),
// as places an agent can move to: the owner must also let it, which the move
// says when it doesn't.
export function agentboxPlaces(remotes: T.ShareRemote[]): Place[] {
  return remotes.map((r) => ({
    kind: 'agentbox',
    value: 'agentbox:' + r.id,
    name: t('placement.agentbox', { name: r.name }),
    detail: t('placement.agentboxDetail'),
    unavailable: r.error ? t('placement.agentboxAway') : undefined,
  }));
}

// hubRows merges the hubs signed in to with the hubs of the daemon's pools, by
// host, signed-in ones first as listed and then the token-only ones.
export function hubRows(accounts: { url: string; email: string }[], pools: T.Pool[]): { key: string; url: string; account?: { url: string; email: string }; pools: T.Pool[] }[] {
  const rows = new Map<string, { key: string; url: string; account?: { url: string; email: string }; pools: T.Pool[] }>();
  for (const account of accounts) rows.set(hubHost(account.url).toLowerCase(), { key: hubHost(account.url).toLowerCase(), url: account.url, account, pools: [] });
  for (const pool of pools) {
    const key = hubHost(pool.hub).toLowerCase();
    const row = rows.get(key) ?? { key, url: pool.hub, pools: [] };
    row.pools.push(pool);
    rows.set(key, row);
  }
  return [...rows.values()];
}

