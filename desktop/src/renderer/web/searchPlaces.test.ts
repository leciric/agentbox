import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as T from '../../shared/api.ts';
import { kindsOf, searchFilters, searchPlace } from './searchPlaces.ts';

const at = (kind: string, hit: Partial<T.SearchHit>) => searchPlace({ kind, hit: { id: 'x', title: '', ...hit } });

test('each result opens its screen', () => {
  assert.deepEqual(at(T.SearchProjects, { id: 'my app', project: 'my app' })?.route, { kind: 'project', project: 'my app' });
  assert.deepEqual(at(T.SearchAgents, { id: 'my app/agent-1' })?.route, { kind: 'agent', ref: 'my app/agent-1' });
  assert.deepEqual(at(T.SearchPulls, { id: '12', project: 'my app', tag: 'open' })?.route, { kind: 'pulls', project: 'my app', pr: 12 });
  assert.deepEqual(at(T.SearchPulls, { id: '9', project: 'my app', tag: 'merged' })?.route, { kind: 'pullFiles', project: 'my app', pr: 9 });
});

test('a message opens its chat, at itself', () => {
  const agent = at(T.SearchChats, { id: 'm1', project: 'my app', agent: 'agent-1' });
  assert.deepEqual(agent?.route, { kind: 'agent', ref: 'my app/agent-1' });
  assert.equal(agent?.reveal?.chat?.item, 'm1');
  assert.deepEqual(at(T.SearchChats, { id: 'm1', project: 'my app', agent: 'agent-1', archived: true })?.route, { kind: 'archived', ref: 'my app/agent-1' });
  const lead = at(T.SearchChats, { id: 'm2', project: T.HomeProject, session: 's1' });
  assert.deepEqual(lead?.route, { kind: 'project', project: T.HomeProject });
  assert.equal(lead?.reveal?.session?.id, 's1');
});

test('a lead is a session of its project, not an agent', () => {
  const closed = at(T.SearchChats, { id: 'm3', project: 'my app', agent: 'lead.release', archived: true });
  assert.deepEqual(closed?.route, { kind: 'project', project: 'my app' });
  assert.deepEqual(closed?.reveal, { chat: { project: 'my app', agent: undefined, item: 'm3', query: undefined, session: 'release' }, session: { project: 'my app', id: 'release' } });
  assert.equal(at(T.SearchChats, { id: 'm3', project: 'my app', agent: 'lead' })?.reveal?.session?.id, 'main');
});

test('nothing asks for, or opens, what a phone may not read', () => {
  const may = [T.SearchProjects, T.SearchAgents, T.SearchChats, T.SearchPulls] as string[];
  for (const f of searchFilters) for (const k of kindsOf(f)) assert.ok(may.includes(k), k);
  for (const k of [T.SearchMemories, T.SearchNotes, T.SearchConnectors, T.SearchSkills]) assert.equal(at(k, {}), undefined);
});
