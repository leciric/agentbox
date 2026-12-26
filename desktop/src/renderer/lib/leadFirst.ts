// UI v2's sidebar (components/v2/SidebarV2.tsx): Home and a row per project's
// lead, each project's agents folded under it. What it shows of an agent is
// one of five states, and filters like T3Code's narrow the list by state,
// project and a search. Here is the reading; the drawing is the component's.
import { plainText } from './plainText.ts';
import type * as T from '../../shared/api';
import { chatLabel } from './agentStatus.ts';
import { live, stOf, type AgentSt, type StContext } from '../../shared/activeProjects.ts';

export { activeProjects, changesPending, foldLeads, leadBusy, live, type AgentSt, type StContext } from '../../shared/activeProjects.ts';

// The order states sort and count in: what needs you first.
export const stOrder: readonly AgentSt[] = ['needs', 'error', 'review', 'working', 'done'];

// The states that need the user, and the only ones the sidebar colours.
export const attention = (st: AgentSt) => st === 'needs' || st === 'error';

// One whose pool can't be reached stays where it was, by its last known state:
// a drop in the connection neither finishes an agent nor sets it to work.
export const agentSt = (a: T.Agent, ctx: StContext): AgentSt => stOf(a, chatLabel(a.state === 'unknown' ? a : { ...a, unreachable: undefined }).tone, ctx);

// awaitsApproval is whether the agent's AI tool waits on the user's
// permission in its chat: one of the 'needs', and the one its lead's chat
// shows as a card to answer there.
export const awaitsApproval = (a: Pick<T.Agent, 'chat'>) => a.chat === 'waiting';

export type Counts = Record<AgentSt, number>;

export function countSt(sts: readonly AgentSt[]): Counts {
  const out: Counts = { needs: 0, error: 0, review: 0, working: 0, done: 0 };
  for (const st of sts) out[st]++;
  return out;
}

export type Filters = {
  st: AgentSt[];
  projects: string[];
  q: string;
};

// noFilters is what v2's sidebar opens with: every project, the idle ones
// folded in the Idle list (v2Projects.ts keeps the user's choice after that).
export const noFilters: Filters = { st: [], projects: [], q: '' };

// filterCount is how many filters are on, for the filter button's badge: the
// search box shows itself.
export const filterCount = (f: Filters) => f.st.length + f.projects.length;

// narrowing is whether the filters narrow agents (a state or a search), which
// hides the projects with no match; a project filter alone only hides the
// other projects.
export const narrowing = (f: Filters) => f.st.length > 0 || f.q.trim() !== '';

// prNumberQuery reads a search as a pull request's number the way people type
// one: "404", "#404", "pr 404", "PR#404".
export function prNumberQuery(q: string): number | undefined {
  const m = /^(?:pr\s*)?#?\s*(\d+)$/i.exec(q.trim());
  return m && Number(m[1]) > 0 ? Number(m[1]) : undefined;
}

// Row is an agent with its state and, when it has one, its pull request's number.
export type Row = { agent: T.Agent; st: AgentSt; pr?: number };

// matches is whether an agent passes the filters. q matches its title, its
// name, its branch and its project's name, ignoring case; a pull request's
// number (prNumberQuery) finds the agent whose it is.
export function matches(row: Row, f: Filters, projectName: string): boolean {
  if (f.st.length && !f.st.includes(row.st)) return false;
  if (f.projects.length && !f.projects.includes(row.agent.project)) return false;
  const q = f.q.trim().toLowerCase();
  if (!q) return true;
  if (row.pr !== undefined && row.pr === prNumberQuery(q)) return true;
  return [row.agent.title, row.agent.name, row.agent.branch, projectName].some((x) => x?.toLowerCase().includes(q));
}

// sortRows puts what needs you first, then by state, then newest first.
export function sortRows(rows: readonly Row[]): Row[] {
  return [...rows].sort(
    (a, b) => stOrder.indexOf(a.st) - stOrder.indexOf(b.st) || b.agent.createdAt.localeCompare(a.agent.createdAt) || a.agent.name.localeCompare(b.agent.name),
  );
}

export type ProjectRows = {
  project: T.Project;
  // Its live agents, for its counts: the done ones are in Past agents, not
  // the sidebar.
  all: Row[];
  // The ones the filters let through, sorted.
  shown: Row[];
  // Whether its agents' list is open: by the user, by a search finding
  // agents in it, or, until the user says otherwise, by an agent waiting on a
  // permission.
  open: boolean;
  // How many of its agents wait on the user's permission (awaitsApproval).
  approvals: number;
};

// liveOrder is stOrder without done, the states the sidebar shows and filters by.
export const liveOrder: readonly AgentSt[] = stOrder.filter(live);

// Where the sidebar stands on each project besides its agents.
export type ProjectCtx = {
  // Projects whose lead is busy (mid-turn): they count as working.
  busy: ReadonlySet<string>;
  // Projects that stay in the list whatever the state filter says: the pinned.
  keep: ReadonlySet<string>;
};

// projectRows is the sidebar's list of projects, in the order given, each
// with its live agents, under the filters. A state filter keeps the projects
// with an agent in one of its states, or, for Working, a busy lead; a search
// leaves out a project it narrows to nothing, unless it matches the
// project's own name, and opens those it found agents in. expanded is what the
// user opened (true) or closed (false), which a filter never changes; a
// project they haven't touched is open when one of its agents waits on a
// permission, so the request is in view.
export function projectRows(projects: readonly T.Project[], rows: readonly Row[], f: Filters, expanded: ReadonlyMap<string, boolean>, label: (p: T.Project) => string, ctx: ProjectCtx = { busy: new Set(), keep: new Set() }): ProjectRows[] {
  const q = f.q.trim().toLowerCase();
  const out: ProjectRows[] = [];
  for (const project of projects) {
    if (f.projects.length && !f.projects.includes(project.name)) continue;
    const name = label(project);
    const all = rows.filter((r) => r.agent.project === project.name && live(r.st));
    const shown = sortRows(all.filter((r) => matches(r, f, name)));
    if (q && shown.length === 0 && !name.toLowerCase().includes(q)) continue;
    const stMatch = shown.length > 0 || (f.st.includes('working') && ctx.busy.has(project.name));
    if (!q && f.st.length && !stMatch && !ctx.keep.has(project.name)) continue;
    const approvals = all.filter((r) => awaitsApproval(r.agent)).length;
    // The chevron alone opens a project, under any state filter, so it
    // folds the same with Working on as with nothing; only a search opens
    // the projects it found agents in.
    out.push({ project, all, shown, open: (q !== '' && shown.length > 0) || (expanded.get(project.name) ?? approvals > 0), approvals });
  }
  return out;
}

// toggle adds x to list, or takes it out.
export const toggle = <X>(list: readonly X[], x: X): X[] => (list.includes(x) ? list.filter((y) => y !== x) : [...list, x]);

// leadLine is a lead's last message for its row: one line (plainText), and who wrote it.
export function leadLine(last: T.ChatLine | undefined): { text: string; mine: boolean } | undefined {
  if (!last?.text) return undefined;
  const text = plainText(last.text);
  return text ? { text, mine: last.kind === 'user' } : undefined;
}
