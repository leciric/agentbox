// What the daemon sends, made safe for the screens to read. The types are
// generated from Go (shared/api.ts), but a phone can be paired with an
// AgentBox older or newer than the one it was built against, and Go writes a
// nil slice as null (ReviewPage.items, ChatPermission.options,
// ProjectPullRequests.pullRequests, …). Every list and object a screen reads
// goes through here: a missing list is empty, a field of the wrong type is
// its zero value, and an item without its id is dropped rather than rendered.
// Fields the phone doesn't read are kept as they came.
import type * as T from '../shared/api.ts';

type Obj = Record<string, unknown>;

const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const optStr = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined);
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
const optNum = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
const strs = (v: unknown): string[] | undefined => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : undefined);

// list is v's items that make sense, each made safe; nothing when v isn't a list.
function list<X>(v: unknown, one: (o: Obj) => X | undefined): X[] {
  if (!Array.isArray(v)) return [];
  const out: X[] = [];
  for (const x of v) {
    const item = isObj(x) ? one(x) : undefined;
    if (item !== undefined) out.push(item);
  }
  return out;
}

const opt = <X>(v: unknown, one: (o: Obj) => X | undefined): X | undefined => (isObj(v) ? one(v) : undefined);

// keyed is o with its id field a non-empty string, or undefined.
const keyed = (o: Obj, field: string) => typeof o[field] === 'string' && o[field] !== '';

export function agent(o: Obj): T.Agent | undefined {
  if (!keyed(o, 'ref') || !keyed(o, 'project') || !keyed(o, 'name')) return undefined;
  return {
    ...(o as unknown as T.Agent),
    title: str(o.title),
    state: str(o.state),
    chat: optStr(o.chat),
    leadSession: optStr(o.leadSession),
    stalledSince: optStr(o.stalledSince),
    background: strs(o.background),
    outcome: optStr(o.outcome),
    outcomeUntil: optStr(o.outcomeUntil),
    queuePosition: optNum(o.queuePosition),
    waiting: optStr(o.waiting),
  };
}

export function project(o: Obj): T.Project | undefined {
  if (!keyed(o, 'name')) return undefined;
  return { ...(o as unknown as T.Project), displayName: str(o.displayName), section: str(o.section) };
}

// section is one of the sidebar's folders (GET /v1/sections).
const section = (o: Obj): T.Section | undefined =>
  keyed(o, 'id') ? { ...(o as unknown as T.Section), name: str(o.name), color: str(o.color), iconKind: optStr(o.iconKind), icon: optStr(o.icon), iconVersion: optNum(o.iconVersion) } : undefined;

export const sections = (v: unknown) => list(v, section);

// sidebarLayout is the projects hidden in the sidebar, none when it can't be read.
export const sidebarLayout = (v: unknown): T.SidebarLayout => ({ hidden: strs(isObj(v) ? v.hidden : undefined) ?? [] });

export function projectChat(v: unknown): T.ProjectChat {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.ProjectChat), project: str(o.project), ref: str(o.ref), started: o.started === true && keyed(o, 'ref'), chat: str(o.chat) };
}

// leadSessions is a project's chat sessions, each with its id and ref, and
// where it stands (daemon/sessionstatus.go).
export function leadSessions(v: unknown): T.LeadSession[] {
  return list(v, (o) =>
    keyed(o, 'id') && keyed(o, 'ref')
      ? {
          ...(o as unknown as T.LeadSession),
          topic: str(o.topic),
          chat: str(o.chat),
          agents: num(o.agents),
          activeAt: str(o.activeAt),
          createdAt: str(o.createdAt),
          status: str(o.status),
          needsYou: num(o.needsYou),
          agentsWorking: num(o.agentsWorking),
          unread: o.unread === true,
          pinned: o.pinned === true,
          group: optStr(o.group),
          closedAt: optStr(o.closedAt),
          snoozedUntil: optStr(o.snoozedUntil),
          seenAt: optStr(o.seenAt),
          computer: opt(o.computer, (c) => ({ id: str(c.id), name: str(c.name), online: c.online === true })),
        }
      : undefined,
  );
}

// leadSessionGroups is a project chat's tab groups, in their order.
export function leadSessionGroups(v: unknown): T.LeadSessionGroup[] {
  return list(v, (o) => (keyed(o, 'id') ? { ...(o as unknown as T.LeadSessionGroup), name: str(o.name), color: str(o.color), collapsed: o.collapsed === true, position: num(o.position) } : undefined));
}

// sessionOutput is what a session made: its agents, each with its pull
// request when it has one.
export function sessionOutput(v: unknown): T.SessionAgent[] {
  const o = isObj(v) ? v : {};
  return list(o.agents, (a) =>
    keyed(a, 'ref')
      ? {
          ...(a as unknown as T.SessionAgent),
          name: str(a.name),
          title: str(a.title),
          branch: str(a.branch),
          working: a.working === true,
          archived: a.archived === true,
          pr: opt(a.pr, (pr) => (typeof pr.number === 'number' ? { ...(pr as unknown as T.PullRequest), state: str(pr.state), checks: str(pr.checks), url: str(pr.url) } : undefined)),
        }
      : undefined,
  );
}

// leadSessionStatus is an EventLeadSessionStatus: a project's open sessions as
// they stand now; undefined for one that names no project.
export function leadSessionStatus(v: unknown): { project: string; sessions: T.LeadSession[] } | undefined {
  const o = isObj(v) ? v : {};
  const project = str(o.project);
  return project ? { project, sessions: leadSessions(o.sessions) } : undefined;
}

export function question(o: Obj): T.Question | undefined {
  if (!keyed(o, 'id')) return undefined;
  return {
    ...(o as unknown as T.Question),
    project: str(o.project),
    agent: str(o.agent),
    ref: str(o.ref),
    kind: optStr(o.kind),
    question: str(o.question),
    context: optStr(o.context),
    status: str(o.status),
    createdAt: str(o.createdAt),
  };
}

const option = (o: Obj): T.ChatPermissionOption | undefined => (keyed(o, 'id') ? { id: str(o.id), name: str(o.name), kind: str(o.kind) } : undefined);

export function permission(o: Obj): T.ChatPermission {
  return { ...(o as unknown as T.ChatPermission), callId: str(o.callId), title: str(o.title), options: list(o.options, option), outcome: optStr(o.outcome) };
}

export function tool(o: Obj): T.ChatTool {
  return {
    ...(o as unknown as T.ChatTool),
    callId: str(o.callId),
    title: str(o.title),
    kind: str(o.kind),
    status: str(o.status),
    name: optStr(o.name),
    command: optStr(o.command),
    paths: strs(o.paths),
    output: optStr(o.output),
    diffs: Array.isArray(o.diffs)
      ? list(o.diffs, (d) => (keyed(d, 'path') ? { path: str(d.path), oldText: str(d.oldText), newText: str(d.newText), created: d.created === true, truncated: d.truncated === true } : undefined))
      : undefined,
  };
}

// person is who wrote a message: another person of a shared project. This
// AgentBox's own user has no author on their messages.
const person = (o: Obj): T.Person => ({ ...(o as unknown as T.Person), id: str(o.id), name: str(o.name) });

export function chatItem(o: Obj): T.ChatItem | undefined {
  if (!keyed(o, 'id')) return undefined;
  const ap = opt(o.agentPermission, (p) =>
    keyed(p, 'ref') ? { ...(p as unknown as T.ChatAgentPermission), agent: str(p.agent), ref: str(p.ref), item: str(p.item), permission: permission(isObj(p.permission) ? p.permission : {}), tool: opt(p.tool, tool) } : undefined,
  );
  return {
    ...(o as unknown as T.ChatItem),
    id: str(o.id),
    turn: str(o.turn),
    kind: str(o.kind),
    text: optStr(o.text),
    to: optStr(o.to),
    parent: optStr(o.parent),
    images: Array.isArray(o.images) ? list(o.images, (i) => (keyed(i, 'id') ? (i as unknown as T.ChatImage) : undefined)) : undefined,
    tool: opt(o.tool, tool),
    permission: opt(o.permission, permission),
    subagent: opt(o.subagent, (s) => ({ name: str(s.name), task: str(s.task), state: str(s.state) })),
    compaction: opt(o.compaction, (c) => ({ ...(c as unknown as T.ChatCompaction), state: str(c.state) })),
    result: opt(o.result, (r) => r as unknown as T.ChatTurnResult),
    agentPermission: ap,
    author: opt(o.author, person),
    createdAt: str(o.createdAt),
    updatedAt: str(o.updatedAt),
  };
}

// chatItemWhole is GET …/chat/items/{id}: one item whole, what a lean page
// left out of it read when it's opened.
export function chatItemWhole(v: unknown): T.ChatItem {
  const it = chatItem(isObj(v) ? v : {});
  if (!it) throw new Error('not a chat item');
  return it;
}

export function chatSession(v: unknown): T.ChatSession {
  const o = isObj(v) ? v : {};
  return {
    ...(o as unknown as T.ChatSession),
    state: str(o.state),
    tool: str(o.tool),
    detail: optStr(o.detail),
    turnStartedAt: optStr(o.turnStartedAt),
    stalledSince: optStr(o.stalledSince),
    quietSince: optStr(o.quietSince),
    background: strs(o.background),
    options: Array.isArray(o.options) ? (o.options as T.ChatOption[]) : [],
    commands: Array.isArray(o.commands) ? (o.commands as T.ChatCommand[]) : [],
  };
}

export function chatThread(v: unknown): T.ChatThread {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.ChatThread), agent: str(o.agent), seq: num(o.seq), session: chatSession(o.session), items: list(o.items, chatItem), older: o.older === true };
}

// label is one of a repository's GitHub labels; one without a name is dropped.
const label = (o: Obj): T.Label | undefined => (keyed(o, 'name') ? { name: str(o.name), color: str(o.color), description: optStr(o.description) } : undefined);

export const labelList = (v: unknown) => list(v, label);

export function labels(v: unknown): T.ProjectLabels {
  return { labels: list(isObj(v) ? v.labels : undefined, label) };
}

// mergeWhenGreen is a pull request's merge when green, waiting or given up.
const mergeWhenGreen = (o: Obj): T.MergeWhenGreen | undefined =>
  typeof o.number === 'number' ? { ...(o as unknown as T.MergeWhenGreen), method: str(o.method), at: str(o.at), error: optStr(o.error), waiting: optStr(o.waiting), detail: optStr(o.detail) } : undefined;

export function pullRequest(o: Obj): T.PullRequest | undefined {
  if (typeof o.number !== 'number') return undefined;
  return {
    ...(o as unknown as T.PullRequest),
    title: str(o.title),
    state: str(o.state),
    checks: str(o.checks),
    url: str(o.url),
    baseBranch: optStr(o.baseBranch),
    additions: optNum(o.additions),
    deletions: optNum(o.deletions),
    author: optStr(o.author),
    agent: optStr(o.agent),
    review: optStr(o.review),
    labels: list(o.labels, label),
    mergeWhenGreen: opt(o.mergeWhenGreen, mergeWhenGreen),
  };
}

// pullDetail is one pull request with its description and check runs; a run
// without a name is dropped.
export function pullDetail(v: unknown): T.PullRequestDetail | undefined {
  const o = isObj(v) ? v : {};
  const pr = pullRequest(o);
  if (!pr) return undefined;
  return {
    ...pr,
    body: str(o.body),
    changedFiles: num(o.changedFiles),
    checkRuns: list(o.checkRuns, (c) => (keyed(c, 'name') ? { name: str(c.name), status: str(c.status), conclusion: optStr(c.conclusion), url: optStr(c.url) } : undefined)),
  };
}

// todo is one of a project's todos; one without an id is dropped.
export function todo(o: Obj): T.Todo | undefined {
  if (!keyed(o, 'id')) return undefined;
  return { ...(o as unknown as T.Todo), project: str(o.project), text: str(o.text), done: o.done === true, position: num(o.position), agent: optStr(o.agent), job: optStr(o.job), createdBy: str(o.createdBy) };
}

export const todos = (v: unknown) => list(v, todo);

// todoCounts is how many todos each project has open, only the counts that
// are numbers.
export function todoCounts(v: unknown): T.TodoCounts {
  const open = isObj(v) && isObj(v.open) ? v.open : {};
  const out: Record<string, number> = {};
  for (const [k, n] of Object.entries(open)) if (typeof n === 'number' && Number.isFinite(n)) out[k] = n;
  return { open: out };
}

export function pulls(v: unknown): T.ProjectPullRequests {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.ProjectPullRequests), project: str(o.project), pullRequests: list(o.pullRequests, pullRequest), mergeMethods: strs(o.mergeMethods) };
}

// pullFiles is a pull request's changed files; one without a path is dropped.
export function pullFiles(v: unknown): T.PullRequestFiles {
  const o = isObj(v) ? v : {};
  return {
    ...(o as unknown as T.PullRequestFiles),
    files: list(o.files, (f) =>
      keyed(f, 'path')
        ? { path: str(f.path), previousPath: optStr(f.previousPath), status: str(f.status), additions: num(f.additions), deletions: num(f.deletions), hasDiff: f.hasDiff === true }
        : undefined,
    ),
    truncated: o.truncated === true,
  };
}

export function pullFileDiff(v: unknown): T.PullFileDiff {
  const o = isObj(v) ? v : {};
  return { path: str(o.path), patch: str(o.patch) };
}

// reviewRisk is why an item ranks where it does; reasons with no code are
// dropped, and an older daemon sends none.
const reviewRisk = (o: Obj): T.ReviewRisk => ({
  score: num(o.score),
  reasons: list(o.reasons, (r) => (keyed(r, 'code') ? { code: str(r.code), count: num(r.count), unknown: strs(r.unknown) } : undefined)),
});

export function reviewItem(o: Obj): T.ReviewItem | undefined {
  if (!keyed(o, 'ref') || !keyed(o, 'project')) return undefined;
  return {
    ...(o as unknown as T.ReviewItem),
    agent: str(o.agent),
    title: optStr(o.title),
    branch: optStr(o.branch),
    summary: optStr(o.summary),
    fingerprint: str(o.fingerprint),
    changes: opt(o.changes, (c) => ({ ...(c as unknown as T.AgentChanges), files: num(c.files), insertions: num(c.insertions), deletions: num(c.deletions) })),
    pr: opt(o.pr, pullRequest),
    risk: opt(o.risk, reviewRisk),
  };
}

export function reviewPage(v: unknown): T.ReviewPage {
  const o = isObj(v) ? v : {};
  const items = list(o.items, reviewItem);
  return { ...(o as unknown as T.ReviewPage), items, ...(o.order !== undefined && { order: optStr(o.order) }), total: typeof o.total === 'number' && Number.isFinite(o.total) ? o.total : items.length };
}

const caseClaim = (o: Obj): T.CaseClaim | undefined =>
  keyed(o, 'id')
    ? {
        ...(o as unknown as T.CaseClaim),
        text: str(o.text),
        kind: str(o.kind),
        status: str(o.status),
        by: str(o.by),
        mark: optStr(o.mark),
        evidence: list(o.evidence, (e) => (keyed(e, 'media') ? ({ ...(e as unknown as T.CaseEvidence), media: str(e.media) }) : undefined)),
        files: strs(o.files),
      }
    : undefined;

// reviewCase is an agent's case: claims without an id dropped, and none at
// all from a daemon that has no case to give.
export function reviewCase(v: unknown): T.ReviewCase {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.ReviewCase), finish: optStr(o.finish), source: str(o.source), claims: list(o.claims, caseClaim), gaps: strs(o.gaps) ?? [] };
}

export function mediaItem(o: Obj): T.MediaItem | undefined {
  if (!keyed(o, 'id')) return undefined;
  return {
    ...(o as unknown as T.MediaItem),
    kind: str(o.kind),
    name: str(o.name),
    agent: str(o.agent),
    size: num(o.size),
    createdAt: str(o.createdAt),
    text: optStr(o.text),
    mime: optStr(o.mime),
    meta: (isObj(o.meta) ? o.meta : {}) as T.MediaMeta,
    removed: o.removed === true,
  };
}

// mediaPage is a page of a Media list; without ?limit= the daemon answers a
// plain list, as one before pages did whatever it was asked.
export function mediaPage(v: unknown): T.MediaPage {
  const o = isObj(v) ? v : { items: v };
  return { items: list(o.items, mediaItem), next: optStr(o.next) || undefined };
}

export function mediaCounts(v: unknown): T.MediaCounts {
  const o = isObj(v) ? v : {};
  const kinds: Record<string, number> = {};
  for (const [k, n] of Object.entries(isObj(o.kinds) ? o.kinds : {})) kinds[k] = num(n);
  return {
    ...(o as unknown as T.MediaCounts),
    total: num(o.total),
    kinds,
    agents: list(o.agents, (a) => (keyed(a, 'agent') && keyed(a, 'name') ? { ...(a as unknown as T.MediaAgentCount), title: optStr(a.title), gone: a.gone === true, count: num(a.count) } : undefined)),
  };
}

// memoryUsage and cpuUsage are the VM's load now (GET /v1/usage/…).
export function memoryUsage(v: unknown): T.MemoryUsage {
  const o = isObj(v) ? v : {};
  return {
    ...(o as unknown as T.MemoryUsage),
    hostTotal: num(o.hostTotal),
    used: num(o.used),
    agentsUsed: num(o.agentsUsed),
    otherUsed: num(o.otherUsed),
    fileCache: num(o.fileCache),
    leads: num(o.leads),
    agentbox: num(o.agentbox),
    kernel: num(o.kernel),
    zram: opt(o.zram, (z) => ({ ...(z as unknown as T.ZramUsage), realBytes: num(z.realBytes), swapBytes: num(z.swapBytes) })),
    agents: list(o.agents, (a) => (keyed(a, 'ref') ? { ...(a as unknown as T.MemoryUsageAgent), title: optStr(a.title), state: str(a.state), memory: num(a.memory) } : undefined)),
  };
}

export function cpuUsage(v: unknown): T.CPUUsage {
  const o = isObj(v) ? v : {};
  return {
    ...(o as unknown as T.CPUUsage),
    hostCPU: num(o.hostCPU),
    hostCores: num(o.hostCores),
    agents: list(o.agents, (a) => (keyed(a, 'ref') ? { ...(a as unknown as T.CPUUsageAgent), cpu: num(a.cpu) } : undefined)),
  };
}

export function version(v: unknown): T.VersionInfo {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.VersionInfo), version: str(o.version), server: opt(o.server, (x) => ({ pool: str(x.pool), hub: str(x.hub) })) };
}

// job is a job as the event stream tells of it; undefined when it names none.
export function job(v: unknown): T.Job | undefined {
  if (!isObj(v) || !str(v.id) || !str(v.status)) return undefined;
  return { ...(v as unknown as T.Job), error: optStr(v.error) };
}

export function settings(v: unknown): T.Settings {
  const o = isObj(v) ? v : {};
  return { ...(o as unknown as T.Settings), language: str(o.language) };
}

// personHere is somebody in a shared project and what they have open. Their id
// is "" for this AgentBox's own user, which the screens leave out.
const personHere = (o: Obj): T.PersonHere => ({
  ...(o as unknown as T.PersonHere),
  id: str(o.id),
  name: str(o.name),
  project: str(o.project),
  session: optStr(o.session),
  agent: optStr(o.agent),
  tab: optStr(o.tab),
  typing: o.typing === true,
  since: str(o.since),
});

// projectHere is the people in one project (EventHere's data, and an entry of
// GET /v1/here); undefined for one that names no project.
const projectHere = (o: Obj): T.ProjectHere | undefined => (keyed(o, 'project') ? { project: str(o.project), people: list(o.people, personHere) } : undefined);

export const hereEvent = (v: unknown): T.ProjectHere | undefined => (isObj(v) ? projectHere(v) : undefined);

export const projectsHere = (v: unknown) => list(v, projectHere);

export const agents = (v: unknown) => list(v, agent);
export const projects = (v: unknown) => list(v, project);
export const questions = (v: unknown) => list(v, question);
export const media = (v: unknown) => list(v, mediaItem);

// chatEvent is a chat event the phone can apply, or undefined.
// A session from a slim stream (?slim=1) leaves its options or commands out
// when they didn't change: same says which, for the thread to keep its own.
export function chatEvent(v: unknown): (T.ChatEvent & { same?: { options?: boolean; commands?: boolean } }) | undefined {
  if (!isObj(v) || !keyed(v, 'agent') || typeof v.seq !== 'number') return undefined;
  const same = isObj(v.session) && (!('options' in v.session) || !('commands' in v.session)) ? { options: !('options' in v.session), commands: !('commands' in v.session) } : undefined;
  return {
    ...(v as unknown as T.ChatEvent),
    same,
    item: opt(v.item, chatItem),
    session: isObj(v.session) ? chatSession(v.session) : undefined,
    append: opt(v.append, (a) => (keyed(a, 'id') ? { id: str(a.id), text: str(a.text) } : undefined)),
    after: optStr(v.after),
    cleared: v.cleared === true,
  };
}

// agentChange is an agent's change of state, or undefined.
export function agentChange(v: unknown): T.AgentChange | undefined {
  if (!isObj(v) || !keyed(v, 'ref')) return undefined;
  return { ...(v as unknown as T.AgentChange), ref: str(v.ref), state: str(v.state), removed: v.removed === true, queuePosition: optNum(v.queuePosition), waiting: optStr(v.waiting) };
}

// skills is what a project's chats may be told to use, as the composer lists
// them.
export function skills(v: unknown): T.Skill[] {
  return list(v, (o) => (keyed(o, 'name') ? { ...(o as unknown as T.Skill), name: str(o.name), description: str(o.description), active: o.active === true, userInvocable: o.userInvocable === true } : undefined));
}
