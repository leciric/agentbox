// The daemon's answers for the phone's past agents, pages, issues, search,
// Resume all and Decline, for dev/phone.tsx: what each asks for changes what
// the next read answers, as the daemon would.
//
//   &hold=1   AgentBox stopped unexpectedly: Home has Resume all
import type { QueryClient } from '@tanstack/react-query';
import * as T from '../../shared/api';
import { PROJECT } from './fixtures';
import { seedIssues } from './issues';
import { resetSeen } from '../lib/pages';

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const hour = 3_600_000;

type World = {
  params: URLSearchParams;
  queryClient: QueryClient;
  projects: T.Project[];
  agents: T.Agent[];
  threads: Map<string, T.ChatThread>;
  notifications: T.Notification[];
  pulls: (project: string) => T.PullRequest[];
  agentOf: (name: string, project: string, over: Partial<T.Agent>) => T.Agent;
  settled: (id: string, ask: string, answer: string, took: number, ago: number) => T.ChatItem[];
  emit: (type: string, data: unknown) => void;
};

export function phoneScreens(w: World) {
  resetSeen();
  seedIssues(w.queryClient);
  const pr = (number: number, state: string, title: string): T.PullRequest => ({ number, state, title, url: `https://github.com/leciric/agentbox/pull/${number}`, checks: '', baseBranch: 'main' });
  const past = (name: string, title: string, archived: number, ask: string, said: string, p?: T.PullRequest): T.ArchivedAgent => {
    const ref = `${PROJECT}/${name}`;
    w.threads.set(ref, { agent: ref, seq: 1, session: { state: 'off', tool: 'claude', options: [], commands: [] }, items: w.settled(`${name}-u`, ask, said, 640_000, archived + hour) });
    return { ref, project: PROJECT, name, title, task: '', ai: 'claude', interface: 'chat', branch: `agentbox/${name}`, baseRef: 'main', baseCommit: '', createdAt: ago(archived + 6 * hour), archivedAt: ago(archived), pr: p, tokens: 0, costUsd: 0 };
  };
  let archived = [
    past('agent-41', 'Remember the last opened project', 2 * hour, 'Open the app on the project I had open.', 'It opens on the project you had open last. PR #471 was merged.', pr(471, 'merged', 'feat: the app opens on the project you had open')),
    past('agent-38', 'Retry the image download when a part fails its checksum halfway through', 20 * hour, 'Retry the download from the part that failed.', 'A failed part is downloaded again, up to three times. The pull request is still open.', pr(466, 'open', 'fix: retry a part of the base image that fails its checksum')),
    past('agent-33', '', 9 * 24 * hour, 'Would a SQLite queue be faster?', 'I measured both: the SQLite queue is slower under four writers, so I left the current one.'),
  ];
  let hold: T.RestartHold = w.params.get('hold') === '1' ? { unexpected: true, since: ago(120_000), agents: [`${PROJECT}/agent-12`, `${PROJECT}/agent-20`], chats: [`${PROJECT}/lead`] } : { agents: [], chats: [] };
  let jobs = 0;
  // job makes an agent a moment later, as the daemon's job does.
  const job = (kind: string, make: () => T.Agent): T.Job => {
    const started: T.Job = { id: `job-${++jobs}`, kind, target: PROJECT, status: T.JobRunning, createdAt: ago(0) };
    setTimeout(() => {
      const a = make();
      w.agents.push(a);
      w.emit(T.EventJob, { ...started, status: 'succeeded', result: { ref: a.ref, project: a.project, name: a.name, title: a.title } });
    }, 1800);
    return started;
  };
  const search = (q: URLSearchParams): T.SearchResults => {
    const query = q.get('q') ?? '';
    const words = query.toLowerCase().split(/\s+/).filter(Boolean);
    const has = (...fields: string[]) => words.every((x) => fields.join(' ').toLowerCase().includes(x));
    const kinds = q.get('kinds')?.split(',');
    const limit = Number(q.get('limit') ?? 5);
    const all: Record<string, T.SearchHit[]> = {
      [T.SearchProjects]: w.projects.filter((p) => has(p.name, p.displayName ?? '')).map((p) => ({ id: p.name, title: p.displayName ?? p.name, project: p.name })),
      [T.SearchAgents]: w.agents.filter((a) => has(a.title, a.name)).map((a) => ({ id: a.ref, title: a.title || a.name, project: a.project, agent: a.name, at: a.createdAt })),
      [T.SearchChats]: [...w.threads].flatMap(([ref, thread]) => {
        const [project, name] = ref.split('/');
        return thread.items
          .filter((it) => (it.kind === 'user' || it.kind === 'assistant') && it.text && it.text.toLowerCase().includes(query.toLowerCase()))
          .map((it) => ({ id: it.id, title: (it.text ?? '').slice(0, 140), tag: it.kind, project, agent: name === 'lead' ? undefined : name, at: it.createdAt, archived: archived.some((a) => a.ref === ref) || undefined }));
      }),
      [T.SearchPulls]: w.pulls(PROJECT).filter((p) => has(p.title, `#${p.number}`)).map((p) => ({ id: String(p.number), title: p.title, detail: `#${p.number}`, tag: p.state, project: PROJECT, at: ago(hour) })),
    };
    return { query, groups: Object.entries(all).filter(([k, hits]) => (!kinds || kinds.includes(k)) && hits.length > 0).map(([kind, hits]) => ({ kind, hits: hits.slice(0, limit), total: hits.length, more: hits.length > limit })) };
  };

  // Answers a request, or undefined for one that isn't these screens'.
  return (method: string, path: string, body: Record<string, unknown>): { value: unknown } | { error: string } | undefined => {
    const [route, qs] = path.split('?');
    const q = new URLSearchParams(qs);
    if (method === 'GET' && route === '/v1/archived-agents') return { value: archived.filter((a) => a.project === q.get('project')) };
    const one = /^\/v1\/archived-agents\/([^/]+)\/([^/]+)(?:\/(restore|continue))?$/.exec(route);
    if (one) {
      const a = archived.find((x) => x.name === one[2]);
      if (!a) return { error: `no past agent ${one[2]}` };
      if (method === 'GET') return { value: a };
      if (one[3] === 'restore')
        return {
          value: job('create', () => {
            archived = archived.filter((x) => x !== a);
            return w.agentOf(a.name, a.project, { title: a.title });
          }),
        };
      return {
        value: job('create', () => {
          const made = w.agentOf(`agent-5${jobs}`, a.project, { title: a.title, chat: 'running' });
          w.threads.set(made.ref, { agent: made.ref, seq: 1, session: { state: 'ready', tool: 'claude', options: [], commands: [] }, items: w.settled(`${made.name}-u`, String(body.message ?? 'Carry it on.'), 'Reading the branch to see where it stands.', 4_000, 1_000) });
          return made;
        }),
      };
    }
    if (method === 'GET' && route === '/v1/search') return { value: search(q) };
    if (method === 'GET' && route === '/v1/restart-hold') return { value: hold };
    if (method === 'POST' && route === '/v1/restart-hold/resume') {
      const done = { agents: hold.agents.length, chats: hold.chats.length };
      hold = { agents: [], chats: [] };
      return { value: done };
    }
    if (method === 'POST' && route === '/v1/notifications/seen') {
      for (const n of w.notifications) n.seen = true;
      return { value: { seen: w.notifications.length } };
    }
    // The finished agents' media (dev/review.tsx seeds an agent's at a time),
    // as a project's or an agent's list, to star and delete.
    const lists = () => w.queryClient.getQueriesData<T.MediaItem[]>({ queryKey: ['media'] }).filter((x): x is [string[], T.MediaItem[]] => Array.isArray(x[1]) && x[0].length === 2);
    if (method === 'GET' && route === `/v1/projects/${PROJECT}/media` && lists().length > 0) {
      const items = lists()
        .filter(([key]) => !q.get('agent') || key[1] === `${PROJECT}/${q.get('agent')}`)
        .flatMap(([, list]) => list)
        .filter((m) => !q.get('kind') || m.kind === q.get('kind'));
      return { value: { items } satisfies T.MediaPage };
    }
    const medium = method === 'PATCH' || method === 'DELETE' ? /^\/v1\/media\/([^/]+)$/.exec(route) : null;
    if (medium) {
      const [key, list] = lists().find(([, l]) => l.some((m) => m.id === medium[1])) ?? [];
      if (!key || !list) return { error: `no media ${medium[1]}` };
      const one = { ...list.find((m) => m.id === medium[1])!, favorite: body.favorite === true };
      w.queryClient.setQueryData(key, method === 'DELETE' ? list.filter((m) => m.id !== one.id) : list.map((m) => (m.id === one.id ? one : m)));
      return { value: one };
    }
    const declined = method === 'POST' ? /^\/v1\/agents\/([^/]+)\/([^/]+)\/decline$/.exec(route) : null;
    if (declined) {
      const i = w.agents.findIndex((a) => a.ref === `${declined[1]}/${declined[2]}`);
      if (i >= 0) w.agents.splice(i, 1);
      return { value: {} };
    }
    return undefined;
  };
}
