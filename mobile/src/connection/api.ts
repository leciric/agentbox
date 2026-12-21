// Typed calls to the daemon's API as a paired phone reaches it: under /api on
// the address it was paired at, with its token. The daemon passes on only
// what the phone's scopes allow (lanRouteOf in internal/daemon/lan.go), and
// a 401 means the pairing was revoked, which forgets it here.
// The paths are the desktop app's (desktop/src/renderer/lib/api.ts). What the
// screens read is made safe on the way in (parse.ts).
import * as T from '../shared/api.ts';
import * as P from './parse.ts';
import { t } from '../shared/i18n.ts';
import { forget, routed, session, supervisor, unreachable, type Session } from './session.ts';

export class ApiError extends Error {
  readonly status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

// request reaches the API under /api, and is the body it answers; a path
// that starts with /lan/ is the phone's own, beside it (its push
// notifications).
// requestTimeout is how long a read may take, its body included, before
// it is given up as failed: a request a tunnel left hanging was a screen
// that loaded forever, where it now says so and offers to try again.
export const requestTimeout = 30_000;

async function request(method: string, path: string, body?: unknown): Promise<string> {
  if (!session()) throw new ApiError('not paired', 401);
  let s: Session;
  try {
    s = await routed();
  } catch (err) {
    throw new ApiError(err instanceof Error ? err.message : String(err), session() ? 0 : 401);
  }
  // Reads only: a message sent with pictures may take longer, and shows
  // it's being sent meanwhile.
  const abort = new AbortController();
  const timer = method === 'GET' ? setTimeout(() => abort.abort(), requestTimeout) : undefined;
  let res: Response;
  let text: string;
  try {
    try {
      res = await fetch(`${s.origin}${path.startsWith('/lan/') ? '' : '/api'}${path}`, {
        method,
        headers: { Authorization: `Bearer ${s.token}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: abort.signal,
      });
      text = await res.text();
    } catch {
      // Nothing answered on the route in use, or not in time: its
      // supervisor looks for another rather than leaving every screen on a
      // route that has gone quiet.
      if (s.route?.url === s.origin && supervisor()?.route?.url === s.origin) supervisor()?.transportFailed(abort.signal.aborted ? 'a request timed out' : 'a request found nothing there');
      throw new ApiError(abort.signal.aborted ? t('mobile.timedOut', { host: new URL(s.origin).hostname }) : unreachable(s.origin).message, 0);
    }
  } finally {
    clearTimeout(timer);
  }
  if (res.status === 401) void forget();
  if (!res.ok) {
    let message = text.trim();
    try {
      message = (JSON.parse(text) as T.Error).error || message;
    } catch {
      // not JSON
    }
    throw new ApiError(message || `HTTP ${res.status}`, res.status);
  }
  return text;
}

// call is request's answer as JSON.
async function call<R>(method: string, path: string, body?: unknown): Promise<R> {
  const text = await request(method, path, body);
  return (text ? JSON.parse(text) : undefined) as R;
}

const project = (name: string) => `/v1/projects/${encodeURIComponent(name)}`;
const agent = (ref: string) => `/v1/agents/${ref.split('/').map(encodeURIComponent).join('/')}`;

// isLead says a chat ref is a project's chat: "web", "web/lead", or one of
// its sessions, "web/lead.prod".
export const isLead = (ref: string) => {
  const [, name] = ref.split('/');
  return !name || name === T.LeadName || name.startsWith(`${T.LeadName}.`);
};

// sessionOf is the session of a project's chat a ref names: "main" for
// "web/lead", the session every chat had before sessions, as the daemon's refs
// say it; undefined for "web", the session most recently active.
export const sessionOf = (ref: string): string | undefined => {
  const [, name] = ref.split('/');
  if (name === T.LeadName) return 'main';
  return name?.startsWith(`${T.LeadName}.`) ? name.slice(T.LeadName.length + 1) : undefined;
};

// sessionRef is the ref a session's chat is known by.
export const sessionRef = (name: string, session: string) => `${name}/${session === 'main' ? T.LeadName : `${T.LeadName}.${session}`}`;

// A project's chat is its leads', under the project, one session's under
// /sessions/<id>; an agent's is its own.
const leadBase = (ref: string) => {
  const name = ref.split('/')[0];
  const session = sessionOf(ref);
  return session ? `${project(name)}/sessions/${encodeURIComponent(session)}` : project(name);
};
const chatBase = (ref: string) => (isLead(ref) ? `${leadBase(ref)}/chat` : `${agent(ref)}/chat`);

export interface ChatPage {
  limit?: number;
  before?: string;
  from?: string;
}

export const api = {
  settings: () => call<unknown>('GET', '/v1/settings').then(P.settings),
  projects: () => call<unknown>('GET', '/v1/projects').then(P.projects),
  agents: () => call<unknown>('GET', '/v1/agents').then(P.agents),
  // Who is in each shared project and where (api.ProjectHere): read only. What
  // a phone has open is not told (lanRefused in internal/daemon/lan.go).
  whoIsHere: () => call<unknown>('GET', '/v1/here').then(P.projectsHere),
  projectChat: (name: string, session?: string) =>
    call<unknown>('GET', session ? `${project(name)}/sessions/${encodeURIComponent(session)}/lead` : `${project(name)}/lead`).then(P.projectChat),
  leadSessions: (name: string) => call<unknown>('GET', `${project(name)}/sessions`).then(P.leadSessions),
  sessionOutput: (name: string, session: string) => call<unknown>('GET', `${project(name)}/sessions/${encodeURIComponent(session)}/output`).then(P.sessionOutput),
  // The session is on screen: every window and the phone show it read.
  seeLeadSession: (name: string, session: string) =>
    call<unknown>('POST', `${project(name)}/sessions/${encodeURIComponent(session)}/seen`, {} satisfies T.SeeLeadSessionRequest),
  newLeadSession: (name: string, req: T.NewLeadSessionRequest = {}) => call<T.LeadSession>('POST', `${project(name)}/sessions`, req satisfies T.NewLeadSessionRequest),
  // A chat is read lean (?lean=1, chat.Lean in the daemon): its newest
  // items, without the tool outputs and diffs the timeline doesn't show,
  // which chatItem reads when a step is opened.
  chat: (ref: string, page: ChatPage = {}) => {
    const q = new URLSearchParams({ lean: '1' });
    if (page.limit) q.set('limit', String(page.limit));
    if (page.before) q.set('before', page.before);
    if (page.from) q.set('from', page.from);
    const qs = q.toString();
    return call<unknown>('GET', `${chatBase(ref)}${qs ? `?${qs}` : ''}`).then(P.chatThread);
  },
  chatItem: (ref: string, id: string) => call<unknown>('GET', `${chatBase(ref)}/items/${encodeURIComponent(id)}`).then(P.chatItemWhole),
  startChat: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/start`),
  // intent is what a message sent mid-turn is: 'ask' is answered by AgentBox
  // from what it knows (the side responder), 'tell' goes to the agent, 'auto'
  // lets AgentBox decide.
  // `to` sends a message written in a project's chat to one of its agents
  // (desktop/src/shared/messageTarget.ts); images and files are attachments.
  sendMessage: (ref: string, text: string, attached: Pick<T.ChatMessageRequest, 'images' | 'files' | 'to' | 'intent'> = {}) =>
    call<T.ChatItem>('POST', `${chatBase(ref)}/messages`, { text, ...attached } satisfies T.ChatMessageRequest),
  // The composer's pickers: the tool's own options (model, context window,
  // effort), and a lead's AI tool and account, from its next message.
  setChatOption: (ref: string, option: string, value: string) =>
    call<T.ChatSession>('PUT', `${chatBase(ref)}/options/${encodeURIComponent(option)}`, { value } satisfies T.ChatOptionRequest),
  // A lead switches at its next message; an agent at once, between turns.
  chatRunners: (ref: string) => call<T.LeadRunners>('GET', `${chatBase(ref)}/runners`),
  setChatRunner: (ref: string, req: T.LeadRunnerRequest) => call<T.ChatSession>('PUT', `${chatBase(ref)}/runner`, req),
  sendStatusToAgent: (ref: string, item: string) => call<T.ChatItem>('POST', `${chatBase(ref)}/status/${encodeURIComponent(item)}/send`),
  cancelChat: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/cancel`),
  answerPermission: (ref: string, item: string, optionId: string) =>
    call<T.ChatItem>('POST', `${chatBase(ref)}/permissions/${encodeURIComponent(item)}`, { optionId } satisfies T.ChatAnswerRequest),
  startAgent: (ref: string, paused: boolean) => call<void>('POST', `${agent(ref)}/${paused ? 'resume' : 'start'}`),
  // A phone with the "chat" scope may pause, stop, set a goal and retire one
  // named agent (lanWrites in internal/daemon/lan.go), not destroy it.
  agentAction: (ref: string, action: 'pause' | 'resume' | 'start' | 'stop') => call<T.Agent>('POST', `${agent(ref)}/${action}`),
  setGoal: (ref: string, spec: T.GoalSpec) => call<T.GoalResult>('PUT', `${agent(ref)}/goal`, spec),
  clearGoal: (ref: string) => call<T.GoalResult>('DELETE', `${agent(ref)}/goal`),
  retire: (name: string, req: T.RetireRequest) => call<T.RetireResult>('POST', `${project(name)}/retire`, req),
  questions: (name: string) => call<unknown>('GET', `${project(name)}/questions?all=1`).then(P.questions),
  answerQuestion: (name: string, id: string, answer: string) =>
    call<T.Question>('POST', `${project(name)}/questions/${encodeURIComponent(id)}/answer`, { answer } satisfies T.AnswerQuestionRequest),
  // The glance screens' reads: all plain GETs, so the "read" scope's.
  limits: (tool?: string) => call<T.ClaudeLimit[]>('GET', `/v1/limits${tool ? `?tool=${encodeURIComponent(tool)}` : ''}`),
  tokens: (since?: string) => call<T.TokenReport>('GET', `/v1/tokens${since ? `?since=${encodeURIComponent(since)}` : ''}`),
  schedules: (name: string) => call<T.Schedule[]>('GET', `${project(name)}/schedules`),
  scheduleRuns: (name: string) => call<T.ScheduleRun[]>('GET', `${project(name)}/schedules/runs`),
  notifications: (limit: number, unseen = false) => call<T.NotificationPage>('GET', `/v1/notifications?limit=${limit}${unseen ? '&unseen=1' : ''}`),
  readyToReview: (name: string) => call<unknown>('GET', `${project(name)}/review?limit=50`).then(P.reviewPage),
  // Marking work reviewed, and asking for changes, are the "answer" scope's
  // (lanWrites in internal/daemon/lan.go).
  markReviewed: (ref: string, fingerprint: string) => call<void>('POST', `${agent(ref)}/review`, { verdict: 'reviewed', fingerprint } satisfies T.ReviewRequest),
  requestChanges: (ref: string, text: string, fingerprint: string) => call<unknown>('POST', `${agent(ref)}/request-changes`, { text, fingerprint } satisfies T.RequestChangesRequest),
  // An agent's case, its claims and the proof of each (L5 of the Case
  // Review), and a mark on one of them: right, wrong or "" to clear it, which
  // is the "answer" scope's as a verdict is.
  reviewCase: (ref: string) => call<unknown>('GET', `${agent(ref)}/case`).then(P.reviewCase),
  markClaim: (ref: string, req: T.CaseMarkRequest) => call<void>('PUT', `${agent(ref)}/case/marks`, req),
  agentMedia: (ref: string) => call<unknown>('GET', `${agent(ref)}/media`).then(P.media),
  projectIcon: (name: string) => call<T.ProjectIcon>('GET', `${project(name)}/icon`),
  pulls: (name: string, refresh = false) => call<unknown>('GET', `${project(name)}/pulls${refresh ? '?refresh=1' : ''}`).then(P.pulls),
  // What an agent changed, read a file at a time as the desktop's review
  // does (AgentDiff): its files as "added<TAB>removed<TAB>path" lines, then
  // one file's patch. A phone may read only these two forms of its diff
  // (lanDiffRefusal in internal/daemon/lan.go).
  diffFiles: (ref: string) => request('GET', `${agent(ref)}/diff?files=true`),
  diffFile: (ref: string, path: string) => request('GET', `${agent(ref)}/diff?path=${encodeURIComponent(path)}`),
  // A pull request's files, and one file's patch, from GitHub.
  pullFiles: (name: string, number: number) => call<unknown>('GET', `${project(name)}/pulls/${number}/files`).then(P.pullFiles),
  pullFileDiff: (name: string, number: number, path: string) =>
    call<unknown>('GET', `${project(name)}/pulls/${number}/diff?path=${encodeURIComponent(path)}`).then(P.pullFileDiff),
  // One pull request as its screen shows it, with its check runs; the
  // repository's labels, and a pull request's put on or taken off, which is
  // the "merge" scope's, as merging is.
  pull: (name: string, number: number) => call<unknown>('GET', `${project(name)}/pulls/${number}`).then(P.pullDetail),
  labels: (name: string) => call<unknown>('GET', `${project(name)}/labels`).then(P.labels),
  editLabels: (name: string, number: number, req: T.EditLabelsRequest) => call<unknown>('POST', `${project(name)}/pulls/${number}/labels`, req satisfies T.EditLabelsRequest).then(P.labelList),
  // confirmed says the user confirmed the merge on the phone, which the
  // daemon asks of a phone's merge, at once or when green (lanAPI in
  // internal/daemon/lan.go). Taking a merge when green back needs no asking.
  merge: (name: string, number: number, method: string) =>
    call<T.PullRequest>('POST', `${project(name)}/pulls/${number}/merge`, { method, confirmed: true } satisfies T.MergePullRequestRequest),
  mergeWhenGreen: (name: string, number: number, req: Omit<T.MergeWhenGreenRequest, 'confirmed'>) =>
    call<T.MergeWhenGreen>('POST', `${project(name)}/pulls/${number}/merge-when-green`, { ...req, confirmed: true } satisfies T.MergeWhenGreenRequest),
  cancelMergeWhenGreen: (name: string, number: number) => call<void>('DELETE', `${project(name)}/pulls/${number}/merge-when-green`),
  // A project's todo list, read with "read" and changed with "todos"
  // (lanWrites in internal/daemon/lan.go); starting one, which creates an
  // agent, is the computer's.
  todos: (name: string) => call<unknown>('GET', `${project(name)}/todos`).then(P.todos),
  todoCounts: () => call<unknown>('GET', '/v1/todos/counts').then(P.todoCounts),
  addTodo: (name: string, text: string) => call<T.Todo>('POST', `${project(name)}/todos`, { text } satisfies T.TodoRequest),
  updateTodo: (name: string, id: string, req: T.TodoRequest) => call<T.Todo>('PATCH', `${project(name)}/todos/${encodeURIComponent(id)}`, req satisfies T.TodoRequest),
  removeTodo: (name: string, id: string) => call<void>('DELETE', `${project(name)}/todos/${encodeURIComponent(id)}`),
  reorderTodos: (name: string, ids: string[]) => call<unknown>('PUT', `${project(name)}/todos/order`, { ids } satisfies T.TodoOrder).then(P.todos),
  // This phone's push notifications (internal/daemon/phonepush.go).
  push: () => call<T.PhonePush>('GET', '/lan/push'),
  setPush: (p: T.PhonePush) => call<T.PhonePush>('PUT', '/lan/push', p),
  testPush: () => call<T.PhonePushTest>('POST', '/lan/push/test'),
};

// mediaSource is an image of the daemon's for <Image source>: its address
// and the token it needs.
export function mediaSource(path: string): { uri: string; headers: Record<string, string> } | undefined {
  const s = session();
  // Only over a route that proved itself: the token goes nowhere else.
  return s?.route ? { uri: `${s.origin}/api${path}`, headers: { Authorization: `Bearer ${s.token}` } } : undefined;
}

export const mediaFilePath = (id: string) => `/v1/media/${encodeURIComponent(id)}/file`;
// mediaThumbPath is an item's small picture: a screenshot's, or a recording's
// poster frame (the daemon's, made with ffmpeg; without one it fails, and the
// tile shows a play mark on its own).
export const mediaThumbPath = (id: string) => `/v1/media/${encodeURIComponent(id)}/thumb`;
export const chatImagePath = (ref: string, id: string) => `${chatBase(ref)}/images/${encodeURIComponent(id)}`;
