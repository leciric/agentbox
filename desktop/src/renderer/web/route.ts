// Where the phone's web app is (web/PhoneApp.tsx), as the page's fragment, so
// a reload, a link and the phone's back gesture all land there:
//   #/                            Home, every project
//   #/n                           the notifications
//   #/p/<project>[/<tab>]         a project: its chat, or another of its tabs
//   #/pr/<project>[/<number>]     its PRs tab, a pull request pointed out
//   #/pr/<project>/<number>/files a pull request's diff, read only
//   #/a/<project>/<agent>[/<tab>] an agent: its chat, or another of its tabs
//   #/m/<project>                 its media
//   #/sc/<project>                its schedules
//   #/u[/<project>]               usage, every project's tokens or one's
// Links from before a screen had tabs name none, and open the chat; so does a
// tab this version doesn't know. A new tab is a word in one of the lists here.
export const projectTabIds = ['agents', 'todos'] as const;
export const agentTabIds = ['changes', 'evidence', 'pr'] as const;
export type ProjectTab = (typeof projectTabIds)[number];
export type AgentTab = (typeof agentTabIds)[number];

export type Route =
  | { kind: 'list' }
  | { kind: 'notifications' }
  | { kind: 'project'; project: string; tab?: ProjectTab }
  | { kind: 'agent'; ref: string; tab?: AgentTab }
  | { kind: 'pulls'; project: string; pr?: number }
  | { kind: 'pullFiles'; project: string; pr: number }
  | { kind: 'media'; project: string }
  | { kind: 'schedules'; project: string }
  | { kind: 'usage'; project?: string };

const tabOf = <Tab extends string>(tabs: readonly Tab[], part: string | undefined): { tab?: Tab } => {
  const tab = tabs.find((x) => x === part);
  return tab ? { tab } : {};
};

export function parseRoute(hash: string): Route {
  let parts: string[];
  try {
    parts = hash.replace(/^#\/?/, '').split('/').map(decodeURIComponent);
  } catch {
    return { kind: 'list' }; // a malformed escape
  }
  // A name is one segment: an escaped slash in it would split the ref.
  if (parts.some((part) => part.includes('/'))) return { kind: 'list' };
  if (parts[0] === 'n') return { kind: 'notifications' };
  if (parts[0] === 'p' && parts[1]) return { kind: 'project', project: parts[1], ...tabOf(projectTabIds, parts[2]) };
  if (parts[0] === 'a' && parts[1] && parts[2]) return { kind: 'agent', ref: `${parts[1]}/${parts[2]}`, ...tabOf(agentTabIds, parts[3]) };
  if (parts[0] === 'm' && parts[1]) return { kind: 'media', project: parts[1] };
  if (parts[0] === 'sc' && parts[1]) return { kind: 'schedules', project: parts[1] };
  if (parts[0] === 'u') return { kind: 'usage', project: parts[1] || undefined };
  if (parts[0] === 'pr' && parts[1] && Number(parts[2]) > 0 && parts[3] === 'files') return { kind: 'pullFiles', project: parts[1], pr: Number(parts[2]) };
  if (parts[0] === 'pr' && parts[1]) return { kind: 'pulls', project: parts[1], pr: Number(parts[2]) || undefined };
  return { kind: 'list' };
}

export function routeHash(route: Route): string {
  const tab = 'tab' in route && route.tab ? `/${route.tab}` : '';
  switch (route.kind) {
    case 'list':
      return '#/';
    case 'notifications':
      return '#/n';
    case 'project':
      return `#/p/${encodeURIComponent(route.project)}${tab}`;
    case 'agent':
      return `#/a/${route.ref.split('/').map(encodeURIComponent).join('/')}${tab}`;
    case 'pulls':
      return `#/pr/${encodeURIComponent(route.project)}${route.pr ? `/${route.pr}` : ''}`;
    case 'pullFiles':
      return `#/pr/${encodeURIComponent(route.project)}/${route.pr}/files`;
    case 'media':
      return `#/m/${encodeURIComponent(route.project)}`;
    case 'schedules':
      return `#/sc/${encodeURIComponent(route.project)}`;
    case 'usage':
      return route.project ? `#/u/${encodeURIComponent(route.project)}` : '#/u';
  }
}

// projectOf is the project a route is in, if any.
export function projectOf(route: Route): string | undefined {
  if (route.kind === 'agent') return route.ref.split('/')[0];
  return 'project' in route ? route.project : undefined;
}

// samePlace is whether two routes are the same project's or agent's screen,
// whichever tab of it each shows.
export function samePlace(a: Route, b: Route): boolean {
  if (a.kind === 'agent' || b.kind === 'agent') return a.kind === 'agent' && b.kind === 'agent' && a.ref === b.ref;
  const place = (r: Route) => (r.kind === 'project' || r.kind === 'pulls' ? `p:${r.project}` : routeHash(r));
  return place(a) === place(b);
}
