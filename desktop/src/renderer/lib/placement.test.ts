// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type * as T from '../../shared/api';
import { lifecycleActions } from './agentActions.ts';
import { chatLabel } from './agentStatus.ts';
import { computerOf, computerPlaces, defaultPlaceOf, withDefault, onPool, requestPlace, placementValue, places, poolDetail, poolLoad, poolOf, poolQueueLabel, poolTraits, poolUsers, poolsByHub, poolsOnHub, projectUsesPools, runsOn } from './placement.ts';
import { t } from '../../shared/i18n/index.ts';

const pools: T.Pool[] = [
  { name: 'team', hub: 'https://hub.acme.dev/', projects: ['app'] },
  { name: 'gpu-lab', hub: 'http://k8s.example.com', projects: ['app', 'web'] },
  { name: 'other', hub: 'http://other.example.com', projects: ['web'] },
];

test('a placement names a pool, or this machine', () => {
  assert.equal(poolOf('pool:team'), 'team');
  assert.equal(poolOf(''), undefined);
  assert.equal(poolOf('local'), undefined);
  assert.equal(poolOf(undefined), undefined);
  assert.equal(onPool({ placement: 'pool:team' }), true);
  assert.equal(onPool({ placement: undefined }), false);
  assert.equal(placementValue(undefined), 'local');
  assert.equal(placementValue('pool:team'), 'pool:team');
});

test('places list this machine, then the pools, by hub', () => {
  const got = places({ name: 'app', githubRepo: 'acme/app' }, pools);
  assert.deepEqual(
    got.map((p) => [p.kind, p.value, p.detail, p.unavailable]),
    [
      ['local', 'local', 'A container on this computer', undefined],
      ['pool', 'pool:team', 'A pod in the cluster behind hub.acme.dev', undefined],
      ['pool', 'pool:gpu-lab', 'A pod in the cluster behind k8s.example.com', undefined],
    ],
  );
});

test("a project without an origin on GitHub can't pick a pool, and says why", () => {
  const got = places({ name: 'app', githubRepo: undefined }, pools);
  assert.equal(got[0].unavailable, undefined);
  assert.ok(got.slice(1).every((p) => p.unavailable === 'Needs an origin on GitHub'));
});

test('only the pools that serve the project are offered, and a saved one that stopped says so', () => {
  assert.deepEqual(
    places({ name: 'web', githubRepo: 'acme/web' }, pools).map((p) => p.value),
    ['local', 'pool:gpu-lab', 'pool:other'],
  );
  const got = places({ name: 'web', githubRepo: 'acme/web', placement: 'pool:team' }, pools);
  assert.equal(got.find((p) => p.value === 'pool:team')?.unavailable, 'Doesn’t serve this project');
});

test("the project's own setting offers every pool, since choosing one grants it", () => {
  assert.deepEqual(
    places({ name: 'web', githubRepo: 'acme/web' }, pools, true).map((p) => [p.value, p.unavailable]),
    [
      ['local', undefined],
      ['pool:team', undefined],
      ['pool:gpu-lab', undefined],
      ['pool:other', undefined],
    ],
  );
  assert.ok(places({ name: 'web', githubRepo: undefined }, pools, true).slice(1).every((p) => p.unavailable === 'Needs an origin on GitHub'));
});

test('a pool lists the projects with access to it and those placed on it, sorted', () => {
  const pool = { name: 'team', hub: 'https://hub.acme.dev', projects: ['web', 'api'] };
  assert.deepEqual(
    poolUsers(pool, [
      { name: 'api', placement: 'pool:team' },
      { name: 'web', placement: '' },
      { name: 'cli', placement: 'pool:team' },
      { name: 'docs', placement: 'pool:other' },
    ]),
    [
      { name: 'api', inUse: true },
      { name: 'cli', inUse: true },
      { name: 'web', inUse: false },
    ],
  );
});

test('a saved pool since disconnected is still listed', () => {
  const got = places({ name: 'app', githubRepo: 'acme/app', placement: 'pool:gone' }, pools);
  assert.equal(got.at(-1)?.value, 'pool:gone');
});

test("a queued pool agent says its place in line, then that it waits for the cluster", () => {
  assert.equal(poolQueueLabel({ poolQueue: { position: 3 } }), 'In the pool’s queue, number 3');
  assert.equal(poolQueueLabel({ poolQueue: {} }), 'In the pool’s queue');
  assert.equal(poolQueueLabel({ poolQueue: { position: 1, waiting: true } }), 'Waiting for a machine in the cluster');
  assert.equal(poolQueueLabel({}), undefined);
  assert.deepEqual(chatLabel({ state: 'initializing', poolQueue: { position: 2 } } as T.Agent), { text: 'In the pool’s queue, number 2', tone: 'live' });
});

test("a pool agent can't be paused, and one starting can be stopped", () => {
  assert.deepEqual(lifecycleActions('running', true), ['stop']);
  assert.deepEqual(lifecycleActions('running'), ['pause', 'stop']);
  assert.deepEqual(lifecycleActions('starting', true), ['stop']);
  assert.deepEqual(chatLabel({ state: 'starting' } as T.Agent), { text: 'Starting', tone: 'live' });
});

test('an agent says where it runs: this machine, or its pool with its pod, node and state', () => {
  assert.deepEqual(runsOn({ placement: '', state: 'running' }), { kind: 'local', state: 'local', label: 'This machine' });
  assert.equal(runsOn({ placement: 'pool:team', state: 'initializing', poolQueue: { position: 2 } }).label, 'In the pool’s queue, number 2');
  assert.equal(runsOn({ placement: 'pool:team', state: 'initializing', poolQueue: { position: 2, waiting: true } }).state, 'waiting');
  assert.deepEqual(runsOn({ placement: 'pool:team', state: 'running', poolRunner: { pod: 'runner-7x2', node: 'aks-pool-1' } }), {
    kind: 'pool', pool: 'team', state: 'running', label: 'Running in a runner pod', pod: 'runner-7x2', node: 'aks-pool-1',
  });
  assert.equal(runsOn({ placement: 'pool:team', state: 'running', poolRunner: { pod: 'p' } }).node, undefined);
  assert.equal(runsOn({ placement: 'pool:team', state: 'stopped' }).state, 'stopped');
});

test("a hub's pools are found whatever its URL's scheme or trailing slash", () => {
  assert.deepEqual(poolsOnHub('https://hub.acme.dev', pools), ['team']);
  assert.deepEqual(poolsOnHub('http://nowhere.dev', pools), []);
  assert.deepEqual(poolsOnHub('https://hub.acme.dev', undefined), []);
});

test('only a project with a pool marks its agents as local or pool', () => {
  assert.equal(projectUsesPools('app', [], pools, []), true); // team serves it
  assert.equal(projectUsesPools('solo', [{ name: 'solo', placement: 'pool:x' } as T.Project], [], []), true);
  assert.equal(projectUsesPools('solo', [], [], [{ project: 'solo', placement: 'pool:team' }]), true);
  assert.equal(projectUsesPools('solo', [{ name: 'solo' } as T.Project], pools, [{ project: 'solo', placement: '' }]), false);
});

test('a pool agent in any state gets an accurate label, never "asking" unless it is being made', () => {
  const r = { pod: 'p', node: 'n' };
  assert.equal(runsOn({ placement: 'pool:team', state: 'initializing' }).label, 'Asking the pool for a machine');
  assert.equal(runsOn({ placement: 'pool:team', state: 'initializing', poolRunner: r }).state, 'starting');
  assert.equal(runsOn({ placement: 'pool:team', state: 'running' }).label, 'Running: its runner pod isn’t known yet');
  assert.equal(runsOn({ placement: 'pool:team', state: 'paused', poolRunner: r }).label, 'Paused: a pool’s machine can’t pause, so check it');
  assert.equal(runsOn({ placement: 'pool:team', state: 'incomplete' }).state, 'other');
  assert.equal(runsOn({ placement: 'pool:team', state: 'weird' }).label, 'Its pod’s state isn’t known (weird)');
  assert.equal(runsOn({ placement: 'pool:team', state: 'stopped', poolRunner: r }).pod, undefined);
});

test('an AgentBox server offers its pool alone, whatever else is connected', () => {
  const got = places({ name: 'app', githubRepo: 'acme/app', placement: '' }, pools, true, { pool: 'team', hub: 'https://hub.acme.dev/' });
  assert.deepEqual(
    got.map((p) => [p.kind, p.value, p.unavailable]),
    [['pool', 'pool:team', undefined]],
  );
  assert.equal(got[0].detail.includes('hub.acme.dev'), true);
});

test('other computers are places, greyed with the reason when off or without the project', () => {
  const machines: T.Machine[] = [
    { id: 'connect:m1', name: 'Studio', hostname: 'studio.local', online: true, hasProject: true, project: 'app', from: 'connect', state: '' },
    { id: 'connect:m2', name: 'Laptop', hostname: 'laptop', online: true, hasProject: false, from: 'connect', state: '' },
    { id: 'connect:m3', name: 'Desk', hostname: 'desk', online: false, hasProject: false, from: 'connect', error: 'off', state: '' },
    { id: 'connect:m4', name: 'Den', hostname: 'den', online: true, hasProject: false, from: 'connect', error: 'Den asks for new devices to be approved', state: '' },
    { id: 'vps', name: 'vps', online: true, hasProject: true, from: 'hub', state: '' },
  ];
  const got = computerPlaces(machines);
  assert.deepEqual(got.map((p) => p.value), ['machine:connect:m1', 'machine:connect:m2', 'machine:connect:m3', 'machine:connect:m4', 'machine:vps']);
  assert.deepEqual(got.map((p) => p.unavailable), [undefined, t('placement.computerNoProject'), t('placement.computerOffline'), 'Den asks for new devices to be approved', undefined]);
  assert.equal(computerOf('machine:connect:m1'), 'm1');
  assert.equal(computerOf('pool:x'), undefined);
  assert.deepEqual(requestPlace('machine:connect:m1'), { machine: 'connect:m1' });
  assert.deepEqual(requestPlace('pool:team'), { placement: 'pool:team' });
  assert.deepEqual(requestPlace(''), {});
  const all = places({ name: 'app', githubRepo: 'a/b' }, pools, false, undefined, got);
  assert.deepEqual(all.filter((p) => p.kind === 'computer').map((p) => p.value), ['machine:connect:m1', 'machine:connect:m2', 'machine:connect:m3', 'machine:connect:m4', 'machine:vps']);
});

test("a project's default is always among the options, a computer of either account included", () => {
  const project = (place: string) => ({ name: 'app', githubRepo: 'a/b', places: { default: place } as T.ProjectPlaces });
  const machine = (id: string, from: string, hasProject: boolean) => ({ id, name: id, from, online: true, hasProject, state: '' }) as T.Machine;
  const computers = computerPlaces([machine('env_1', 'hub', false), machine('connect:m1', 'connect', true), machine('share:p', 'share', true)]);
  assert.deepEqual(computers.map((p) => [p.value, p.unavailable, p.detail]), [
    ['machine:env_1', undefined, t('placement.hubComputerDetail')],
    ['machine:connect:m1', undefined, t('placement.computerDetail')],
  ]);
  assert.deepEqual(requestPlace('machine:env_1'), { machine: 'env_1' });
  for (const value of ['machine:env_1', 'machine:connect:m1', 'local', 'pool:team']) {
    const p = project(value);
    const listed = places(p, pools, false, undefined, computers);
    assert.equal(defaultPlaceOf(p), value);
    assert.deepEqual(withDefault(listed, p), listed);
  }
  // Not listed: named as another computer, never this one.
  const gone = project('machine:env_9');
  const found = withDefault(places(gone, pools, false, undefined, computers), gone).find((o) => o.value === 'machine:env_9');
  assert.equal(found?.name, t('placement.otherComputer'));
  assert.equal(defaultPlaceOf(undefined), 'local');
});

test('hubRows lists signed-in hubs and token-only hubs once each, with their pools', async () => {
  const { hubRows } = await import('./placement.ts');
  const rows = hubRows(
    [{ url: 'https://hub.example.com', email: 'a@b.c' }],
    [
      { name: 'team', hub: 'https://hub.example.com/', projects: [] },
      { name: 'dev', hub: 'https://agentbox.dev.example.ai', projects: ['x'] },
      { name: 'dev2', hub: 'https://AgentBox.dev.example.ai', projects: [] },
    ],
  );
  assert.equal(rows.length, 2);
  assert.equal(rows[0].account?.email, 'a@b.c');
  assert.deepEqual(rows[0].pools.map((p) => p.name), ['team']);
  assert.equal(rows[1].account, undefined);
  assert.deepEqual(rows[1].pools.map((p) => p.name), ['dev', 'dev2']);
});

test("a hub's pool says what its machines are and how busy, and a pool whose hub didn't say falls back to its hub", () => {
  const kata: T.PoolInfo = { name: 'kata', arch: 'amd64', isolation: 'kata', spot: true, nodeSize: 'Standard_D16ds_v5', maxRunners: 8, running: 3, queued: 2 };
  assert.deepEqual(poolTraits(kata), ['x86', 'Kata', 'Spot', 'Standard_D16ds_v5']);
  assert.deepEqual(poolTraits({ name: 'arm', arch: 'arm64', isolation: 'runc', spot: false, running: 0, queued: 0 }), ['Arm', 'runc']);
  assert.deepEqual(poolTraits(undefined), []);
  assert.equal(poolLoad(kata), '3 of 8 running · 2 queued');
  assert.equal(poolLoad({ name: 'x', spot: false, running: 1, queued: 0 }), '1 running · 0 queued');
  assert.equal(poolDetail({ hub: 'https://a.example', info: kata }), 'x86 · Kata · Spot · Standard_D16ds_v5 · 3 of 8 running · 2 queued');
  assert.equal(poolDetail({ hub: 'https://a.example/' }), t('placement.poolDetail', { hub: 'a.example' }));
});

test('pools on several hubs are grouped by hub, in the pickers and in Settings', () => {
  const multi: T.Pool[] = [
    { name: 'aks-kata', hub: 'https://a.example', hubPool: 'kata', projects: ['app'] },
    { name: 'gke', hub: 'https://b.example/', projects: ['app'] },
    { name: 'aks-arm', hub: 'https://A.example/', hubPool: 'default', projects: ['app'] },
  ];
  assert.deepEqual(
    poolsByHub(multi).map((g) => [g.host, g.pools.map((p) => p.name)]),
    [
      ['a.example', ['aks-kata', 'aks-arm']],
      ['b.example', ['gke']],
    ],
  );
  const got = places({ name: 'app', githubRepo: 'acme/app', placement: '' }, multi).filter((p) => p.kind === 'pool');
  assert.deepEqual(
    got.map((p) => [p.group, p.value]),
    [
      ['a.example', 'pool:aks-kata'],
      ['a.example', 'pool:aks-arm'],
      ['b.example', 'pool:gke'],
    ],
  );
});

test('a pool that can’t be reached is said, not its machine’s last state', () => {
  const where = runsOn({ placement: 'pool:team', state: 'running', unreachable: true, poolRunner: { pod: 'p' } });
  assert.equal(where.label, 'No connection to the pool right now');
  assert.equal(where.pod, 'p');
});
