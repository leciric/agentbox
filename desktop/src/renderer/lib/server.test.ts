// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as T from '../../shared/api.ts';
import { isNotOnServer, serverReason, serverSettings, withoutServerGroups, withoutServerSettings } from './server.ts';

const entry = (id: string) => ({ id });
const group = (id: string, ...ids: string[]) => ({ id, entries: ids.map(entry) });

test('a server leaves out the settings that need its VM, image or Incus, and the groups they empty', () => {
  const groups = [group('disk', 'disk-usage', 'media-retention', 'package-caches'), group('vm', 'vm-size', 'vm-swap'), group('placement', 'placement', 'nesting')];
  const got = withoutServerGroups(groups);
  assert.deepEqual(
    got.map((g) => [g.id, g.entries.map((e) => e.id)]),
    [
      ['disk', ['media-retention']],
      ['placement', ['placement']],
    ],
  );
});

test('a section that lost some says why; one it emptied goes; one untouched is as it was', () => {
  const sections = [
    { id: 'resources', note: '', groups: [group('disk', 'disk-usage', 'media-retention')] },
    { id: 'transfer', note: '', groups: [group('transfer', 'export', 'import')] },
    { id: 'general', note: '', groups: [group('appearance', 'appearance')] },
  ];
  const got = withoutServerSettings(sections, (s) => ({ ...s, note: 'why' }));
  assert.deepEqual(
    got.map((s) => [s.id, s.note, s.groups.flatMap((g) => g.entries.map((e) => e.id))]),
    [
      ['resources', 'why', ['media-retention']],
      ['general', '', ['appearance']],
    ],
  );
  assert.equal(got[1], sections[2]);
});

test('nothing a server answers is left out', () => {
  for (const id of ['placement', 'appearance', 'media-retention', 'pools', 'connectors']) assert.equal(serverSettings.has(id), false, id);
});

test('a 501 not-on-server is told from other errors, and the reason names the pool', () => {
  const refused = Object.assign(new Error('Snapshots: not available on an AgentBox server, which has no Incus and runs every agent on the pool team'), { status: 501, code: T.ErrorNotOnServer });
  assert.equal(isNotOnServer(refused), true);
  assert.equal(isNotOnServer(Object.assign(new Error('boom'), { status: 500 })), false);
  assert.equal(isNotOnServer('not-on-server'), false);
  assert.match(serverReason({ pool: 'team', hub: 'https://hub.acme.dev' }), /team/);
});

test('a refusal is said in the app’s words when its feature is known, else in the daemon’s', async () => {
  const { notOnServerSentence } = await import('./server.ts');
  const { setLanguage } = await import('../../shared/i18n/index.ts');
  const daemon = 'Snapshots: not available on an AgentBox server, which has no Incus and runs every agent on the pool team';
  setLanguage('pt-BR');
  try {
    assert.match(notOnServerSentence(T.ServerFeatureSnapshots, daemon), /^Snapshots não estão disponíveis num servidor AgentBox/);
    assert.match(notOnServerSentence(T.ServerFeaturePlacement, daemon), /pool/);
    assert.equal(notOnServerSentence('something-newer', daemon), daemon);
    assert.equal(notOnServerSentence(undefined, daemon), daemon);
    assert.equal(notOnServerSentence('constructor', daemon), daemon);
    assert.equal(notOnServerSentence('toString', daemon), daemon);
  } finally {
    setLanguage('en-US');
  }
  assert.match(notOnServerSentence(T.ServerFeatureSnapshots, daemon), /^Snapshots aren’t available/);
});

test('every feature the API names has the app’s own words', async () => {
  const { notOnServerSentence } = await import('./server.ts');
  for (const [name, feature] of Object.entries(T)) {
    if (!name.startsWith('ServerFeature')) continue;
    assert.notEqual(notOnServerSentence(feature as string, 'daemon'), 'daemon', name);
  }
});
