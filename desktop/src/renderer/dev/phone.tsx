// The phone's web app (web/PhoneApp.tsx) against made-up chats, for
// preview.tsx's ?phone= scenarios: two projects whose chats are in every
// state a phone shows — a turn running live (thinking, reading a file,
// running the tests, writing its answer, done, and again), a permission to
// give, a question, an error, work left in the background, an unread
// answer — with the connection to drop and get back.
//
//   ?phone=list             Home, every project (the default)
//   ?phone=agent20&tasks=many  agent-20's chat, fifteen tasks in the background
//                           (&tasks=one: a single short one)
//   ?phone=chat             agent-12's chat, its turn running live; its ⋯
//                           pauses, stops, retires it and sets its goal
//   ?phone=agent09          agent-09's chat, whose uncommitted work a retire refuses
//   ?phone=lead             the project's chat, rich blocks and code in it
//                           (&tabgroups=1: eleven sessions, three tab groups)
//   ?phone=agents           the project's Agents tab, its agents by state
//   ?phone=todos            its Todos tab: one with an agent, one to start, the done folded
//   ?phone=schedules        its schedules: one a night, one paused, one on an event, and their runs
//                           (dev/phoneWork.ts keeps both, and makes the agents they ask for)
//   ?phone=changes          agent-12's Changes tab: its files, each one's diff a tap away
//   ?phone=pr               agent-12's PR tab: #482, to merge, and its files
//   ?phone=notifications    the questions agents asked, behind Home's bell
//   ?phone=pulls            the project's PRs tab: its open pull requests, to merge one
//   ?phone=usage            usage: the VM's memory and CPU, the accounts' limits and tokens
//   ?phone=diff             #482's files, its first file's diff open: a line too
//                           wide for the phone scrolls inside the diff
//   ?phone=evidence         the project's chat ending on agent-15's and
//                           agent-17's finished work: the evidence cards,
//                           which open the review (dev/review.tsx's agents)
//   ?phone=review           agent-15's chat, finished: the review card over
//                           its composer, which opens the review
//   &scopes=read,answer     the phone's scopes (all six by default): without
//                           answer and merge the review can only look
//   ?phone=archived         agent-41's past chat, to restore or continue
//   ?phone=pages            the pages the project's agents made
//   ?phone=issues           the project's open issues
//   &read=offline           its pull requests and issues as last read, 14 hours ago
//   ?phone=search           search, across the projects
//   ?phone=frame            the list in a 390×844 frame in the middle of the
//                           page, for watching it on a wide screen
//   &controls=1             a button to drop the connection and get it back
//                           (beside the phone, with ?phone=frame)
//   &hold=1                 AgentBox stopped unexpectedly: Resume all (dev/phoneScreens.ts)
//   &still=1                no turn running live: the agent stays idle
//   &offline=1              starts with the connection dropped
//   &speech=fake            a made-up speech recogniser, for the composer's mic
//                           (it "hears" a sentence, word by word, and listens until the mic is tapped);
//                           =insecure is the plain-http LAN page, =none a
//                           browser with no speech API
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createRoot } from 'react-dom/client';
import { Toaster } from 'sonner';
import type { ConnectionState } from '../../preload';
import * as T from '../../shared/api';
import { TooltipProvider } from '../components/ui/tooltip';
import { connectEvents } from '../lib/events';
import { PhoneApp } from '../web/PhoneApp';
import { seen } from '../web/seen';
import { awaitingChat, awaitingTasks, buildFixtures, claudeLimits, PROJECT, projectTokenReport, richChat, seedMeterUsage } from './fixtures';
import { phoneSettings, phoneWork } from './phoneWork';
import { seedReview } from './review';
import { phoneScreens } from './phoneScreens';

const OTHER = 'reminders-app';
const at = (ago: number) => new Date(Date.now() - ago).toISOString();
// pulls is a project's open pull requests: passing, failing, running, a
// draft, and a title long enough to wrap; the other project has none.
const pulls = (project: string): T.ProjectPullRequests => ({
  project,
  canMerge: true,
  mergeMethods: ['squash'],
  // &read=offline: as last read, GitHub out of reach since.
  ...(new URLSearchParams(location.search).get('read') === 'offline' && { stale: true, fetchedAt: new Date(Date.now() - 14 * 3600_000).toISOString() }),
  pullRequests:
    project === OTHER
      ? []
      : [
          { number: 482, title: 'feat: the reminders page lists reminders by due date, and Snooze moves one to tomorrow', state: 'open', checks: 'passing', url: '', baseBranch: 'main', agent: 'agent-12', additions: 412, deletions: 38 },
          { number: 479, title: 'fix: a reminder due at midnight shows on the right day', state: 'open', checks: 'failing', url: '', baseBranch: 'main', agent: 'agent-09', additions: 23, deletions: 4 },
          { number: 477, title: 'refactor: one clock for every reminder', state: 'open', checks: 'pending', url: '', baseBranch: 'main', additions: 88, deletions: 120 },
          { number: 470, title: 'WIP: push notifications', state: 'open', checks: '', url: '', baseBranch: 'main', draft: true },
          // From a stranger's fork, which the user hasn't allowed.
          {
            number: 466, title: 'docs: fix a typo in the README', state: 'open', checks: 'passing', url: '', baseBranch: 'main', author: 'mallory-dev', fork: true,
            from: { repo: 'mallory-dev/agentbox', ownerId: 6666, authorId: 6666, trust: T.ForkUntrusted },
          },
        ],
});
// pullFiles is what #482 (any pull request here) changes, and patches each
// file's diff: a nested path, a line wider than a phone, an added file, a
// lockfile, a picture and a rename.
const pullFiles: T.PullRequestFiles = {
  files: [
    { path: 'web/src/reminders/ReminderList.tsx', status: 'modified', additions: 14, deletions: 3, hasDiff: true },
    { path: 'web/src/reminders/snooze.ts', status: 'added', additions: 21, deletions: 0, hasDiff: true },
    { path: 'web/src/reminders/dueDate.test.ts', previousPath: 'web/src/reminders/due.test.ts', status: 'renamed', additions: 4, deletions: 2, hasDiff: true },
    { path: 'package-lock.json', status: 'modified', additions: 362, deletions: 31, hasDiff: true },
    { path: 'docs/snooze.png', status: 'added', additions: 0, deletions: 0, hasDiff: false },
  ],
};
const patches: Record<string, string> = {
  'web/src/reminders/ReminderList.tsx': `@@ -1,9 +1,20 @@
 import { useQuery } from '@tanstack/react-query';
-import { listReminders } from './api';
+import { listReminders, snoozeReminder } from './api';
+import { byDueDate } from './dueDate';
 
 export function ReminderList() {
   const reminders = useQuery({ queryKey: ['reminders'], queryFn: listReminders });
-  return <ul>{reminders.data?.map((r) => <li key={r.id}>{r.title}</li>)}</ul>;
+  const sorted = [...(reminders.data ?? [])].sort(byDueDate);
+  return (
+    <ul className="reminders">
+      {sorted.map((r) => (
+        <li key={r.id} className="reminder" data-due={r.dueAt} aria-label={\`\${r.title}, due \${new Date(r.dueAt).toLocaleDateString()}\`}>
+          {r.title}
+          <button onClick={() => snoozeReminder(r.id)}>Snooze</button>
+        </li>
+      ))}
+    </ul>
+  );
 }
@@ -40,6 +51,9 @@ export function EmptyReminders() {
   return <p>Nothing due.</p>;
 }
+
+// A reminder snoozed today comes back tomorrow at the same time.
+export const snoozeDays = 1;
`,
  'web/src/reminders/snooze.ts': `@@ -0,0 +1,21 @@
+// snooze moves a reminder to the same time tomorrow.
+export function snooze(dueAt: Date): Date {
+  const next = new Date(dueAt);
+  next.setDate(next.getDate() + 1);
+  return next;
+}
`,
  'web/src/reminders/dueDate.test.ts': `@@ -1,6 +1,8 @@
-import { byDue } from './due';
+import { byDueDate } from './dueDate';
`,
  'package-lock.json': `@@ -1,4 +1,4 @@
-  "version": "0.3.0",
+  "version": "0.4.0",
`,
};
const session = (over: Partial<T.ChatSession> = {}): T.ChatSession => ({ state: 'ready', tool: 'claude', options: [], commands: [], ...over });

type Bridge = {
  request: (method: string, path: string, body?: unknown) => Promise<unknown>;
  onEvent: (fn: (event: unknown) => void) => () => void;
  connection: () => Promise<ConnectionState>;
  onConnection: (fn: (state: ConnectionState) => void) => () => void;
  renderUrl: (html: string, network: boolean) => Promise<string | null>;
};

function agentOf(name: string, project: string, over: Partial<T.Agent>): T.Agent {
  return {
    ref: `${project}/${name}`,
    project,
    name,
    title: '',
    instance: '',
    ai: 'claude',
    autonomous: true,
    branch: `agentbox/${name}`,
    baseRef: 'main',
    baseCommit: 'abc123',
    worktree: `/w/${name}`,
    source: 'main',
    claudeAccount: '',
    githubAccount: '',
    interface: 'claude',
    state: 'running',
    chat: 'ready',
    ip: '',
    createdAt: at(3_600_000),
    ...over,
  };
}

// A finished turn: your message, some work, and its answer.
function settled(id: string, ask: string, answer: string, took: number, ago: number, tools: Partial<T.ChatTool>[] = []): T.ChatItem[] {
  const start = ago + took;
  return [
    { id, turn: '', kind: 'user', text: ask, result: { state: 'completed', endedAt: at(ago) }, createdAt: at(start), updatedAt: at(ago) },
    ...tools.map((tool, i) => ({
      id: `${id}-t${i}`,
      turn: id,
      kind: 'tool',
      tool: { callId: `${id}-c${i}`, title: tool.command ?? tool.title ?? 'tool', kind: 'other', status: 'completed', ...tool },
      createdAt: at(start - 1000 * (i + 1)),
      updatedAt: at(start - 1000 * (i + 1)),
    })),
    { id: `${id}-a`, turn: id, kind: 'assistant', text: answer, createdAt: at(ago + 500), updatedAt: at(ago) },
  ] as T.ChatItem[];
}

export function startPhonePreview(mode: string, params: URLSearchParams): void {
  // web.html's viewport, which preview.html lacks: without it a phone lays
  // the page out 980 px wide and shrinks it.
  const viewport = document.createElement('meta');
  viewport.name = 'viewport';
  viewport.content = document.querySelector<HTMLMetaElement>('meta[name=viewport]')?.content || 'width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content';
  if (!document.head.querySelector('meta[name=viewport]')) document.head.append(viewport);
  const base = buildFixtures().projects[0];
  const projects: T.Project[] = [
    { ...base, name: PROJECT, displayName: 'AgentBox', section: 'sec-product' },
    { ...base, name: 'notes-app', displayName: 'Notes app', section: 'sec-product' },
    { ...base, name: OTHER, displayName: 'Reminders app', section: 'sec-side' },
    { ...base, name: 'blog', displayName: 'Blog' },
    { ...base, name: 'old-experiments', displayName: 'Old experiments' },
  ];
  // The desktop sidebar's folders and its hidden projects, which the phone's
  // list groups by.
  const sections = [
    { id: 'sec-product', name: 'Product', position: 0, collapsed: false, color: 'sky', description: '', createdAt: '' },
    { id: 'sec-side', name: 'Side projects', position: 1, collapsed: false, color: 'peach', description: '', createdAt: '' },
  ] satisfies T.Section[];
  const agents: T.Agent[] = [
    agentOf('agent-12', PROJECT, { title: 'Reminders page with tests', chat: 'running' }),
    agentOf('agent-09', PROJECT, { title: 'Clean up the build folder', chat: 'waiting' }),
    agentOf('agent-31', PROJECT, { title: 'Fix the login redirect', outcome: 'asking', outcomeNote: 'Should the redirect keep the query string?' }),
    agentOf('agent-20', PROJECT, { title: 'Watch CI on #301', background: ['gh run watch 1832'] }),
    agentOf('agent-04', PROJECT, { title: 'Translate the settings page', outcome: 'done' }),
    agentOf('agent-07', OTHER, { title: 'Flaky upload test', outcome: 'failed', outcomeNote: 'websocket: close 1006 (abnormal closure)' }),
    agentOf('agent-02', OTHER, { title: 'Dark mode for the calendar', state: 'stopped', chat: 'off' }),
  ];
  // ?phone=evidence and =review: dev/review.tsx's finished agents, their
  // media and pull requests.
  const reviewing = mode === 'evidence' || mode === 'review';
  if (reviewing) {
    agents.push(
      agentOf('agent-15', PROJECT, { title: 'Settings tabs no longer clip at 1024px', outcome: 'done', chat: 'ready' }),
      agentOf('agent-17', PROJECT, { title: 'Markdown previews in the sidebar', outcome: 'done', chat: 'ready' }),
    );
  }
  const lead = (project: string, chat: string, last?: T.ChatLine): T.ProjectChat => ({ project, ref: `${project}/lead`, started: true, chat, baseRef: 'main', last });
  const leads: Record<string, T.ProjectChat> = {
    [PROJECT]: lead(PROJECT, 'running', { kind: 'user', text: 'Check what agent-12 is doing and merge it once CI passes.', at: at(41_000) }),
    [OTHER]: lead(OTHER, 'ready', { kind: 'assistant', text: 'Two things: the flaky upload test (agent-07 stopped on it) and the calendar’s dark mode.', at: at(3_000_000) }),
    'notes-app': lead('notes-app', 'ready', { kind: 'assistant', text: 'Search now finds words inside code blocks. It’s in #88, merged.', at: at(9_000_000) }),
    blog: lead('blog', 'ready', { kind: 'user', text: 'Thanks, publish it on Monday.', at: at(90_000_000) }),
    _home: lead('_home', 'ready', { kind: 'assistant', text: 'AgentBox: agent-31 is asking about the login redirect. Reminders app: the flaky upload test failed.', at: at(120_000) }),
  };
  // What each agent's branch has (the fleet), the questions waiting, the
  // notifications they made and what is ready to review.
  const fleet: Record<string, Partial<T.FleetAgent>> = {
    'agent-12': { pr: pulls(PROJECT).pullRequests[0], changes: { files: 5, insertions: 412, deletions: 38 } as T.FleetAgent['changes'] },
    'agent-09': { pr: pulls(PROJECT).pullRequests[1], changes: { files: 2, insertions: 23, deletions: 4 } as T.FleetAgent['changes'] },
    'agent-04': { changes: { files: 3, insertions: 168, deletions: 84 } as T.FleetAgent['changes'] },
  };
  const questions = [{ id: 'q31', ref: `${PROJECT}/agent-31`, project: PROJECT, agent: 'agent-31', question: 'Should the redirect keep the query string? Keeping it is safer for deep links.', status: 'escalated', createdAt: at(400_000) }] as unknown as T.Question[];
  const notifications: T.Notification[] = [
    { id: 'n3', kind: 'question', project: PROJECT, agent: 'agent-31', ref: `${PROJECT}/agent-31`, title: 'Fix the login redirect', text: 'Should the redirect keep the query string? Keeping it is safer for deep links.', at: at(400_000) },
    { id: 'n2', kind: 'question', project: OTHER, agent: 'agent-07', ref: `${OTHER}/agent-07`, title: 'Flaky upload test', text: 'The upload server closes the socket after 30 s. May I raise its timeout?', at: at(5_000_000) },
    { id: 'n1', kind: 'question', project: 'notes-app', agent: 'agent-03', ref: 'notes-app/agent-03', title: 'Search in code blocks', text: 'Index the code blocks’ language too?', at: at(100_000_000), seen: true },
  ];

  // The chats, as the daemon holds them.
  const rich = richChat();
  const threads = new Map<string, T.ChatThread>();
  const put = (ref: string, items: T.ChatItem[], s: T.ChatSession = session()) => threads.set(ref, { agent: ref, seq: 1, session: s, items });
  put(`${PROJECT}/lead`, [
    ...rich.items.map((it) => ({ ...it, createdAt: at(600_000), updatedAt: at(590_000) })),
    { id: 'lu2', turn: '', kind: 'user', text: 'Check what agent-12 is doing and merge it once CI passes.', createdAt: at(41_000), updatedAt: at(41_000) },
    { id: 'lu2-t', turn: 'lu2', kind: 'tool', tool: { callId: 'x1', title: 'gh pr checks 302 --watch', kind: 'execute', command: 'gh pr checks 302 --watch', status: 'in_progress' }, createdAt: at(38_000), updatedAt: at(38_000) },
  ] as T.ChatItem[], session({ state: 'running', turnStartedAt: at(41_000) }));
  put(`${OTHER}/lead`, settled('ou1', 'What is left before the release?', 'Two things: the flaky upload test (agent-07 stopped on it) and the calendar’s dark mode.', 64_000, 3_000_000));
  put('_home/lead', settled('uh1', 'Which of my projects needs me most?', 'AgentBox: agent-31 is asking about the login redirect. Reminders app: the flaky upload test failed.', 52_000, 120_000));
  put(`${PROJECT}/agent-09`, [
    { id: 'u9', turn: '', kind: 'user', text: 'Clean the build folder and rebuild.', createdAt: at(80_000), updatedAt: at(80_000) },
    { id: 'p9', turn: 'u9', kind: 'permission', permission: { callId: 'c9', title: 'rm -rf build', options: [{ id: 'allow', name: 'Allow', kind: 'allow_once' }, { id: 'reject', name: 'Reject', kind: 'reject_once' }] }, createdAt: at(20_000), updatedAt: at(20_000) },
  ] as T.ChatItem[], session({ state: 'waiting', turnStartedAt: at(80_000) }));
  put(`${PROJECT}/agent-31`, settled('u31', 'Fix the login redirect.', 'I found two ways to fix it. **Should the redirect keep the query string?** Keeping it is safer for deep links.', 142_000, 400_000, [{ kind: 'read', title: 'Read auth.go', paths: ['/w/internal/auth.go'] }]));
  // With many tasks, one is a subagent: its card is in the chat for its chip to go to.
  const many = params.get('tasks') === 'many';
  const ci = settled('u20', 'Watch CI on #301.', 'CI is running; I’m watching it in the background.', 21_000, 200_000);
  if (many) ci.splice(1, 0, ...awaitingChat().items.filter((i) => i.id === 'w1s' || i.parent === 'w1s').map((i) => ({ ...i, turn: 'u20' })));
  put(`${PROJECT}/agent-20`, ci, session({ background: ['gh run watch 1832'], backgroundTasks: params.has('tasks') ? awaitingTasks() : undefined }));
  put(`${PROJECT}/agent-04`, settled('u4', 'Translate the settings page into Portuguese.', 'Done: 84 strings in `pt-BR.ts`, and the PR is #305.', 318_000, 90_000, [{ kind: 'edit', title: 'pt-BR.ts', paths: ['/w/desktop/src/shared/i18n/pt-BR.ts'] }]));
  put(`${OTHER}/agent-07`, [
    ...settled('u7', 'Find out why the upload test is flaky.', 'Looking at the retries now.', 95_000, 700_000),
    { id: 'e7', turn: 'u7', kind: 'error', text: 'websocket: close 1006 (abnormal closure)', createdAt: at(699_000), updatedAt: at(699_000) },
  ] as T.ChatItem[]);
  put(`${OTHER}/agent-02`, settled('u2', 'Dark mode for the calendar.', 'Paused here: the machine was stopped.', 30_000, 86_400_000));
  // agent-12's earlier turn, then the live one (below).
  put(`${PROJECT}/agent-12`, settled('u12a', 'Plan the reminders page.', 'Plan: an API under `/v1/reminders`, a page, and tests for both.', 47_000, 900_000, [
    { kind: 'search', title: 'routes' },
    { kind: 'read', title: 'Read router.go', paths: ['/w/internal/api/router.go'] },
  ]));

  if (reviewing) {
    const finished = (id: string, agent: string, ago: number): T.ChatItem => ({ id, turn: 'lf', kind: 'notice', hidden: true, finished: [`${PROJECT}/${agent}`], text: `${agent} finished.`, createdAt: at(ago), updatedAt: at(ago) });
    const thread = threads.get(`${PROJECT}/lead`)!;
    threads.set(`${PROJECT}/lead`, {
      ...thread,
      session: session(),
      items: [
        ...thread.items.filter((it) => it.kind !== 'tool'),
        finished('lf17', 'agent-17', 480_000),
        { id: 'lf17a', turn: 'lf', kind: 'assistant', text: 'agent-17 finished the markdown previews. It hasn’t opened a PR yet: its diff is on the review’s Changes tab.', createdAt: at(475_000), updatedAt: at(475_000) },
        finished('lf15', 'agent-15', 120_000),
        { id: 'lf15a', turn: 'lf', kind: 'assistant', text: 'agent-15 fixed Settings’ clipped tabs. PR #371 is green, and its recording walks all four sizes.', createdAt: at(115_000), updatedAt: at(115_000) },
      ] as T.ChatItem[],
    });
    leads[PROJECT] = lead(PROJECT, 'ready');
    put(`${PROJECT}/agent-15`, settled('u15', 'Fix the Settings tabs that clip at 1024px.', 'Fixed: the tabs wrap instead of clipping, checked at four sizes. PR #371 is green.', 412_000, 120_000, [
      { kind: 'edit', title: 'SettingsTabs.tsx', paths: ['/w/desktop/src/renderer/components/SettingsTabs.tsx'] },
    ]));
  }

  // What this phone read: agent-04's answer came after, so it is new.
  localStorage.removeItem('agentbox.phone.seen');
  seen.read(`${PROJECT}/agent-04`, at(600_000));

  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false, staleTime: 5_000 } } });

  // The bridge: the daemon's answers, its events and the connection.
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  const work = phoneWork({ project: PROJECT, agents, agentOf, emit: (type, data) => listeners.forEach((fn) => fn({ type, time: new Date().toISOString(), data })) });
  const answer = (value: unknown) => ({ status: 200, body: JSON.stringify(value), contentType: 'application/json' });
  const listeners = new Set<(event: unknown) => void>();
  const connListeners = new Set<(state: ConnectionState) => void>();
  let connection: ConnectionState = params.get('offline') === '1' ? { state: 'disconnected', error: "AgentBox on your computer isn't reachable" } : { state: 'connected' };
  const chatRef = (path: string) => {
    const lead = /^\/v1\/projects\/([^/]+)(?:\/sessions\/main)?\/chat$/.exec(path);
    if (lead) return `${decodeURIComponent(lead[1])}/lead`;
    const agent = /^\/v1\/agents\/([^/]+)\/([^/]+)\/chat$/.exec(path);
    return agent ? `${decodeURIComponent(agent[1])}/${decodeURIComponent(agent[2])}` : undefined;
  };
  const screens = phoneScreens({
    params,
    queryClient,
    projects,
    agents,
    threads,
    notifications,
    pulls: (project) => pulls(project).pullRequests,
    agentOf,
    settled,
    emit: (type, data) => {
      for (const fn of listeners) fn({ type, time: new Date().toISOString(), data });
    },
  });
  bridge.request = async (method, path, body) => {
    if (connection.state !== 'connected') return { status: 502, body: '{"error":"unreachable"}', contentType: 'application/json' };
    const [route] = path.split('?');
    if (method === 'GET' && route === '/v1/projects') return answer(projects);
    if (method === 'GET' && route === '/v1/agents') return answer(agents);
    if (method === 'GET' && route === '/v1/sections') return answer(sections);
    if (method === 'GET' && route === '/v1/sidebar') return answer({ hidden: ['old-experiments'] } satisfies T.SidebarLayout);
    if (method === 'GET' && route === '/v1/settings') return answer({ ...phoneSettings, language: params.get('lang') ?? 'en-US' });
    const leadOf = method === 'GET' ? /^\/v1\/projects\/([^/]+)(?:\/sessions\/main)?\/lead$/.exec(route) : null;
    if (leadOf) return answer(leads[decodeURIComponent(leadOf[1])]);
    // Claude Code signed in, as on a computer the phone was paired from: or
    // every composer says to log in first, over a permission to give.
    if (method === 'GET' && route === '/v1/auth') {
      return answer({ claude: true, codex: false, opencode: false, cursor: false, gemini: false, copilot: false, claudeAccounts: [{ name: 'default', default: true, savedAt: at(86_400_000) }], codexAccounts: [], openCodeAccounts: [], cursorAccounts: [], geminiAccounts: [], copilotAccounts: [], github: true, githubAccounts: [], gitlabHosts: [] } satisfies T.AuthStatus);
    }
    // The Usage screen: the project's ledger, two accounts' limits (the VM's
    // memory and CPU are seedMeterUsage's, answered by the dev bridge).
    if (method === 'GET' && route === '/v1/tokens') return answer(projectTokenReport());
    // The composer's Claude organization skills, none here.
    if (method === 'GET' && route === '/v1/org-skills') return answer([]);
    if (method === 'GET' && route === '/v1/limits') return answer(path.includes('tool=codex') ? [] : claudeLimits(true));
    // The review's agents' media, as dev/review.tsx seeded it, and their
    // pull requests (its bridge, below).
    const mediaOf = reviewing && method === 'GET' ? /^\/v1\/agents\/([^/]+)\/([^/]+)\/media$/.exec(route) : null;
    if (mediaOf) return answer(queryClient.getQueryData(['media', `${decodeURIComponent(mediaOf[1])}/${decodeURIComponent(mediaOf[2])}`]) ?? []);
    if (reviewing && method === 'GET' && route === `/v1/projects/${PROJECT}/media/counts`) {
      const agent = new URLSearchParams(path.split('?')[1]).get('agent') ?? '';
      const items = queryClient.getQueryData<T.MediaItem[]>(['media', `${PROJECT}/${agent}`]) ?? [];
      const kinds: Record<string, number> = {};
      for (const m of items) kinds[m.kind] = (kinds[m.kind] ?? 0) + 1;
      return answer({ total: items.length, bytes: 0, kinds, favorites: 0, unseen: 0, agents: [], projects: [], matching: items.length, matchingBytes: 0 } satisfies T.MediaCounts);
    }
    const pullsOf = method === 'GET' && !(reviewing && route === `/v1/projects/${PROJECT}/pulls`) ? /^\/v1\/projects\/([^/]+)\/pulls$/.exec(route) : null;
    if (pullsOf) return answer(pulls(decodeURIComponent(pullsOf[1])));
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/pulls\/[0-9]+\/files$/.test(route)) return answer(pullFiles);
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/pulls\/[0-9]+\/diff$/.test(route)) {
      const file = new URLSearchParams(path.split('?')[1]).get('path') ?? '';
      return answer({ path: file, patch: patches[file] ?? '' } satisfies T.PullFileDiff);
    }
    // Controlling an agent (web/PhoneAgentActions.tsx): its machine, its goal,
    // and retiring it, where agent-09 has uncommitted work (refused) and
    // agent-12 commits that aren't pushed (a warning).
    const json = (typeof body === 'string' ? JSON.parse(body || '{}') : (body ?? {})) as Record<string, unknown>;
    const worked = work(method, route, json);
    if (worked) return { status: worked[0], body: JSON.stringify(worked[1]), contentType: 'application/json' };
    const lifecycle = method === 'POST' ? /^\/v1\/agents\/([^/]+)\/([^/]+)\/(pause|resume|stop|start)$/.exec(route) : null;
    if (lifecycle) {
      const a = agents.find((x) => x.ref === `${decodeURIComponent(lifecycle[1])}/${decodeURIComponent(lifecycle[2])}`);
      if (a) a.state = { pause: 'paused', resume: 'running', start: 'running', stop: 'stopped' }[lifecycle[3]]!;
      return answer(a);
    }
    const goalOf = /^\/v1\/agents\/([^/]+)\/([^/]+)\/goal$/.exec(route);
    const goalAgent = goalOf && agents.find((x) => x.ref === `${decodeURIComponent(goalOf[1])}/${decodeURIComponent(goalOf[2])}`);
    if (goalAgent && method === 'PUT') {
      const spec = json as unknown as T.GoalSpec;
      goalAgent.goal = { objective: spec.objective, source: 'agentbox', status: 'active', checks: spec.checks, checked: 0, budget: spec.budget ?? 10, continuations: 0, updatedAt: new Date().toISOString() };
      return answer({ goal: goalAgent.goal, told: 'aside' } satisfies T.GoalResult);
    }
    if (goalAgent && method === 'DELETE') {
      goalAgent.goal = goalAgent.goal && { ...goalAgent.goal, status: 'cleared' };
      return answer({ goal: goalAgent.goal } as T.GoalResult);
    }
    const retireOf = method === 'POST' ? /^\/v1\/projects\/([^/]+)\/retire$/.exec(route) : null;
    if (retireOf) {
      const req = json as unknown as T.RetireRequest;
      const a = agents.find((x) => x.project === decodeURIComponent(retireOf[1]) && x.name === req.agents?.[0]);
      if (!a) return answer({ how: 'stop', retired: [], skipped: [] } satisfies T.RetireResult);
      const who: T.RetiredAgent = { name: a.name, title: a.title, branch: a.branch };
      if (a.name === 'agent-09') return answer({ how: 'stop', dryRun: req.dryRun, retired: [], skipped: [{ ...who, reason: `it has uncommitted work: committing it puts it on ${a.branch}` }] } satisfies T.RetireResult);
      if (!req.dryRun) a.state = 'stopped';
      return answer({ how: 'stop', dryRun: req.dryRun, retired: [{ ...who, unpushed: a.name === 'agent-12' }], skipped: [] } satisfies T.RetireResult);
    }
    const screen = screens(method, path, json);
    if (screen) return 'error' in screen ? { status: 404, body: JSON.stringify(screen), contentType: 'application/json' } : answer(screen.value);
    const query = new URLSearchParams(path.split('?')[1]);
    if (method === 'GET' && route === '/v1/notifications') {
      const items = notifications.filter((n) => !query.get('unseen') || !n.seen);
      return answer({ items, total: items.length } satisfies T.NotificationPage);
    }
    const fleetOf = method === 'GET' ? /^\/v1\/projects\/([^/]+)\/fleet$/.exec(route) : null;
    if (fleetOf && !reviewing) return answer({ project: decodeURIComponent(fleetOf[1]), agents: agents.filter((a) => a.project === decodeURIComponent(fleetOf[1])).map((a) => ({ ...a, ...fleet[a.name] })) });
    if (method === 'GET' && route === `/v1/projects/${PROJECT}/questions`) return answer(questions);
    // agent-04 finished and waits for review.
    if (!reviewing && method === 'GET' && (route === '/v1/review' || route === `/v1/projects/${PROJECT}/review`)) {
      const a = agents.find((x) => x.name === 'agent-04')!;
      const items = query.get('reviewed') ? [] : [{ ref: a.ref, project: a.project, agent: a.name, title: a.title, branch: a.branch, outcome: 'done', finishedAt: at(90_000), media: [] } as unknown as T.ReviewItem];
      return answer({ items, total: items.length });
    }
    // An agent's changes (web/PhoneChanges.tsx): its files, then one's patch.
    if (!reviewing && method === 'GET' && /^\/v1\/agents\/[^/]+\/[^/]+\/diff$/.test(route)) {
      const file = query.get('path');
      const text = file === null ? (pullFiles.files ?? []).map((f) => `${f.hasDiff ? `${f.additions}\t${f.deletions}` : '-\t-'}\t${f.path}\n`).join('') : `diff --git a/${file} b/${file}\n--- a/${file}\n+++ b/${file}\n${patches[file] ?? ''}`;
      return { status: 200, body: text, contentType: 'text/plain' };
    }
    const ref = chatRef(route);
    if (method === 'GET' && ref && threads.has(ref)) return answer(threads.get(ref));
    if (method === 'POST' && route.endsWith('/chat/start')) return answer(session());
    if (method === 'GET' && route.endsWith('/chat/runners')) return answer({ tool: 'claude', runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true }] } satisfies T.LeadRunners);
    // Lists no fixture fills: none waiting, rather than the dev bridge's {}.
    if (method === 'GET' && /\/(questions|events|agent-events|pages|connectors|credentials|skills|checkpoints|notes)$/.test(route)) return answer([]);
    return inner(method, path, body);
  };
  // As the phone's bridge (web/bridge.ts): no render host, so a chat's page
  // is its frame's srcdoc, under the page's policy.
  bridge.renderUrl = () => Promise.resolve(null);
  bridge.onEvent = (fn) => {
    listeners.add(fn);
    return () => listeners.delete(fn);
  };
  bridge.connection = async () => connection;
  bridge.onConnection = (fn) => {
    connListeners.add(fn);
    return () => connListeners.delete(fn);
  };
  const setConnection = (next: ConnectionState) => {
    connection = next;
    for (const fn of connListeners) fn(next);
  };
  const toggle = () => setConnection(connection.state === 'connected' ? { state: 'disconnected', error: "AgentBox on your computer isn't reachable" } : { state: 'connected' });
  // The frame's button, outside the phone (startPhoneFrame).
  window.addEventListener('message', (event) => {
    if (event.data === 'phone-preview:toggle') toggle();
  });

  // An event changes the daemon's thread, and reaches the app only while
  // connected: what happens while it's away is read again on reconnecting.
  const emit = (ref: string, ev: Omit<T.ChatEvent, 'agent' | 'seq'>) => {
    const thread = threads.get(ref)!;
    const seq = thread.seq + 1;
    let items = thread.items;
    if (ev.item) {
      const i = items.findIndex((it) => it.id === ev.item!.id);
      items = i < 0 ? [...items, ev.item] : items.with(i, ev.item);
    }
    if (ev.append) items = items.map((it) => (it.id === ev.append!.id ? { ...it, text: (it.text ?? '') + ev.append!.text } : it));
    threads.set(ref, { ...thread, seq, items, session: ev.session ?? thread.session });
    if (ev.session) {
      const a = agents.find((x) => x.ref === ref);
      if (a) a.chat = ev.session.state;
    }
    if (connection.state !== 'connected') return;
    for (const fn of listeners) fn({ type: 'chat', time: new Date().toISOString(), data: { agent: ref, seq, ...ev } });
  };

  // agent-12's turn, over and over: thinking, reading, the tests, its
  // answer streaming in, done.
  const ref = `${PROJECT}/agent-12`;
  let turn = 0;
  const live = () => {
    turn++;
    const id = `live${turn}`;
    const started = new Date().toISOString();
    const user: T.ChatItem = { id, turn: '', kind: 'user', text: turn === 1 ? 'Add the reminders page, with tests.' : `Run the tests again (pass ${turn}).`, createdAt: started, updatedAt: started };
    const toolItem = (n: number, tool: Partial<T.ChatTool>, status: string): T.ChatItem => ({
      id: `${id}-t${n}`,
      turn: id,
      kind: 'tool',
      tool: { callId: `${id}-c${n}`, title: tool.title ?? '', kind: 'other', status, ...tool },
      createdAt: started,
      updatedAt: new Date().toISOString(),
    });
    const read = { kind: 'read', title: 'Read reminders.go', paths: ['/w/internal/api/reminders.go'] };
    const test = { kind: 'execute', title: 'go test ./internal/api/...', command: 'go test ./internal/api/...' };
    const words = 'All 14 tests pass. The page lists reminders by due date, and **Snooze** moves one to tomorrow. Next I’ll open the pull request.'.split(/(?<= )/);
    const steps: [number, () => void][] = [
      [0, () => emit(ref, { item: user })],
      [100, () => emit(ref, { session: session({ state: 'running', turnStartedAt: started }) })],
      [2500, () => emit(ref, { item: toolItem(1, read, 'in_progress') })],
      [2500, () => emit(ref, { item: toolItem(1, read, 'completed') })],
      [300, () => emit(ref, { item: toolItem(2, test, 'in_progress') })],
      [5000, () => emit(ref, { item: { ...toolItem(2, test, 'completed'), tool: { ...toolItem(2, test, 'completed').tool!, output: 'ok  \tagentbox/internal/api\t2.41s' } } })],
      [1500, () => emit(ref, { item: { id: `${id}-a`, turn: id, kind: 'assistant', text: '', streaming: true, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() } })],
      ...words.map((w): [number, () => void] => [140, () => emit(ref, { append: { id: `${id}-a`, text: w } })]),
      [400, () => {
        const text = words.join('');
        const now = new Date().toISOString();
        emit(ref, { item: { id: `${id}-a`, turn: id, kind: 'assistant', text, createdAt: now, updatedAt: now } });
        emit(ref, { item: { ...user, result: { state: 'completed', endedAt: now }, updatedAt: now } });
        emit(ref, { session: session() });
      }],
      [7000, live],
    ];
    let wait = 0;
    for (const [delay, step] of steps) {
      wait += delay;
      setTimeout(step, wait);
    }
  };
  if (params.get('still') !== '1') setTimeout(live, 600);

  fakeSpeech(new URLSearchParams(location.search).get('speech'));
  if (mode === 'chat') location.hash = `#/a/${PROJECT}/agent-12`;
  else if (mode === 'agent20') location.hash = `#/a/${PROJECT}/agent-20`;
  else if (mode === 'agent09') location.hash = `#/a/${PROJECT}/agent-09`;
  else if (mode === 'lead' || mode === 'evidence') location.hash = `#/p/${PROJECT}`;
  else if (mode === 'review') location.hash = `#/a/${PROJECT}/agent-15`;
  else if (mode === 'agents') location.hash = `#/p/${PROJECT}/agents`;
  else if (mode === 'todos') location.hash = `#/p/${PROJECT}/todos`;
  else if (mode === 'schedules') location.hash = `#/sc/${PROJECT}`;
  else if (mode === 'changes' || mode === 'pr') location.hash = `#/a/${PROJECT}/agent-12/${mode}`;
  else if (mode === 'notifications') location.hash = '#/n';
  else if (mode === 'pulls') location.hash = `#/pr/${PROJECT}`;
  else if (mode === 'usage') location.hash = '#/u';
  else if (mode === 'archived') location.hash = `#/past/${PROJECT}/agent-41`;
  else if (mode === 'pages' || mode === 'issues') location.hash = `#/${mode}/${PROJECT}`;
  else if (mode === 'search') location.hash = '#/search';
  else if (mode === 'diff') {
    location.hash = `#/pr/${PROJECT}/482/files`;
    // Open the first file once its row is there, as a tap would.
    const timer = setInterval(() => {
      const first = document.querySelector<HTMLButtonElement>('[data-phone-pull-file] button');
      if (!first) return;
      clearInterval(timer);
      first.click();
    }, 100);
  }
  else if (!location.hash.startsWith('#/')) location.hash = '#/';

  connectEvents(queryClient);
  seedMeterUsage(queryClient);
  if (reviewing) {
    seedReview(queryClient);
    // Its pages' lead chat (dev/pages.ts) isn't this one's.
    queryClient.removeQueries({ queryKey: ['chat', `${PROJECT}/lead`] });
  }
  const phone: T.LANPhone = { id: 'p1', name: 'Pixel 9', paired: at(86_400_000), scopes: params.get('scopes')?.split(',') ?? ['read', 'chat', 'answer', 'todos', 'merge', 'agents'] };
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={queryClient}>
      <TooltipProvider delayDuration={250}>
        <PhoneApp phone={phone} />
        <Toaster position="top-center" />
        {params.get('controls') === '1' && (
          <div style={{ position: 'fixed', right: 8, bottom: 92, zIndex: 80, display: 'grid', gap: 6 }}>
            <button
              data-dev-drop
              className="rounded-lg border border-line-strong bg-overlay px-2.5 py-1 text-caption text-secondary shadow-pop"
              onClick={toggle}
            >
              Drop / restore
            </button>
          </div>
        )}
      </TooltipProvider>
    </QueryClientProvider>,
  );
}

// PhoneFrame shows the phone's page at a phone's size, in a frame in the
// middle of a wide window: the page itself, at 390 px, in an iframe.
export function startPhoneFrame(params: URLSearchParams): void {
  const inner = new URLSearchParams(params);
  inner.set('phone', inner.get('open') ?? 'list');
  inner.delete('open');
  inner.delete('controls');
  let frame: HTMLIFrameElement | null = null;
  document.body.style.margin = '0';
  document.body.style.background = params.get('theme') === 'light' ? '#e7e7ee' : '#030306';
  createRoot(document.getElementById('root')!).render(
    <div style={{ display: 'flex', height: '100vh', alignItems: 'center', justifyContent: 'center', gap: 24 }}>
      <iframe
        ref={(el) => {
          frame = el;
        }}
        title="phone"
        src={`${location.pathname}?${inner}`}
        style={{ width: 390, height: 844, maxHeight: 'calc(100vh - 24px)', border: '10px solid #1c1c22', borderRadius: 44, background: 'transparent', boxShadow: '0 20px 60px rgb(0 0 0 / 0.5)' }}
      />
      {params.get('controls') === '1' && (
        <button
          data-dev-drop
          style={{ padding: '6px 12px', borderRadius: 8, border: '1px solid #444', background: '#1c1c22', color: '#ddd', font: '13px system-ui' }}
          onClick={() => frame?.contentWindow?.postMessage('phone-preview:toggle', '*')}
        >
          Drop / restore the connection
        </button>
      )}
    </div>,
  );
}

// fakeSpeech stands in for the browser's recogniser (localhost is a secure
// context, and a headless Chromium hears nothing).
function fakeSpeech(kind: string | null) {
  if (!kind) return;
  const w = window as unknown as Record<string, unknown>;
  if (kind === 'none') {
    delete w.SpeechRecognition;
    delete w.webkitSpeechRecognition;
    return;
  }
  if (kind === 'insecure') Object.defineProperty(window, 'isSecureContext', { value: false });
  const words = 'fix the failing test in the checkout flow'.split(' ');
  class Fake {
    onresult: ((e: unknown) => void) | null = null;
    onend: (() => void) | null = null;
    timer = 0;
    said = '';
    start() {
      let n = 0;
      this.timer = window.setInterval(() => {
        n++;
        // Listening carries on after the last word until the mic is tapped, so
        // a screenshot can catch it.
        this.said = words.slice(0, Math.min(n, words.length)).join(' ');
        this.onresult?.({ results: [Object.assign([{ transcript: this.said }], { isFinal: false })] });
      }, 700);
    }
    stop() {
      window.clearInterval(this.timer);
      if (this.said) this.onresult?.({ results: [Object.assign([{ transcript: this.said }], { isFinal: true })] });
      this.said = '';
      this.onend?.();
    }
    abort() {
      this.stop();
    }
  }
  w.SpeechRecognition = Fake;
  w.webkitSpeechRecognition = Fake;
}
