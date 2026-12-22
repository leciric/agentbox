// Home's lists on the phone (web/PhoneHome.tsx), and the switcher's: the
// desktop sidebar's (components/v2/SidebarV2.tsx), by its own rules
// (lib/projectOrder.ts, lib/sidebarHidden.ts, lib/sidebar.ts) — the pinned,
// the user's sections, the rest, those another AgentBox shares, then Idle and
// Hidden, folded. A list with no project in it is left out.
//
// The pins and "Group idle projects" live in the desktop app's localStorage
// (lib/v2Projects.ts, lib/groupIdle.ts), which a phone can't read: until the
// daemon keeps them, the phone passes neither, and has no Pinned or Idle list.
import type * as T from '../../shared/api';
import { orderProjects } from '../lib/projectOrder.ts';
import { projectLabel } from '../lib/projectName.ts';
import { buildLists, sectionsAside } from '../lib/sidebar.ts';
import { arrange } from '../lib/sidebarHidden.ts';

export type HomeGroup = {
  // id names the list for what is folded on this phone (phoneFolders.ts).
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
