// ?server=team: the preview talks to an AgentBox server, a daemon with no
// Incus that runs every agent on the pool "team" (lib/server.ts). Its
// GET /v1/version says so, and what needs Incus answers 501 not-on-server
// with the daemon's sentence, as internal/daemon/serverpool.go's
// serverRefuses does, so anything the app still asks for shows what it says.
//
// The environment switcher offers both: "This machine", a plain daemon, and
// the server on a hub, so switching between them shows the app adapting
// without a reload (App's target.onChange clears the query cache). The
// preview starts on the server; ?server=team&env=local starts on this machine.
import * as T from '../../shared/api';

type Answer = { status: number; body: string; contentType: string };
type Target = { kind: 'local' | 'hub'; hub?: string; environmentId?: string; environmentName?: string };

const params = new URLSearchParams(location.search);
const pool = params.get('server');
const hub = 'https://hub.acme.dev';

// devServerInfo is the server the preview's hub environment is, or undefined
// outside ?server=.
export const devServerInfo: T.ServerInfo | undefined = pool ? { pool, hub } : undefined;

const serverTarget: Target = { kind: 'hub', hub, environmentId: 'srv', environmentName: 'AgentBox server' };
let target: Target = devServerInfo && params.get('env') !== 'local' ? serverTarget : { kind: 'local' };
const listeners = new Set<(t: Target) => void>();
const reseeds = new Set<() => void>();

// onDevSwitch runs fn after each switch of environment: preview.tsx seeds
// its fixtures again.
export function onDevSwitch(fn: () => void): void {
  reseeds.add(fn);
}

// onServer: the preview is on the server now.
export const onDevServer = () => !!devServerInfo && target.kind === 'hub';

// The bridge's target and hubs, under ?server=: a hub with the server on it.
export const devTarget = {
  get: async () => target,
  set: async (next: Target) => {
    target = next;
    for (const fn of listeners) fn(next);
    // App starts over from an empty query cache; the preview's fixtures
    // are put back once it has, since the bridge answers only some of them.
    setTimeout(() => reseeds.forEach((fn) => fn()), 0);
    return next;
  },
  onChange: (fn: (t: Target) => void) => {
    listeners.add(fn);
    return () => listeners.delete(fn);
  },
};
// ?computers=many: signed in to a hub with computers on it too, for Settings →
// Computers and the switcher (with ?connect=linked, Connect's computers).
const manyComputers = params.get('computers') === 'many' || params.get('computers') === 'long';
const longComputers = params.get('computers') === 'long';
export const devHubs = devServerInfo || manyComputers ? [{ url: hub, email: 'dev@acme.dev' }] : [];
// The server the hub runs itself has no hostname or address of its own
// (lib/computers.ts isServerEnvironment).
export const devEnvironments = async () => [
  ...(devServerInfo || manyComputers ? [{ id: 'srv', name: 'AgentBox server', online: true, createdAt: '2026-12-01T00:00:00Z' }] : []),
  ...(manyComputers
    ? [
        { id: 'vps', name: 'build-vps', online: true, hostname: 'build-vps', transport: 'cloudflare', address: 'https://e-vps.hub.acme.dev', createdAt: '2026-11-01T00:00:00Z' },
        ...(longComputers
          ? [{ id: 'lng', name: 'build-vps-with-a-very-long-environment-name', online: true, hostname: 'build-vps-with-a-very-long-hostname.internal.example.com', transport: 'cloudflare', address: 'https://e-lng.hub.acme.dev', createdAt: '2026-11-02T00:00:00Z' }]
          : []),
        { id: 'old', name: 'old-laptop', online: false, hostname: 'old-laptop', lastSeenAt: '2026-12-12T09:00:00Z', createdAt: '2026-10-01T00:00:00Z' },
      ]
    : []),
];

const json = (status: number, body: unknown): Answer => ({ status, body: JSON.stringify(body), contentType: 'application/json' });

// refused mirrors serverRefuses: what the route needs that a server hasn't.
function refused(path: string): [feature: string, what: string] | undefined {
  const p = path.split('?')[0];
  const agent = /^\/v1\/agents\/[^/]+\/[^/]+\/([^/]+)/.exec(p)?.[1];
  if (agent === 'snapshots' || agent === 'restore') return [T.ServerFeatureSnapshots, 'Snapshots'];
  if (agent === 'fork') return [T.ServerFeatureFork, 'Forking an agent (it copies its machine’s snapshot); make a new agent from its branch instead'];
  if (agent === 'recreate') return [T.ServerFeatureRecreate, 'Recreating a machine'];
  if (agent === 'android') return [T.ServerFeatureAndroid, 'Android'];
  if (agent === 'ios') return [T.ServerFeatureIOS, 'The iOS Simulator'];
  if (agent === 'disk') return [T.ServerFeatureMachineDisk, 'A machine’s disk'];
  if (/^\/v1\/projects\/[^/]+\/base/.test(p)) return [T.ServerFeatureProjectBase, 'A project’s base image'];
  if (p.startsWith('/v1/image')) return [T.ServerFeatureBaseImage, 'The base image; the pool’s runner image is every agent’s'];
  if (p.startsWith('/v1/stopped-machines')) return [T.ServerFeatureStoppedMachines, 'Stopped machines'];
  if (p.startsWith('/v1/transfer/')) return [T.ServerFeatureTransfer, 'Moving a machine to or from another computer'];
  if (p === '/v1/usage/disk/trim') return [T.ServerFeatureDiskTrim, 'Trimming the VM’s disk'];
  if (p === '/v1/diagnostics/package-cache') return [T.ServerFeaturePackageCache, 'The machines’ package cache'];
  if (p === '/v1/vm/share') return [T.ServerFeatureVMShare, 'The VM’s share'];
  return undefined;
}

// serverRequest answers what a server answers differently, or undefined for
// the preview's usual answer.
export function serverRequest(method: string, path: string): Answer | undefined {
  if (method === 'GET' && path === '/v1/version') {
    return json(200, onDevServer() ? { version: 'dev', server: devServerInfo } : { version: 'dev', incus: true });
  }
  if (!onDevServer()) return undefined;
  const refusal = refused(path);
  if (refusal) {
    const [feature, what] = refusal;
    const [name, how] = what.split('; ');
    return json(501, { error: `${name}: not available on an AgentBox server, which has no Incus and runs every agent on the pool ${pool}${how ? `; ${how}` : ''}`, code: T.ErrorNotOnServer, feature } satisfies T.Error);
  }
  if (method === 'GET' && path === '/v1/setup') {
    const none: T.ImageComponents = { android: false, codex: false, opencode: false, devCaches: false, incus: false };
    const setup: T.SetupStatus = {
      ready: true,
      image: { version: '', components: none, installed: none, downloads: [], hint: '' },
      checks: [
        { id: 'pool', title: 'Pool', required: true, status: 'ok', detail: `every agent runs on the pool ${pool}, at ${hub}` },
        { id: 'claude', title: 'Claude Code login', required: true, status: 'ok', detail: 'default' },
      ],
    };
    return json(200, setup);
  }
  if (method === 'GET' && path === '/v1/pools') return json(200, [{ name: pool ?? '', hub, projects: [] }] satisfies T.Pool[]);
  return undefined;
}

// serverPlaced is the fixtures' projects and agents as a server has them,
// every one on its pool.
export function serverPlaced<V extends { placement?: string }>(v: V): V {
  return onDevServer() ? { ...v, placement: `pool:${pool}` } : v;
}
