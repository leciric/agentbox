// Typed calls to the daemon's API as a paired phone reaches it: under /api on
// the address it was paired at, with its token. The daemon passes on only
// what the phone's scopes allow (lanRouteOf in internal/daemon/lan.go), and
// a 401 means the pairing was revoked, which forgets it here.
// The paths are the desktop app's (desktop/src/renderer/lib/api.ts). What the
// screens read is made safe on the way in (parse.ts).
import * as T from '../shared/api.ts';
import * as P from './parse.ts';
import { t } from '../shared/i18n.ts';
import { failed, timed, type Pace } from '../features/threads/prefetchRules.ts';
import { lanes, type Lane } from './lanes.ts';
import { useMemo } from 'react';
import { isOpen, refused, routed, session, supervisor, unreachable, useSession, type Session } from './session.ts';

export class ApiError extends Error {
  readonly status: number;
  // said is that AgentBox itself answered, with its reason, rather than a
  // server with no such route or something on the way.
  readonly said: boolean;
  constructor(message: string, status: number, said = false) {
    super(message);
    this.status = status;
    this.said = said;
  }
}

// requestTimeout is how long a read may take, its body included, before
// it is given up as failed: a request a tunnel left hanging was a screen
// that loaded forever, where it now says so and offers to try again.
export const requestTimeout = 30_000;

// Unsent is a request that never left the phone: no route reached the
// computer. Anything else that failed without an answer may have arrived.
export class Unsent extends ApiError {}

const queue = lanes();
// The lane of the read being started: request reads it before it waits for
// anything, so it is that read's own. Undefined is one with a turn already.
let lane: Lane | undefined = 'screen';
const inLane = <R>(l: Lane | undefined, read: () => Promise<R>): Promise<R> => {
  const was = lane;
  lane = l;
  try {
    return read();
  } finally {
    lane = was;
  }
};

// background reads when nothing the user asked for is waiting (lanes.ts): the
// lists' many small reads, and chats read ahead. tag names the read, for
// promote and so that one still waiting isn't asked for twice.
//
// It is a read of the computer open now: one still waiting when another is
// opened fails instead, and isn't taken for the other's, whose chats may have
// the same names.
export const background = <R>(tag: string, read: () => Promise<R>): Promise<R> => {
  const of = session()?.key;
  return queue.run('background', async () => {
    if (!isOpen(of)) throw new Unsent('another computer is open', 0);
    return inLane(undefined, read);
  }, tagged(of, tag));
};
const tagged = (computer: string | undefined, tag: string) => `${computer ?? ''} ${tag}`;
export const promote = (tag: string): void => queue.promote(tagged(session()?.key, tag));
export const requestsIdle = queue.idle;

let reads: Pace = {};
// pace is how the last reads went (prefetchRules.ts).
export const pace = (): Pace => reads;

// The requests under way that may be asked again: every read, and a message
// with an ID (ChatMessageRequest.ID).
const repeatable = new Set<AbortController>();

// abandon gives up on them: the connection they went over is gone, and React
// Native's HTTP client can wait on a dead socket until its timeout, for as
// long as a chat shows nothing. A read asks again over the next route.
export function abandon(): void {
  for (const a of repeatable) a.abort();
}

// something says the answer can't be empty.
function request(method: string, path: string, body?: unknown, again = method === 'GET', something = false, headers?: Record<string, string>): Promise<string> {
  const read = method === 'GET';
  // The computer it is for: waiting for a route or its turn, it goes to no other.
  const of = session()?.key;
  const ask = async (patient = false) => {
    const text = await attempt(of, method, path, body, again, patient, headers);
    // Every read of JSON answers something: nothing at all is a proxy's or a
    // cut connection's, and read as an empty list it would clear the screen.
    if (something && !text) throw new ApiError(t('mobile.emptyAnswer'), 0);
    return text;
  };
  const run = async () => {
    try {
      return await ask();
    } catch (err) {
      // Once more when the connection dropped under it, as soon as there is
      // a route: a blip is not an answer.
      if (!read || !(err instanceof ApiError) || err.status !== 0 || err instanceof Unsent) throw err;
      return ask(true);
    }
  };
  // A write goes at once: it is something the user did.
  return !read || lane === undefined ? run() : queue.run(lane, run);
}

// attempt asks once: under /api, and what it answers is the body; a path
// that starts with /lan/ is the phone's own, beside it (its push
// notifications).
async function attempt(of: string | undefined, method: string, path: string, body: unknown, again: boolean, patient = false, more?: Record<string, string>): Promise<string> {
  if (!session()) throw new ApiError('not paired', 401);
  let s: Session;
  try {
    s = await routed(undefined, patient);
  } catch (err) {
    throw new Unsent(err instanceof Error ? err.message : String(err), session() ? 0 : 401);
  }
  if (!isOpen(of)) throw new Unsent('another computer is open', 0);
  const abort = new AbortController();
  if (again) repeatable.add(abort);
  let late = false;
  // Reads only: a message sent with pictures may take longer, and shows
  // it's being sent meanwhile.
  const timer =
    method === 'GET'
      ? setTimeout(() => {
          late = true;
          abort.abort();
        }, requestTimeout)
      : undefined;
  const started = Date.now();
  let res: Response;
  let text: string;
  try {
    try {
      res = await fetch(`${s.origin}${path.startsWith('/lan/') ? '' : '/api'}${path}`, {
        method,
        headers: { Authorization: `Bearer ${s.token}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...more },
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: abort.signal,
      });
      text = await res.text();
    } catch {
      reads = failed(reads, Date.now());
      // Nothing answered on the route in use, or not in time: its
      // supervisor looks for another rather than leaving every screen on a
      // route that has gone quiet. One given up because the connection was
      // already known to be gone says nothing new.
      if ((late || !abort.signal.aborted) && s.route?.url === s.origin && supervisor()?.route?.url === s.origin) supervisor()?.transportFailed(late ? 'a request timed out' : 'a request found nothing there');
      throw new ApiError(late ? t('mobile.timedOut', { host: new URL(s.origin).hostname }) : unreachable(s.origin).message, 0);
    }
  } finally {
    clearTimeout(timer);
    repeatable.delete(abort);
  }
  if (method === 'GET') reads = timed(reads, Date.now() - started, text.length);
  if (res.status === 401) refused(s.token);
  if (!res.ok) {
    let message = text.trim();
    let said = false;
    try {
      const { error } = JSON.parse(text) as T.Error;
      if (error) [message, said] = [error, true];
    } catch {
      // not JSON
    }
    throw new ApiError(message || `HTTP ${res.status}`, res.status, said);
  }
  return text;
}

// call is request's answer as JSON.
async function call<R>(method: string, path: string, body?: unknown, again?: boolean): Promise<R> {
  const text = await request(method, path, body, again, method === 'GET');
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
const sessionPath = (name: string, session: string) => `${project(name)}/sessions/${encodeURIComponent(session)}`;
const oneSession = (v: unknown): T.LeadSession => {
  const [s] = P.leadSessions([v]);
  if (!s) throw new ApiError(t('mobile.emptyAnswer'), 0);
  return s;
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
  // The sidebar's folders, what is hidden in it, and a folder's icon when it
  // is an image. A computer whose AgentBox is older refuses them (refusedHere).
  sections: () => call<unknown>('GET', '/v1/sections').then(P.sections),
  sidebarLayout: () => call<unknown>('GET', '/v1/sidebar').then(P.sidebarLayout),
  sectionIcon: (id: string) => call<T.SectionIcon>('GET', `/v1/sections/${encodeURIComponent(id)}/icon`),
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
  // What the session's ⋯ does (features/threads/SessionSheet.tsx), all the
  // "chat" scope's. A computer from before #1150 refuses them to any phone
  // (features/threads/sessionRules.ts' refusalOf).
  leadSessionGroups: (name: string) => call<unknown>('GET', `${project(name)}/session-groups`).then(P.leadSessionGroups),
  closedLeadSessions: (name: string) => call<unknown>('GET', `${project(name)}/sessions?closed=true`).then(P.leadSessions),
  patchLeadSession: (name: string, session: string, patch: T.LeadSessionPatch) => call<unknown>('PATCH', sessionPath(name, session), patch satisfies T.LeadSessionPatch).then(oneSession),
  orderLeadSessions: (name: string, ids: string[]) => call<unknown>('PUT', `${project(name)}/sessions/order`, { ids } satisfies T.LeadSessionOrder).then(P.leadSessions),
  newLeadSessionGroup: (name: string, req: T.NewLeadSessionGroup) => call<T.LeadSessionGroup>('POST', `${project(name)}/session-groups`, req satisfies T.NewLeadSessionGroup),
  closeLeadSession: (name: string, session: string) => call<unknown>('POST', `${sessionPath(name, session)}/close`).then(oneSession),
  reopenLeadSession: (name: string, session: string) => call<unknown>('POST', `${sessionPath(name, session)}/reopen`).then(oneSession),
  // Without a time, it wakes.
  snoozeLeadSession: (name: string, session: string, until?: Date) => call<unknown>('POST', `${sessionPath(name, session)}/snooze`, { until: until?.toISOString() } satisfies T.LeadSessionSnooze).then(oneSession),
  // A chat is read lean (?lean=1, chat.Lean in the daemon): its newest
  // items, without the tool outputs and diffs the timeline doesn't show,
  // which chatItem reads when a step is opened.
  chat: (ref: string, page: ChatPage = {}) => {
    const q = new URLSearchParams({ lean: '1' });
    if (page.limit) q.set('limit', String(page.limit));
    if (page.before) q.set('before', page.before);
    if (page.from) q.set('from', page.from);
    const qs = q.toString();
    return inLane(lane && 'chat', () => call<unknown>('GET', `${chatBase(ref)}${qs ? `?${qs}` : ''}`)).then(P.chatThread);
  },
  chatItem: (ref: string, id: string) => call<unknown>('GET', `${chatBase(ref)}/items/${encodeURIComponent(id)}`).then(P.chatItemWhole),
  startChat: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/start`),
  // intent is what a message sent mid-turn is: 'ask' is answered by AgentBox
  // from what it knows (the side responder), 'tell' goes to the agent, 'auto'
  // lets AgentBox decide.
  // `to` sends a message written in a project's chat to one of its agents
  // (desktop/src/shared/messageTarget.ts); images and files are attachments.
  // id is the message's own, which makes sending it again safe (outbox.ts).
  sendMessage: (ref: string, text: string, attached: Pick<T.ChatMessageRequest, 'id' | 'images' | 'files' | 'to' | 'intent'> = {}) =>
    call<unknown>('POST', `${chatBase(ref)}/messages`, { text, ...attached } satisfies T.ChatMessageRequest, !!attached.id).then((v) => P.chatItemWhole(v)),
  // A message still waiting for the AI tool can be edited or taken back;
  // AgentBox answers 409 once the tool has it. An edit asked twice is the
  // same edit; a second withdrawal is refused, the message being gone already.
  editMessage: (ref: string, item: string, text: string) =>
    call<unknown>('PATCH', `${chatBase(ref)}/messages/${encodeURIComponent(item)}`, { text } satisfies T.ChatMessageEdit, true).then(P.chatItemWhole),
  withdrawMessage: (ref: string, item: string) => call<unknown>('DELETE', `${chatBase(ref)}/messages/${encodeURIComponent(item)}`, undefined, true).then(P.chatItemWhole),
  // The project's skills: a phone may not read AgentBox's own list, nor a
  // Claude organization's (internal/daemon/lan.go).
  skills: (name: string) => call<unknown>('GET', `${project(name)}/skills`).then(P.skills),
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
  // Lets a queued agent start despite the files another is changing. It may
  // still wait, for its project's number of agents running at once.
  startQueued: (ref: string) => call<unknown>('POST', `${agent(ref)}/queue`, { ignoreOverlap: true } satisfies T.QueuedAgentRequest).then((v) => P.agents([v])[0] as T.Agent | undefined),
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
  // Which agents of every project are ready to review, and no more of them:
  // the most a page holds.
  reviewing: (): Promise<T.ReviewPage> =>
    call<unknown>('GET', '/v1/review?limit=200')
      .then(P.reviewPage)
      .then(({ items, total }) => ({ items: items.map(({ ref, project: name, agent: a }) => ({ ref, project: name, agent: a }) as T.ReviewItem), total })),
  readyToReview: (name: string) => call<unknown>('GET', `${project(name)}/review?limit=50`).then(P.reviewPage),
  // Marking work reviewed, and asking for changes, are the "answer" scope's
  // (lanWrites in internal/daemon/lan.go).
  markReviewed: (ref: string, fingerprint: string) => call<void>('POST', `${agent(ref)}/review`, { verdict: 'reviewed', fingerprint } satisfies T.ReviewRequest),
  requestChanges: (ref: string, text: string, fingerprint: string) => call<unknown>('POST', `${agent(ref)}/request-changes`, { text, fingerprint } satisfies T.RequestChangesRequest),
  // An agent's case, its claims and the proof of each (L5 of the Case
  // Review), and a mark on one of them: right, wrong or "" to clear it, which
  // is the "answer" scope's as a verdict is.
  reviewCase: (ref: string) => call<unknown>('GET', `${agent(ref)}/case`).then(P.reviewCase),
  // The order every client lists what's ready to review in: T.ReviewByRisk or T.ReviewNewest.
  setReviewOrder: (order: string) => call<void>('PUT', '/v1/review/order', { order } satisfies T.ReviewOrderRequest),
  markClaim: (ref: string, req: T.CaseMarkRequest) => call<void>('PUT', `${agent(ref)}/case/marks`, req),
  agentMedia: (ref: string) => call<unknown>('GET', `${agent(ref)}/media`).then(P.media),
  // Every agent's of a project, a page at a time, and the counts on its filters.
  projectMedia: (name: string, query: URLSearchParams) => call<unknown>('GET', `${project(name)}/media?${query}`).then(P.mediaPage),
  projectMediaCounts: (name: string, query: URLSearchParams) => call<unknown>('GET', `${project(name)}/media/counts?${query}`).then(P.mediaCounts),
  // The first limit bytes of an item that is text.
  mediaText: (id: string, limit: number) => request('GET', mediaFilePath(id), undefined, true, false, { Range: `bytes=0-${limit - 1}` }),
  // The VM's load now, and the version that says a computer is a server, with no VM.
  memoryUsage: () => call<unknown>('GET', '/v1/usage/memory').then(P.memoryUsage),
  cpuUsage: () => call<unknown>('GET', '/v1/usage/cpu?interval=500ms').then(P.cpuUsage),
  version: () => call<unknown>('GET', '/v1/version').then(P.version),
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
  // agent, is the "agents" scope's.
  todos: (name: string) => call<unknown>('GET', `${project(name)}/todos`).then(P.todos),
  todoCounts: () => call<unknown>('GET', '/v1/todos/counts').then(P.todoCounts),
  addTodo: (name: string, text: string) => call<T.Todo>('POST', `${project(name)}/todos`, { text } satisfies T.TodoRequest),
  updateTodo: (name: string, id: string, req: T.TodoRequest) => call<T.Todo>('PATCH', `${project(name)}/todos/${encodeURIComponent(id)}`, req satisfies T.TodoRequest),
  removeTodo: (name: string, id: string) => call<void>('DELETE', `${project(name)}/todos/${encodeURIComponent(id)}`),
  reorderTodos: (name: string, ids: string[]) => call<unknown>('PUT', `${project(name)}/todos/order`, { ids } satisfies T.TodoOrder).then(P.todos),
  // What a phone with the "agents" scope starts, with only the fields the
  // daemon takes from one (lanBodies in internal/daemon/lan.go). Sent
  // through startOnce and change (features/start/start.ts): asked twice, the
  // computer would make two.
  createAgent: (req: Pick<T.CreateAgentRequest, 'project' | 'task' | 'title' | 'model'>) => call<T.Job>('POST', '/v1/agents', req),
  startTodo: (name: string, id: string, req: Pick<T.TodoStartRequest, 'task' | 'model'>) => call<T.TodoStart>('POST', `${project(name)}/todos/${encodeURIComponent(id)}/start`, req),
  addSchedule: (name: string, req: Omit<T.ScheduleRequest, 'precheck'>) => call<T.Schedule>('POST', `${project(name)}/schedules`, req),
  updateSchedule: (name: string, id: string, req: Omit<T.ScheduleRequest, 'precheck'>) => call<T.Schedule>('PATCH', `${project(name)}/schedules/${encodeURIComponent(id)}`, req),
  removeSchedule: (name: string, id: string) => call<void>('DELETE', `${project(name)}/schedules/${encodeURIComponent(id)}`),
  runSchedule: (name: string, id: string) => call<T.ScheduleRun>('POST', `${project(name)}/schedules/${encodeURIComponent(id)}/run`),
  // This phone's push notifications (internal/daemon/phonepush.go).
  push: () => call<T.PhonePush>('GET', '/lan/push'),
  setPush: (p: T.PhonePush) => call<T.PhonePush>('PUT', '/lan/push', p),
  testPush: () => call<T.PhonePushTest>('POST', '/lan/push/test'),
};

// refusedHere says the computer won't give a phone this at all: its AgentBox
// is from before phones could read it, so asking again changes nothing.
export const refusedHere = (err: Error | null): boolean => err instanceof ApiError && (err.status === 403 || err.status === 404);
// onceRefused is a query's retry: once, as every other's, unless refused.
export const onceRefused = (failures: number, err: Error): boolean => failures < 1 && !refusedHere(err);

export interface MediaSource {
  uri: string;
  headers?: Record<string, string>;
  cacheKey: string;
}

// mediaSource is an image of the daemon's for <Image source>: its address,
// the token it needs, and the name it is kept under on the phone, which is
// the same whatever route it came over. Without a route it still names the
// picture, so one already on the phone stays on screen while the connection
// is away; the token goes only to a route that proved itself.
export function mediaSource(path: string, s: Session | null | undefined = session()): MediaSource | undefined {
  if (!s) return undefined;
  const uri = `${s.origin}/api${path}`;
  return { uri, cacheKey: `${s.key}${path}`, ...(s.route ? { headers: { Authorization: `Bearer ${s.token}` } } : {}) };
}

// useMediaSource is mediaSource for what stays mounted across a drop: it
// changes when the route does, so a picture that couldn't load is asked for
// again.
export function useMediaSource(path: string) {
  const s = useSession();
  return useMemo(() => mediaSource(path, s), [path, s]);
}

export const mediaFilePath = (id: string) => `/v1/media/${encodeURIComponent(id)}/file`;
// mediaThumbPath is an item's small picture: a screenshot's, or a recording's
// poster frame (the daemon's, made with ffmpeg; without one it fails, and the
// tile shows a play mark on its own).
export const mediaThumbPath = (id: string) => `/v1/media/${encodeURIComponent(id)}/thumb`;
export const chatImagePath = (ref: string, id: string) => `${chatBase(ref)}/images/${encodeURIComponent(id)}`;
