// GET /v1/places as a daemon would answer it, for ?pool=1: this computer, with
// &connect=linked two others on AgentBox Connect (one of them off), and two
// hubs, the first with two pools. The profiles use them differently.
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { allowsPlace } from '../lib/profilePlaces';

const GiB = 1024 ** 3;

// &gone=1: the first profile still names a pool disconnected since.
const goneNames = new URLSearchParams(location.search).get('gone') ? ['old-pool'] : [];

const profilePlaces: T.ProfilePlaces[] = [
  { allComputers: true, allowed: ['pool:team', ...goneNames.map((n) => `pool:${n}`)], default: 'local' },
  { allComputers: false, allowed: ['local', 'pool:team', 'pool:aks-kata'], default: 'pool:team' },
  { allComputers: false, allowed: ['local', 'machine:connect:k3d9x2m1pq'], default: 'machine:connect:k3d9x2m1pq' },
];

// seedPlaces gives each profile its places, and each project its profile's.
export function seedPlaces(queryClient: QueryClient): void {
  const profiles = queryClient.getQueryData<T.AccountProfile[]>(['accountProfiles']) ?? [];
  profiles.forEach((p, i) => {
    p.places = { ...profilePlaces[i % profilePlaces.length] };
  });
  for (const project of queryClient.getQueryData<T.Project[]>(['projects']) ?? []) {
    const profile = profiles.find((p) => p.id === project.accountProfile);
    if (profile) project.places = { ...profile.places, ownAllowed: false, ownDefault: false };
  }
}

function placesOf(pools: T.Pool[], profiles: T.AccountProfile[], projects: T.Project[], linked: boolean): T.Places {
  const uses = (id: string) => ({
    profiles: profiles.filter((p) => allowsPlace(p.places, id)).map((p) => ({ id: p.id, name: p.name, default: p.places.default === id })),
    projects: projects.filter((p) => p.places?.ownAllowed && allowsPlace(p.places, id)).map((p) => ({ name: p.name, default: p.places.default === id })),
  });
  const computer = (id: string, name: string, p: Partial<T.Place>): T.Place => ({ id, kind: 'computer', name, state: 'online', canOpen: true, pools: [], ...uses(id), ...p });
  const hubs = [...new Set(pools.map((p) => p.hub))].map((url): T.Place => {
    const own = pools.filter((p) => p.hub === url);
    const sum = (of: (i: T.PoolInfo) => number) => own.reduce((n, p) => n + (p.info ? of(p.info) : 0), 0);
    const load = { running: sum((i) => i.running), queued: sum((i) => i.queued), max: sum((i) => i.maxRunners ?? 0) };
    const host = url.replace('https://', '');
    return {
      id: `hub:${host}`, kind: 'hub', name: host, url, state: 'online', canOpen: false, profiles: [], projects: [], load,
      pools: own.map((p) => ({ id: `pool:${p.name}`, name: p.name, hubPool: p.hubPool, state: 'online', info: p.info, load: p.info && { running: p.info.running, queued: p.info.queued, max: p.info.maxRunners }, ...uses(`pool:${p.name}`) })),
    };
  });
  return {
    places: [
      computer('local', 'ana-desktop', { self: true, load: { running: 5, queued: 0, memoryTotal: 48 * GiB, memoryAvailable: 21 * GiB } }),
      ...(linked ? [
      computer('machine:connect:k3d9x2m1pq', 'Studio Mac', { from: 'connect', hostname: 'ab-k3d9x2m1pq.useagentbox.dev', load: { running: 2, queued: 0 } }),
      computer('machine:connect:h5c1v7l9ds', 'build-box', { from: 'connect', hostname: 'ab-h5c1v7l9ds.useagentbox.dev', state: 'offline', canOpen: false, error: 'It is off, or AgentBox isn’t running there' }),
      ] : []),
      ...hubs,
      ...goneNames.map((name): T.Place => ({ id: `hub:gone:${name}`, kind: 'hub', name, state: 'gone', canOpen: false, profiles: [], projects: [], pools: [{ id: `pool:${name}`, name, state: 'gone', ...uses(`pool:${name}`) }] })),
    ],
    errors: [],
  };
}

// answerPlaces serves the list, made anew on every read from what the profiles
// and projects have become.
export function answerPlaces(queryClient: QueryClient, pools: T.Pool[], linked: boolean): void {
  const read = () => placesOf(pools, queryClient.getQueryData<T.AccountProfile[]>(['accountProfiles']) ?? [], queryClient.getQueryData<T.Project[]>(['projects']) ?? [], linked);
  queryClient.setQueryData(['places'], read());
  const bridge = (window as unknown as { agentbox: { request: (method: string, path: string, body?: unknown) => Promise<unknown> } }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => (method === 'GET' && path === '/v1/places' ? { status: 200, body: JSON.stringify(read()), contentType: 'application/json' } : inner(method, path, body));
}
