import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseRoute, projectOf, routeHash, samePlace, type Route } from './route.ts';

test('every screen survives its fragment, a name with a space too', () => {
  const routes: Route[] = [
    { kind: 'list' },
    { kind: 'project', project: 'my app' },
    { kind: 'agent', ref: 'my app/agent-12' },
    { kind: 'pulls', project: 'agentbox' },
    { kind: 'pulls', project: 'agentbox', pr: 482 },
    { kind: 'media', project: 'my app' },
    { kind: 'pullFiles', project: 'my app', pr: 482 },
    { kind: 'notifications' },
    { kind: 'project', project: 'my app', tab: 'agents' },
    { kind: 'agent', ref: 'my app/agent-12', tab: 'changes' },
    { kind: 'agent', ref: 'my app/agent-12', tab: 'evidence' },
    { kind: 'agent', ref: 'my app/agent-12', tab: 'pr' },
    { kind: 'agent', ref: 'my app/agent-12', tab: 'pages' },
    { kind: 'archived', ref: 'my app/agent-9' },
    { kind: 'archived', ref: 'my app/agent-9', tab: 'evidence' },
    { kind: 'pages', project: 'my app' },
    { kind: 'page', project: 'my app', id: 'Q3_x-1' },
    { kind: 'issues', project: 'my app' },
    { kind: 'search' },
  ];
  for (const route of routes) assert.deepEqual(parseRoute(routeHash(route)), route.kind === 'pulls' && !route.pr ? { ...route, pr: undefined } : route);
});

test('a fragment that names no screen is the list', () => {
  for (const hash of ['', '#', '#/', '#/a/only-project', '#/x/y', '#/p/', '#/m/', '#/past/only-project', '#/pages/', '#/issues/']) assert.deepEqual(parseRoute(hash), { kind: 'list' });
  assert.deepEqual(parseRoute('#/pr/agentbox/not-a-number'), { kind: 'pulls', project: 'agentbox', pr: undefined });
  assert.deepEqual(parseRoute('#/pr/agentbox/x/files'), { kind: 'pulls', project: 'agentbox', pr: undefined });
});

test('a fragment that would break the page, or split a name, is the list', () => {
  assert.deepEqual(parseRoute('#/a/%E0%A4%A/x'), { kind: 'list' });
  assert.deepEqual(parseRoute('#/a/agent%20box/a%2Fb'), { kind: 'list' });
});

test('the Home chat is a project route like any other', () => {
  const route = { kind: 'project', project: '_home' } as const;
  assert.deepEqual(parseRoute(routeHash(route)), route);
});

test('to-dos are a tab of the project, and its schedules a screen of their own', () => {
  assert.deepEqual(parseRoute('#/p/my%20app/todos'), { kind: 'project', project: 'my app', tab: 'todos' });
  assert.equal(routeHash({ kind: 'schedules', project: 'my app' }), '#/sc/my%20app');
  assert.deepEqual(parseRoute('#/sc/my%20app'), { kind: 'schedules', project: 'my app' });
  assert.deepEqual(parseRoute('#/sc'), { kind: 'list' });
});

test('usage is every project, or one', () => {
  assert.equal(routeHash({ kind: 'usage' }), '#/u');
  assert.deepEqual(parseRoute('#/u'), { kind: 'usage', project: undefined });
  assert.deepEqual(parseRoute('#/u/'), { kind: 'usage', project: undefined });
  const one = { kind: 'usage', project: 'my app' } as const;
  assert.deepEqual(parseRoute(routeHash(one)), one);
});

test('a link from before the tabs opens the chat, and so does a tab it has no word for', () => {
  assert.deepEqual(parseRoute('#/p/agentbox'), { kind: 'project', project: 'agentbox' });
  assert.deepEqual(parseRoute('#/a/agentbox/agent-12'), { kind: 'agent', ref: 'agentbox/agent-12' });
  assert.deepEqual(parseRoute('#/p/agentbox/later'), { kind: 'project', project: 'agentbox' });
  assert.deepEqual(parseRoute('#/a/agentbox/agent-12/agents'), { kind: 'agent', ref: 'agentbox/agent-12' });
});

test('the tabs of a project, or of an agent, are one place', () => {
  assert.ok(samePlace(parseRoute('#/p/agentbox'), parseRoute('#/p/agentbox/agents')));
  assert.ok(samePlace(parseRoute('#/pr/agentbox/12'), parseRoute('#/p/agentbox')));
  assert.ok(samePlace(parseRoute('#/a/agentbox/agent-1'), parseRoute('#/a/agentbox/agent-1/changes')));
  assert.ok(!samePlace(parseRoute('#/a/agentbox/agent-1'), parseRoute('#/a/agentbox/agent-2')));
  assert.ok(!samePlace(parseRoute('#/a/agentbox/agent-1'), parseRoute('#/p/agentbox')));
  assert.ok(!samePlace(parseRoute('#/m/agentbox'), parseRoute('#/p/agentbox')));
  assert.ok(samePlace(parseRoute('#/past/agentbox/agent-1'), parseRoute('#/past/agentbox/agent-1/evidence')));
  assert.ok(!samePlace(parseRoute('#/past/agentbox/agent-1'), parseRoute('#/a/agentbox/agent-1')));
});

test('the project a screen is in', () => {
  assert.equal(projectOf(parseRoute('#/a/my%20app/agent-1/pr')), 'my app');
  assert.equal(projectOf(parseRoute('#/pr/agentbox/3/files')), 'agentbox');
  assert.equal(projectOf(parseRoute('#/past/my%20app/agent-1')), 'my app');
  assert.equal(projectOf(parseRoute('#/u')), undefined);
  assert.equal(projectOf(parseRoute('#/n')), undefined);
});
