// Home's lists on the phone, in its web app (renderer/web/PhoneHome.tsx) and
// its native one (mobile/src/features/home), and the switcher's: the
// desktop sidebar's (components/v2/SidebarV2.tsx), by its own rules
// (projectOrder.ts, sidebarHidden.ts, sidebar.ts) — the pinned,
// the user's sections, the rest, those another AgentBox shares, then Idle and
// Hidden, folded. A list with no project in it is left out.
//
// The pins and "Group idle projects" live in the desktop app's localStorage
// (lib/v2Projects.ts, lib/groupIdle.ts), which a phone can't read: until the
// daemon keeps them, the phone passes neither, and has no Pinned or Idle list.
import type * as T from './api.ts';
import type { MessageKey } from './i18n/index.ts';
import { orderProjects } from './projectOrder.ts';
import { projectLabel } from './projectName.ts';
import { buildLists, sectionsAside } from './sidebar.ts';
import { arrange } from './sidebarHidden.ts';

export type HomeGroup = {
  // id names the list for what is folded on this phone (foldOf).
  id: string;
  kind: 'pinned' | 'section' | 'rest' | 'remote' | 'idle' | 'hidden';
  section?: T.Section;
  projects: T.Project[];
  // folded is how it starts.
  folded: boolean;
};

export type HomeInput = {
  projects: readonly T.Project[];
  sections: readonly T.Section[];
  // The hidden projects' names (GET /v1/sidebar).
  hidden: readonly string[];
  // The projects with something going on (leadFirst.activeProjects), which
  // are never in Idle or Hidden.
  active: ReadonlySet<string>;
  pins?: readonly string[];
  groupIdle?: boolean;
  activity?: ReadonlyMap<string, T.ProjectActivity>;
};

export function homeGroups({ projects, sections, hidden, active, pins = [], groupIdle = false, activity = new Map() }: HomeInput): HomeGroup[] {
  const local = projects.filter((p) => !p.remote);
  const lists = buildLists(local, [...sections]);
  const manual = lists.find((l) => !l.section)?.projects.map((p) => p.name);
  const order = orderProjects({ projects: local, pins, activity, active, groupIdle, manual, label: (p) => projectLabel(p) });
  const placed = arrange(order, { hidden: [...hidden] }, active);
  const aside = sectionsAside(lists, new Set([...placed.pinned, ...placed.hidden].map((p) => p.name)));
  const loose = (ps: T.Project[]) => ps.filter((p) => !aside.shown.has(p.name));
  const groups: HomeGroup[] = [
    { id: 'pinned', kind: 'pinned', projects: placed.pinned, folded: false },
    ...aside.sections.map((l): HomeGroup => ({ id: `s:${l.section!.id}`, kind: 'section', section: l.section!, projects: l.projects, folded: false })),
    { id: 'rest', kind: 'rest', projects: loose(placed.rest), folded: false },
    { id: 'remote', kind: 'remote', projects: projects.filter((p) => p.remote), folded: false },
    { id: 'idle', kind: 'idle', projects: loose(placed.idle), folded: true },
    { id: 'hidden', kind: 'hidden', projects: placed.hidden, folded: true },
  ];
  return groups.filter((g) => g.projects.length > 0);
}

const names: Record<Exclude<HomeGroup['kind'], 'section'>, MessageKey> = {
  pinned: 'v2.sidebar.pinned',
  rest: 'shell.sidebar.projects',
  remote: 'shell.sidebar.remote',
  idle: 'v2.sidebar.idle',
  hidden: 'web.phone.hiddenProjects',
};

// groupName is a list's heading: a section's own, or the sidebar's word.
export const groupName = (t: (key: MessageKey) => string, g: HomeGroup) => (g.kind === 'section' ? g.section!.name : t(names[g.kind]));

// alone says the projects in no list of the user's are all there is, besides
// the hidden, and need no heading.
export const alone = (groups: readonly HomeGroup[], g: HomeGroup) => g.kind === 'rest' && groups.every((x) => x === g || x.kind === 'hidden');

// foldOf is whether a list is folded, and the key its header toggles in what
// the phone keeps: its id, or 'open:<id>' for one that starts folded.
export function foldOf(toggled: { has: (key: string) => boolean }, list: { id: string; folded: boolean }): { folded: boolean; key: string } {
  const key = list.folded ? `open:${list.id}` : list.id;
  return { folded: list.folded ? !toggled.has(key) : toggled.has(key), key };
}
