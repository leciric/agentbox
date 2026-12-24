// Every place agents can run, as one list: the computers this app reaches
// (lib/computers.ts) and the hubs it knows, whose pools run agents on
// machines of the hub's. Settings → Places and the list at the sidebar's foot
// draw it. This file only merges what the caller read, so the list is tested
// without a page.
//
//   - computer: an AgentBox on a computer. Opening it moves this window there.
//   - hub: known by signing in to it, by a pool connected with a token, or
//     both. It has no window of its own to open, unless it also runs an
//     AgentBox server (Computer.kind 'server'), which is then the hub's and
//     not a row beside it.
import type * as T from '../../shared/api';
import { hostOf, type Computer } from './computers.ts';
import { hubRows, poolOf } from './placement.ts';

type PlacedAgent = Pick<T.Agent, 'ref' | 'state' | 'placement' | 'computer'>;

export interface PlaceLoad {
  running: number;
  // max is the most the hub's pools run at once, when each of them has one.
  max?: number;
  queued: number;
}

export interface ComputerPlace<A = PlacedAgent> {
  kind: 'computer';
  key: string;
  online?: boolean;
  current: boolean;
  computer: Computer;
  // The agents this window knows of that run there.
  agents: A[];
}

export interface HubPlace<A = PlacedAgent> {
  kind: 'hub';
  key: string;
  // online is undefined when nothing the hub was asked has answered yet.
  online?: boolean;
  current: boolean;
  name: string;
  url: string;
  account?: { url: string; email: string };
  pools: T.Pool[];
  load?: PlaceLoad;
  // The AgentBox the hub runs itself, which can be opened.
  server?: Computer;
  agents: A[];
}

export type PlaceItem<A = PlacedAgent> = ComputerPlace<A> | HubPlace<A>;

export interface PlaceSources<A> {
  computers: Computer[];
  accounts: { url: string; email: string }[];
  pools: T.Pool[];
  agents: A[];
  // reached: whether each hub signed in to answered, by its URL.
  reached?: Record<string, boolean | undefined>;
  // thisMachineId is this computer's machine on AgentBox Connect, by which
  // another computer's daemon names the agents mounted from here.
  thisMachineId?: string;
}

export function listPlaces<A extends PlacedAgent>(src: PlaceSources<A>): PlaceItem<A>[] {
  const hubs = hubRows(src.accounts, src.pools);
  const server = (c: Computer) => c.kind === 'server' && hubs.some((h) => hostKey(h.url) === hostKey(c.hub ?? ''));
  const computers = src.computers
    .filter((c) => !server(c))
    .map((c): ComputerPlace<A> => ({ kind: 'computer', key: c.key, online: c.online, current: c.current, computer: c, agents: src.agents.filter((a) => runsOnComputer(a, c, src.thisMachineId)) }));
  const rows = hubs.map((h): HubPlace<A> => {
    const own = src.computers.find((c) => server(c) && hostKey(c.hub ?? '') === hostKey(h.url));
    const names = new Set(h.pools.map((p) => p.name));
    return {
      kind: 'hub',
      key: `place:${h.key}`,
      online: hubOnline(h.pools, h.account ? src.reached?.[h.account.url] : undefined, own),
      current: own?.current ?? false,
      name: hostOf(h.url),
      url: h.url,
      account: h.account,
      pools: h.pools,
      load: hubLoad(h.pools),
      server: own,
      agents: src.agents.filter((a) => !a.computer && names.has(poolOf(a.placement) ?? '')),
    };
  });
  return [...computers, ...rows];
}

function hostKey(url: string): string {
  return hostOf(url).toLowerCase();
}

// runsOnComputer: an agent mounted from another computer names it; any other
// one not on a pool runs on the computer this window manages.
function runsOnComputer(a: PlacedAgent, c: Computer, thisMachineId?: string): boolean {
  if (a.computer) return a.computer.id === (c.kind === 'this' ? thisMachineId : c.connectId);
  return c.current && !poolOf(a.placement);
}

// hubOnline: a hub is up when anything it was asked was answered.
function hubOnline(pools: T.Pool[], reached: boolean | undefined, server: Computer | undefined): boolean | undefined {
  if (reached || server?.online || pools.some((p) => p.info)) return true;
  if (reached === false || pools.some((p) => p.infoError)) return false;
  return undefined;
}

// hubLoad adds up what a hub's pools run and queue, everyone's agents and not
// only the user's. Two names for one of the hub's pools count it once.
export function hubLoad(pools: T.Pool[]): PlaceLoad | undefined {
  const infos = [...new Map(pools.flatMap((p) => (p.info ? [[p.hubPool || p.info.name, p.info] as const] : []))).values()];
  if (infos.length === 0) return undefined;
  const sum = (of: (i: T.PoolInfo) => number) => infos.reduce((n, i) => n + of(i), 0);
  return { running: sum((i) => i.running), queued: sum((i) => i.queued), max: infos.every((i) => i.maxRunners) ? sum((i) => i.maxRunners ?? 0) : undefined };
}

// runningOn is how many of a place's agents have their machine up.
export function runningOn(agents: Pick<T.Agent, 'state'>[]): number {
  return agents.filter((a) => a.state === 'running').length;
}

// showPlaces: whether the sidebar shows the list at all. This computer alone
// leaves nothing to tell apart; one hub beside it does.
export function showPlaces(places: PlaceItem<never>[] | PlaceItem[]): boolean {
  return places.length > 1;
}

// placeValues is what a place is called where one is chosen
// (lib/placement.ts): a hub is as many as it has pools.
export function placeValues(place: PlaceItem): string[] {
  if (place.kind === 'hub') return place.pools.map((p) => `pool:${p.name}`);
  if (place.computer.kind === 'this') return ['local'];
  return place.computer.connectId ? [`connect:${place.computer.connectId}`] : [];
}
