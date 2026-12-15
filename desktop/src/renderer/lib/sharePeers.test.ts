import assert from 'node:assert/strict';
import { test } from 'node:test';
import { choose, matching, peerLimit, peerStatus, preview, reached, remoteAccessLevel } from './sharePeers.ts';

const local = [{ name: 'agentbox' }, { name: 'pawly', displayName: 'Pawly app' }, { name: 'billing-api' }];

test('a peer reaches every project with allProjects, else those given that still exist', () => {
  assert.deepEqual(reached({ allProjects: true, projects: [] }, local), ['agentbox', 'pawly', 'billing-api']);
  assert.deepEqual(reached({ allProjects: false, projects: ['billing-api', 'gone', 'agentbox'] }, local), ['agentbox', 'billing-api']);
  assert.deepEqual(reached({ allProjects: false, projects: [] }, local), []);
});

test("a peer's limit is its own, or the default for -1", () => {
  assert.equal(peerLimit({ slots: -1 }, 4), 4);
  assert.equal(peerLimit({ slots: 0 }, 4), 0);
  assert.equal(peerLimit({ slots: 8 }, 4), 8);
});

test('a peer is online while connected, else seen once or never', () => {
  assert.equal(peerStatus({ online: true, lastSeen: '' }), 'online');
  assert.equal(peerStatus({ online: false, lastSeen: '2026-12-01T10:00:00Z' }), 'seen');
  assert.equal(peerStatus({ online: false, lastSeen: '' }), 'never');
});

test('the search matches every word in the name or display name, in any case', () => {
  assert.equal(matching(local, '').length, 3);
  assert.deepEqual(matching(local, 'APP').map((p) => p.name), ['pawly']);
  assert.deepEqual(matching(local, 'bill api').map((p) => p.name), ['billing-api']);
  assert.deepEqual(matching(local, 'nothing'), []);
});

test('select all and none change only the projects shown, in the projects’ order', () => {
  const order = ['agentbox', 'pawly', 'billing-api'];
  assert.deepEqual(choose(['billing-api'], ['agentbox', 'pawly'], true, order), ['agentbox', 'pawly', 'billing-api']);
  assert.deepEqual(choose(['agentbox', 'billing-api'], ['agentbox'], false, order), ['billing-api']);
  // A name no longer kept here drops out.
  assert.deepEqual(choose(['gone'], ['pawly'], true, order), ['pawly']);
});

test('the preview is the first names and how many more', () => {
  assert.deepEqual(preview(['a', 'b']), { names: ['a', 'b'], more: 0 });
  assert.deepEqual(preview(['a', 'b', 'c', 'd', 'e']), { names: ['a', 'b', 'c'], more: 2 });
});

test('the access a remote gave is what it said, full from an owner before access levels, unknown before it lists a project', () => {
  assert.equal(remoteAccessLevel({ access: 'chat', projects: 2 }), 'chat');
  assert.equal(remoteAccessLevel({ access: undefined, projects: 2 }), 'full');
  assert.equal(remoteAccessLevel({ access: undefined, projects: 0 }), '');
});
