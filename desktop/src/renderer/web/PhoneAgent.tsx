// An agent on the phone: its header, with back and its ⋯, and, as tabs
// (tabs.ts), what the desktop has beside its chat: what it changed, what it
// kept to show its work, the pages it made and its pull request, once it has
// any. Under every
// tab but the chat, whose composer carries it, is the card of a finished
// agent, which opens the review: marking it reviewed, asking for changes and
// merging are there, under the scopes this phone has (lib/phoneReview.ts).
import { useMutation, useQuery } from '@tanstack/react-query';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { ChatTab } from '../components/chat/ChatTab';
import { AgentReviewCard, useAgentPr } from '../components/v2/ReviewV2';
import { api } from '../lib/api';
import { agentChatStatus } from '../lib/chatActivity';
import { useT } from '../lib/i18n';
import { useChatOpenAt } from '../lib/reveal';
import { errorMessage } from '../lib/utils';
import type { Nav } from './nav';
import { AgentActionsButton } from './PhoneAgentActions';
import { AgentChanges } from './PhoneChanges';
import { useMarkRead, useThread, type Chats } from './PhoneChats';
import { Missing, ScreenHeader, type HeaderNav } from './PhoneHeader';
import { MediaBrowser } from './PhoneMedia';
import { PageList, useAgentPages } from './PhonePages';
import type { Can } from './PhoneProject';
import { AgentPull } from './PhonePulls';
import { PhoneTabs } from './PhoneTabs';
import { agentTabs, type AgentTabId } from './tabs';

type Props = { agentRef: string; tab: AgentTabId; chats: Chats; can: Can; header: HeaderNav; nav: Nav };

export function PhoneAgent(props: Props) {
  const { agentRef, header } = props;
  const t = useT();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const agent = agents.data?.find((a) => a.ref === agentRef);
  // Its own per agent: back to another agent's screen keeps this one
  // mounted, and a draft or dialog must not carry over to it.
  if (agent) return <Agent key={agent.ref} {...props} agent={agent} />;
  return (
    <>
      <ScreenHeader title={agentRef.split('/')[1]} header={header} />
      <Missing loading={agents.isPending} message={t('web.phone.missingAgent', { name: agentRef })} />
    </>
  );
}

function Agent({ agent, tab, chats, can, header, nav }: Props & { agent: T.Agent }) {
  const t = useT();
  const thread = useThread(agent.ref);
  const pr = useAgentPr(agent);
  const pages = useAgentPages(agent.ref).length;
  const name = agent.title || agent.name;
  return (
    <>
      <ScreenHeader
        title={name}
        subtitle={agent.title ? agent.name : undefined}
        status={agentChatStatus(agent, thread.data)}
        header={header}
        action={can.control && <AgentActionsButton agent={agent} />}
      />
      <PhoneTabs tabs={agentTabs(agent.ref, { chatNew: chats.of(agent.ref)?.unread, pr, pages })} current={tab} label={t('web.phone.tabsOf', { name })} onTab={nav.swap} />
      <div className="flex min-h-0 flex-1 flex-col" data-phone-agent-tab={tab}>
        {tab === 'changes' ? (
          <AgentChanges agent={agent} />
        ) : tab === 'evidence' ? (
          <MediaBrowser project={agent.project} agent={agent.name} empty={t('panel.evidence.empty', { name })} change={can.control} />
        ) : tab === 'pages' ? (
          <PageList project={agent.project} agent={agent.ref} onOpen={nav.open} />
        ) : tab === 'pr' ? (
          pr ? <AgentPull project={agent.project} pr={pr} merge={can.merge} /> : <NoPull project={agent.project} />
        ) : (
          <Chat agent={agent} thread={thread.data} />
        )}
        {tab !== 'chat' && (
          <div className="px-3 pb-3 empty:hidden">
            <AgentReviewCard agent={agent} />
          </div>
        )}
      </div>
    </>
  );
}

function Chat({ agent, thread }: { agent: T.Agent; thread: T.ChatThread | undefined }) {
  const t = useT();
  useMarkRead(agent.ref, thread);
  // A message a search found (PhoneSearch.tsx).
  const openAt = useChatOpenAt(agent.project, agent.name);
  const start = useMutation({
    mutationFn: () => api.agentAction(agent.ref, agent.state === 'paused' ? 'resume' : 'start'),
    onError: (err) => toast.error(t('web.phone.couldntStart', { agent: agent.ref }), { description: errorMessage(err) }),
  });
  // A finished agent's card over its composer, as on the desktop (App.tsx):
  // what it made, its pull request, and Review.
  return <ChatTab agent={agent} starting={start.isPending} onStart={() => start.mutate()} openAt={openAt} aboveComposer={(wake) => <AgentReviewCard agent={agent} wake={wake} />} />;
}

// NoPull is the PR tab's address for an agent that has none, or none yet read.
function NoPull({ project }: { project: string }) {
  const t = useT();
  const fleet = useQuery({ queryKey: ['fleet', project], queryFn: () => api.fleet(project) });
  return <Missing loading={fleet.isPending} message={t('web.phone.noPull')} />;
}
