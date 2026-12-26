// Home's list: the projects under the user's folders, as the computer's
// sidebar and the paired phone's web page group them (shared/homeGroups.ts),
// apart from the screen so it can be tested. A folded folder keeps in view
// the projects that need the user, cut to what asks.
import { alone, foldLeads, foldOf, homeGroups, stOf, activeProjects, type AgentSt, type HomeGroup } from '../../shared/homeGroups.ts';
import type * as T from '../../shared/api.ts';
import { agentLabel } from '../threads/activity.ts';

// asksUser says a question waits on the user, here or on the computer: one
// its lead passed on, or a credential request, which only the computer takes.
export const asksUser = (q: Pick<T.Question, 'status' | 'kind'>) => q.status === 'escalated' || (q.status === 'pending' && !!q.kind);

// needYou is how many of a project's agents and questions wait on the user,
// here or on the computer (asksUser), given the agents whose status is urgent
// and all the project's questions: an agent whose question is among them is
// counted once.
export function needYou(urgent: readonly string[], questions: readonly Pick<T.Question, 'ref' | 'status' | 'kind'>[]): number {
  const asks = questions.filter(asksUser);
  const asked = new Set(asks.map((q) => q.ref));
  return urgent.filter((ref) => !asked.has(ref)).length + asks.length;
}

export interface Standing {
  // Where each agent stands.
  st: ReadonlyMap<string, AgentSt>;
  // The projects with something going on, which are never under Hidden.
  active: Set<string>;
  // Those that need the user: an agent or a chat that asks, or that failed.
  needs: Set<string>;
}

export interface StandingInput {
  agents: readonly T.Agent[];
  // Every project's, what of it was read.
  questions: readonly T.Question[];
  review: readonly Pick<T.ReviewItem, 'ref'>[];
  // The projects' names, each with its chat's state and its sessions, in the
  // same order.
  names: readonly string[];
  chats: readonly (string | undefined)[];
  sessions: readonly (readonly Pick<T.LeadSession, 'chat'>[] | undefined)[];
}

// standing reads where everything stands by the sidebar's own rules
// (shared/activeProjects.ts).
export function standing({ agents, questions, review, names, chats, sessions }: StandingInput): Standing {
  const asks = questions.filter(asksUser);
  const ctx = { review: new Set(review.map((r) => r.ref)), asking: new Set(asks.map((q) => q.ref)) };
  const rows = agents.map((agent) => ({ agent, st: stOf(agent, toneOf(agent), ctx) }));
  const leads = foldLeads(new Map(names.map((n, i) => [n, chats[i]])), names, sessions);
  const needs = new Set(rows.filter((r) => r.st === 'needs' || r.st === 'error').map((r) => r.agent.project));
  // A question counts though its agent isn't in the list read last.
  for (const q of asks) needs.add(q.project);
  for (const [name, chat] of leads) if (chat === 'waiting' || chat === 'error') needs.add(name);
  const active = activeProjects(rows, leads, ctx.asking);
  for (const name of needs) active.add(name);
  return { st: new Map(rows.map((r) => [r.agent.ref, r.st])), active, needs };
}

// One agent that can't be summed up doesn't take Home with it: its row says so.
function toneOf(agent: T.Agent): string {
  try {
    return agentLabel(agent).tone;
  } catch {
    return 'muted';
  }
}

export type HomeRow =
  // toggle is the key its header folds and unfolds, none while a search
  // shows what it finds in every folder.
  | { kind: 'folder'; key: string; group: HomeGroup; folded: boolean; toggle?: string; count: number; needs: number }
  // brief is one kept in view from a folded folder.
  | { kind: 'project'; key: string; project: T.Project; brief: boolean };

export interface HomeRowsInput {
  projects: readonly T.Project[];
  // None until read, or from a computer too old to say: every project is
  // then in one list, as before folders.
  sections: readonly T.Section[] | undefined;
  hidden: readonly string[] | undefined;
  active: ReadonlySet<string>;
  needs: ReadonlySet<string>;
  // The projects the search keeps, in the order chosen; that order holds
  // within each folder, and the folders keep their own.
  shown: readonly string[];
  searching: boolean;
  // Keep the sidebar's order within a folder, rather than shown's.
  sidebarOrder: boolean;
  toggled: { has: (key: string) => boolean };
}

export function homeRows({ projects, sections, hidden, active, needs, shown, searching, sidebarOrder, toggled }: HomeRowsInput): HomeRow[] {
  const at = new Map(shown.map((name, i) => [name, i]));
  const groups = homeGroups({ projects, sections: sections ?? [], hidden: hidden ?? [], active })
    .map((g) => {
      const kept = g.projects.filter((p) => at.has(p.name));
      return { ...g, projects: sidebarOrder ? kept : kept.sort((a, b) => at.get(a.name)! - at.get(b.name)!) };
    })
    .filter((g) => g.projects.length > 0);
  return groups.flatMap((group): HomeRow[] => {
    const row = (brief: boolean) => (project: T.Project): HomeRow => ({ kind: 'project', key: `p:${project.name}`, project, brief });
    if (alone(groups, group)) return group.projects.map(row(false));
    const fold = foldOf(toggled, group);
    const folded = fold.folded && !searching;
    const asking = group.projects.filter((p) => needs.has(p.name));
    return [
      { kind: 'folder', key: `f:${group.id}`, group, folded, toggle: searching ? undefined : fold.key, count: group.projects.length, needs: asking.length },
      ...(folded ? asking.map(row(true)) : group.projects.map(row(false))),
    ];
  });
}

// decodeFolds is what the phone kept of the folders tapped, whatever is there.
export const decodeFolds = (v: unknown): Set<string> => new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

export function toggleFold(toggled: ReadonlySet<string>, key: string): Set<string> {
  const next = new Set(toggled);
  if (!next.delete(key)) next.add(key);
  return next;
}
