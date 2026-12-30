// Settings → Other AgentBoxes against fixtures (?settings=agentboxes&share=many): several
// paired AgentBoxes, thirty-odd projects to choose from, and two AgentBoxes
// sharing theirs with this one. It answers what the daemon's /v1/share routes
// would (internal/daemon/sharepeers.go, shareremote.go, shareactivity.go),
// keeping what is changed, and a pairing link is taken by "Dana's laptop" a
// few seconds after it is made, as if pasted there. Not part of the app.
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api.ts';

type Answer = { status: number; body: string; contentType: string };
type Request = (method: string, path: string, body?: unknown) => Promise<unknown>;

const NAMES = [
  'agentbox', 'pawly', 'billing-api', 'checkout-web', 'design-system', 'docs-site', 'mobile-app', 'infra',
  'data-pipeline', 'ml-ranking', 'search-service', 'notifications', 'auth-gateway', 'admin-console', 'marketing-site',
  'analytics', 'feature-flags', 'payments-ledger', 'support-bot', 'status-page', 'terraform-modules', 'helm-charts',
  'ios-widgets', 'android-wear', 'recommendations', 'image-resizer', 'email-templates', 'onboarding-flow',
  'partner-portal', 'pricing-engine', 'audit-log', 'scheduler', 'video-transcoder', 'geo-service', 'i18n-strings',
  'legacy-monolith',
];

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

export function shareFixture(inner: Request, queryClient: QueryClient, empty = false): (method: string, path: string, body?: unknown) => Promise<Answer | undefined> {
  const answer = (value: unknown, status = 200): Answer => ({ status, body: value === undefined ? '' : JSON.stringify(value), contentType: 'application/json' });
  const parse = <V>(body: unknown) => (typeof body === 'string' ? JSON.parse(body) : body) as V;
  const usage = (tokens: number, agentMinutes: number): T.SharePeerUsage => ({ tokens, costUsd: 0, agentMinutes });
  let st: T.ShareStatus = {
    name: 'Leandro’s workstation',
    slots: 4,
    ready: true,
    peers: [
      { id: 'peer_ana', name: 'Ana’s MacBook', paired: ago(60 * 24 * 21), lastSeen: ago(1), online: true, lastAddr: '192.168.1.34', allProjects: false, projects: ['agentbox', 'pawly', 'design-system'], slots: -1, running: 2, access: 'full', ownMachine: true, machine: true, sync: false, agents: false, usage: usage(4_820_000, 312) },
      { id: 'peer_bob', name: 'Bob (build box)', paired: ago(60 * 24 * 9), lastSeen: ago(60 * 26), online: false, lastAddr: '10.0.0.12', allProjects: true, projects: [], slots: 8, running: 0, access: 'chat', ownMachine: false, machine: false, sync: true, agents: true, usage: usage(1_200_000, 41) },
      { id: 'peer_carol', name: 'Carol’s ThinkPad', paired: ago(60 * 24 * 2), lastSeen: ago(60 * 3), online: false, allProjects: false, projects: NAMES.filter((_, i) => i % 3 === 0), slots: 2, running: 1, access: 'full', ownMachine: false, machine: false, sync: false, agents: false, usage: usage(310_000, 18) },
      { id: 'peer_dev', name: 'CI runner', paired: ago(30), lastSeen: '', online: false, allProjects: false, projects: [], slots: 0, running: 0, access: 'view', ownMachine: false, machine: false, sync: false, agents: false, usage: usage(0, 0) },
    ],
    remotes: [
      { id: 'remote_ana', name: 'Ana’s MacBook', url: 'https://ana-macbook.tail1234.ts.net', paired: ago(60 * 24 * 20), projects: 3, leadProjects: [], machine: true, access: 'chat' },
      { id: 'remote_eve', name: 'Eve’s studio', url: 'https://quiet-river-1234.trycloudflare.com', paired: ago(60 * 24 * 4), projects: 1, access: 'view', error: 'not reachable since 09:12: connection refused', leadProjects: [], machine: false, machineError: 'its AgentBox is offline' },
    ],
  };
  // ?share=none: nothing paired either way.
  if (empty) st = { ...st, peers: [], remotes: [] };
  const remoteProjects: [string, string, string][] = empty ? [] : [
    ['remote_ana', 'Ana’s MacBook', 'portfolio'],
    ['remote_ana', 'Ana’s MacBook', 'thesis-notes'],
    ['remote_ana', 'Ana’s MacBook', 'game-jam'],
    ['remote_eve', 'Eve’s studio', 'synth-plugin'],
  ];
  const kinds = ['create-agent', 'prompt', 'message', 'merge', 'open-terminal', 'answer', 'review', 'stop-agent'];
  // The projects are seeded before the first request; they're swapped once.
  let projects: T.Project[] | null = null;
  const withProjects = (base: T.Project) => {
    const local = NAMES.map((name, i) => ({ ...base, name, displayName: name, position: i, remote: undefined }));
    const remote = remoteProjects.map(([id, owner, name], i) => ({ ...base, name: `${id}~${name}`, displayName: name, position: 100 + i, remote: { id, owner, access: 'full', ...(id === 'remote_eve' && { fetchedAt: ago(60 * 14), stale: true }) } }));
    return [...local, ...remote];
  };
  const swap = setInterval(() => {
    const seeded = queryClient.getQueryData<T.Project[]>(['projects']);
    if (!seeded?.[0] || seeded === projects) return;
    projects ??= withProjects(seeded[0]);
    queryClient.setQueryData(['projects'], projects);
  }, 100);
  setTimeout(() => clearInterval(swap), 10_000);
  return async (method, path, body) => {
    if (method === 'GET' && path === '/v1/projects') {
      if (!projects) {
        const res = (await inner(method, path, body)) as Answer;
        projects = withProjects((JSON.parse(res.body) as T.Project[])[0]);
      }
      return answer(projects);
    }
    if (method === 'GET' && path === '/v1/share') return answer(st);
    if (method === 'PATCH' && path === '/v1/share') {
      st = { ...st, ...parse<T.UpdateShareRequest>(body) };
      return answer(st);
    }
    if (method === 'POST' && path === '/v1/share/pairings') {
      // The daemon's share event, when the other AgentBox takes it.
      setTimeout(() => {
        st = { ...st, peers: [{ id: 'peer_dana', name: 'Dana’s laptop', paired: new Date().toISOString(), lastSeen: new Date().toISOString(), online: true, allProjects: false, projects: [], slots: -1, running: 0, access: 'full', ownMachine: false, machine: false, sync: false, agents: false, usage: usage(0, 0) }, ...st.peers] };
        void queryClient.invalidateQueries({ queryKey: ['share'] });
      }, 8_000);
      const link = 'https://3fa9c0e1d2b4a5968778695a.agentbox.dev/#share=k7Q2mXp9Lr4vT8wZ';
      return answer({ link, links: [link], expires: new Date(Date.now() + 10 * 60_000).toISOString() } satisfies T.SharePairing);
    }
    const peer = /^\/v1\/share\/peers\/([^/]+)(\/activity)?/.exec(path);
    if (peer) {
      const id = decodeURIComponent(peer[1]);
      if (peer[2]) {
        const p = st.peers.find((x) => x.id === id);
        const n = !p || p.usage.tokens === 0 ? 0 : 14;
        return answer(
          Array.from({ length: n }, (_, i): T.ShareActivity => ({ id: i + 1, at: ago(i * 47 + 3), kind: kinds[i % kinds.length], project: p?.allProjects ? NAMES[i % 5] : p?.projects[i % p.projects.length], agent: `agent-${String(40 - i).padStart(2, '0')}`, detail: kinds[i % kinds.length] === 'merge' ? String(800 + i) : undefined })),
        );
      }
      if (method === 'PATCH') {
        const req = parse<T.UpdateSharePeerRequest>(body);
        st = { ...st, peers: st.peers.map((p) => (p.id === id ? { ...p, ...req } : p)) };
        return answer(st.peers.find((p) => p.id === id));
      }
      if (method === 'DELETE') {
        st = { ...st, peers: st.peers.filter((p) => p.id !== id) };
        return answer(undefined);
      }
    }
    if (method === 'POST' && path === '/v1/share/remotes') {
      const r: T.ShareRemote = { id: 'remote_new', name: 'Frank’s desktop', url: 'https://frank.example.com', paired: new Date().toISOString(), projects: 2, leadProjects: [], machine: false };
      st = { ...st, remotes: [...st.remotes, r] };
      return answer(r);
    }
    const remote = /^\/v1\/share\/remotes\/([^/]+)$/.exec(path);
    if (remote && method === 'DELETE') {
      st = { ...st, remotes: st.remotes.filter((r) => r.id !== decodeURIComponent(remote[1])) };
      return answer(undefined);
    }
    return undefined;
  };
}
