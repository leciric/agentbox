// Every chat the phone can open and what each is doing (useChats), which Home,
// a project's tabs, the header's count and the switcher read, from the same
// queries; and how a chat's status and row are drawn.
import { useQueries, useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { Check, ChevronRight, Gauge, GitPullRequest, Images } from 'lucide-react';
import { useEffect, useSyncExternalStore, type ReactNode } from 'react';
import * as T from '../../shared/api';
import { Elapsed } from '../components/chat/Timeline';
import { AIIcon, LiveAgentAvatar } from '../components/state';
import { rank, type StatusTone } from '../lib/agentStatus';
import { api } from '../lib/api';
import { chatKey, fetchThread, peekThread } from '../lib/chat';
import { agentChatStatus, lastReply, leadChatStatus, type ChatStatus } from '../lib/chatActivity';
import { useChatsUnread } from '../lib/useChatsUnread';
import { useT } from '../lib/i18n';
import { cn } from '../lib/utils';
import { projectOf, type Route } from './route';
import { seen } from './seen';

const toneText: Record<StatusTone, string> = {
  urgent: 'text-amber-300',
  error: 'text-rose-300',
  warning: 'text-amber-300/80',
  live: 'text-emerald-300',
  muted: 'text-subtle',
};

const toneDot: Record<StatusTone, string> = {
  urgent: 'bg-amber-400',
  error: 'bg-rose-400',
  warning: 'bg-amber-300/80',
  live: 'bg-emerald-400',
  muted: 'bg-faint',
};

// The chats whose conversation can be read: a lead once started, and an
// agent whose machine is, or was, up.
const readable = (a: T.Agent) => a.state === 'running' || a.state === 'stopped' || a.state === 'paused';

// useThread is a chat's thread, as its screen reads it.
export function useThread(ref: string | undefined) {
  const queryClient = useQueryClient();
  return useQuery({ queryKey: chatKey(ref ?? ''), queryFn: () => fetchThread(queryClient, ref!), enabled: !!ref });
}

// useMarkRead marks a chat read while it is on screen, up to what it last said.
export function useMarkRead(ref: string | undefined, thread: T.ChatThread | undefined) {
  const reply = lastReply(thread);
  useEffect(() => {
    if (!ref || document.visibilityState === 'hidden') return;
    seen.read(ref, reply && Date.parse(reply) > Date.now() ? reply : new Date().toISOString());
  }, [ref, reply]);
}

// A ChatEntry is one row of the switcher: a chat, or a project's pull
// requests or media. Home and the Agents tab show the chats' status by it.
export type ChatEntry = {
  route: Route;
  // project is absent on the Home chat's row: it belongs to none.
  project?: T.Project;
  icon: ReactNode;
  title: string;
  subtitle?: string;
  status: ChatStatus;
  unread: boolean;
  // plain is a row that isn't a chat: its line has no dot.
  plain?: boolean;
  chat?: string;
  // last is what a lead's chat last said, for its row on Home.
  last?: T.ChatLine;
};

export type Chats = {
  projects: UseQueryResult<T.Project[]>;
  // Each project's rows, in the rail's order, which follows the agents'
  // states: not what each is doing this second, or rows would move under
  // your finger.
  groups: { project: T.Project; rows: ChatEntry[] }[];
  // The Home chat, above every project (the Expo app's list does the same).
  home: ChatEntry;
  // of is a chat's row, by its ref: a project's lead's by its project's name.
  of: (ref: string) => ChatEntry | undefined;
  // Usage, under the Home chat: not a chat, so not in rows.
  usage: ChatEntry;
  rows: ChatEntry[];
};

// useChats is every chat the phone can open, with what each is doing: the
// list and the switcher both read it, from the same queries.
export function useChats(phone: T.LANPhone): Chats {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const chats = useQueries({
    queries: (projects.data ?? []).map((p) => ({ queryKey: ['projectChat', p.name], queryFn: () => api.projectChat(p.name) })),
  });
  // Each chat's latest turn, for what it is doing and when it last answered.
  const queryClient = useQueryClient();
  const homeChat = useQuery({ queryKey: ['projectChat', T.HomeProject], queryFn: () => api.projectChat(T.HomeProject) });
  const homeRef = homeChat.data?.started ? homeChat.data.ref : undefined;
  const refs = [...(homeRef ? [homeRef] : []), ...chats.flatMap((c) => (c.data?.started ? [c.data.ref] : [])), ...(agents.data ?? []).filter(readable).map((a) => a.ref)];
  const threads = useQueries({
    queries: refs.map((ref) => ({ queryKey: chatKey(ref), queryFn: () => peekThread(queryClient, ref), staleTime: Infinity })),
  });
  const threadOf = (ref: string | undefined) => (ref ? threads[refs.indexOf(ref)]?.data : undefined);
  useSyncExternalStore(seen.subscribe, seen.version);
  const marked = useChatsUnread();
  const unread = (ref: string | undefined, status: ChatStatus) => !!ref && (marked.has(ref) || (!status.live && seen.unread(ref, lastReply(threadOf(ref)))));
  const merge = (phone.scopes ?? []).includes('merge');
  const homeStatus = leadChatStatus(homeChat.data?.chat, threadOf(homeRef));
  const home: ChatEntry = {
    route: { kind: 'project', project: T.HomeProject },
    icon: (
      <div className="flex size-9 items-center justify-center rounded-full bg-surface-raised">
        <AIIcon ai="claude" className="size-4" />
      </div>
    ),
    title: t('chat.home.title'),
    status: homeStatus,
    unread: unread(homeRef, homeStatus),
    last: homeChat.data?.last,
  };
  const groups = (projects.data ?? []).filter((p) => p.name !== T.HomeProject).map((p) => {
    const lead = chats[(projects.data ?? []).indexOf(p)]?.data;
    const leadRef = lead?.started ? lead.ref : undefined;
    const leadStatus = leadChatStatus(lead?.chat, threadOf(leadRef));
    const rows: ChatEntry[] = [
      {
        route: { kind: 'project', project: p.name },
        project: p,
        icon: (
          <div className="flex size-9 items-center justify-center rounded-full bg-surface-raised">
            <AIIcon ai="claude" className="size-4" />
          </div>
        ),
        title: t('web.phone.projectChat'),
        status: leadStatus,
        unread: unread(leadRef, leadStatus),
        last: lead?.last,
      },
      ...(agents.data ?? [])
        .filter((a) => a.project === p.name)
        .sort((x, y) => rank(x) - rank(y) || x.name.localeCompare(y.name))
        .map((a): ChatEntry => {
          const status = agentChatStatus(a, threadOf(a.ref));
          return {
            route: { kind: 'agent', ref: a.ref },
            project: p,
            icon: <LiveAgentAvatar agent={a} className="size-9" />,
            title: a.title || a.name,
            subtitle: a.title ? a.name : undefined,
            status,
            unread: unread(a.ref, status),
            chat: a.ref,
          };
        }),
    ];
    // Its media, read only: what the agents kept to show their work.
    rows.push({
      route: { kind: 'media', project: p.name },
      project: p,
      icon: (
        <div className="flex size-9 items-center justify-center rounded-full bg-surface-raised">
          <Images className="size-4 text-secondary" />
        </div>
      ),
      title: t('web.phone.mediaTitle'),
      status: { text: t('web.phone.mediaHint'), tone: 'muted', live: false },
      unread: false,
      plain: true,
    });
    if (merge && p.pullRequests) {
      rows.push({
        route: { kind: 'pulls', project: p.name },
        project: p,
        icon: (
          <div className="flex size-9 items-center justify-center rounded-full bg-surface-raised">
            <GitPullRequest className="size-4 text-secondary" />
          </div>
        ),
        title: t('web.phone.pulls'),
        status: { text: t('web.phone.pullsHint'), tone: 'muted', live: false },
        unread: false,
        plain: true,
      });
    }
    return { project: p, rows };
  });
  // What AgentBox is using: tokens, the accounts' limits and the VM's load.
  const usage: ChatEntry = {
    route: { kind: 'usage' },
    icon: (
      <div className="flex size-9 items-center justify-center rounded-full bg-surface-raised">
        <Gauge className="size-4 text-secondary" />
      </div>
    ),
    title: t('web.phone.usageTitle'),
    status: { text: t('web.phone.usageHint'), tone: 'muted', live: false },
    unread: false,
    plain: true,
  };
  const rows = [home, ...groups.flatMap((g) => g.rows)];
  const byRef = new Map(rows.filter((r) => !r.plain).map((r) => [r.route.kind === 'agent' ? r.route.ref : (projectOf(r.route) ?? ''), r]));
  return { projects, groups, home, usage, rows, of: (ref) => byRef.get(ref) };
}

// needsYou is the chats waiting on an answer or a permission, from every
// project: the list and the switcher put them first, so none waits below
// the fold.
export const needsYou = (rows: ChatEntry[]) => rows.filter((r) => r.status.tone === 'urgent');

// NewPill marks a chat that said something since this phone last showed it.
export function NewPill() {
  const t = useT();
  return (
    <span className="flex shrink-0 items-center gap-1 rounded-full bg-brand-500/15 px-2 py-0.5 text-caption font-semibold text-brand-200" data-phone-new>
      <span className="size-1.5 rounded-full bg-brand-400" />
      {t('web.phone.unread')}
    </span>
  );
}

export function ChatRow({
  icon,
  title,
  subtitle,
  status,
  unread,
  plain,
  current,
  onClick,
  ...rest
}: {
  icon: ReactNode;
  title: string;
  subtitle?: string;
  status: ChatStatus;
  unread?: boolean;
  plain?: boolean;
  // current is the chat on screen, in the switcher.
  current?: boolean;
  onClick: () => void;
  'data-phone-chat'?: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={current || undefined}
      className={cn(
        'flex min-h-14 w-full items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised',
        status.tone === 'urgent' && 'bg-amber-500/10',
        current && 'bg-surface-raised ring-1 ring-line-strong',
      )}
      data-phone-row
      data-phone-live={status.live || undefined}
      data-phone-unread={unread || undefined}
      {...rest}
    >
      <div className="shrink-0">{icon}</div>
      <div className="min-w-0 flex-1">
        <p className={cn('truncate text-heading text-primary', unread ? 'font-semibold text-title' : 'font-medium')}>{title}</p>
        {plain ? <p className="truncate text-caption text-subtle">{status.text}</p> : <StatusLine status={status} after={subtitle} className="text-caption" />}
      </div>
      {unread && <NewPill />}
      {current ? <Check className="size-4 shrink-0 text-secondary" /> : <ChevronRight className="size-4 shrink-0 text-faint" />}
    </button>
  );
}

// StatusLine is a chat's status in one line: a dot that pulses while it is
// live, what it is doing, the command it runs, and for how long. after is
// what follows, fainter: the agent's name, or its project.
export function StatusLine({ status, after, className }: { status: ChatStatus; after?: string; className?: string }) {
  return (
    <p className={cn('flex min-w-0 items-center gap-1.5', className)} data-phone-status={status.tone}>
      <span className="relative flex size-2 shrink-0 items-center justify-center">
        <span className={cn('relative inline-flex size-1.5 rounded-full', toneDot[status.tone], status.live && 'animate-working')} />
      </span>
      <span className="flex min-w-0 items-baseline gap-1 truncate">
        <span className={cn('shrink-0', toneText[status.tone])}>{status.text}</span>
        {status.command && <code className="min-w-0 truncate rounded bg-surface-raised px-1 font-mono text-[0.92em] text-secondary">{status.command}</code>}
        {status.since && (
          <span className="shrink-0 tabular-nums text-subtle">
            · <Elapsed since={status.since} />
          </span>
        )}
        {after && <span className="min-w-0 truncate text-faint">· {after}</span>}
      </span>
    </p>
  );
}
