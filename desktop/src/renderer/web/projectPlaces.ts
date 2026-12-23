// Where a project's ⋯ and More lead on the phone. projectMore is what has no
// tab of its own: an entry added there shows in More and in the ⋯.
import { Bot, CircleDot, Gauge, GitPullRequest, Images, PanelsTopLeft } from 'lucide-react';
import type { useT } from '../lib/i18n';
import type { Nav } from './nav';
import type { SheetItem } from './PhoneSheet';

type Translate = ReturnType<typeof useT>;

export const projectMore = (t: Translate, project: string, open: Nav['open']): SheetItem[] => [
  { id: 'media', icon: Images, label: t('web.phone.mediaTitle'), hint: t('web.phone.mediaHint'), onSelect: () => open({ kind: 'media', project }) },
  { id: 'pages', icon: PanelsTopLeft, label: t('web.phone.pages'), hint: t('web.phone.pagesHint'), onSelect: () => open({ kind: 'pages', project }) },
  { id: 'issues', icon: CircleDot, label: t('issues.title'), hint: t('web.phone.issuesHint'), onSelect: () => open({ kind: 'issues', project }) },
  { id: 'usage', icon: Gauge, label: t('web.phone.usageTitle'), hint: t('web.phone.usageProjectHint'), onSelect: () => open({ kind: 'usage', project }) },
];

// projectActions is a project's ⋯, on its row and in its header: its tabs
// besides the chat, which a tap on the row opens, and the rest.
export const projectActions = (t: Translate, project: { name: string; pullRequests?: boolean }, open: Nav['open']): SheetItem[] => [
  { id: 'agents', icon: Bot, label: t('web.phone.tab.agents'), hint: t('web.phone.agentsHint'), onSelect: () => open({ kind: 'project', project: project.name, tab: 'agents' }) },
  ...(project.pullRequests ? [{ id: 'pulls', icon: GitPullRequest, label: t('web.phone.pulls'), onSelect: () => open({ kind: 'pulls', project: project.name }) }] : []),
  ...projectMore(t, project.name, open),
];
