import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import type { Computer } from './computers.ts';
import { hubsFromPools, listPlaces, profilesOf, showPlaces, usablePlaces } from './places.ts';

const here: Computer = { key: 'this', kind: 'this', name: 'desk', online: true, route: 'local', current: true };
const mac: Computer = { key: 'connect:m2', kind: 'connect', name: 'Studio Mac', online: true, route: 'connect', current: false, connectId: 'm2' };
const server: Computer = { key: 'hub:https://hub.acme.dev#s', kind: 'server', name: 'team', online: true, route: 'hub', current: false, hub: 'https://hub.acme.dev', environmentId: 's' };
const profile = (id: number, name: string): T.PlaceProfile => ({ id, name, default: false });
const place = (id: string, p: Partial<T.Place> = {}): T.Place => ({ id, kind: 'computer', name: id, state: 'online', profiles: [], projects: [], canOpen: true, pools: [], ...p });
const pool = (name: string, profiles: T.PlaceProfile[] = []): T.PlacePool => ({ id: `pool:${name}`, name, state: 'online', profiles, projects: [] });
const hub = (url: string, pools: T.PlacePool[], p: Partial<T.Place> = {}) => place(`hub:${url}`, { kind: 'hub', url, pools, ...p });
const agent = (ref: string, a: Partial<T.Agent> = {}) => ({ ref, state: 'running', ...a }) as T.Agent;
const base = { accounts: [], places: [], agents: [] };

test('a hub known only by its pools is a place, and one row however many pools it has', () => {
  const places = listPlaces({ ...base, computers: [here], places: [place('local', { self: true }), hub('https://hub.acme.dev/', [pool('team', [profile(1, 'Default')]), pool('kata', [profile(1, 'Default'), profile(2, 'Work')])])] });
  assert.deepEqual(places.map((p) => p.kind), ['computer', 'hub']);
  assert.ok(showPlaces(places));
  const row = places[1];
  assert.ok(row.kind === 'hub');
  assert.equal(row.name, 'hub.acme.dev');
  assert.deepEqual(row.pools.map((p) => p.name), ['team', 'kata']);
  assert.deepEqual(profilesOf(row).map((p) => p.name), ['Default', 'Work']);
});

test('a hub signed in to and connected with a token is one row', () => {
  const places = listPlaces({ ...base, computers: [here], accounts: [{ url: 'https://HUB.acme.dev', email: 'a@b.c' }], places: [hub('https://hub.acme.dev', [pool('team')])] });
  assert.equal(places.length, 2);
  const row = places[1];
  assert.ok(row.kind === 'hub');
  assert.equal(row.account?.email, 'a@b.c');
  assert.equal(row.pools.length, 1);
});

test('this computer alone shows no list', () => {
  assert.equal(showPlaces(listPlaces({ ...base, computers: [here], places: [place('local', { self: true })] })), false);
});

test("an AgentBox server is its hub's, not a row beside it", () => {
  const places = listPlaces({ ...base, computers: [here, server], accounts: [{ url: 'https://hub.acme.dev', email: 'a@b.c' }], places: [place('machine:s', { from: 'hub' })] });
  assert.equal(places.length, 2);
  const row = places[1];
  assert.ok(row.kind === 'hub');
  assert.equal(row.server?.name, 'team');
});

test('each computer takes what the daemon says of it, and one only the daemon knows cannot be opened', () => {
  const places = listPlaces({ ...base, computers: [here, mac], places: [place('local', { self: true, load: { running: 3, queued: 0 } }), place('machine:connect:m2', { load: { running: 1, queued: 0 } }), place('machine:env9', { from: 'hub', state: 'gone' })] });
  assert.deepEqual(places.map((p) => [p.key, p.place?.load?.running, p.kind === 'computer' && p.openable, p.online]), [['this', 3, true, true], ['connect:m2', 1, true, true], ['machine:env9', undefined, false, false]]);
});

test('agents are counted where they run', () => {
  const agents = [
    agent('app/a'),
    agent('app/c', { placement: 'pool:team' }),
    agent('app/d', { computer: { id: 'm2', name: 'Studio Mac', online: true } }),
    // On the other computer's own pool: not on this app's hub of that name.
    agent('app/e', { placement: 'pool:team', computer: { id: 'm2', name: 'Studio Mac', online: true } }),
  ];
  const places = listPlaces({ ...base, computers: [here, mac], places: [hub('https://h', [pool('team')])], agents });
  assert.deepEqual(places.map((p) => p.agents.map((a) => a.ref)), [['app/a'], ['app/d', 'app/e'], ['app/c']]);
});

test('a window on another computer: that one is "local", and this one its Connect machine', () => {
  const agents = [agent('app/a'), agent('app/b', { computer: { id: 'm1', name: 'desk', online: true } })];
  const places = listPlaces({ ...base, computers: [{ ...here, current: false }, { ...mac, current: true }], agents, thisMachineId: 'm1', places: [place('local', { self: true, name: 'mac' }), place('machine:connect:m1', { name: 'desk' })] });
  assert.deepEqual(places.map((p) => [p.place?.name, p.agents[0].ref]), [['desk', 'app/b'], ['mac', 'app/a']]);
});

test("a hub's state is what it answered, and unknown before it does", () => {
  const online = (state?: string, reached?: boolean) => listPlaces({ ...base, computers: [], accounts: [{ url: 'https://h', email: 'a' }], places: state ? [hub('https://h', [], { state })] : [], reached: { 'https://h': reached } })[0].online;
  assert.equal(online(), undefined);
  assert.equal(online('offline'), false);
  assert.equal(online('offline', true), true);
  assert.equal(online('online'), true);
  assert.equal(online(undefined, false), false);
});

test('hubs come from the pools when the daemon has no list of places', () => {
  const hubs = hubsFromPools([
    { name: 'a', hub: 'https://h', projects: [], info: { name: 'x', spot: false, running: 0, queued: 0 } },
    { name: 'b', hub: 'https://H/', projects: [], infoError: 'refused' },
  ]);
  assert.deepEqual(hubs.map((h) => [h.name, h.state, h.pools.map((p) => p.state)]), [['h', 'online', ['online', 'offline']]]);
});

test('a pool or computer no longer connected is kept to be taken out, and is no place to go', () => {
  const places = listPlaces({ ...base, computers: [here], places: [place('local', { self: true }), hub('', [{ ...pool('old', [profile(1, 'Work')]), state: 'gone' }], { id: 'hub:gone:old', name: 'old', url: undefined, state: 'gone' }), place('machine:connect:m9', { from: 'connect', state: 'gone' })] });
  assert.deepEqual(places.map((p) => [p.kind, p.gone]), [['computer', false], ['computer', true], ['hub', true]]);
  assert.deepEqual(profilesOf(places[2]).map((p) => p.name), ['Work']);
  assert.deepEqual(usablePlaces(places).map((p) => p.key), ['this']);
  assert.equal(showPlaces(places), false);
});
