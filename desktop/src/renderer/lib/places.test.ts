import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import type { Computer } from './computers.ts';
import { hubLoad, listPlaces, placeValues, runningOn, showPlaces } from './places.ts';

const here: Computer = { key: 'this', kind: 'this', name: 'desk', online: true, route: 'local', current: true };
const mac: Computer = { key: 'connect:m2', kind: 'connect', name: 'Studio Mac', online: true, route: 'connect', current: false, connectId: 'm2' };
const server: Computer = { key: 'hub:https://hub.acme.dev#s', kind: 'server', name: 'team', online: true, route: 'hub', current: false, hub: 'https://hub.acme.dev', environmentId: 's' };
const info = (name: string, running: number, maxRunners?: number, queued = 0): T.PoolInfo => ({ name, spot: false, running, queued, maxRunners });
const pool = (name: string, hub: string, i?: T.PoolInfo, infoError?: string): T.Pool => ({ name, hub, projects: [], hubPool: i?.name, info: i, infoError });
const agent = (ref: string, a: Partial<T.Agent> = {}) => ({ ref, state: 'running', placement: '', ...a }) as T.Agent;

test('a hub known only by its pools is a place, and one row however many pools it has', () => {
  const pools = [pool('team', 'https://hub.acme.dev', info('default', 4, 12, 2)), pool('kata', 'https://HUB.acme.dev/', info('kata', 1, 8))];
  const places = listPlaces({ computers: [here], accounts: [], pools, agents: [] });
  assert.deepEqual(places.map((p) => p.kind), ['computer', 'hub']);
  assert.ok(showPlaces(places));
  const hub = places[1];
  assert.ok(hub.kind === 'hub');
  assert.equal(hub.name, 'hub.acme.dev');
  assert.equal(hub.online, true);
  assert.deepEqual(hub.load, { running: 5, max: 20, queued: 2 });
  assert.deepEqual(placeValues(hub), ['pool:team', 'pool:kata']);
});

test('this computer alone shows no list', () => {
  assert.equal(showPlaces(listPlaces({ computers: [here], accounts: [], pools: [], agents: [] })), false);
});

test("an AgentBox server is its hub's, not a row beside it", () => {
  const places = listPlaces({ computers: [here, server], accounts: [{ url: 'https://hub.acme.dev', email: 'a@b.c' }], pools: [], agents: [] });
  assert.equal(places.length, 2);
  const hub = places[1];
  assert.ok(hub.kind === 'hub');
  assert.equal(hub.server?.name, 'team');
});

test('agents are counted where they run', () => {
  const agents = [
    agent('app/a'),
    agent('app/b', { state: 'stopped' }),
    agent('app/c', { placement: 'pool:team' }),
    agent('app/d', { computer: { id: 'm2', name: 'Studio Mac', online: true } }),
    // On the other computer's own pool: not on this app's hub of that name.
    agent('app/e', { placement: 'pool:team', computer: { id: 'm2', name: 'Studio Mac', online: true } }),
  ];
  const places = listPlaces({ computers: [here, mac], accounts: [], pools: [pool('team', 'https://h')], agents });
  assert.deepEqual(places.map((p) => p.agents.map((a) => a.ref)), [['app/a', 'app/b'], ['app/d', 'app/e'], ['app/c']]);
  assert.equal(runningOn(places[0].agents), 1);
});

test('a window on another computer counts the agents without one as that computer’s', () => {
  const agents = [agent('app/a'), agent('app/b', { computer: { id: 'm1', name: 'desk', online: true } })];
  const places = listPlaces({ computers: [{ ...here, current: false }, { ...mac, current: true }], accounts: [], pools: [], agents, thisMachineId: 'm1' });
  assert.deepEqual(places.map((p) => p.agents.map((a) => a.ref)), [['app/b'], ['app/a']]);
});

test("a hub's state is what it answered, and unknown before it does", () => {
  const online = (pools: T.Pool[], reached?: boolean) => listPlaces({ computers: [], accounts: reached === undefined ? [] : [{ url: 'https://h', email: 'a' }], pools, agents: [], reached: reached === undefined ? {} : { 'https://h': reached } })[0]?.online;
  assert.equal(online([pool('a', 'https://h')]), undefined);
  assert.equal(online([pool('a', 'https://h', undefined, 'refused')]), false);
  assert.equal(online([pool('a', 'https://h', undefined, 'refused')], true), true);
  assert.equal(online([], false), false);
});

test("a hub's most is unknown when a pool of it has none, and one pool under two names counts once", () => {
  assert.deepEqual(hubLoad([pool('a', 'https://h', info('x', 1, 4)), pool('b', 'https://h', info('y', 2))]), { running: 3, queued: 0, max: undefined });
  assert.deepEqual(hubLoad([pool('a', 'https://h', info('x', 1, 4)), pool('b', 'https://h', info('x', 1, 4))]), { running: 1, queued: 0, max: 4 });
  assert.equal(hubLoad([pool('a', 'https://h')]), undefined);
});
