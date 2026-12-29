// Every place agents can run, as one list: the computers this app reaches
// (lib/computers.ts) and the hubs it knows, whose pools run agents on
// machines of the hub's. Settings → Places and the list at the sidebar's foot
// draw it. The app knows how each is opened, and the daemon what it is and who
// uses it (GET /v1/places); this file only merges the two, so the list is
// tested without a page.
//
//   - computer: an AgentBox on a computer. Opening it moves this window there.
//   - hub: known by signing in to it, by a pool connected with a token, by
//     being on the AgentBox Connect account, or several of these. It has no window of its own to open, unless it also runs an
//     AgentBox server (Computer.kind 'server'), which is then the hub's and
//     not a row beside it.
import type * as T from '../../shared/api';
import { hostOf, type Computer } from './computers.ts';
import { poolOf } from './placement.ts';

type PlacedAgent = Pick<T.Agent, 'ref' | 'placement' | 'computer'>;

interface Row<A> {
  key: string;
  // online is undefined when nothing has said yet.
  online?: boolean;
  current: boolean;
  // gone: a pool or computer that isn't connected any more, which a profile or
  // a project still names. It is listed to be taken out, not to be used.
  gone: boolean;
  // What the daemon says of it; absent until it answers, or when only the
  // app knows the place.
  place?: T.Place;
  // The user's agents this window knows of that run there.
  agents: A[];
}

export interface ComputerPlace<A = PlacedAgent> extends Row<A> {
  kind: 'computer';
  computer: Computer;
  // openable is false for a computer only the daemon knows: this app has no
  // way to it.
  openable: boolean;
}

export interface HubPlace<A = PlacedAgent> extends Row<A> {
  kind: 'hub';
  name: string;
  url: string;
  account?: { url: string; email: string };
  pools: T.PlacePool[];
  // The AgentBox the hub runs itself, which can be opened.
  server?: Computer;
}

export type PlaceItem<A = PlacedAgent> = ComputerPlace<A> | HubPlace<A>;

export interface PlaceSources<A> {
  computers: Computer[];
  accounts: { url: string; email: string }[];
  // places is what the daemon this window manages lists.
  places: T.Place[];
  agents: A[];
  // reached: whether each hub signed in to answered, by its URL.
  reached?: Record<string, boolean | undefined>;
  // thisMachineId is this computer's machine on AgentBox Connect, by which
  // another computer's daemon names it.
  thisMachineId?: string;
}

// hubAddress is a hub's address as somebody typed it, https unless they said
// otherwise.
export function hubAddress(typed: string): string {
  const url = typed.trim().replace(/\/+$/, '');
  return url && !/^[a-z][a-z0-9+.-]*:\/\//i.test(url) ? `https://${url}` : url;
}

const hostKey = (url: string) => hostOf(url).toLowerCase();

export function listPlaces<A extends PlacedAgent>(src: PlaceSources<A>): PlaceItem<A>[] {
  const hubs = new Map<string, { url: string; account?: { url: string; email: string }; place?: T.Place }>();
  for (const account of src.accounts) hubs.set(hostKey(account.url), { url: account.url, account });
  for (const place of src.places) {
    if (place.kind !== 'hub') continue;
    const key = hostKey(place.url ?? place.name);
    hubs.set(key, { url: place.url ?? place.name, ...hubs.get(key), place });
  }
  const isHubs = (c: Computer) => c.kind === 'server' && hubs.has(hostKey(c.hub ?? ''));
  const byId = new Map(src.places.map((p) => [p.id, p]));
  const matched = new Set<string>();
  const computers = src.computers
    .filter((c) => !isHubs(c))
    .map((c): ComputerPlace<A> => {
      const id = placeId(c, src.thisMachineId);
      if (id) matched.add(id);
      return { kind: 'computer', key: c.key, online: c.online, current: c.current, computer: c, openable: true, gone: false, place: id ? byId.get(id) : undefined, agents: src.agents.filter((a) => runsOnComputer(a, c, src.thisMachineId)) };
    });
  for (const c of src.computers) if (isHubs(c)) matched.add(`machine:${c.environmentId}`);
  const others = src.places
    .filter((p) => p.kind === 'computer' && !p.self && !matched.has(p.id))
    .map((p): ComputerPlace<A> => {
      const online = p.state === 'online';
      const computer: Computer = { key: p.id, kind: p.from === 'connect' ? 'connect' : 'hub', name: p.name, online, route: p.from === 'connect' ? 'connect' : 'hub', via: p.hostname, current: false, approvalCode: p.approvalCode, lastSeen: p.lastSeenAt };
      return { kind: 'computer', key: p.id, online, current: false, computer, openable: false, gone: p.state === 'gone', place: p, agents: [] };
    });
  const rows = [...hubs.entries()].map(([key, h]): HubPlace<A> => {
    const server = src.computers.find((c) => c.kind === 'server' && hostKey(c.hub ?? '') === key);
    const pools = h.place?.pools ?? [];
    const names = new Set(pools.map((p) => p.name));
    return {
      kind: 'hub',
      key: `place:${key}`,
      online: hubOnline(h.place, h.account && src.reached?.[h.account.url], server),
      current: server?.current ?? false,
      name: hostOf(h.url),
      url: h.url,
      account: h.account,
      pools,
      gone: h.place?.state === 'gone',
      place: h.place,
      server,
      agents: src.agents.filter((a) => !a.computer && names.has(poolOf(a.placement) ?? '')),
    };
  });
  return [...computers, ...others, ...rows];
}

// placeId is what the daemon this window manages calls a computer: itself
// "local", another one on AgentBox Connect or a hub by its machine.
export function placeId(c: Computer, thisMachineId?: string): string | undefined {
  if (c.current) return 'local';
  if (c.kind === 'this') return thisMachineId && `machine:connect:${thisMachineId}`;
  if (c.connectId) return `machine:connect:${c.connectId}`;
  return c.environmentId && `machine:${c.environmentId}`;
}

// runsOnComputer: an agent mounted from another computer names it; any other
// one not on a pool runs on the computer this window manages.
function runsOnComputer(a: PlacedAgent, c: Computer, thisMachineId?: string): boolean {
  if (a.computer) return a.computer.id === (c.kind === 'this' ? thisMachineId : c.connectId);
  return c.current && !poolOf(a.placement);
}

// hubOnline: a hub is up when anything it was asked was answered.
function hubOnline(place: T.Place | undefined, reached: boolean | undefined, server: Computer | undefined): boolean | undefined {
  if (reached || server?.online || place?.state === 'online') return true;
  return reached === false || place ? false : undefined;
}

// usablePlaces are those that are still there, which the sidebar lists.
export function usablePlaces<P extends { gone: boolean }>(places: P[]): P[] {
  return places.filter((p) => !p.gone);
}

// showPlaces: whether the sidebar shows the list at all. This computer alone
// leaves nothing to tell apart; one hub beside it does.
export function showPlaces(places: { gone: boolean }[]): boolean {
  return usablePlaces(places).length > 1;
}

// profilesOf are the profiles that may use a place: a hub's are its pools'.
export function profilesOf(item: { place?: T.Place }): T.PlaceProfile[] {
  if (!item.place) return [];
  const all = [...item.place.profiles, ...item.place.pools.flatMap((p) => p.profiles)];
  return [...new Map(all.map((p) => [p.id, p])).values()];
}

// hubsFromPools is a hub list made of the pools alone, for a window on another
// computer whose AgentBox is from before GET /v1/places.
export function hubsFromPools(pools: T.Pool[]): T.Place[] {
  const hubs = new Map<string, T.Place>();
  for (const p of pools) {
    const key = hostKey(p.hub);
    const hub = hubs.get(key) ?? { id: `hub:${key}`, kind: 'hub', name: key, url: p.hub, state: 'offline', profiles: [], projects: [], canOpen: false, pools: [] };
    if (p.info) hub.state = 'online';
    hub.pools.push({ id: `pool:${p.name}`, name: p.name, hubPool: p.hubPool, state: p.info ? 'online' : 'offline', error: p.infoError, info: p.info, profiles: [], projects: [], fromAccount: p.fromAccount });
    hubs.set(key, hub);
  }
  return [...hubs.values()];
}
