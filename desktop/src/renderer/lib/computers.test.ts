import assert from 'node:assert/strict';
import { test } from 'node:test';
import { listComputers } from './computers.ts';

const machine = (id: string, name: string, connected: boolean) => ({ id, name, hostname: name, url: `https://ab-${id}.useagentbox.dev`, lastSeen: '', connected });

test('this computer first, Connect computers without this one, then hub environments', () => {
  const list = listComputers({
    web: false,
    target: { kind: 'local' },
    thisName: 'desk',
    connect: { linked: true, machineId: 'm1' },
    connectMachines: [machine('m1', 'desk', true), machine('m3', 'zed', true), machine('m2', 'laptop', false)],
    hubs: [{ url: 'https://hub.example.com', environments: [{ id: 'e1', name: 'server', online: true }, { id: 'e2', name: 'box', online: false, hostname: 'box' }] }],
  });
  assert.deepEqual(
    list.map((c) => [c.key, c.kind, c.route, c.current]),
    [
      ['this', 'this', 'local', true],
      ['connect:m3', 'connect', 'connect', false],
      ['connect:m2', 'connect', 'connect', false],
      ['hub:https://hub.example.com#e1', 'server', 'hub', false],
      ['hub:https://hub.example.com#e2', 'hub', 'hub', false],
    ],
  );
  assert.equal(list[1].via, 'ab-m3.useagentbox.dev');
});

test('signed out of Connect lists none of its computers; a browser has no this computer', () => {
  const list = listComputers({ web: true, connect: { linked: false }, connectMachines: [machine('m3', 'zed', true)], hubs: [] });
  assert.deepEqual(list, []);
});

test('the environment this window is on is current, even when its hub no longer lists it', () => {
  const target = { kind: 'hub' as const, hub: 'https://h', environmentId: 'gone', environmentName: 'old' };
  const list = listComputers({ web: false, target, hubs: [{ url: 'https://h', environments: [] }] });
  assert.deepEqual(list.map((c) => [c.key, c.current, c.name]), [['this', false, ''], ['hub:https://h#gone', true, 'old']]);
});
