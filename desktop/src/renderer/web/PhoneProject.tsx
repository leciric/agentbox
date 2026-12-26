// A project on the phone: its header, with back and its ⋯, and its tabs
// (tabs.ts) under it — its chat, its agents, its pull requests, and More for
// the places with a screen of their own (projectPlaces.ts). The Home chat is
// one too, with a chat alone. The tabs replace each other in the phone's
// history, so back always leaves the project.
import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import * as T from '../../shared/api';
import { ChatTab } from '../components/chat/ChatTab';
import { homeAgentFrom } from '../components/HomeChatPanel';
import { ProjectChatPanel, SessionChatPanel, useCurrentSession, type PhoneSessions } from '../components/ProjectChatPanel';
import { api } from '../lib/api';
import { leadChatStatus } from '../lib/chatActivity';
import { useT } from '../lib/i18n';
import { inSession, useChatOpenAt } from '../lib/reveal';
import { projectLabel } from '../lib/projectName';
import type { AgentCounts } from '../lib/useAgentCounts';
import type { Nav } from './nav';
import { PhoneAgents } from './PhoneAgents';
import { PhoneSessionRow } from './PhoneSessions';
import { NewAgentBar } from './PhoneNewAgent';
import { useMarkRead, useThread, type Chats } from './PhoneChats';
import { Missing, ScreenHeader, type HeaderNav } from './PhoneHeader';
import { ProjectPulls, useOpenPulls } from './PhonePulls';
import { MoreButton, SheetMenu } from './PhoneSheet';
import { PhoneTabs } from './PhoneTabs';
import { PhoneTodos, useTodos } from './PhoneTodos';
import { projectActions, projectMore } from './projectPlaces';
import { projectTabs, type ProjectTabId } from './tabs';
import { openTodos } from './todoList';

// Can is what this phone's scopes let it do.
export type Can = { merge: boolean; control: boolean; todos: boolean; create: boolean };

export function PhoneProject({ project, tab, highlight, chats, counts, can, header, nav }: {
  project: string;
  tab: ProjectTabId;
  // highlight is a pull request to point out in the PRs tab.
  highlight?: number;
  chats: Chats;
  counts: AgentCounts;
  can: Can;
  header: HeaderNav;
  nav: Nav;
}) {
  const t = useT();
  const { projects } = chats;
  const p = projects.data?.find((x) => x.name === project);
  const home = project === T.HomeProject;
  // The session its chips show (ProjectChatPanel), which the header says.
  const session = useCurrentSession(project);
  const chat = useQuery({ queryKey: ['projectChat', project, session?.id], queryFn: () => api.projectChat(project, session!.id), enabled: !!session });
  const ref = chat.data?.started ? chat.data.ref : undefined;
  const thread = useThread(ref);
  const pulls = useOpenPulls(project, !!p?.pullRequests && !home);
  const todos = useTodos(project, !home);
  const [sheet, setSheet] = useState<'actions' | 'more' | null>(null);
  const tally = counts.of(project);
  const name = home ? t('chat.home.title') : projectLabel(project, projects.data);
  const shut = (open: boolean) => !open && setSheet(null);
  const tabs = projectTabs(project, {
    home,
    agents: tally.agents,
    needs: tally.needs + tally.error > 0,
    todos: todos.data && openTodos(todos.data).length,
    chatNew: chats.of(project)?.unread,
    // An address of the PRs tab keeps it, whatever the project says yet.
    pulls: p?.pullRequests || tab === 'pulls' ? { count: pulls.data && pulls.open.length } : undefined,
  });
  return (
    <>
      <ScreenHeader
        title={name}
        subtitle={session?.topic || (home ? t('shell.nav.home') : t('web.phone.projectChat'))}
        status={chat.data ? leadChatStatus(chat.data.chat, thread.data) : undefined}
        header={header}
        action={!home && p && <MoreButton label={t('web.phone.agent.actions', { name })} onClick={() => setSheet('actions')} data-phone-project-actions={project} />}
      />
      <PhoneTabs tabs={tabs} current={tab} label={t('web.phone.tabsOf', { name })} onTab={nav.swap} onMore={home ? undefined : () => setSheet('more')} />
      <div className="flex min-h-0 flex-1 flex-col" data-phone-project-tab={tab}>
        {!home && !p ? (
          <Missing loading={projects.isPending} message={t('web.phone.missingProject', { name })} />
        ) : tab === 'agents' ? (
          <>
            <NewAgentBar project={project} can={can.create} onOpen={nav.open} />
            <PhoneAgents project={project} chats={chats} counts={counts} control={can.control} onOpen={nav.open} />
          </>
        ) : tab === 'todos' ? (
          <PhoneTodos project={project} can={can} onOpen={nav.open} />
        ) : tab === 'pulls' ? (
          <ProjectPulls project={project} highlight={highlight} merge={can.merge} onOpen={nav.open} />
        ) : (
          <Chat project={p} chatRef={ref} thread={thread.data} manage={can.control} />
        )}
      </div>
      <SheetMenu open={sheet === 'actions'} onOpenChange={shut} title={name} items={p ? projectActions(t, p, nav.open) : []} />
      <SheetMenu open={sheet === 'more'} onOpenChange={shut} title={t('common.more')} items={projectMore(t, project, nav.open)} data-phone-more />
    </>
  );
}

// Chat is the chat's tab, read while it is on screen. No project is the Home
// chat. manage is the "chat" scope, which its sessions' ⋯ takes.
function Chat({ project, chatRef, thread, manage }: { project?: T.Project; chatRef: string | undefined; thread: T.ChatThread | undefined; manage: boolean }) {
  useMarkRead(chatRef, thread);
  const openAt = useChatOpenAt(T.HomeProject);
  const phone: PhoneSessions = { manage, row: (props) => <PhoneSessionRow {...props} manage={manage} /> };
  if (project && project.name !== T.HomeProject) return <ProjectChatPanel project={project} phone={phone} />;
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <SessionChatPanel project={T.HomeProject} phone={phone}>{(info, s) => <ChatTab key={info.ref} agent={homeAgentFrom(info, s.topic)} starting={false} onStart={() => {}} openAt={inSession(openAt, s.id)} />}</SessionChatPanel>
    </div>
  );
}
