import { Activity, Brain, LayoutDashboard, MessagesSquare } from 'lucide-react';
import { useQuery } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import * as T from '../../shared/api';
import { api } from '../lib/api';
import { chatLoadRetry } from '../lib/chat';
import { t, useT } from '../lib/i18n';
import { inSession, useChatOpenAt } from '../lib/reveal';
import { ChatMenu, ChatStatus, ChatTab } from './chat/ChatTab';
import { SessionChatPanel, useCurrentSession } from './ProjectChatPanel';
import { GlobalMemoryPanel } from './GlobalMemoryPanel';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './ui/tabs';

// homeAgentFrom builds the Agent ChatTab expects out of one session of the
// Home chat: a lead like a project's, kept under T.HomeProject, standing in
// ~/.agentbox rather than in a worktree.
export function homeAgentFrom(info: T.ProjectChat, topic?: string): T.Agent {
  return {
    ref: info.ref,
    project: T.HomeProject,
    name: info.ref.split('/')[1] || T.LeadName,
    title: topic || t('chat.home.agentTitle'),
    instance: '',
    ai: 'claude',
    autonomous: false,
    branch: '',
    baseRef: '',
    baseCommit: '',
    worktree: info.worktree || '',
    source: '',
    claudeAccount: '',
    githubAccount: '',
    interface: 'chat',
    chat: info.chat,
    state: 'running', // no machine: the chat can always run
    ip: '',
    createdAt: '',
  };
}

// The Home chat: the user's main chat, across every project and tied to none.
// Its tools list the projects and their agents, create agents, tell a
// project's own chat something, search any project's memory and add projects,
// so it's there even before the first project is. It has sessions as a
// project's chat does, with the same tabs above it (SessionChatPanel).
// home makes it Home, the one place across every project: the
// chat, and beside it a Status tab (status) with every project's agents and
// the machine's load, which was its own Overview page. Status is a view of
// its own, { kind: 'home' }, which the app opens on; the chat is homeChat.
// dashboard is the Dashboard tab (components/dashboard): views across every
// project, the Graph first.
export type HomeTabs = { status: ReactNode; dashboard: ReactNode; onStatus: boolean; onTab: (status: boolean) => void };

export function HomeChatPanel({ home }: { home?: HomeTabs }) {
  const t = useT();
  // The session shown, for the status and menu beside the tabs: the same
  // query SessionChatPanel makes for it.
  const current = useCurrentSession(T.HomeProject);
  const chat = useQuery({
    queryKey: ['projectChat', T.HomeProject, current?.id],
    queryFn: () => api.projectChat(T.HomeProject, current!.id),
    enabled: !!current,
    ...chatLoadRetry,
  });
  const info = current && chat.data?.ref === current.ref ? chat.data : undefined;
  const openAt = useChatOpenAt(T.HomeProject);
  // Chat, Memory or Dashboard, whichever was last open beside Status.
  const [inner, setInner] = useState('chat');
  const tabs = home
    ? {
        value: home.onStatus ? 'status' : inner,
        onValueChange: (v: string) => {
          if (v !== 'status') setInner(v);
          home.onTab(v === 'status');
        },
      }
    : { defaultValue: 'chat' };
  return (
    <Tabs {...tabs} className="flex h-full min-h-0 flex-col">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-3 px-4 pb-3 pt-5 md:px-8">
        <div className="min-w-0">
          <h1 className="text-xl font-semibold tracking-tight text-title">{t('shell.nav.home')}</h1>
          <p className="mt-0.5 text-ui text-muted">{t('chat.home.subtitle')}</p>
        </div>
        <div className="flex min-w-0 max-w-full items-center gap-3">
          <TabsList className="min-w-0 overflow-x-auto [scrollbar-width:none]">
            <TabsTrigger value="chat" data-home-tab="chat">
              <MessagesSquare />
              {t('project.view.tab.chat')}
            </TabsTrigger>
            {home && (
              <TabsTrigger value="status" data-home-tab="status">
                <Activity />
                {t('chat.home.tab.status')}
              </TabsTrigger>
            )}
            <TabsTrigger value="memory" data-home-tab="memory">
              <Brain />
              {t('chat.home.tab.memory')}
            </TabsTrigger>
            {home && (
              <TabsTrigger value="dashboard" data-home-tab="dashboard">
                <LayoutDashboard />
                {t('chat.home.tab.dashboard')}
              </TabsTrigger>
            )}
          </TabsList>
          {info && (
            <div className="flex shrink-0 items-center gap-2">
              <ChatStatus agent={homeAgentFrom(info, current?.topic)} />
              <ChatMenu agent={homeAgentFrom(info, current?.topic)} />
            </div>
          )}
        </div>
      </div>
      <TabsContent value="chat" className="flex flex-col">
        <div className={'flex min-h-0 flex-1 flex-col overflow-hidden'}>
          <SessionChatPanel project={T.HomeProject}>
            {(info, session) => <ChatTab key={info.ref} agent={homeAgentFrom(info, session.topic)} starting={false} onStart={() => {}} openAt={inSession(openAt, session.id)} />}
          </SessionChatPanel>
        </div>
      </TabsContent>
      {home && (
        <TabsContent value="status" className="overflow-hidden">
          {home.status}
        </TabsContent>
      )}
      <TabsContent value="memory" className="overflow-y-auto">
        <div className="mx-auto max-w-4xl px-4 py-2 md:px-8 md:pb-7">
          <p className="mb-3 text-ui text-muted">{t('chat.home.memoryIntro')}</p>
          <GlobalMemoryPanel />
        </div>
      </TabsContent>
      {home && (
        <TabsContent value="dashboard" className="flex flex-col overflow-hidden">
          {home.dashboard}
        </TabsContent>
      )}
    </Tabs>
  );
}
