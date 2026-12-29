// Where an agent's machine runs (T.Agent.placement, T.Project.places): this
// computer, another one, or a pool — a Kubernetes cluster's pods, handed out
// by a hub (Settings → Places). The daemon stores "" for this computer and
// "pool:<name>" for a pool; a request may say "local" for this computer, which
// is what the pickers send, so that a new agent's "this computer" isn't read
// as "the project's".
//
// A place is a kind and a value, so that another kind of place (another
// machine of a hub account, say) is one more kind here and one more group in
// the pickers, not a new picker.
import type * as T from '../../shared/api';
import { t } from '../../shared/i18n/index.ts';
import { allowsPlace } from './profilePlaces.ts';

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

// computerPlaces are the account's other computers, on AgentBox Connect or a
// hub, among a project's machines (GET /v1/projects/{project}/machines, whose
// ids are "connect:<id>" and "<id>") as places. One that is off, that couldn't
// be asked, or a Connect one that doesn't have the project — the daemon clones
// it only on a hub's — is listed greyed with the reason.
export function computerPlaces(machines: T.Machine[]): Place[] {
  return machines
    .filter((m) => m.from === 'connect' || m.from === 'hub')
    .map((m) => {
      const unavailable = !m.online ? t('placement.computerOffline') : m.error ? m.error : m.from === 'connect' && !m.hasProject ? t('placement.computerNoProject') : undefined;
      return { kind: 'computer', value: machinePrefix + m.id, name: m.name || m.hostname || m.id, detail: t(m.from === 'hub' ? 'placement.hubComputerDetail' : 'placement.computerDetail'), unavailable };
    });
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

// poolProblem is why no new agent can go to a pool that is allowed.
function poolProblem(pool: T.Pool): string | undefined {
  if (!pool.problem) return undefined;
  return pool.encryption?.state === 'needs-key' ? t('pools.encryption.needsKey') : pool.problem;
}

// projectPlace is where a project's new agents go, as the pickers' value.
export function projectPlace(project: Pick<T.Project, 'placement' | 'places'> | undefined): string {
  return project?.places?.default || placementValue(project?.placement);
}

// notAllowed says why a project's agents can't go to a place that is there:
// the profile the project uses leaves it out, or the project itself does.
function notAllowed(project: Pick<T.Project, 'places' | 'accountProfileName'> | undefined, id: string): string | undefined {
  if (!project?.places || allowsPlace(project.places, id)) return undefined;
  return project.places.ownAllowed ? t('placement.notInProject') : t('placement.notInProfile', { profile: project.accountProfileName });
}

// places is everything a project's agents can run on: this computer, the
// others of the account (computerPlaces), then the pools under their hubs.
// Only the places its profile allows are offered (T.ProjectPlaces); the rest
// are listed after them, unavailable, each with its reason. A default since
// disconnected is kept, so the picker still says where new agents go.
//
// On an AgentBox server (T.VersionInfo.server) there is one place, its pool:
// it has no machine of its own for agents, and refuses any other pool.
export function places(project: Pick<T.Project, 'name' | 'githubRepo' | 'placement' | 'places' | 'accountProfileName'> | undefined, pools: T.Pool[], server?: T.ServerInfo, computers: Place[] = []): Place[] {
  if (server) {
    return [{ kind: 'pool', value: poolPrefix + server.pool, name: server.pool, detail: server.hub ? t('placement.poolDetail', { hub: hubHost(server.hub) }) : '' }];
  }
  const needsGitHub = project && !project.githubRepo ? t('placement.needsGitHubShort') : undefined;
  const out: Place[] = [{ kind: 'local', value: localPlacement, name: t('placement.local'), detail: t('placement.localDetail') }, ...computers];
  // By hub, in the order the hubs first appear, so each hub's pools sit
  // together under it.
  const host = (p: T.Pool) => hubHost(p.hub).toLowerCase();
  const hubs = [...new Set(pools.map(host))];
  for (const pool of [...pools].sort((a, b) => hubs.indexOf(host(a)) - hubs.indexOf(host(b)))) {
    out.push({ kind: 'pool', value: poolPrefix + pool.name, name: pool.name, detail: poolDetail(pool), group: host(pool), unavailable: needsGitHub ?? poolProblem(pool) });
  }
  const saved = projectPlace(project);
  if (!out.some((p) => p.value === saved)) {
    const pool = poolOf(saved);
    // A pool that isn't listed is gone. A computer may only not be listed
    // yet (they are asked over the network), so it isn't called gone: it
    // shows as another computer, rather than the picker saying this one.
    out.push(pool ? { kind: 'pool', value: saved, name: pool, detail: '', unavailable: t('placement.gone') } : { kind: 'computer', value: saved, name: t('placement.otherComputer'), detail: '' });
  }
  const checked = out.map((p) => ({ ...p, unavailable: notAllowed(project, p.value) ?? p.unavailable }));
  return [...checked.filter((p) => !p.unavailable), ...checked.filter((p) => p.unavailable)];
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

// projectUsesPools says whether a project's agent lists mark each agent as
// local or on a pool: once its new agents go to a pool, it may use one, or
// one of its agents is on one. A project with none looks as it always did.
export function projectUsesPools(project: string, projects: T.Project[] | undefined, pools: T.Pool[] | undefined, agents: Pick<T.Agent, 'project' | 'placement'>[] | undefined): boolean {
  const of = projects?.find((p) => p.name === project);
  if (poolOf(projectPlace(of))) return true;
  if ((Array.isArray(pools) ? pools : []).some((p) => (of?.places ? allowsPlace(of.places, poolPrefix + p.name) : (p.projects ?? []).includes(project)))) return true;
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
