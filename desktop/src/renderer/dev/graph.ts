import * as T from '../../shared/api.ts';

// fixtureGraph is the dev preview's GET /v1/graph (?app=home, Dashboard tab):
// four projects, a stack three deep, a fan-out, the sessions that made
// agents, a pool and another machine, and leads that talked. retired adds two
// past agents, one stacked on a live one.
export function fixtureGraph(path: string): T.Graph {
  const q = new URLSearchParams(path.split('?')[1] ?? '');
  const retired = q.get('retired') === '1';
  const days = Number(q.get('days')) || 7;
  const project = (name: string, title: string, placement = 'local'): T.GraphNode => ({ id: `project:${name}`, kind: T.GraphProject, project: name, name, title, placement });
  const agent = (p: string, name: string, title: string, status: string, placement = 'local', extra: Partial<T.GraphNode> = {}): T.GraphNode => ({
    id: `agent:${p}/${name}`, kind: T.GraphAgent, project: p, name, title, ref: `${p}/${name}`, status, placement, ...extra,
  });
  const session = (p: string, id: string, title: string): T.GraphNode => ({ id: `session:${p}/${id}`, kind: T.GraphSession, project: p, name: id, title, status: 'open' });
  const edge = (kind: string, source: string, target: string, weight = 1): T.GraphEdge => ({ id: `${kind}:${source}->${target}`, kind, source, target, weight });

  const nodes: T.GraphNode[] = [
    project('storefront', 'Storefront'),
    project('payments-api', 'Payments API', 'pool:spot'),
    project('mobile', 'Mobile app'),
    project('docs', 'Docs'),
    project(T.HomeProject, 'Home'),
    session('storefront', 'checkout', 'Checkout redesign'),
    agent('storefront', 'agent-41', 'Cart drawer', 'running'),
    agent('storefront', 'agent-42', 'Cart totals', 'running'),
    agent('storefront', 'agent-43', 'Promo codes', 'stopped'),
    agent('storefront', 'agent-44', 'Search filters', 'running', 'pool:spot'),
    session('payments-api', 'limits', 'Rate limits'),
    { id: 'group:g1', kind: T.GraphGroup, project: 'payments-api', name: 'g1', title: 'Rate limits', status: 'open' },
    agent('payments-api', 'agent-17', 'Rate limits · A', 'running', 'pool:spot'),
    agent('payments-api', 'agent-18', 'Rate limits · B', 'running', 'pool:spot'),
    agent('payments-api', 'agent-19', 'Webhook retries', 'paused', 'pool:spot'),
    session('mobile', 'release', 'Release 2.4'),
    agent('mobile', 'agent-07', 'Offline mode', 'running'),
    { id: 'remote:mobile/m1/agent-03', kind: T.GraphAgent, project: 'mobile', name: 'agent-03', title: 'Push notifications', status: 'working', placement: 'machine:studio-mac' },
  ];
  const edges: T.GraphEdge[] = [
    edge(T.GraphMade, 'session:storefront/checkout', 'agent:storefront/agent-41'),
    edge(T.GraphMade, 'session:storefront/checkout', 'agent:storefront/agent-43'),
    edge(T.GraphStack, 'agent:storefront/agent-41', 'agent:storefront/agent-42'),
    edge(T.GraphStack, 'agent:storefront/agent-42', 'agent:storefront/agent-43'),
    edge(T.GraphMade, 'session:payments-api/limits', 'agent:payments-api/agent-17'),
    edge(T.GraphMade, 'session:payments-api/limits', 'agent:payments-api/agent-18'),
    edge(T.GraphFanOut, 'group:g1', 'agent:payments-api/agent-17'),
    edge(T.GraphFanOut, 'group:g1', 'agent:payments-api/agent-18'),
    edge(T.GraphMade, 'session:mobile/release', 'agent:mobile/agent-07'),
    edge(T.GraphMessages, 'project:payments-api', 'project:storefront', days >= 7 ? 14 : 3),
    edge(T.GraphMessages, 'project:mobile', 'project:payments-api', days >= 7 ? 5 : 1),
    edge(T.GraphMessages, `project:${T.HomeProject}`, 'project:storefront', 9),
    edge(T.GraphMessages, `project:${T.HomeProject}`, 'project:payments-api', 6),
    edge(T.GraphMessages, `project:${T.HomeProject}`, 'project:mobile', 4),
  ];
  if (retired) {
    nodes.push(agent('storefront', 'agent-38', 'Cart API client', 'retired', 'local', { retired: true }));
    nodes.push(agent('mobile', 'agent-05', 'Login screen', 'retired', 'local', { retired: true }));
    edges.push(edge(T.GraphStack, 'agent:storefront/agent-38', 'agent:storefront/agent-41'));
  }
  return { nodes, edges, since: new Date(Date.now() - days * 86_400_000).toISOString(), days };
}
