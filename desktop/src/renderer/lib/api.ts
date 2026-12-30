// Typed calls to the daemon's HTTP API, sent through the main process.
import type { ApiResponse } from '../../preload';
import * as T from '../../shared/api.ts';
import { recordRequest, clientSpansPath } from './appTiming.ts';
import { recapQuery } from './recap.ts';
import type * as D from './diagnostics.ts';
import { Overview } from './overview.ts';
import { errorMessage } from './utils.ts';
import { t } from '../../shared/i18n/index.ts';
import { ensureVMRunning } from './vm.ts';
import { begin as beginRequest } from './daemonBusy.ts';
import { notOnServerSentence } from './server.ts';

export class ApiError extends Error {
  readonly status: number;
  // code is the daemon's Error.code: which refusal this is, when it says.
  readonly code?: string;
  // skipped is the daemon's Error.skipped: what making a folder a repository
  // would leave out of its first commit.
  readonly skipped?: T.SkippedPath[];
  // feature is the daemon's Error.feature: with not-on-server, which feature
  // an AgentBox server refused (lib/server.ts words it).
  readonly feature?: string;
  constructor(message: string, status: number, code?: string, skipped?: T.SkippedPath[], feature?: string) {
    super(message);
    this.status = status;
    this.code = code;
    this.skipped = skipped;
    this.feature = feature;
  }
}

// timed sends a request with send, as a span of the app's own (appTiming.ts)
// that counts toward the top bar's busy mark (daemonBusy.ts), but for the
// timing's own posts.
async function timed(method: string, path: string, send: () => Promise<ApiResponse>): Promise<ApiResponse> {
  const started = performance.now();
  const done = path.startsWith(clientSpansPath) ? () => {} : beginRequest();
  try {
    const res = await send();
    done(res.status === 504 && res.body.includes('"daemon_timeout"'));
    recordRequest(method, path, started, res.status);
    return res;
  } catch (err) {
    done();
    recordRequest(method, path, started, 0, errorMessage(err));
    throw new ApiError(errorMessage(err), 0);
  }
}

// failure is the error an answer of 400 or more is.
async function failure(res: ApiResponse): Promise<ApiError> {
  let message = res.body.trim();
  let code: string | undefined;
  let skipped: T.SkippedPath[] | undefined;
  let feature: string | undefined;
  let json = false;
  try {
    ({ error: message, code, skipped, feature } = JSON.parse(res.body) as T.Error);
    json = true;
  } catch {
    // not JSON
  }
  if (!json && (res.status === 404 || res.status === 405)) {
    const outdated = await outdatedDaemon();
    if (outdated) return new ApiError(t('shell.app.daemonOutdated', outdated), res.status, 'daemon_outdated');
  }
  // An AgentBox server's refusal, said in the app's language when the
  // feature is one it knows, else in the daemon's English.
  if (code === T.ErrorNotOnServer) message = notOnServerSentence(feature, message);
  return new ApiError(message || `HTTP ${res.status}`, res.status, code, skipped, feature);
}

async function call<R>(method: string, path: string, body?: unknown): Promise<R> {
  const res = await timed(method, path, () => window.agentbox.request(method, path, body));
  if (res.status >= 400) throw await failure(res);
  if (res.status === 204 || res.body === '') return undefined as R;
  return (res.contentType.includes('application/json') ? JSON.parse(res.body) : res.body) as R;
}

// What every project is asked for at once goes as one request (overview.ts).
export const overview = new Overview({
  lines: () => {
    const { overview: ask } = window.agentbox;
    return ask && ((path, onLines) => timed('GET', path, () => ask(path, onLines)));
  },
  failure,
});

// outdatedDaemon is the daemon's version and the app's when they differ. A
// request the daemon has no route for is answered by Go's own plain-text
// "404 page not found" (or 405), never the daemon's JSON errors: it's a
// request newer than the daemon, which is still the version from before the
// app updated (main/daemon.ts restarts it once its jobs are done).
async function outdatedDaemon(): Promise<{ daemon: string; app: string } | undefined> {
  try {
    const [info, version] = await Promise.all([window.agentbox.info(), window.agentbox.request('GET', '/v1/version')]);
    const daemon = (JSON.parse(version.body) as { version?: string }).version;
    if (!info.packaged || !daemon || daemon === 'dev' || daemon === info.version) return undefined;
    return { daemon, app: info.version };
  } catch {
    return undefined;
  }
}

// page is call for a list read a page at a time (?limit=), whose answer is
// a page with its items in. A daemon from before these lists paged (still
// running after the app was updated: restartIfStale leaves one busy with jobs
// alone) answers the plain list, whose page.items was undefined, and the app
// crashed with "Cannot read properties of undefined (reading 'map')". Such a
// list is one page holding it all.
// mediaListPath is where a Media list is read: one project's under the
// project, which a paired phone may read too (lanReads in
// internal/daemon/lan.go), and every project's at /v1/media, which it may not.
// Both answer the same filters.
function mediaListPath(suffix: string, query: URLSearchParams): string {
  const project = query.get('project');
  if (!project) return `/v1/media${suffix}?${query}`;
  const q = new URLSearchParams(query);
  q.delete('project');
  return `/v1/projects/${encodeURIComponent(project)}/media${suffix}?${q}`;
}

async function page<P extends { items: unknown[]; next?: string; total?: number }>(path: string): Promise<P> {
  const res = await call<P | P['items'] | null | undefined>('GET', path);
  if (Array.isArray(res)) return { items: res, total: res.length } as unknown as P;
  if (!res || typeof res !== 'object') return { items: [], total: 0 } as unknown as P;
  return { ...res, items: Array.isArray(res.items) ? res.items : [] };
}

// text is call for an endpoint that answers plain text. An empty answer is ''
// rather than call's undefined: a job that hasn't logged a line, an agent with
// no changes or an empty brief is an empty body, and callers treat it as text.
async function text(method: string, path: string): Promise<string> {
  return (await call<string | undefined>(method, path)) ?? '';
}

// pagePath is the daemon path of a Hatch page's HTML, which the app frames
// through agentbox-media://api (main/media.ts).
export const pagePath = (name: string, id: string) =>
  `/v1/projects/${encodeURIComponent(name)}/artifacts/${encodeURIComponent(id)}/page`;

const project = (name: string) => `/v1/projects/${encodeURIComponent(name)}`;
const agent = (ref: string) => `/v1/agents/${ref.split('/').map(encodeURIComponent).join('/')}`;

// isLeadName says a name is one a session of a project's chat runs under: the
// lead's, "lead", or "lead.<session>" (internal/state/leadsessions.go).
export const isLeadName = (name: string | undefined) => !name || name === T.LeadName || name.startsWith(`${T.LeadName}.`);

// sessionOfRef is the session of a project's chat, or of the Home chat, a
// lead's ref names: "main" for "web/lead", the session every chat had before
// sessions, and undefined for an agent's ref.
export const sessionOfRef = (ref: string): string | undefined => {
  const [, name] = ref.split('/');
  if (!name) return undefined;
  if (name === T.LeadName) return 'main';
  return name.startsWith(`${T.LeadName}.`) ? name.slice(T.LeadName.length + 1) : undefined;
};

// untitledTopic shows an untitled session's placeholder topic in the app's
// language.
export const untitledTopic = (s: T.LeadSession): T.LeadSession => (s.untitled ? { ...s, topic: t('sessions.untitled') } : s);

// sessionRef is the ref a session's lead, and its chat, are known by.
export const sessionRef = (project: string, session: string) => `${project}/${session === 'main' ? T.LeadName : `${T.LeadName}.${session}`}`;

// A chat's routes for one of its sessions: the project's own, or the Home
// chat's (T.HomeProject), under /sessions/<id>.
// wholeThread fills in a chat's lists that a daemon sent as null, as earlier
// ones did for an offline Connect computer's chat (its options and commands):
// every reader takes them as arrays, and one null took the agent list down.
export function wholeThread(thread: T.ChatThread): T.ChatThread {
  const session = thread.session ?? ({ state: 'off', tool: '' } as T.ChatSession);
  return { ...thread, items: thread.items ?? [], session: { ...session, options: session.options ?? [], commands: session.commands ?? [] } };
}

const projectChatBase = (ref: string) => {
  const [p] = ref.split('/');
  const session = sessionOfRef(ref);
  return session ? `${project(p)}/sessions/${encodeURIComponent(session)}` : project(p);
};

// A chat belongs to an agent, or to a project. A project's chat is driven by its
// lead, which has no machine of its own, so it lives under the project.
const chatBase = (ref: string) => {
  const [, name] = ref.split('/');
  return isLeadName(name) ? `${projectChatBase(ref)}/chat` : `${agent(ref)}/chat`;
};

export const isProjectChat = (ref: string) => {
  const [, name] = ref.split('/');
  return isLeadName(name);
};
export const agentPath = agent;
// The WebSocket paths of an agent's VNC displays, for lib/vnc.
export const browserViewPath = (ref: string) => `${agent(ref)}/browser/view`;
// The WebSocket of an iOS simulator's screen, which the agent drives from
// its panel (internal/iossim): H.264 frames and input, not VNC.
export const iosViewPath = (ref: string, device: string) => `${agent(ref)}/ios/view?device=${encodeURIComponent(device)}`;
export const androidStreamPath = (ref: string) => `${agent(ref)}/android/stream`;

// The Home chat is a lead kept under T.HomeProject rather than a project.
export const isHomeChat = (ref: string) => ref.split('/')[0] === T.HomeProject;

// A worktree's files live at the same base as its chat: the lead's under the
// project, an agent's under the agent.
// A past agent's ("past:<ref>", lib/rightPanel.ts) are read from its branch.
const filesBase = (ref: string) => {
  if (ref.startsWith('past:')) return `/v1/archived-agents/${ref.slice(5).split('/').map(encodeURIComponent).join('/')}/files`;
  const [, name] = ref.split('/');
  return isLeadName(name) ? `${projectChatBase(ref)}/files` : `${agent(ref)}/files`;
};

// A secrets target is a project ("pawly"), one agent ("pawly/agent-01"), or
// globalSecrets for every agent of every project: the scopes the command line
// takes.
export const globalSecrets = '*';
const secretsBase = (target: string) =>
  target === globalSecrets ? '/v1/secrets' : target.includes('/') ? `${agent(target)}/secrets` : `${project(target)}/secrets`;
// Connectors take the same two targets, and '' for the AgentBox-wide ones.
const connectorsBase = (target: string) =>
  target === '' ? '/v1/connectors' : target.includes('/') ? `${agent(target)}/connectors` : `${project(target)}/connectors`;
const connectorPath = (target: string, name: string) => `${connectorsBase(target)}/${encodeURIComponent(name)}`;

export type AgentAction = 'start' | 'stop' | 'pause' | 'resume';

// A past agent, by ref, under /v1/archived-agents.
const archived = (ref: string) => `/v1/archived-agents/${ref.split('/').map(encodeURIComponent).join('/')}`;

// Which past agents to list: of one project or every one, matching q (name,
// title, task, branch, pull request), by their pull request's state (or
// 'none'), archived at or after since and up to until (dates or ISO times).
export interface ArchivedQuery {
  project?: string;
  q?: string;
  pr?: string;
  since?: string;
  until?: string;
  limit?: number;
}

// ChatPage is which part of a chat to read (api.chat), by item id.
export interface ChatPage {
  limit: number;
  before?: string;
  from?: string;
  around?: string;
  after?: string;
}

// A part of the token ledger: every project, one project, or one agent, since
// a time or a stretch back from now ("5h", "7d"); no since is all of it.
export interface TokenQuery {
  project?: string;
  agent?: string;
  since?: string;
}

export interface ResourceTimeQuery {
  since: string;
}

const resourceTimeParams = (q: ResourceTimeQuery) => `?${new URLSearchParams({ since: q.since })}`;

const tokenParams = (q: TokenQuery, extra: Record<string, string> = {}) => {
  const params = new URLSearchParams(extra);
  if (q.project) params.set('project', q.project);
  if (q.agent) params.set('agent', q.agent);
  if (q.since) params.set('since', q.since);
  const s = params.toString();
  return s ? `?${s}` : '';
};

// providerQuery names an OpenCode account's provider in its path.
function providerQuery(provider?: string): string {
  return provider ? `?provider=${encodeURIComponent(provider)}` : '';
}

export const api = {
  settings: () => call<T.Settings>('GET', '/v1/settings'),
  // Chatting from a phone on the local network.
  connect: () => call<T.ConnectStatus>('GET', '/v1/connect'),
  connectDeletion: () => call<T.ConnectDeletion>('GET', '/v1/connect/deletion'),
  linkConnect: (req: T.ConnectLinkRequest) => call<T.ConnectStatus>('POST', '/v1/connect/link', req),
  cancelConnectLink: () => call<void>('DELETE', '/v1/connect/link'),
  unlinkConnect: () => call<T.ConnectStatus>('DELETE', '/v1/connect'),
  updateConnect: (req: T.UpdateConnectRequest) => call<T.ConnectStatus>('PATCH', '/v1/connect', req),
  approveConnect: (code: string) => call<T.ConnectStatus>('POST', '/v1/connect/approve', { code } satisfies T.ConnectApproveRequest),
  removeConnectDevice: (key: string) => call<void>('DELETE', `/v1/connect/devices/${encodeURIComponent(key)}`),
  // The hubs on the account (internal/daemon/accounthubs.go).
  connectHubs: () => call<T.ConnectHubs>('GET', '/v1/connect/hubs'),
  addConnectHub: (req: T.AddConnectHubRequest) => call<T.ConnectHubs>('POST', '/v1/connect/hubs', req),
  cancelConnectHub: () => call<void>('DELETE', '/v1/connect/hubs'),
  removeConnectHub: (id: string) => call<T.ConnectHubs>('DELETE', `/v1/connect/hubs/${encodeURIComponent(id)}`),
  connectMachines: () => call<T.ConnectMachines>('GET', '/v1/connect/machines'),
  openConnectMachine: (id: string) => call<T.ConnectOpen>('POST', `/v1/connect/machines/${encodeURIComponent(id)}/open`),
  // A project's "Sync with my computers" (internal/api/projectsync.go).
  projectSync: (project: string) => call<T.ProjectSync>('GET', `/v1/projects/${encodeURIComponent(project)}/sync`),
  setProjectSync: (project: string, enabled: boolean) => call<T.ProjectSync>('PUT', `/v1/projects/${encodeURIComponent(project)}/sync`, { enabled } satisfies T.ProjectSyncRequest),
  // This machine's connection to a hub, as an environment.
  remote: () => call<T.RemoteStatus>('GET', '/v1/remote'),
  pairRemote: (req: T.RemotePairRequest) => call<T.RemoteStatus>('POST', '/v1/remote/pair', req),
  // The pools agents can run on, through a hub: a Kubernetes cluster's pods.
  pools: () => call<T.Pool[]>('GET', '/v1/pools'),
  discoverPools: (req: T.HubPoolsRequest) => call<T.HubPools>('POST', '/v1/pools/discover', req),
  connectPool: (name: string, req: T.PoolConnectRequest) => call<T.Pool>('PUT', `/v1/pools/${encodeURIComponent(name)}`, req),
  setPoolKey: (name: string, key: string) => call<T.Pool>('PUT', `/v1/pools/${encodeURIComponent(name)}/key`, { key } satisfies T.PoolKeyRequest),
  disconnectPool: (name: string) => call<void>('DELETE', `/v1/pools/${encodeURIComponent(name)}`),
  // The projects a pool serves: none until some are chosen.
  lan: () => call<T.LANStatus>('GET', '/v1/lan'),
  updateLAN: (req: T.UpdateLANRequest) => call<T.LANStatus>('PATCH', '/v1/lan', req),
  pairLAN: () => call<T.LANPairing>('POST', '/v1/lan/pairings'),
  share: () => call<T.ShareStatus>('GET', '/v1/share'),
  updateShare: (req: T.UpdateShareRequest) => call<T.ShareStatus>('PATCH', '/v1/share', req),
  pairShare: () => call<T.SharePairing>('POST', '/v1/share/pairings'),
  updateSharePeer: (id: string, req: T.UpdateSharePeerRequest) => call<T.SharePeer>('PATCH', `/v1/share/peers/${encodeURIComponent(id)}`, req),
  removeSharePeer: (id: string) => call<void>('DELETE', `/v1/share/peers/${encodeURIComponent(id)}`),
  addShareRemote: (link: string) => call<T.ShareRemote>('POST', '/v1/share/remotes', { link } satisfies T.AddShareRemoteRequest),
  updateShareRemote: (id: string, req: T.UpdateShareRemoteRequest) => call<T.ShareRemote>('PATCH', `/v1/share/remotes/${encodeURIComponent(id)}`, req),
  removeShareRemote: (id: string) => call<void>('DELETE', `/v1/share/remotes/${encodeURIComponent(id)}`),
  // Syncing with paired AgentBoxes (Settings → Other AgentBoxes): a job that works out
  // what a sync would do, whose result is a SyncPlan, then the job that does
  // it with the user's choices, whose result is a SyncReport.
  planSync: (req: T.SyncPlanRequest) => call<T.Job>('POST', '/v1/share/sync/plan', req),
  sync: (req: T.SyncRequest) => call<T.Job>('POST', '/v1/share/sync', req),
  sharePeerActivity: (id: string, limit = 100) => call<T.ShareActivity[]>('GET', `/v1/share/peers/${encodeURIComponent(id)}/activity?limit=${limit}`),
  // What was written in a shared project while its owner was away, waiting
  // to be sent once it is back (lib/outbox.ts), and taking one back.
  shareOutbox: () => call<T.ShareQueued[]>('GET', '/v1/share/outbox'),
  cancelShareQueued: (id: number) => call<void>('DELETE', `/v1/share/outbox/${id}`),
  // What this window has open, for the people of a shared project
  // (lib/here.ts), and who is in each project.
  renewHere: (req: T.HereRequest) => call<void>('PUT', '/v1/here', req),
  leaveHere: (client: string) => call<void>('DELETE', `/v1/here/${encodeURIComponent(client)}`),
  whoIsHere: () => call<T.ProjectHere[]>('GET', '/v1/here'),
  // Whether this computer can run the agents a remote project's chat makes
  // for you ("On my PC" beside its composer), and why not.
  shareRunOn: (project: string) => call<T.ShareRunOn>('GET', `/v1/projects/${encodeURIComponent(project)}/run-on`),
  mcpApps: () => call<T.MCPPairings>('GET', '/v1/remote/mcp'),
  updateMCPApps: (req: T.UpdateMCPRequest) => call<T.MCPPairings>('PATCH', '/v1/remote/mcp', req),
  pairMCPApp: (req: T.MCPPairRequest) => call<T.MCPPairingSecret>('POST', '/v1/remote/mcp/pairings', req),
  newMCPAppCode: (id: string) => call<T.MCPPairingSecret>('POST', `/v1/remote/mcp/pairings/${encodeURIComponent(id)}/code`),
  revokeMCPApp: (id: string) => call<void>('DELETE', `/v1/remote/mcp/pairings/${encodeURIComponent(id)}`),
  removeLANPhone: (id: string) => call<void>('DELETE', `/v1/lan/phones/${encodeURIComponent(id)}`),
  updateLANPhone: (id: string, scopes: string[]) =>
    call<T.LANPhone>('PATCH', `/v1/lan/phones/${encodeURIComponent(id)}`, { scopes } satisfies T.UpdateLANPhoneRequest),
  lanPhoneAudit: (id: string, before = 0) =>
    call<T.LANAudit>('GET', `/v1/lan/phones/${encodeURIComponent(id)}/audit${before > 0 ? `?before=${before}` : ''}`),
  update: () => call<T.UpdateStatus>('GET', '/v1/update'),
  latestRelease: () => call<T.UpdateRelease>('GET', '/v1/update/release'),
  updateSettings: (req: T.UpdateSettingsRequest) => call<T.Settings>('PATCH', '/v1/settings', req),
  usageStatsPending: () => call<T.UsageStatsPending>('GET', '/v1/usage-stats/pending'),
  countFeature: (feature: string) => call<void>('POST', `/v1/usage-stats/${encodeURIComponent(feature)}`),
  reportDraft: (req: T.ReportDraftRequest) => call<T.ReportDraft>('POST', '/v1/reports/draft', req),
  sendReport: (req: T.ReportRequest) => call<T.ReportSent>('POST', '/v1/reports', req),
  tokens: (q: TokenQuery) => call<T.TokenReport>('GET', `/v1/tokens${tokenParams(q)}`),
  // The user's week with AgentBox (components/RecapView): this one, or weeks before.
  recap: (weeks: number) => call<T.Recap>('GET', recapQuery(weeks)),
  // Where agents' time went (components/ResourceTime.tsx).
  agentResourceTime: (ref: string, q: ResourceTimeQuery) => call<T.AgentResourceReport>('GET', `/v1/agents/${ref.split('/').map(encodeURIComponent).join('/')}/resource-time${resourceTimeParams(q)}`),
  projectResourceTime: (project: string, q: ResourceTimeQuery) => call<T.ProjectResourceReport>('GET', `/v1/projects/${encodeURIComponent(project)}/resource-time${resourceTimeParams(q)}`),
  vmResourceTime: (q: ResourceTimeQuery) => call<T.VMResourceReport>('GET', `/v1/resource-time${resourceTimeParams(q)}`),
  claudeLimits: () => call<T.ClaudeLimit[]>('GET', '/v1/limits'),
  codexLimits: () => call<T.ClaudeLimit[]>('GET', '/v1/limits?tool=codex'),
  tokenTurns: (q: TokenQuery, limit = 100) => call<T.TokenTurn[]>('GET', `/v1/tokens/turns${tokenParams(q, { limit: String(limit) })}`),
  theme: () => call<T.Theme>('GET', '/v1/theme'),
  updateTheme: (req: T.UpdateThemeRequest) => call<T.Theme>('PATCH', '/v1/theme', req),
  // The user's customization of the app's look (lib/customization.ts): what
  // a chat's appearance tool changes, and Settings resets.
  customization: () => call<T.CustomizationStatus>('GET', '/v1/customization'),
  // Dictation and read aloud, run by the daemon (internal/speech): the app
  // records and plays, and sends WAV as base64 inside JSON.
  speech: () => call<T.SpeechStatus>('GET', '/v1/speech'),
  updateSpeech: (req: T.UpdateSpeechRequest) => call<T.SpeechStatus>('PATCH', '/v1/speech', req),
  downloadSpeechModel: (id: string) => call<T.SpeechStatus>('POST', `/v1/speech/models/${encodeURIComponent(id)}`),
  removeSpeechModel: (id: string) => call<T.SpeechStatus>('DELETE', `/v1/speech/models/${encodeURIComponent(id)}`),
  setSpeechKey: (provider: string, value: string) =>
    value
      ? call<T.SpeechStatus>('PUT', `/v1/speech/keys/${encodeURIComponent(provider)}`, { value } satisfies T.SpeechKeyRequest)
      : call<T.SpeechStatus>('DELETE', `/v1/speech/keys/${encodeURIComponent(provider)}`),
  transcribe: (req: T.TranscribeRequest) => call<T.Transcription>('POST', '/v1/speech/transcribe', req),
  synthesize: (req: T.SynthesizeRequest) => call<T.Synthesis>('POST', '/v1/speech/synthesize', req),
  resetCustomization: () => call<T.CustomizationStatus>('DELETE', '/v1/customization'),
  projects: () => call<T.Project[]>('GET', '/v1/projects'),
  // project is one project with its envFiles, which the list leaves empty.
  project: (name: string) => call<T.Project>('GET', `/v1/projects/${encodeURIComponent(name)}`),
  addProject: (req: T.AddProjectRequest) => call<T.Project>('POST', '/v1/projects', req),
  // cloneProject starts the job that clones a repository and adds it: the
  // finished job's result is the Project.
  cloneProject: (req: T.CloneProjectRequest) => call<T.Job>('POST', '/v1/projects/clone', req),
  updateProject: (name: string, req: T.UpdateProjectRequest) => call<T.Project>('PATCH', project(name), req),
  // Whose pull requests from forks the project always allows, and allowing one
  // at the commit the user looked at.
  forkAuthors: (name: string) => call<T.ForkAuthors>('GET', `${project(name)}/fork-authors`),
  addForkAuthor: (name: string, login: string) => call<T.ForkAuthors>('POST', `${project(name)}/fork-authors`, { login } satisfies T.AddPRSteerUserRequest),
  removeForkAuthor: (name: string, id: number) => call<T.ForkAuthors>('DELETE', `${project(name)}/fork-authors/${id}`),
  allowForkPull: (name: string, number: number, headSha: string) =>
    call<T.PullFork>('PUT', `${project(name)}/pulls/${number}/fork-allowed`, { headSha } satisfies T.AllowForkPullRequest),
  disallowForkPull: (name: string, number: number) => call<T.PullFork>('DELETE', `${project(name)}/pulls/${number}/fork-allowed`),
  // The gitignored files the project's new agents are given.
  agentFiles: (name: string) => call<T.AgentFiles>('GET', `${project(name)}/agent-files`),
  setSendAgentFiles: (name: string, send: boolean) => call<T.AgentFiles>('PUT', `${project(name)}/agent-files`, { send } satisfies T.AgentFilesRequest),
  // Who may steer the project's agents from comments on their pull requests.
  prSteering: (name: string) => call<T.PRSteering>('GET', `${project(name)}/pr-steering`),
  setPRSteering: (name: string, on: boolean) => call<T.PRSteering>('PUT', `${project(name)}/pr-steering`, { on } satisfies T.UpdatePRSteeringRequest),
  addPRSteerUser: (name: string, login: string) => call<T.PRSteering>('POST', `${project(name)}/pr-steering/users`, { login } satisfies T.AddPRSteerUserRequest),
  removePRSteerUser: (name: string, id: number) => call<T.PRSteering>('DELETE', `${project(name)}/pr-steering/users/${id}`),
  removeProject: (name: string) => call<void>('DELETE', project(name)),
  // When the user last wrote to each project and when anything last happened
  // in its chats: v2's sidebar sorts and settles projects by them.
  projectActivity: () => call<T.ProjectActivity[]>('GET', '/v1/project-activity'),
  // A project's icon: the user's choice, else the one found in its repository.
  projectIcon: (name: string) => overview.read(T.OverviewIcon, name, () => call<T.ProjectIcon>('GET', `${project(name)}/icon`)),
  projectIconCandidates: (name: string) => call<T.ProjectIconCandidate[]>('GET', `${project(name)}/icon/candidates`),
  setProjectIcon: (name: string, req: T.SetProjectIconRequest) => call<T.ProjectIcon>('PUT', `${project(name)}/icon`, req),
  resetProjectIcon: (name: string) => call<T.ProjectIcon>('DELETE', `${project(name)}/icon`),
  // How the projects list is organised (D79): the sections, and one call that
  // carries a whole new order rather than a move for the daemon to infer.
  sections: () => call<T.Section[]>('GET', '/v1/sections'),
  addSection: (name: string) => call<T.Section>('POST', '/v1/sections', { name } satisfies T.AddSectionRequest),
  updateSection: (id: string, req: T.UpdateSectionRequest) => call<T.Section>('PATCH', `/v1/sections/${encodeURIComponent(id)}`, req),
  removeSection: (id: string) => call<void>('DELETE', `/v1/sections/${encodeURIComponent(id)}`),
  // A section's icon (D79): an image's data, which the list leaves out;
  // choosing one, and the folder again.
  sectionIcon: (id: string) => call<T.SectionIcon>('GET', `/v1/sections/${encodeURIComponent(id)}/icon`),
  setSectionIcon: (id: string, req: T.SetSectionIconRequest) => call<T.Section>('PUT', `/v1/sections/${encodeURIComponent(id)}/icon`, req),
  resetSectionIcon: (id: string) => call<T.Section>('DELETE', `/v1/sections/${encodeURIComponent(id)}/icon`),
  // The sidebar's hidden projects, replaced whole.
  sidebarLayout: () => call<T.SidebarLayout>('GET', '/v1/sidebar'),
  setSidebarLayout: (layout: T.SidebarLayout) => call<T.SidebarLayout>('PUT', '/v1/sidebar', layout),
  setProjectLayout: (layout: T.ProjectLayout) => call<T.Project[]>('PUT', '/v1/projects/layout', layout),
  brief: (name: string) => text('GET', `${project(name)}/brief`),
  instructions: () => call<T.Instructions>('GET', '/v1/instructions'),
  saveInstructions: (text: string) => call<T.Instructions>('PUT', '/v1/instructions', { text } satisfies T.InstructionsRequest),
  notes: (name: string) => call<T.Notes>('GET', `${project(name)}/notes`),
  saveNotes: (name: string, text: string) => call<T.Notes>('PUT', `${project(name)}/notes`, { text } satisfies T.NotesRequest),
  base: async (name: string) => {
    try {
      return await call<T.Base>('GET', `${project(name)}/base`);
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) return null;
      throw err;
    }
  },
  // Saving is a job: it snapshots a whole machine, copies it and scrubs the
  // copy, which takes seconds to minutes. The other three are renames and
  // deletes, and answer in the request.
  saveBase: (name: string, agent: string) => call<T.Job>('POST', `${project(name)}/base`, { agent } satisfies T.SaveBaseRequest),
  revertBase: (name: string) => call<T.Base>('POST', `${project(name)}/base/revert`),
  removeBase: (name: string) => call<void>('DELETE', `${project(name)}/base`),
  removePreviousBase: (name: string) => call<void>('DELETE', `${project(name)}/base?previous=1`),

  agents: () => call<T.Agent[]>('GET', '/v1/agents'),
  oneAgent: (ref: string) => call<T.Agent>('GET', agent(ref)),
  // Making or starting an agent in VM mode brings the VM up first, so the
  // one click is all it takes after Free resources turned everything off.
  createAgent: async (req: T.CreateAgentRequest) => {
    await ensureVMRunning();
    return call<T.Job>('POST', '/v1/agents', req);
  },
  // createAgentFromPhone is all a paired phone may say of a new agent
  // (lanBodies in internal/daemon/lan.go): the rest is the project's.
  createAgentFromPhone: (req: Pick<T.CreateAgentRequest, 'project' | 'task' | 'title' | 'model'>) => call<T.Job>('POST', '/v1/agents', req),
  // Groups: one task on several agents at once, compared to keep one.
  fanOut: async (req: T.FanOutRequest) => {
    await ensureVMRunning();
    return call<T.FanOutResult>('POST', '/v1/groups', req);
  },
  groups: () => call<T.Group[]>('GET', '/v1/groups'),
  // How projects and agents connect, for the Home Dashboard's Graph.
  graph: (retired: boolean, days: number) => call<T.Graph>('GET', `/v1/graph?retired=${retired ? 1 : 0}&days=${days}`),
  group: (id: string) => call<T.Group>('GET', `/v1/groups/${encodeURIComponent(id)}`),
  keepInGroup: (id: string, agent: string) => call<T.Group>('POST', `/v1/groups/${encodeURIComponent(id)}/keep`, { agent } satisfies T.KeepRequest),
  closeGroup: (id: string) => call<T.Group>('POST', `/v1/groups/${encodeURIComponent(id)}/close`),
  judgeGroup: (id: string) => call<T.Group>('POST', `/v1/groups/${encodeURIComponent(id)}/judge`),
  updateAgent: (ref: string, req: T.UpdateAgentRequest) => call<T.Agent>('PATCH', agent(ref), req),
  // An existing agent's goal set or changed, which sends it to work towards
  // it, or cleared (internal/daemon/goals.go).
  setGoal: (ref: string, spec: T.GoalSpec) => call<T.GoalResult>('PUT', `${agent(ref)}/goal`, spec),
  clearGoal: (ref: string) => call<T.GoalResult>('DELETE', `${agent(ref)}/goal`),
  destroyAgent: (ref: string, force: boolean, deleteBranch: boolean, deleteMedia: boolean) =>
    call<void>('DELETE', `${agent(ref)}?force=${force}&deleteBranch=${deleteBranch}&deleteMedia=${deleteMedia}`),
  agentDisk: (ref: string) => call<T.AgentDisk>('GET', `${agent(ref)}/disk`),
  // The agents holding a stopped machine, in project or every project; check
  // adds what "remove stopped agents' machines" would do with each.
  stoppedMachines: (project: string, check: boolean) =>
    call<T.StoppedMachines>('GET', `/v1/stopped-machines?${new URLSearchParams({ ...(project && { project }), ...(check && { check: '1' }) })}`),
  removeStopped: (agents: string[]) => call<T.RemoveStoppedResult>('POST', '/v1/stopped-machines/remove', { agents } satisfies T.RemoveStoppedRequest),
  agentCredential: (ref: string) => call<T.ToolCredential>('GET', `${agent(ref)}/credential`),
  agentAction: async (ref: string, action: AgentAction) => {
    if (action === 'start' || action === 'resume') await ensureVMRunning();
    return call<T.Agent>('POST', `${agent(ref)}/${action}`);
  },
  // Free resources: stop every running or paused agent, or only refs, as a
  // job whose result is a StopAgentsResult.
  stopAgents: (refs?: string[]) => call<T.Job>('POST', '/v1/agents/stop', { refs } satisfies T.StopAgentsRequest),
  diffStat: (ref: string) => text('GET', `${agent(ref)}/diff?stat=true`),
  // diff is the agent's whole diff against its base, for a review with no pull request.
  diff: (ref: string) => text('GET', `${agent(ref)}/diff`),
  // flaggedFiles are the files its branch adds or changes that make tools run code.
  flaggedFiles: (ref: string) => call<T.FlaggedFile[]>('GET', `${agent(ref)}/flagged-files`),
  // mergeAgent merges the agent's branch into the one it started from, here:
  // how a project with no remote lands its work.
  mergeAgent: (ref: string, req: T.MergeAgentRequest = {}) => call<T.MergeAgentResult>('POST', `${agent(ref)}/merge`, req),

  // Past agents: an agent whose machine was removed is kept, with its chat,
  // until it is deleted here. Its chat reads through the live routes
  // (api.chat, api.searchChat), and nothing can be sent to it; continuing it
  // makes a new agent on its branch, as a job like createAgent's.
  archivedAgents: (q: ArchivedQuery = {}) => {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(q)) if (v) params.set(k, String(v));
    const query = params.toString();
    return call<T.ArchivedAgent[]>('GET', `/v1/archived-agents${query ? `?${query}` : ''}`);
  },
  archivedAgent: (ref: string) => call<T.ArchivedAgent>('GET', archived(ref)),
  // archivedDiff is a past agent's whole diff, its kept branch against where it started.
  archivedDiff: (ref: string) => text('GET', `${archived(ref)}/diff`),
  // diffFiles is the changed files of an agent's diff, as "added<TAB>removed<TAB>path" lines, and
  // diffFile one file's patch, so a big change is read a file at a time. (A daemon that doesn't know
  // them answers the whole diff: parseNumstat says so.)
  diffFiles: (ref: string, past: boolean) => text('GET', `${past ? archived(ref) : agent(ref)}/diff?files=true`),
  diffFile: (ref: string, past: boolean, path: string) => text('GET', `${past ? archived(ref) : agent(ref)}/diff?path=${encodeURIComponent(path)}`),
  deleteArchived: (ref: string) => call<void>('DELETE', archived(ref)),
  deleteArchivedMany: (refs: string[]) => call<T.DeleteArchivedResult>('POST', '/v1/archived-agents/delete', { refs } satisfies T.DeleteArchivedRequest),
  continueArchived: async (ref: string, req: T.ContinueArchivedRequest) => {
    await ensureVMRunning();
    return call<T.Job>('POST', `${archived(ref)}/continue`, req);
  },
  // restoreArchived brings a past agent back as it was: its job's result is the agent.
  restoreArchived: async (ref: string) => {
    await ensureVMRunning();
    return call<T.Job>('POST', `${archived(ref)}/restore`);
  },

  // A chat is read a page at a time: the latest limit messages, the ones
  // before an item, everything from an item on, limit messages on each side
  // of an item (around), or the ones after it. Without a page it is the whole
  // conversation.
  chat: (ref: string, page?: ChatPage) => {
    const q = page && Object.entries({ ...page, limit: String(page.limit) }).filter((kv): kv is [string, string] => !!kv[1]);
    return call<T.ChatThread>('GET', q ? `${chatBase(ref)}?${new URLSearchParams(q)}` : chatBase(ref)).then(wholeThread);
  },
  // What in a chat holds query, loaded or not: its items, oldest first.
  // kinds narrows it to items of those kinds (user, aside, assistant…).
  searchChat: (ref: string, query: string, kinds: string[] = []) =>
    call<T.ChatSearch>('GET', `${chatBase(ref)}/search?${new URLSearchParams({ q: query, ...(kinds.length ? { kinds: kinds.join(',') } : {}) })}`),
  // One of a chat's background tasks with the end of its output, or the
  // piece of it that ends at byte offset before.
  chatBackgroundTask: (ref: string, task: string, before?: number) =>
    call<T.ChatBackgroundDetail>('GET', `${chatBase(ref)}/background/${encodeURIComponent(task)}${before ? `?before=${before}` : ''}`),
  startChat: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/start`),
  // viewAgent says the app shows an agent: its builds go first while memory is
  // short, and one On hold after sitting idle starts again (daemon/viewing.go).
  viewAgent: (ref: string) => call<void>('PUT', `${agent(ref)}/viewing`),
  // to sends a message written in a project's chat to one of its agents
  // instead (shared/messageTarget.ts).
  // extra is who it goes to (to) in a project's chat, or where the agents it
  // asks for run (runOn) in a project another AgentBox shares. intent is what a
  // message sent mid-turn is: 'ask' is answered by AgentBox from what it knows
  // (the side responder), 'tell' goes to the agent, and 'auto' lets AgentBox
  // decide.
  sendChat: (ref: string, text: string, images?: T.ChatImageUpload[], files?: T.ChatFileUpload[], extra?: { to?: string; runOn?: string; intent?: 'auto' | 'ask' | 'tell' }) =>
    call<T.ChatItem>('POST', `${chatBase(ref)}/messages`, { text, images, files: files?.length ? files : undefined, ...extra } satisfies T.ChatMessageRequest),
  // sendStatusToAgent sends a status question AgentBox answered on to the
  // agent, as a message.
  sendStatusToAgent: (ref: string, item: string) => call<T.ChatItem>('POST', `${chatBase(ref)}/status/${encodeURIComponent(item)}/send`),
  chatImageUrl: (ref: string, id: string) => window.agentbox.chatImageUrl(`${chatBase(ref)}/images/${encodeURIComponent(id)}`),
  // chatFileUrl is where the renderer plays a file sent in a chat from.
  chatFileUrl: (ref: string, file: T.ChatFile) => window.agentbox.chatImageUrl(`${chatBase(ref)}/files/${encodeURIComponent(file.id)}`),
  // openChatFile opens a file sent in a chat with the system's default app:
  // the desktop downloads it first, a browser saves it.
  openChatFile: (ref: string, file: T.ChatFile) => window.agentbox.openChatFile(`${chatBase(ref)}/files/${encodeURIComponent(file.id)}`, file.name),
  // A message still waiting for the AI tool can be edited or withdrawn; the
  // daemon answers 409 once the tool has it.
  editChatMessage: (ref: string, item: string, text: string) =>
    call<T.ChatItem>('PATCH', `${chatBase(ref)}/messages/${encodeURIComponent(item)}`, { text } satisfies T.ChatMessageEdit),
  withdrawChatMessage: (ref: string, item: string) => call<T.ChatItem>('DELETE', `${chatBase(ref)}/messages/${encodeURIComponent(item)}`),
  cancelChat: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/cancel`),
  // resumeChat is "Resume now" on an agent paused on a usage limit.
  resumeChat: (ref: string) => call<void>('POST', `${chatBase(ref)}/resume`),
  reloadChatTools: (ref: string) => call<T.ChatSession>('POST', `${chatBase(ref)}/reload`),
  answerChat: (ref: string, item: string, optionId: string) =>
    call<T.ChatItem>('POST', `${chatBase(ref)}/permissions/${encodeURIComponent(item)}`, { optionId } satisfies T.ChatAnswerRequest),
  // Dismisses a card of an agent's permission request in a lead's chat that
  // was settled somewhere it never heard of: only the card settles.
  dismissAgentPermission: (leadRef: string, item: string) =>
    call<T.ChatItem>('POST', `${chatBase(leadRef)}/agent-permissions/${encodeURIComponent(item)}/dismiss`),
  setChatOption: (ref: string, option: string, value: string) =>
    call<T.ChatSession>('PUT', `${chatBase(ref)}/options/${encodeURIComponent(option)}`, { value } satisfies T.ChatOptionRequest),
  // How far you have read a chat, saying you read on, and marking it unread
  // from an item (lib/chatRead.ts).
  chatRead: (ref: string) => call<T.ChatRead>('GET', `${chatBase(ref)}/read`),
  readChat: (ref: string, req: T.ReadChatRequest) => call<T.ChatRead>('PUT', `${chatBase(ref)}/read`, req),
  unreadChat: (ref: string, item: string) => call<T.ChatRead>('POST', `${chatBase(ref)}/unread`, { item } satisfies T.UnreadChatRequest),
  chatsUnread: () => call<T.ChatsUnread>('GET', '/v1/chat-reads'),
  clearChat: (ref: string) => call<void>('DELETE', chatBase(ref)),
  // A lead's AI tool and account, chosen in its composer: what it can switch
  // to, and the choice, which applies from its next message. project is the
  // project's name, or T.HomeProject for the Home chat.
  // ref is the chat's lead's: a session's, or the Home chat's.
  chatRunners: (ref: string) => call<T.LeadRunners>('GET', `${chatBase(ref)}/runners`),
  setChatRunner: (ref: string, req: T.LeadRunnerRequest) => call<T.ChatSession>('PUT', `${chatBase(ref)}/runner`, req),
  // An agent's, in the lead's shapes: which AI tools its machine has and the
  // accounts of each, and the switch, which applies at once, between turns.
  agentRunners: (ref: string) => call<T.LeadRunners>('GET', `${chatBase(ref)}/runners`),
  setAgentRunner: (ref: string, req: T.LeadRunnerRequest) => call<T.ChatSession>('PUT', `${chatBase(ref)}/runner`, req),
  // A project chat's prompt cache, and the card that asks before a message
  // re-sends a context whose cache is about to expire (or has).
  chatCache: (ref: string) => call<T.ChatCache>('GET', `${chatBase(ref)}/cache`),
  chooseChatCache: (ref: string, choice: T.ChatCacheChoice) => call<T.ChatItem | undefined>('POST', `${chatBase(ref)}/cache`, choice),
  files: (ref: string) => call<T.WorktreeFiles>('GET', filesBase(ref)),
  // The file tree and viewer beside a chat (components/files).
  listFolder: (ref: string, path: string, ignored: boolean) =>
    call<T.FileList>('GET', `${filesBase(ref)}/list?${new URLSearchParams({ path, ...(ignored ? { ignored: '1' } : {}) })}`),
  readFile: (ref: string, path: string, full = false) =>
    call<T.FileContent>('GET', `${filesBase(ref)}/read?${new URLSearchParams({ path, base: '1', ...(full ? { full: '1' } : {}) })}`),
  // A database in the worktree, read-only: its tables, and with table a page of its rows.
  sqlite: (ref: string, path: string, table = '', offset = 0, limit = 0) =>
    call<T.SQLiteQuery>('GET', `${filesBase(ref)}/sqlite?${new URLSearchParams({ path, ...(table ? { table, offset: String(offset), limit: String(limit) } : {}) })}`),
  fileStatus: (ref: string, fresh = false) => call<T.FileStatus>('GET', `${filesBase(ref)}/status${fresh ? '?fresh=1' : ''}`),

  // Agent lifecycle hooks (internal/daemon/hooks.go): the project's chat or its Settings make them.
  hooks: (projectName: string) => call<T.Hook[]>('GET', `${project(projectName)}/hooks`),
  addHook: (projectName: string, req: T.HookRequest) => call<T.Hook>('POST', `${project(projectName)}/hooks`, req),
  updateHook: (projectName: string, id: string, req: T.HookRequest) => call<T.Hook>('PATCH', `${project(projectName)}/hooks/${encodeURIComponent(id)}`, req),
  removeHook: (projectName: string, id: string) => call<void>('DELETE', `${project(projectName)}/hooks/${encodeURIComponent(id)}`),
  testHook: (projectName: string, id: string, req: T.HookTestRequest) => call<T.HookRun>('POST', `${project(projectName)}/hooks/${encodeURIComponent(id)}/test`, req),
  // A project's todo list (internal/daemon/todos.go), which the paired
  // phone's web page keeps.
  todos: (projectName: string) => call<T.Todo[]>('GET', `${project(projectName)}/todos`),
  addTodo: (projectName: string, text: string) => call<T.Todo>('POST', `${project(projectName)}/todos`, { text } satisfies T.TodoRequest),
  updateTodo: (projectName: string, id: string, req: T.TodoRequest) => call<T.Todo>('PATCH', `${project(projectName)}/todos/${encodeURIComponent(id)}`, req),
  removeTodo: (projectName: string, id: string) => call<void>('DELETE', `${project(projectName)}/todos/${encodeURIComponent(id)}`),
  orderTodos: (projectName: string, ids: string[]) => call<T.Todo[]>('PUT', `${project(projectName)}/todos/order`, { ids } satisfies T.TodoOrder),
  startTodo: (projectName: string, id: string, req: T.TodoStartRequest) => call<T.TodoStart>('POST', `${project(projectName)}/todos/${encodeURIComponent(id)}/start`, req),
  // When marked todos start on spare quota (internal/daemon/quota.go).
  quotaPlan: (projectName: string) => call<T.QuotaPlan>('GET', `${project(projectName)}/quota-plan`),
  setQuotaPlan: (projectName: string, req: T.QuotaPlanRequest) => call<T.QuotaPlan>('PATCH', `${project(projectName)}/quota-plan`, req),
  // Scheduled tasks (internal/daemon/schedules.go): a project's, and their runs.
  schedules: (projectName: string) => call<T.Schedule[]>('GET', `${project(projectName)}/schedules`),
  addSchedule: (projectName: string, req: T.ScheduleRequest) => call<T.Schedule>('POST', `${project(projectName)}/schedules`, req),
  updateSchedule: (projectName: string, id: string, req: T.ScheduleRequest) =>
    call<T.Schedule>('PATCH', `${project(projectName)}/schedules/${encodeURIComponent(id)}`, req),
  removeSchedule: (projectName: string, id: string) => call<void>('DELETE', `${project(projectName)}/schedules/${encodeURIComponent(id)}`),
  runSchedule: (projectName: string, id: string) => call<T.ScheduleRun>('POST', `${project(projectName)}/schedules/${encodeURIComponent(id)}/run`),
  scheduleRuns: (projectName: string) => call<T.ScheduleRun[]>('GET', `${project(projectName)}/schedules/runs`),

  // Skills (internal/skills): stored by the daemon, installed into every agent
  // and lead whose project has them on. A project's list says, for each,
  // whether its agents get it (active).
  skills: (projectName?: string) => call<T.Skill[]>('GET', projectName ? `${project(projectName)}/skills` : '/v1/skills'),
  skill: (name: string) => call<T.SkillDetail>('GET', `/v1/skills/${encodeURIComponent(name)}`),
  // orgSkills are the Claude organizations' skills: one account's ("" for the
  // default), a project's accounts', or every stored account's.
  orgSkills: (opts: { account?: string; project?: string }) => {
    const q = new URLSearchParams();
    if (opts.account !== undefined) q.set('account', opts.account);
    if (opts.project) q.set('project', opts.project);
    const qs = q.toString();
    return call<T.OrgSkill[]>('GET', `/v1/org-skills${qs ? `?${qs}` : ''}`);
  },
  saveSkill: (name: string, body: T.SaveSkillRequest) => call<T.Skill>('PUT', `/v1/skills/${encodeURIComponent(name)}`, body),
  setSkillEnabled: (name: string, enabled: boolean) =>
    call<T.Skill>('PATCH', `/v1/skills/${encodeURIComponent(name)}`, { enabled } satisfies T.UpdateSkillRequest),
  setSkillOverride: (projectName: string, name: string, override: '' | 'on' | 'off') =>
    call<T.Skill>('PUT', `${project(projectName)}/skills/${encodeURIComponent(name)}`, { override } satisfies T.SkillOverrideRequest),
  removeSkill: (name: string) => call<void>('DELETE', `/v1/skills/${encodeURIComponent(name)}`),
  scanSkills: (source: string) => call<T.SkillCandidate[]>('POST', '/v1/skills/scan', { source } satisfies T.ScanSkillsRequest),
  importSkills: (body: T.ImportSkillsRequest) => call<T.Skill[]>('POST', '/v1/skills/import', body),

  // Secrets: names in, names out. A value only ever goes in — no call here
  // reads one back, because the daemon has no route that returns one.
  secrets: (target: string) => call<T.Secret[]>('GET', secretsBase(target)),
  setSecret: (target: string, name: string, value: string) =>
    call<T.Secret>('PUT', `${secretsBase(target)}/${encodeURIComponent(name)}`, { value } satisfies T.SetSecretRequest),
  setSecretDelivery: (target: string, name: string, delivery: T.SecretDelivery) =>
    call<T.Secret>('PUT', `${secretsBase(target)}/${encodeURIComponent(name)}/delivery`, delivery),
  setSecretLeadManaged: (project: string, name: string, leadManaged: boolean) =>
    call<T.Secret>('PATCH', `${secretsBase(project)}/${encodeURIComponent(name)}`, { leadManaged } satisfies T.SecretSettingsRequest),
  shareSecret: (name: string, secret: string, withProject: string) =>
    call<T.Secret>('PUT', `${project(name)}/secrets/${encodeURIComponent(secret)}/shares/${encodeURIComponent(withProject)}`),
  unshareSecret: (name: string, secret: string, withProject: string) =>
    call<void>('DELETE', `${project(name)}/secrets/${encodeURIComponent(secret)}/shares/${encodeURIComponent(withProject)}`),
  removeSecret: (target: string, name: string) => call<void>('DELETE', `${secretsBase(target)}/${encodeURIComponent(name)}`),

  // A project's browser cookies, imported from an export the user made: the
  // export goes in, and only domains and counts come back (internal/cookieimport).
  browserCookies: (name: string) => call<T.BrowserCookies>('GET', `${project(name)}/browser-cookies`),
  previewBrowserCookies: (name: string, exported: string) =>
    call<T.BrowserCookiesPreview>('POST', `${project(name)}/browser-cookies/preview`, { export: exported } satisfies T.BrowserCookiesPreviewRequest),
  importBrowserCookies: (name: string, exported: string, domains: string[]) =>
    call<T.BrowserCookies>('PUT', `${project(name)}/browser-cookies`, { export: exported, domains } satisfies T.ImportBrowserCookiesRequest),
  removeBrowserCookies: (name: string) => call<void>('DELETE', `${project(name)}/browser-cookies`),
  // The browsers installed on the host, to import cookies from directly
  // (internal/cookieimport).
  browserProfiles: (name: string) => call<T.BrowserProfiles>('GET', `${project(name)}/browser-cookies/profiles`),
  // Import every cookie of one installed browser profile. For a Chromium
  // profile the keyring passphrase is fetched on the host first (the daemon
  // in the VM can't reach the keyring) and passed in; Firefox needs none.
  importFromBrowser: async (name: string, profile: T.BrowserProfile) => {
    const keyringSecret = profile.keyring ? await window.agentbox.browserKeyringSecret(profile.keyring) : '';
    return call<T.BrowserCookies>('POST', `${project(name)}/browser-cookies/from-browser`, {
      profileId: profile.id,
      keyringSecret,
    } satisfies T.ImportFromBrowserRequest);
  },
  // Seal cookies read and decrypted on the host (a Windows app-bound browser
  // the daemon in the VM can't open; the host read them by launching the
  // browser itself). source names the browser and profile for the card.
  importDecryptedCookies: (name: string, source: string, cookies: T.ImportedCookie[]) =>
    call<T.BrowserCookies>('POST', `${project(name)}/browser-cookies/from-browser-decrypted`, {
      source,
      cookies,
    } satisfies T.ImportDecryptedCookiesRequest),

  // SnapShots waiting for the composer (agentbox snap), and sending one.
  snaps: () => call<T.Snap[]>('GET', '/v1/snaps'),
  sendSnap: (id: string, req: T.SnapSendRequest) => call<T.ChatItem>('POST', `/v1/snaps/${id}/send`, req),
  dropSnap: (id: string) => call<void>('DELETE', `/v1/snaps/${id}`),

  // Connectors: remote MCP servers the agents use, signed in on the host. No
  // answer carries a token (internal/connectors).
  connectors: (target: string) => call<T.Connector[]>('GET', connectorsBase(target)),
  setConnector: (target: string, name: string, req: T.SetConnectorRequest) => call<T.Connector>('PUT', connectorPath(target, name), req),
  removeConnector: (target: string, name: string) => call<void>('DELETE', connectorPath(target, name)),
  // A project's connector's tools, listed with the project's credentials: a hook's tool is picked from them.
  connectorTools: (projectName: string, name: string) => call<T.ConnectorTool[]>('GET', `${connectorPath(projectName, name)}/tools`),
  connectConnector: (target: string, name: string) => call<T.ConnectResult>('POST', `${connectorPath(target, name)}/connect`),
  disconnectConnector: (target: string, name: string) => call<T.Connector>('POST', `${connectorPath(target, name)}/disconnect`),
  // A project's say on an AgentBox-wide connector: 'on', 'off', or '' to follow AgentBox's.
  setConnectorOverride: (projectName: string, name: string, override: '' | 'on' | 'off') =>
    call<T.Connector>('PUT', `${connectorPath(projectName, name)}/override`, { override } satisfies T.ConnectorOverrideRequest),
  // Starts an AgentBox-wide connector's command on the user's computer: where it
  // stands then says whether it works.
  checkConnector: (name: string) => call<T.Connector>('POST', `${connectorPath('', name)}/check`),
  // The MCP servers the user's own AI tools have, as they would be imported
  // into a project ('' for AgentBox-wide); a header's value never comes back.
  scanConnectors: (project: string) => call<T.ConnectorScan>('POST', '/v1/connectors/scan', { project } satisfies T.ScanConnectorsRequest),
  importConnectors: (req: T.ImportConnectorsRequest) => call<T.ImportConnectorsResult>('POST', '/v1/connectors/import', req),

  // The pages a project's chats published on Hatch, and one of them brought
  // up to date from Hatch; its HTML is framed from pageUrl, and snapshotted
  // for its thumbnail by the main process (main/pagethumbs.ts).
  pages: (name: string) => call<T.Artifacts>('GET', `${project(name)}/artifacts`),
  pagePreview: (name: string, id: string) => call<T.ArtifactPreview>('GET', `${project(name)}/artifacts/${encodeURIComponent(id)}`),
  pageUrl: (name: string, id: string) => window.agentbox.chatImageUrl(pagePath(name, id)),
  // publishRender publishes a block a chat rendered on Hatch, as a page; the
  // chat gets the publish_page line, which makes it one of the project's pages.
  publishRender: (ref: string, req: T.PublishRenderRequest) => call<T.PublishRenderResult>('POST', `${chatBase(ref)}/publish`, req),
  pageThumb: (name: string, id: string, key: string): Promise<string | null> =>
    window.agentbox.pageThumb(pagePath(name, id), key),

  fleet: (name: string) => overview.read(T.OverviewFleet, name, () => call<T.Fleet>('GET', `${project(name)}/fleet`)),
  // The project's other machines (hub, AgentBox Connect, paired), each asked whether it has the project.
  projectMachines: (project: string) => call<T.Machine[]>('GET', `/v1/projects/${encodeURIComponent(project)}/machines`),
  // When each of the project's agents last used its desktop (components/pip).
  projectDesktops: (project: string) => call<T.DesktopUse[]>('GET', `/v1/projects/${encodeURIComponent(project)}/desktops`),
  projectCredentials: (project: string) => call<T.ToolCredential[]>('GET', `/v1/projects/${encodeURIComponent(project)}/credentials`),

  // What a project's agents reported, newest first, which the rail reads for
  // when each last did; and the questions they asked, which the avatars and
  // the credential cards read.
  agentEvents: (name: string) => call<T.AgentEvent[]>('GET', `${project(name)}/agent-events`),
  // "Ready to review": a project's agents that finished and nobody has
  // looked at since, or every project's, a page at a time (query: limit, cursor);
  // and a verdict on one.
  readyToReviewPage: (query: URLSearchParams, name?: string) => page<T.ReviewPage>(`${name ? `${project(name)}/review` : '/v1/review'}?${query}`),
  // The order what's ready to review is listed in, in every client: T.ReviewByRisk or T.ReviewNewest.
  setReviewOrder: (order: string) => call<void>('PUT', '/v1/review/order', { order } satisfies T.ReviewOrderRequest),
  // Reviewed: the agents already looked at or dismissed, the latest first.
  reviewedPage: (query: URLSearchParams, name?: string) => page<T.ReviewPage>(`${name ? `${project(name)}/review` : '/v1/review'}?reviewed=1&${query}`),
  // Work: every agent's work, live and past, of a project or every one,
  // newest first, a page at a time (query: filter, q, limit, cursor).
  workPage: (query: URLSearchParams, name?: string) => page<T.WorkPage>(`${name ? `${project(name)}/work` : '/v1/work'}?${query}`),
  review: (ref: string, req: T.ReviewRequest) => call<void>('POST', `${agent(ref)}/review`, req),
  // Reviewed, and the agent retired (ReviewRequest.Retire): Unsafe, with nothing recorded, asks first.
  reviewAndRetire: (ref: string, req: T.ReviewRequest) => call<T.ReviewResult | undefined>('POST', `${agent(ref)}/review`, { ...req, retire: true }),
  decline: (ref: string, req: T.DeclineRequest) => call<T.DeclineResult>('POST', `${agent(ref)}/decline`, req),
  requestChanges: (ref: string, req: T.RequestChangesRequest) => call<T.ChatItem>('POST', `${agent(ref)}/request-changes`, req),
  // Notes on lines of an agent's diff, drafts until Request changes sends them.
  reviewNotes: (ref: string) => call<T.ReviewNote[]>('GET', `${agent(ref)}/review-notes`),
  reviewCase: (ref: string) => call<T.ReviewCase>('GET', `${agent(ref)}/case`),
  // What changed since the user sent the work back (L3), or null when it hasn't come back from one.
  reviewRound: async (ref: string) => (await call<T.ReviewRound | undefined>('GET', `${agent(ref)}/round`)) ?? null,
  seeRound: (ref: string) => call<void>('POST', `${agent(ref)}/round/seen`),
  diffSinceVerdict: (ref: string) => text('GET', `${agent(ref)}/diff?since=verdict`),
  markClaim: (ref: string, req: T.CaseMarkRequest) => call<void>('PUT', `${agent(ref)}/case/marks`, req),
  addReviewNote: (ref: string, req: T.AddReviewNoteRequest) => call<T.ReviewNote>('POST', `${agent(ref)}/review-notes`, req),
  editReviewNote: (ref: string, id: number, req: T.EditReviewNoteRequest) => call<T.ReviewNote>('PATCH', `${agent(ref)}/review-notes/${id}`, req),
  deleteReviewNote: (ref: string, id: number) => call<void>('DELETE', `${agent(ref)}/review-notes/${id}`),
  questions: (name: string) => overview.read(T.OverviewQuestions, name, () => call<T.Question[]>('GET', `${project(name)}/questions?all=1`)),
  // Closes a question waiting on you without an answer: it was settled in the chat.
  dismissQuestion: (name: string, id: string) => call<T.Question>('POST', `${project(name)}/questions/${encodeURIComponent(id)}/dismiss`),
  // An agent's credential request: the value goes to the daemon, which puts it
  // into the agent, and the agent is told only what happened (D95).
  answerCredential: (name: string, id: string, req: T.AnswerCredentialRequest) =>
    call<T.Question>('POST', `${project(name)}/questions/${encodeURIComponent(id)}/credential`, req),
  retire: (project: string, req: T.RetireRequest) => call<T.RetireResult>('POST', `/v1/projects/${encodeURIComponent(project)}/retire`, req),
  projectMedia: (project: string, agent = '', kind = '') => {
    const q = new URLSearchParams();
    if (agent) q.set('agent', agent);
    if (kind) q.set('kind', kind);
    const query = q.toString();
    return call<T.MediaItem[]>('GET', `/v1/projects/${encodeURIComponent(project)}/media${query ? `?${query}` : ''}`);
  },
  // refresh re-reads GitHub behind the answer whatever the age of the
  // daemon's cache: the tab's refresh button.
  projectPullRequests: (project: string, refresh = false) =>
    call<T.ProjectPullRequests>('GET', `/v1/projects/${encodeURIComponent(project)}/pulls${refresh ? '?refresh=1' : ''}`),
  // A project repository's open issues, each with the agent it was handed to;
  // refresh reads GitHub now. Handing one over is createAgent with its issue.
  projectIssues: (project: string, refresh = false) =>
    call<T.ProjectIssues>('GET', `/v1/projects/${encodeURIComponent(project)}/issues${refresh ? '?refresh=1' : ''}`),
  projectLabels: (project: string) => call<T.ProjectLabels>('GET', `/v1/projects/${encodeURIComponent(project)}/labels`),
  editPullRequestLabels: (project: string, number: number, edit: T.EditLabelsRequest) =>
    call<T.Label[]>('POST', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/labels`, edit satisfies T.EditLabelsRequest),
  // confirmed is the phone saying the user confirmed the merge there, which
  // the daemon asks of a phone (internal/daemon/lan.go).
  mergePullRequest: (project: string, number: number, method: string, confirmed?: boolean, headSha?: string) =>
    call<T.PullRequest>('POST', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/merge`, { method, headSha: headSha || undefined, confirmed } satisfies T.MergePullRequestRequest),
  // mergeWhenGreen resolves an agent's work and has the daemon merge its
  // pull request once its checks pass; cancelMergeWhenGreen takes that back,
  // or dismisses one the daemon gave up on.
  mergeWhenGreen: (project: string, number: number, req: T.MergeWhenGreenRequest) =>
    call<T.MergeWhenGreen>('POST', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/merge-when-green`, req satisfies T.MergeWhenGreenRequest),
  cancelMergeWhenGreen: (project: string, number: number) => call<void>('DELETE', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/merge-when-green`),
  // forgeLink is the pull request or issue a terminal's link names: its
  // address, or #123 in the project's own repository.
  forgeLink: (project: string, ref: string) => call<T.ForgeLink>('GET', `/v1/projects/${encodeURIComponent(project)}/forge-link?ref=${encodeURIComponent(ref)}`),
  pullRequestDetail: (project: string, number: number) => call<T.PullRequestDetail>('GET', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}`),
  pullRequestFiles: (project: string, number: number) => call<T.PullRequestFiles>('GET', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/files`),
  pullFileDiff: (project: string, number: number, path: string) =>
    call<T.PullFileDiff>('GET', `/v1/projects/${encodeURIComponent(project)}/pulls/${number}/diff?path=${encodeURIComponent(path)}`),
  // pullImageUrl is where the renderer loads a picture in a pull request's
  // description: the daemon reads it with the project's GitHub account.
  pullImageUrl: (project: string, src: string) =>
    window.agentbox.chatImageUrl(`/v1/projects/${encodeURIComponent(project)}/pulls/image?src=${encodeURIComponent(src)}`),

  saveGitHubToken: (token: string, account?: string) => call<{ user: string }>('POST', '/v1/auth/github', { token, account } satisfies T.GitHubTokenRequest),
  // Signing in from the app: the daemon runs `gh auth login --web` as a job, and
  // says which code to enter while it waits for you to enter it.
  startGitHubLogin: (account?: string) => call<T.Job>('POST', '/v1/auth/github/login', { account } satisfies T.GitHubLoginRequest),
  githubLogin: (job: string) => call<T.GitHubLogin>('GET', `/v1/auth/github/login/${encodeURIComponent(job)}`),
  // searchGitHubRepos finds a GitHub account's repositories by name, all it
  // reaches ("" for the default account), or its recent ones for no query.
  searchGitHubRepos: (account: string, query: string, refresh = false) =>
    call<T.GitHubRepoSearch>('GET', `/v1/github/repos/search?${new URLSearchParams({ account, q: query, ...(refresh ? { refresh: '1' } : {}) })}`),
  removeGitHubAccount: (account: string) => call<void>('DELETE', `/v1/auth/github/${encodeURIComponent(account)}`),
  saveGitLabToken: (host: string, token: string) => call<{ user: string }>('POST', '/v1/auth/gitlab', { host, token } satisfies T.GitLabTokenRequest),
  removeGitLabToken: (host: string) => call<void>('DELETE', `/v1/auth/gitlab/${encodeURIComponent(host)}`),
  setDefaultGitHubAccount: (account: string) => call<void>('POST', `/v1/auth/github/${encodeURIComponent(account)}/default`),
  renameGitHubAccount: (account: string, name: string) =>
    call<T.RenamedGitHubAccount>('POST', `/v1/auth/github/${encodeURIComponent(account)}/rename`, { name } satisfies T.RenameGitHubAccountRequest),

  // session undefined is the session most recently active.
  projectChat: (name: string, session?: string) =>
    session
      ? call<T.ProjectChat>('GET', `${project(name)}/sessions/${encodeURIComponent(session)}/lead`)
      : overview.read(T.OverviewLead, name, () => call<T.ProjectChat>('GET', `${project(name)}/lead`)),
  // An untitled session's topic is the daemon's placeholder, in English: it
  // reads in the app's language until its first turn names it.
  leadSessions: (name: string) => overview.read(T.OverviewSessions, name, () => call<T.LeadSession[]>('GET', `${project(name)}/sessions`)).then((list) => list.map(untitledTopic)),
  // With no topic the session is untitled, and named after its first turn;
  // from is the session whose tool, model, mode and effort it starts on.
  newLeadSession: (name: string, req: T.NewLeadSessionRequest = {}) =>
    call<T.LeadSession>('POST', `${project(name)}/sessions`, req satisfies T.NewLeadSessionRequest).then(untitledTopic),
  renameLeadSession: (name: string, session: string, topic: string) =>
    call<T.LeadSession>('PATCH', `${project(name)}/sessions/${encodeURIComponent(session)}`, { topic } satisfies T.LeadSessionPatch),
  // A tab pinned before the others, or unpinned; and the order the tabs were
  // dragged into, which answers the open sessions in it.
  pinLeadSession: (name: string, session: string, pinned: boolean) =>
    call<T.LeadSession>('PATCH', `${project(name)}/sessions/${encodeURIComponent(session)}`, { pinned } satisfies T.LeadSessionPatch).then(untitledTopic),
  orderLeadSessions: (name: string, ids: string[]) =>
    call<T.LeadSession[]>('PUT', `${project(name)}/sessions/order`, { ids } satisfies T.LeadSessionOrder).then((list) => list.map(untitledTopic)),
  // The chat's tab groups (shared/tabGroups.ts): a group made of sessions,
  // renamed, recoloured, folded or spread, ungrouped, reordered; and a
  // session moved into one, or out with ''.
  leadSessionGroups: (name: string) => call<T.LeadSessionGroup[]>('GET', `${project(name)}/session-groups`),
  newLeadSessionGroup: (name: string, req: T.NewLeadSessionGroup) => call<T.LeadSessionGroup>('POST', `${project(name)}/session-groups`, req satisfies T.NewLeadSessionGroup),
  updateLeadSessionGroup: (name: string, group: string, req: T.LeadSessionGroupPatch) =>
    call<T.LeadSessionGroup>('PATCH', `${project(name)}/session-groups/${encodeURIComponent(group)}`, req satisfies T.LeadSessionGroupPatch),
  ungroupLeadSessions: (name: string, group: string) => call<void>('DELETE', `${project(name)}/session-groups/${encodeURIComponent(group)}`),
  orderLeadSessionGroups: (name: string, ids: string[]) => call<T.LeadSessionGroup[]>('PUT', `${project(name)}/session-groups/order`, { ids } satisfies T.LeadSessionGroupOrder),
  groupLeadSession: (name: string, session: string, group: string) =>
    call<T.LeadSession>('PATCH', `${project(name)}/sessions/${encodeURIComponent(session)}`, { group } satisfies T.LeadSessionPatch).then(untitledTopic),
  // The sessions in the chat's history (closeLeadSession), the most recently
  // closed first; reopenLeadSession brings one back, deleteLeadSession removes
  // one, open or closed, for good.
  closedLeadSessions: (name: string) => call<T.LeadSession[]>('GET', `${project(name)}/sessions?closed=true`).then((list) => list.map(untitledTopic)),
  closeLeadSession: (name: string, session: string) =>
    call<T.LeadSession>('POST', `${project(name)}/sessions/${encodeURIComponent(session)}/close`).then(untitledTopic),
  reopenLeadSession: (name: string, session: string) =>
    call<T.LeadSession>('POST', `${project(name)}/sessions/${encodeURIComponent(session)}/reopen`).then(untitledTopic),
  // The session was on screen at at: every window and the phone show it read.
  seeLeadSession: (name: string, session: string, at?: string) =>
    call<T.LeadSession>('POST', `${project(name)}/sessions/${encodeURIComponent(session)}/seen`, { at } satisfies T.SeeLeadSessionRequest).then(untitledTopic),
  deleteLeadSession: (name: string, session: string) => call<void>('DELETE', `${project(name)}/sessions/${encodeURIComponent(session)}`),
  // snoozeLeadSession hides an open session from the tabs until a time, or
  // with none brings it back now; it comes back early when one of its agents
  // needs you (daemon/sessionsettle.go).
  snoozeLeadSession: (name: string, session: string, until?: Date) =>
    call<T.LeadSession>('POST', `${project(name)}/sessions/${encodeURIComponent(session)}/snooze`, { until: until?.toISOString() } satisfies T.LeadSessionSnooze).then(untitledTopic),
  // sessionOutput is what a session made: its agents, live and retired, with
  // their pull requests.
  sessionOutput: (name: string, session: string) => call<T.SessionOutput>('GET', `${project(name)}/sessions/${encodeURIComponent(session)}/output`),
  handOverAgent: (ref: string, session: string) => call<void>('PUT', `${agent(ref)}/session`, { session } satisfies T.AgentSessionRequest),
  resetProjectChat: (project: string) => call<void>('DELETE', `/v1/projects/${encodeURIComponent(project)}/lead`),

  // Project memory (D72): what the project knows, over and above any one
  // agent's conversation. Memories() and Reports() and Artifacts() already
  // return at most memory.MaxLimit (200), newest or most important first, so
  // nothing here paginates past what the daemon already caps.
  memoryWorking: (name: string) => call<T.WorkingMemory>('GET', `${project(name)}/memory/working`),
  setMemoryWorking: (name: string, patch: T.WorkingMemoryPatch) => call<T.WorkingMemory>('PATCH', `${project(name)}/memory/working`, patch),
  memories: (name: string, kinds: string[] = []) => {
    const q = new URLSearchParams();
    for (const kind of kinds) q.append('kind', kind);
    const query = q.toString();
    return call<T.Memory[]>('GET', `${project(name)}/memory/memories${query ? `?${query}` : ''}`);
  },
  addMemory: (name: string, req: T.AddMemoryRequest) => call<T.Memory>('POST', `${project(name)}/memory/memories`, req),
  searchMemory: (name: string, req: T.MemorySearchRequest) => call<T.MemorySearchResults>('POST', `${project(name)}/memory/search`, req),
  memoryEvents: (name: string, opts: { agent?: string; types?: string[]; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (opts.agent) q.set('agent', opts.agent);
    for (const type of opts.types ?? []) q.append('type', type);
    if (opts.limit) q.set('limit', String(opts.limit));
    const query = q.toString();
    return call<T.MemoryEvent[]>('GET', `${project(name)}/memory/events${query ? `?${query}` : ''}`);
  },
  memoryArtifacts: (name: string) => call<T.MemoryArtifact[]>('GET', `${project(name)}/memory/artifacts`),
  memoryReports: (name: string, agent = '') => call<T.AgentReport[]>('GET', `${project(name)}/memory/reports${agent ? `?agent=${encodeURIComponent(agent)}` : ''}`),
  memoryContext: (name: string, req: T.ContextRequest) => call<T.ContextResult>('POST', `${project(name)}/memory/context`, req),
  memoryContextStats: (name: string) => call<T.ContextAccount>('GET', `${project(name)}/memory/context/stats`),
  memoryConsolidation: (name: string) => call<T.MemoryConsolidation>('GET', `${project(name)}/memory/consolidation`),
  memoryDuplicates: (name: string) => call<T.MemoryDuplicate[]>('GET', `${project(name)}/memory/duplicates`),
  resolveMemory: (name: string, req: T.ResolveMemoryRequest) => call<T.Memory>('POST', `${project(name)}/memory/resolve`, req),
  // AgentBox-wide memory: what the user asked to hold in every project, which
  // every project reads beside its own. Deleting one is the user's alone.
  globalMemories: () => call<T.Memory[]>('GET', '/v1/global/memory/memories'),
  deleteGlobalMemory: (id: string) => call<void>('DELETE', `/v1/global/memory/memories/${encodeURIComponent(id)}`),

  snapshots: (ref: string) => call<T.Snapshot[]>('GET', `${agent(ref)}/snapshots`),
  takeSnapshot: (ref: string, req: T.SnapshotRequest) => call<T.Snapshot>('POST', `${agent(ref)}/snapshots`, req),
  deleteSnapshot: (ref: string, name: string) => call<void>('DELETE', `${agent(ref)}/snapshots/${encodeURIComponent(name)}`),
  restore: (ref: string, snapshot: string) => call<T.Job>('POST', `${agent(ref)}/restore`, { snapshot } satisfies T.RestoreRequest),
  fork: (ref: string, req: T.ForkRequest) => call<T.Job>('POST', `${agent(ref)}/fork`, req),
  // Continue on another machine: a job answering a T.MoveResult.
  moveAgent: (ref: string, req: T.MoveRequest) => call<T.Job>('POST', `${agent(ref)}/move`, req),
  // The agents the user's other computers carry on in a synced project;
  // moveAgent("<project>/<id>", { to: 'local' }) carries one on here.
  syncedAgents: (name: string) => call<T.SyncedAgent[]>('GET', `${project(name)}/synced-agents`),
  // Forget an agent on another computer (T.RemoteAgent) here, and only here.
  removeRemoteAgent: (name: string, machineId: string, agentName: string) => call<void>('DELETE', `${project(name)}/remote-agents/${encodeURIComponent(machineId)}/${encodeURIComponent(agentName)}`),
  checkpoints: (ref: string) => call<T.Checkpoint[]>('GET', `${agent(ref)}/checkpoints`),
  rollback: (ref: string, checkpoint: string) => call<T.RollbackResult>('POST', `${agent(ref)}/rollback`, { checkpoint } satisfies T.RollbackRequest),

  browser: (ref: string) => call<T.BrowserStatus>('GET', `${agent(ref)}/browser`),
  browserAction: (ref: string, action: 'start' | 'stop') => call<T.BrowserStatus>('POST', `${agent(ref)}/browser/${action}`),
  // browserOpen starts ref's browser if it must and opens url in it, on its
  // desktop: the review's Try it (L4).
  browserOpen: (ref: string, url: string) => call<T.BrowserStatus>('POST', `${agent(ref)}/browser/open`, { url } satisfies T.BrowserOpenRequest),
  // pickElement shows the element picker on the page in ref's browser and
  // answers once an element is clicked, or with none once it is cancelled.
  pickElement: (ref: string, hint: string) => call<T.ElementPickResult>('POST', `${agent(ref)}/browser/pick`, { hint } satisfies T.ElementPickRequest),
  cancelPick: (ref: string) => call<void>('POST', `${agent(ref)}/browser/pick/cancel`),
  openInBrowser: (ref: string, url: string) =>
    call<T.BrowserStatus>('POST', `${agent(ref)}/browser/open`, { url } satisfies T.BrowserOpenRequest),
  preview: () => call<T.PreviewInfo>('GET', '/v1/preview'),

  android: (ref: string) => call<T.AndroidStatus>('GET', `${agent(ref)}/android`),
  startAndroid: (ref: string, req: T.AndroidStartRequest = {}) => call<T.AndroidStatus>('POST', `${agent(ref)}/android/start`, req),
  stopAndroid: (ref: string) => call<T.AndroidStatus>('POST', `${agent(ref)}/android/stop`),

  // The Mac's iOS Simulator, as an agent sees it (internal/iossim).
  ios: (ref: string) => call<T.IOSStatus>('GET', `${agent(ref)}/ios`),
  openIOS: (ref: string, device: string) => call<T.IOSStatus>('POST', `${agent(ref)}/ios/open`, { device } satisfies T.IOSDeviceRequest),
  closeIOS: (ref: string, device: string) => call<T.IOSStatus>('POST', `${agent(ref)}/ios/close`, { device } satisfies T.IOSDeviceRequest),
  iosInput: (ref: string, input: T.IOSInput) => call<void>('POST', `${agent(ref)}/ios/input`, input),

  media: (ref: string) => call<T.MediaItem[]>('GET', `${agent(ref)}/media`),
  // What an agent did, as steps read out of its chat (internal/timeline); a
  // past agent's too.
  timeline: (ref: string) => call<T.Timeline>('GET', `${agent(ref)}/timeline`),
  // saveShare saves what the agent did as one page to send anyone, where the
  // user picks (a browser downloads it): where it went, or '' for nowhere.
  // With replay, a page that plays the run.
  saveShare: (ref: string, replay = false) => window.agentbox.saveShare(`${agent(ref)}/share${replay ? '?replay=1' : ''}`, `${ref.replace(/[^A-Za-z0-9_-]/g, '-')}${replay ? '-replay' : ''}.html`),
  // What an agent did, moment by moment (lib/replay.ts): the run's index, and
  // a page of its moments; a past agent's too.
  replay: (ref: string) => call<T.Replay>('GET', `${agent(ref)}/replay`),
  replayPage: (ref: string, page: number) => call<T.ReplayPage>('GET', `${agent(ref)}/replay/moments?page=${page}`),
  // A recording's steps and idle stretches, worked out once by the daemon
  // (internal/daemon/media_steps.go).
  mediaSteps: (id: string) => call<T.MediaSteps>('GET', `/v1/media/${encodeURIComponent(id)}/steps`),
  deleteMedia: (id: string) => call<void>('DELETE', `/v1/media/${encodeURIComponent(id)}`),
  setMediaFavorite: (id: string, favorite: boolean) =>
    call<T.MediaItem>('PATCH', `/v1/media/${encodeURIComponent(id)}`, { favorite } satisfies T.UpdateMediaRequest),
  // Everything AgentBox keeps, in every project, that has the words typed: the search palette.
  // What every project holds that matches query: of only the kinds asked for,
  // in one project, at or after since (an ISO time), when those are given;
  // with archived, past agents' chats too.
  search: (query: string, opts: { limit?: number; kinds?: string[]; project?: string; since?: string; archived?: boolean } = {}) => {
    const params = new URLSearchParams({ q: query });
    if (opts.limit) params.set('limit', String(opts.limit));
    if (opts.kinds?.length) params.set('kinds', opts.kinds.join(','));
    if (opts.project) params.set('project', opts.project);
    if (opts.since) params.set('since', opts.since);
    if (opts.archived) params.set('archived', 'true');
    return call<T.SearchResults>('GET', `/v1/search?${params}`);
  },
  // Every project's media, of the given kinds, each marked unseen while its notification is.
  allMedia: (kinds: string[] = []) => call<T.MediaItem[]>('GET', `/v1/media${kinds.length ? `?kind=${kinds.join(',')}` : ''}`),
  // A page of a Media list, and the counts on its filters (lib/mediaPages.ts).
  mediaPage: (query: URLSearchParams) => page<T.MediaPage>(mediaListPath('', query)),
  mediaCounts: (query: URLSearchParams) => call<T.MediaCounts>('GET', mediaListPath('/counts', query)),
  // What needs you from the daemon: questions, a page at a time (query: limit, cursor, unseen).
  notificationPage: (query: URLSearchParams) => page<T.NotificationPage>(`/v1/notifications?${query}`),
  seeNotifications: (req: T.SeeNotificationsRequest) => call<T.SeeNotificationsResult>('POST', '/v1/notifications/seen', req),
  // Bulk deletes: the items named by id, or everything the list filters match.
  deleteProjectMedia: (project: string, req: T.DeleteMediaRequest) =>
    call<T.DeleteMediaResult>('POST', `/v1/projects/${encodeURIComponent(project)}/media/delete`, req),
  deleteAgentMedia: (ref: string, req: T.DeleteMediaRequest) => call<T.DeleteMediaResult>('POST', `${agent(ref)}/media/delete`, req),
  screenshot: (ref: string, req: T.ScreenshotRequest = {}) => call<T.MediaItem>('POST', `${agent(ref)}/media/screenshot`, req),
  recording: (ref: string) => call<T.RecordingStatus>('GET', `${agent(ref)}/media/record`),
  startRecording: (ref: string, req: T.RecordRequest = {}) => call<T.RecordingStatus>('POST', `${agent(ref)}/media/record/start`, req),
  stopRecording: (ref: string) => call<T.MediaItem>('POST', `${agent(ref)}/media/record/stop`),
  addNote: (ref: string, req: T.NoteRequest) => call<T.MediaItem>('POST', `${agent(ref)}/media/note`, req),
  addLogs: (ref: string, req: T.LogsRequest) => call<T.MediaItem>('POST', `${agent(ref)}/media/logs`, req),
  exportMedia: (ref: string) => call<T.ExportResult>('POST', `${agent(ref)}/media/export`, {}),

  // version says which daemon this is, and whether it is an AgentBox server
  // (T.VersionInfo.server), whose Incus features the app hides (lib/server.ts).
  version: () => call<T.VersionInfo>('GET', '/v1/version'),
  usage: () => call<T.Usage>('GET', '/v1/usage?interval=500ms'),
  // Presence (lib/presence.ts): this window's lease on what it shows, and an
  // agent's live resources, sampled while a lease asks for them.
  renewPresence: (req: T.PresenceRequest) => call<T.PresenceResponse>('PUT', '/v1/presence', req),
  endPresence: (client: string) => call<void>('DELETE', `/v1/presence/${encodeURIComponent(client)}`),
  agentResources: (ref: string) => call<T.AgentResourceHistory>('GET', `${agent(ref)}/resources`),
  // What agents still have running (Running view): every agent with a running
  // machine, in one project or all, or one agent; and killing a tree.
  processes: (project?: string) => call<T.ProcessList>('GET', project ? `/v1/processes?project=${encodeURIComponent(project)}` : '/v1/processes'),
  agentProcesses: (ref: string) => call<T.AgentProcesses>('GET', `${agent(ref)}/processes`),
  killProcess: (ref: string, pid: number) => call<T.KillProcessResult>('POST', `${agent(ref)}/processes/${pid}/kill`),
  pressure: () => call<T.PressureStatus>('GET', '/v1/pressure'),
  // Settings → Diagnostics: spans and stalls since a stretch back from now
  // ("30m"), resource samples over a window ("1h"), and the app's own spans.
  diagnosticSpans: (since: string) => call<T.DiagnosticsSpans>('GET', `/v1/diagnostics/spans?since=${encodeURIComponent(since)}`),
  diagnosticStalls: (since: string) => call<T.DiagnosticsStalls>('GET', `/v1/diagnostics/stalls?since=${encodeURIComponent(since)}`),
  diagnosticCreates: (since: string) => call<T.DiagnosticsCreates>('GET', `/v1/diagnostics/creates?since=${encodeURIComponent(since)}`),
  diagnosticFiles: () => call<T.DiagnosticsFiles>('GET', '/v1/diagnostics/files'),
  diagnosticResources: (span: D.ResourceWindow) => call<T.DiagnosticsResources>('GET', `/v1/diagnostics/resources?window=${span}`),
  diagnosticPackageCache: () => call<T.DiagnosticsPackageCache>('GET', '/v1/diagnostics/package-cache'),
  sendClientSpans: (spans: T.TraceSpan[]) => call<void>('POST', clientSpansPath, { spans } satisfies T.ClientSpansRequest),
  diskUsage: () => call<T.DiskUsage>('GET', '/v1/usage/disk'),
  trimDisk: () => call<T.DiskTrim>('POST', '/v1/usage/disk/trim'),
  databaseSpace: () => call<T.DatabaseSpace>('GET', '/v1/usage/disk/database'),
  reclaimDatabase: () => call<T.DatabaseReclaimed>('POST', '/v1/usage/disk/database/reclaim'),
  reclaimPlan: () => call<T.ReclaimPlan>('GET', '/v1/usage/disk/reclaim'),
  reclaim: (req: T.ReclaimRequest) => call<T.ReclaimResult>('POST', '/v1/usage/disk/reclaim', req),
  diskGuard: () => call<T.DiskGuard>('GET', '/v1/disk'),
  // What AgentBox didn't carry on by itself after it stopped unexpectedly,
  // and the user's Resume all (daemon/restart.go).
  restartHold: () => call<T.RestartHold>('GET', '/v1/restart-hold'),
  resumeAll: () => call<T.ResumeAllResult>('POST', '/v1/restart-hold/resume', {}),
  memoryUsage: () => call<T.MemoryUsage>('GET', '/v1/usage/memory'),
  cpuUsage: () => call<T.CPUUsage>('GET', '/v1/usage/cpu?interval=500ms'),
  // The end of the named agents' terminals, for the agent list's thumbnails.
  terminalTails: (project: string, agents: string[], lines?: number) =>
    call<T.TerminalTails>('GET', `/v1/projects/${encodeURIComponent(project)}/terminals?agents=${encodeURIComponent(agents.join(','))}${lines ? `&lines=${lines}` : ''}`),
  auth: () => call<T.AuthStatus>('GET', '/v1/auth'),
  // Every place agents can run, computers and hubs, with who uses each.
  places: () => call<T.Places>('GET', '/v1/places'),
  accountProfiles: () => call<T.AccountProfile[]>('GET', '/v1/auth/account-profiles'),
  createAccountProfile: (req: T.CreateAccountProfileRequest) => call<T.AccountProfile>('POST', '/v1/auth/account-profiles', req),
  updateAccountProfile: (id: number, req: T.UpdateAccountProfileRequest) => call<T.AccountProfile>('PATCH', `/v1/auth/account-profiles/${id}`, req),
  deleteAccountProfile: (id: number) => call<void>('DELETE', `/v1/auth/account-profiles/${id}`),
  assignAccountProfile: (id: number, projects: string[]) => call<void>('POST', `/v1/auth/account-profiles/${id}/projects`, { projects } satisfies T.AssignAccountProfileRequest),
  // Cursor signs in with an API key (checked with Cursor before it is kept) or
  // through its own browser flow, which the daemon runs and reports on.
  saveCursorKey: (apiKey: string, account?: string) =>
    call<T.CursorKeyResponse>('POST', '/v1/auth/cursor', { apiKey, account } satisfies T.CursorKeyRequest),
  startCursorLogin: (account?: string) => call<T.CursorLogin>('POST', '/v1/auth/cursor/login', { account } satisfies T.CursorLoginRequest),
  // Codex, OpenCode, Cursor and Gemini CLI accounts: an API key stored under a name
  // (OpenCode's for a provider), and the stored ones managed like GitHub's.
  saveToolAccount: (tool: string, req: T.ToolAccountRequest) => call<void>('POST', `/v1/auth/accounts/${encodeURIComponent(tool)}`, req),
  removeToolAccount: (tool: string, account: string, provider?: string) =>
    call<void>('DELETE', `/v1/auth/accounts/${encodeURIComponent(tool)}/${encodeURIComponent(account)}${providerQuery(provider)}`),
  setDefaultToolAccount: (tool: string, account: string, provider?: string) =>
    call<void>('POST', `/v1/auth/accounts/${encodeURIComponent(tool)}/${encodeURIComponent(account)}/default${providerQuery(provider)}`),
  renameToolAccount: (tool: string, account: string, name: string, provider?: string) =>
    call<T.RenamedToolAccount>(
      'POST',
      `/v1/auth/accounts/${encodeURIComponent(tool)}/${encodeURIComponent(account)}/rename${providerQuery(provider)}`,
      { name } satisfies T.RenameToolAccountRequest,
    ),
  cursorLogin: () => call<T.CursorLogin>('GET', '/v1/auth/cursor/login'),
  // Gemini CLI's Google sign-in from the app: the same "open this page, paste
  // the code" flow as Claude Code's, run by the daemon as a job.
  startGeminiLogin: (account?: string) => call<T.Job>('POST', '/v1/auth/gemini/login', { account } satisfies T.ClaudeLoginRequest),
  geminiLogin: (job: string) => call<T.ClaudeLogin>('GET', `/v1/auth/gemini/login/${encodeURIComponent(job)}`),
  geminiLoginCode: (job: string, code: string) =>
    call<void>('POST', `/v1/auth/gemini/login/${encodeURIComponent(job)}/code`, { code } satisfies T.ClaudeLoginCodeRequest),
  // The AI tools in AgentBox's own machine, and installing a missing one as a
  // job (the one already running, if there is one).
  toolInstalls: () => call<T.ToolInstalls>('GET', '/v1/tools/installs'),
  installTool: (tool: string) => call<T.Job>('POST', `/v1/tools/${encodeURIComponent(tool)}/install`),
  saveClaudeToken: (token: string, account?: string) => call<void>('POST', '/v1/auth/claude', { token, account } satisfies T.ClaudeTokenRequest),
  // Logging in from the app: the daemon runs `claude setup-token` as a job, and
  // says which page to open while it waits for you to approve it.
  startClaudeLogin: (account?: string) => call<T.Job>('POST', '/v1/auth/claude/login', { account } satisfies T.ClaudeLoginRequest),
  claudeLogin: (job: string) => call<T.ClaudeLogin>('GET', `/v1/auth/claude/login/${encodeURIComponent(job)}`),
  startCodexLogin: (account?: string, deviceAuth?: boolean) =>
    call<T.Job>('POST', '/v1/auth/codex/login', { account, deviceAuth: deviceAuth || undefined } satisfies T.CodexLoginRequest),
  codexLogin: (job: string) => call<T.CodexLogin>('GET', `/v1/auth/codex/login/${encodeURIComponent(job)}`),
  claudeLoginCode: (job: string, code: string) =>
    call<void>('POST', `/v1/auth/claude/login/${encodeURIComponent(job)}/code`, { code } satisfies T.ClaudeLoginCodeRequest),
  removeClaudeAccount: (account: string) => call<void>('DELETE', `/v1/auth/claude/${encodeURIComponent(account)}`),
  setDefaultClaudeAccount: (account: string) => call<void>('POST', `/v1/auth/claude/${encodeURIComponent(account)}/default`),
  renameClaudeAccount: (account: string, name: string) =>
    call<T.RenamedClaudeAccount>('POST', `/v1/auth/claude/${encodeURIComponent(account)}/rename`, { name } satisfies T.RenameClaudeAccountRequest),
  setup: () => call<T.SetupStatus>('GET', '/v1/setup'),
  // The doctor: Setup's checks as what's wrong and what fixes it, the fixes
  // that fix themselves, and a hand-off of a failure to the Home chat.
  doctor: () => call<T.DoctorReport>('GET', '/v1/doctor'),
  doctorFix: (req: T.DoctorFixRequest = {}) => call<T.DoctorFixResult>('POST', '/v1/doctor/fix', req),
  doctorHome: (req: T.DoctorHomeRequest) => call<T.DoctorHomeResult>('POST', '/v1/doctor/home', req),
  image: () => call<T.ImageStatus>('GET', '/v1/image'),
  buildImage: (req: T.BuildImageRequest = {}) => call<T.Job>('POST', '/v1/image/build', req),

  // Export and import of this instance's data (Settings → Export / Import).
  exportPreview: () => call<T.InstanceExportPreview>('GET', '/v1/transfer/export'),
  exportInstance: (req: T.InstanceExportRequest) => call<T.Job>('POST', '/v1/transfer/export', req),
  inspectImport: (req: T.InstanceImportInspectRequest) => call<T.InstanceImportContents>('POST', '/v1/transfer/import/inspect', req),
  importInstance: (req: T.InstanceImportRequest) => call<T.Job>('POST', '/v1/transfer/import', req),

  jobs: () => call<T.Job[]>('GET', '/v1/jobs'),
  job: (id: string) => call<T.Job>('GET', `/v1/jobs/${id}`),
  jobLog: (id: string) => text('GET', `/v1/jobs/${id}/log`),
  cancelJob: (id: string) => call<T.Job>('POST', `/v1/jobs/${id}/cancel`),
};
