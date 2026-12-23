// Which tabs a project's and an agent's screen have on the phone
// (web/PhoneTabs.tsx draws them), and where each leads. A new tab is an entry
// here, its word in route.ts and its case in PhoneProject.tsx or PhoneAgent.tsx.
import type * as T from '../../shared/api';
import { t, type MessageKey } from '../../shared/i18n/index.ts';
import type { AgentTab, ArchivedTab, ProjectTab, Route } from './route.ts';

export type PhoneTab<Id extends string = string> = {
  id: Id;
  label: string;
  count?: number;
  // dot marks a tab with something in it for you: amber for what needs you,
  // the brand's for something new.
  dot?: 'needs' | 'new';
  // checks colours a pull request's tab by its checks.
  checks?: string;
  route: Route;
};

const tab = (key: MessageKey) => t(key);

export type ProjectTabId = 'chat' | ProjectTab | 'pulls';

// projectTabs: the Home chat (home) is a chat alone, and a project whose
// repository has no pull requests to read (pulls undefined) has no PRs.
export function projectTabs(project: string, has: { home?: boolean; agents: number; needs?: boolean; todos?: number; chatNew?: boolean; pulls?: { count?: number } }): PhoneTab<ProjectTabId>[] {
  const chat: PhoneTab<ProjectTabId> = { id: 'chat', label: tab('web.phone.tab.chat'), dot: has.chatNew ? 'new' : undefined, route: { kind: 'project', project } };
  if (has.home) return [chat];
  return [
    chat,
    { id: 'agents', label: tab('web.phone.tab.agents'), count: has.agents, dot: has.needs ? 'needs' : undefined, route: { kind: 'project', project, tab: 'agents' } },
    { id: 'todos', label: tab('mobile.todos.title'), count: has.todos, route: { kind: 'project', project, tab: 'todos' } },
    ...(has.pulls ? [{ id: 'pulls', label: tab('web.phone.tab.pulls'), count: has.pulls.count, route: { kind: 'pulls', project } } satisfies PhoneTab<ProjectTabId>] : []),
  ];
}

export type AgentTabId = 'chat' | AgentTab;

export function agentTabs(ref: string, has: { chatNew?: boolean; pr?: Pick<T.PullRequest, 'number' | 'checks' | 'state'>; pages?: number }): PhoneTab<AgentTabId>[] {
  const at = (id: AgentTab): Route => ({ kind: 'agent', ref, tab: id });
  return [
    { id: 'chat', label: tab('web.phone.tab.chat'), dot: has.chatNew ? 'new' : undefined, route: { kind: 'agent', ref } },
    { id: 'changes', label: tab('web.phone.tab.changes'), route: at('changes') },
    { id: 'evidence', label: tab('panel.view.evidence'), route: at('evidence') },
    ...(has.pages ? [{ id: 'pages', label: tab('web.phone.pages'), count: has.pages, route: at('pages') } satisfies PhoneTab<AgentTabId>] : []),
    ...(has.pr ? [{ id: 'pr', label: t('web.phone.tab.pull', { number: has.pr.number }), checks: has.pr.state === 'open' ? has.pr.checks : undefined, route: at('pr') } satisfies PhoneTab<AgentTabId>] : []),
  ];
}

export type ArchivedTabId = 'chat' | ArchivedTab;

export const archivedTabs = (ref: string): PhoneTab<ArchivedTabId>[] => [
  { id: 'chat', label: tab('web.phone.tab.chat'), route: { kind: 'archived', ref } },
  { id: 'evidence', label: tab('panel.view.evidence'), route: { kind: 'archived', ref, tab: 'evidence' } },
];
