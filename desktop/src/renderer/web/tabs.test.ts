import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseRoute, routeHash } from './route.ts';
import { agentTabs, archivedTabs, projectTabs } from './tabs.ts';

test('a project has its chat, its agents, its to-dos and, with pull requests, its PRs', () => {
  const tabs = projectTabs('my app', { agents: 4, needs: true, todos: 3, pulls: { count: 2 } });
  assert.deepEqual(tabs.map((x) => [x.id, x.count, x.dot]), [['chat', undefined, undefined], ['agents', 4, 'needs'], ['todos', 3, undefined], ['pulls', 2, undefined]]);
  assert.deepEqual(projectTabs('my app', { agents: 0 }).map((x) => x.id), ['chat', 'agents', 'todos']);
});

test('the Home chat is a chat alone', () => {
  assert.deepEqual(projectTabs('_home', { home: true, agents: 0, pulls: {} }).map((x) => x.id), ['chat']);
});

test('an agent has a PR tab only with one, coloured by its checks while it is open', () => {
  assert.deepEqual(agentTabs('app/agent-1', {}).map((x) => x.id), ['chat', 'changes', 'evidence']);
  const pr = agentTabs('app/agent-1', { pr: { number: 7, checks: 'failing', state: 'open' } }).at(-1)!;
  assert.equal(pr.id, 'pr');
  assert.match(pr.label, /#7/);
  assert.equal(pr.checks, 'failing');
  assert.equal(agentTabs('app/agent-1', { pr: { number: 7, checks: 'failing', state: 'merged' } }).at(-1)!.checks, undefined);
});

test('an agent has a Pages tab only once it made some', () => {
  assert.ok(!agentTabs('app/agent-1', { pages: 0 }).some((x) => x.id === 'pages'));
  assert.equal(agentTabs('app/agent-1', { pages: 2 }).find((x) => x.id === 'pages')?.count, 2);
});

test('every tab has an address of its own that opens it', () => {
  for (const tab of [...projectTabs('my app', { agents: 1, pulls: {} }), ...archivedTabs('my app/agent-1'), ...agentTabs('my app/agent-1', { pages: 1, pr: { number: 7, checks: '', state: 'open' } })]) {
    const back = parseRoute(routeHash(tab.route));
    assert.equal(back.kind, tab.route.kind);
    assert.equal('tab' in back ? back.tab : undefined, 'tab' in tab.route ? tab.route.tab : undefined);
  }
});
