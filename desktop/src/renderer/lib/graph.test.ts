import assert from 'node:assert/strict';
import { test } from 'node:test';
import ELK from 'elkjs/lib/elk.bundled.js';
import * as T from '../../shared/api.ts';
import { counts, fromElk, placementOf, strokeWidth, targetOf, toElk, visible } from './graph.ts';

const node = (n: Partial<T.GraphNode> & { id: string; kind: string; project: string }): T.GraphNode => ({ name: n.id, ...n });
const edge = (kind: string, source: string, target: string, weight = 1): T.GraphEdge => ({ id: `${kind}:${source}->${target}`, kind, source, target, weight });

// Two projects whose leads talked, a stack and a session in one, and an
// empty third project.
const graph: T.Graph = {
  since: '2026-11-27T00:00:00Z',
  days: 7,
  nodes: [
    node({ id: 'project:api', kind: T.GraphProject, project: 'api' }),
    node({ id: 'project:empty', kind: T.GraphProject, project: 'empty' }),
    node({ id: 'project:shop', kind: T.GraphProject, project: 'shop' }),
    node({ id: 'agent:shop/a1', kind: T.GraphAgent, project: 'shop', ref: 'shop/a1', placement: 'local' }),
    node({ id: 'agent:shop/a2', kind: T.GraphAgent, project: 'shop', ref: 'shop/a2', placement: 'pool:spot' }),
    node({ id: 'session:shop/main', kind: T.GraphSession, project: 'shop', name: 'main' }),
    node({ id: 'agent:api/b1', kind: T.GraphAgent, project: 'api', ref: 'api/b1', retired: true }),
  ],
  edges: [
    edge(T.GraphStack, 'agent:shop/a1', 'agent:shop/a2'),
    edge(T.GraphMade, 'session:shop/main', 'agent:shop/a1'),
    edge(T.GraphMessages, 'project:api', 'project:shop', 12),
  ],
};

test('placementOf reads local, a pool and another machine', () => {
  assert.deepEqual(placementOf(undefined), { kind: 'local', name: '' });
  assert.deepEqual(placementOf('local'), { kind: 'local', name: '' });
  assert.deepEqual(placementOf('pool:spot'), { kind: 'pool', name: 'spot' });
  assert.deepEqual(placementOf('machine:laptop'), { kind: 'machine', name: 'laptop' });
});

test('toElk boxes each project with what it holds and keeps edges at the root', () => {
  const elk = toElk(graph);
  assert.equal(elk.layoutOptions?.['elk.hierarchyHandling'], 'INCLUDE_CHILDREN');
  const shop = elk.children!.find((c) => c.id === 'project:shop')!;
  assert.deepEqual(shop.children!.map((c) => c.id), ['agent:shop/a1', 'agent:shop/a2', 'session:shop/main']);
  assert.equal(shop.width, undefined, 'a box with children is sized by ELK');
  const empty = elk.children!.find((c) => c.id === 'project:empty')!;
  assert.ok(empty.width! > 0 && empty.children!.length === 0);
  assert.equal(elk.edges!.length, 3);
});

test('visible leaves out empty projects unless asked for', () => {
  assert.deepEqual(visible(graph, { emptyProjects: true }).nodes.length, graph.nodes.length);
  const shown = visible(graph, { emptyProjects: false });
  assert.ok(!shown.nodes.some((n) => n.id === 'project:empty'));
  assert.equal(shown.edges.length, 3);
  // A project only joined by messages stays.
  const talking: T.Graph = { ...graph, nodes: graph.nodes.filter((n) => n.project !== 'api' || n.kind === T.GraphProject) };
  assert.ok(visible(talking, { emptyProjects: false }).nodes.some((n) => n.id === 'project:api'));
});

test('visible leaves Home and its edges out when home is false', () => {
  const node = (id: string, project: string, kind: string): T.GraphNode => ({ id, project, kind, name: id }) as T.GraphNode;
  const graph = {
    nodes: [node('project:home', T.HomeProject, T.GraphProject), node('project:api', 'api', T.GraphProject), node('a1', 'api', T.GraphAgent)],
    edges: [{ id: 'e1', kind: T.GraphMessages, source: 'project:home', target: 'project:api' }, { id: 'e2', kind: T.GraphStack, source: 'a1', target: 'project:api' }],
  } as unknown as T.Graph;
  assert.equal(visible(graph, { emptyProjects: true }).nodes.length, 3);
  const shown = visible(graph, { emptyProjects: true, home: false });
  assert.deepEqual(shown.nodes.map((n) => n.id), ['project:api', 'a1']);
  assert.deepEqual(shown.edges.map((e) => e.id), ['e2']);
});

test('fromElk puts each project before what it holds, at positions ELK laid out', async () => {
  const laid = await new ELK().layout(toElk(graph));
  const { nodes, edges } = fromElk(graph, laid);
  assert.equal(nodes.length, graph.nodes.length);
  for (const n of nodes) {
    if (!n.parentId) continue;
    const parent = nodes.findIndex((p) => p.id === n.parentId);
    assert.ok(parent >= 0 && parent < nodes.indexOf(n), `${n.parentId} before ${n.id}`);
  }
  const shop = nodes.find((n) => n.id === 'project:shop')!;
  const a1 = nodes.find((n) => n.id === 'agent:shop/a1')!;
  const a2 = nodes.find((n) => n.id === 'agent:shop/a2')!;
  assert.equal(a1.parentId, 'project:shop');
  assert.equal(shop.data.count, 3);
  assert.ok(shop.style!.width >= a1.width! && shop.style!.height > a1.height!);
  assert.ok(a2.position.x > a1.position.x, 'a stacked agent stands to the right of its base');
  assert.ok(a1.position.y >= 44, 'below the project name');
  assert.deepEqual(edges.map((e) => e.type), [T.GraphStack, T.GraphMade, T.GraphMessages]);
});

test('strokeWidth grows with messages and stays bounded', () => {
  assert.equal(strokeWidth(edge(T.GraphStack, 'a', 'b')), 1.5);
  assert.equal(strokeWidth(edge(T.GraphMessages, 'a', 'b', 1)), 1.5);
  assert.ok(strokeWidth(edge(T.GraphMessages, 'a', 'b', 8)) > strokeWidth(edge(T.GraphMessages, 'a', 'b', 2)));
  assert.equal(strokeWidth(edge(T.GraphMessages, 'a', 'b', 100000)), 6);
});

test('counts and targetOf', () => {
  assert.deepEqual(counts(graph), { projects: 3, agents: 3, stacks: 1 });
  const find = (id: string) => graph.nodes.find((n) => n.id === id)!;
  assert.deepEqual(targetOf(find('agent:shop/a1')), { kind: 'agent', ref: 'shop/a1' });
  assert.deepEqual(targetOf(find('agent:api/b1')), { kind: 'pastAgents', ref: 'api/b1' });
  assert.deepEqual(targetOf(find('project:shop')), { kind: 'project', project: 'shop' });
  assert.deepEqual(targetOf(find('session:shop/main')), { kind: 'project', project: 'shop', session: 'main' });
  assert.deepEqual(targetOf(node({ id: 'remote:shop/m/x', kind: T.GraphAgent, project: 'shop' })), { kind: 'project', project: 'shop' });
  assert.deepEqual(targetOf(node({ id: 'group:g', kind: T.GraphGroup, project: 'api', name: 'g' })), { kind: 'group', id: 'g' });
  assert.deepEqual(targetOf(node({ id: 'project:' + T.HomeProject, kind: T.GraphProject, project: T.HomeProject })), { kind: 'homeChat' });
});
