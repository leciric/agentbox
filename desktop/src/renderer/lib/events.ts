// Keeps the query cache in step with the daemon's event stream, and collects
// job logs as they stream in.
import type { InfiniteData, QueryClient } from '@tanstack/react-query';
import { useSyncExternalStore } from 'react';
import type { ConnectionState } from '../../preload';
import * as T from '../../shared/api.ts';
import { api, overview, sessionOfRef, sessionRef, untitledTopic } from './api.ts';
import { agentReviewPrefix, questionsKey, withQuestion } from './inboxPages.ts';
import { applyMediaEvent, setMediaUnseen } from './mediaPages.ts';
import { pastAgentsKey } from './pastAgents.ts';
import { workKey } from './work.ts';
import { sessionsSettled } from './sessions.ts';
import { applySeen } from './notifications.ts';
import { onChatItem as onPageCall } from './pages.ts';
import { applyChatEvent, resetChatEvents } from './chat.ts';
import { applyChatRead, chatReadKey, chatsUnreadKey, chatWentBack } from './chatRead.ts';
import { changesFiles, refreshFiles } from './files.ts';
import { applyHere, loadHere } from './here.ts';
import { applyOutbox } from './outbox.ts';

const listeners = new Set<() => void>();
const mediaListeners = new Set<(item: T.MediaItem) => void>();
const notificationListeners = new Set<(n: T.Notification) => void>();
type SessionStatusListener = (project: string, prev: T.LeadSession[] | undefined, next: T.LeadSession[]) => void;
const sessionStatusListeners = new Set<SessionStatusListener>();
// pushedSessions is the sessions list each project's last status event
// carried: what the next one is compared with for notices, since the cached
// list may have been read again in between, already changed.
const pushedSessions = new Map<string, T.LeadSession[]>();
const logs = new Map<string, string[]>();
const noLines: string[] = [];
let connection: ConnectionState = { state: 'connecting' };

function notify(): void {
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

// seedConnection sets the connection for dev/preview.tsx, which has no event
// stream to say it.
export function seedConnection(state: ConnectionState): void {
  connection = state;
  notify();
}

export function useConnection(): ConnectionState {
  return useSyncExternalStore(subscribe, () => connection);
}

export function useJobLog(id: string | undefined): string[] {
  return useSyncExternalStore(subscribe, () => (id ? (logs.get(id) ?? noLines) : noLines));
}

// onMedia calls fn for every media item added or removed, from any agent.
export function onMedia(fn: (item: T.MediaItem) => void): () => void {
  mediaListeners.add(fn);
  return () => {
    mediaListeners.delete(fn);
  };
}

// onNotification calls fn for every notification as the daemon makes it.
// onSessionStatus calls fn whenever the daemon says where a project's chat
// sessions stand (EventLeadSessionStatus), with the list it said before.
export function onSessionStatus(fn: SessionStatusListener): () => void {
  sessionStatusListeners.add(fn);
  return () => {
    sessionStatusListeners.delete(fn);
  };
}

export function onNotification(fn: (n: T.Notification) => void): () => void {
  notificationListeners.add(fn);
  return () => {
    notificationListeners.delete(fn);
  };
}

// addFetchedLog merges a log fetched from the API with the lines that have
// arrived as events. Lines are kept by position, so a line that arrives both
// ways shows once. (slice, not spread, keeps the gaps of lines still to come.)
export function addFetchedLog(id: string, text: string): void {
  const fetched = text === '' ? [] : text.replace(/\n$/, '').split('\n');
  const merged = (logs.get(id) ?? []).slice();
  fetched.forEach((line, i) => (merged[i] = line));
  logs.set(id, merged);
  notify();
}

const newestFirst = (a: { createdAt: string }, b: { createdAt: string }) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime();

function upsert<V extends { id: string; createdAt: string }>(list: V[] | undefined, value: V): V[] | undefined {
  if (!list) return list;
  return [value, ...list.filter((v) => v.id !== value.id)].sort(newestFirst);
}

// appendResourcePoint adds a live sample to an agent's resource history,
// dropping what falls out of its window.
export function appendResourcePoint(h: T.AgentResourceHistory, point: T.AgentResourcePoint): T.AgentResourceHistory {
  const last = h.points[h.points.length - 1];
  if (last && last.at >= point.at) return h;
  const cut = new Date(point.at).getTime() - h.windowSeconds * 1000;
  return { ...h, points: [...h.points.filter((p) => new Date(p.at).getTime() > cut), point] };
}

// graphEvents are the events that can change GET /v1/graph.
const graphEvents = new Set<string>([T.EventAgent, T.EventProject, T.EventGroup, T.EventLeadSessions, T.EventRemoteAgents]);

// reviewsMoved reads again what shows the work to review of project, or of
// every one without it: the lists of all projects, and the project's own and
// its agents'. Another project's are as they were, and reading each again is
// dozens of git processes in the daemon.
function reviewsMoved(queryClient: QueryClient, project?: string): void {
  void queryClient.invalidateQueries({
    queryKey: ['review'],
    predicate: ({ queryKey: [, kind, name] }) => !project || kind !== 'project' || name === project,
  });
  void queryClient.invalidateQueries({
    queryKey: [agentReviewPrefix],
    predicate: ({ queryKey: [, ref] }) => !project || String(ref).split('/')[0] === project,
  });
  void queryClient.invalidateQueries({ queryKey: workKey });
}

// leasedKeys are the queries whose events the daemon sends only while the app
// keeps asking: the worktrees' watches (internal/daemon/filetree.go) and the
// agents' live resources (presence.go) lapse while it is away, so changes to
// them may have had no event at all. Reading a folder again watches it again.
const leasedKeys = new Set(['fileTree', 'file', 'files', 'fileStatus', 'agentResources']);

export function connectEvents(queryClient: QueryClient): void {
  window.agentbox.onEvent((raw) => {
    const event = raw as T.Event;
    // The Home Dashboard's Graph is read again as agents, sessions, groups
    // and projects come and go.
    if (graphEvents.has(event.type)) void queryClient.invalidateQueries({ queryKey: ['graph'] });
    switch (event.type) {
      case T.EventFiles: {
        // Files moved in a worktree whose tree is open: read again the folders
        // and files that did, and what changed (components/files).
        const change = event.data as T.FilesChange;
        for (const dir of change.dirs) void queryClient.invalidateQueries({ queryKey: ['fileTree', change.ref, dir] });
        for (const path of change.files) void queryClient.invalidateQueries({ queryKey: ['file', change.ref, path] });
        if (change.dirs.length > 0) void queryClient.invalidateQueries({ queryKey: ['files', change.ref] });
        void queryClient.invalidateQueries({ queryKey: ['fileStatus', change.ref] });
        break;
      }
      case T.EventChat: {
        const chat = event.data as T.ChatEvent;
        applyChatEvent(queryClient, chat);
        if (chat.cleared || chat.after) chatWentBack(queryClient, chat.agent);
        // A group's new notice takes the place of its last, which may be one of
        // the unread ones the daemon counted.
        else if (chat.item?.group) void queryClient.invalidateQueries({ queryKey: chatReadKey(chat.agent) });
        // A session's state, or a new message in it, is what its tab and the
        // sidebar show.
        if (sessionOfRef(chat.agent) && (chat.session || (chat.item && (chat.item.kind === 'user' || chat.item.kind === 'assistant')))) {
          void queryClient.invalidateQueries({ queryKey: ['leadSessions', chat.agent.split('/')[0]] });
        }
        // An agent's goal moved (agent goals): its row and header show it.
        if (chat.item?.kind === 'goal') void queryClient.invalidateQueries({ queryKey: ['agents'] });
        // A message sends a finished agent back to work: no longer to review.
        if (chat.item?.kind === 'user') void queryClient.invalidateQueries({ queryKey: [agentReviewPrefix, chat.agent] });
        // An open replay of an agent at rest goes on with its new turn, and
        // reads itself again from there while it works.
        if (chat.item?.kind === 'user') void queryClient.invalidateQueries({ queryKey: ['replay', chat.agent] });
        // A tool call that finished may have changed files the tree shows.
        if (chat.item && changesFiles(chat.item)) refreshFiles(queryClient, chat.agent, api.fileStatus);
        // A page published on Hatch joins the project's pages.
        if (chat.item) onPageCall(queryClient, chat.agent, chat.item, api.pages);
        break;
      }
      case T.EventChatRead:
        // How far a chat is read moved, in another window or on the phone.
        applyChatRead(queryClient, event.data as T.ChatRead);
        break;
      case T.EventChatCache: {
        // A project chat's cache card went up or down (see CacheCard): one
        // session's, or the Home chat's.
        const cache = event.data as T.ChatCache;
        queryClient.setQueryData(['chatCache', cache.session ? sessionRef(cache.project, cache.session) : `${cache.project}/${T.LeadName}`], cache);
        break;
      }
      case T.EventLeadSessions: {
        // A project's chat sessions were opened, renamed or deleted, or an
        // agent moved between them.
        const change = event.data as T.LeadSessionsChange;
        void queryClient.invalidateQueries({ queryKey: ['leadSessions', change.project] });
        void queryClient.invalidateQueries({ queryKey: ['projectChat', change.project], exact: true });
        void queryClient.invalidateQueries({ queryKey: ['fleet', change.project] });
        void queryClient.invalidateQueries({ queryKey: ['sessionOutput', change.project] });
        break;
      }
      case T.EventSessionsSettled: {
        // Sessions whose work is in closed into History by themselves: the
        // toast offers them back (SettledToasts).
        const settled = event.data as T.SessionsSettled;
        void queryClient.invalidateQueries({ queryKey: ['leadSessions', settled.project] });
        sessionsSettled(settled);
        break;
      }
      case T.EventLeadSessionStatus: {
        // Where each session stands moved: its tab, its sidebar row and the
        // badge read the list, which is the daemon's whole open list.
        const change = event.data as T.LeadSessionStatusChange;
        const next = change.sessions.map(untitledTopic);
        const key = ['leadSessions', change.project];
        const prev = pushedSessions.get(change.project) ?? queryClient.getQueryData<T.LeadSession[]>(key);
        pushedSessions.set(change.project, next);
        queryClient.setQueryData(key, next);
        for (const fn of sessionStatusListeners) fn(change.project, prev, next);
        break;
      }
      case T.EventAgentEvent: {
        // One of a project's agents reported something. It goes at the head of
        // that project's list, which the rail reads for when each last did.
        const agentEvent = event.data as T.AgentEvent;
        queryClient.setQueryData<T.AgentEvent[]>(['agentEvents', agentEvent.project], (events) =>
          events ? [agentEvent, ...events.filter((e) => e.id !== agentEvent.id)] : events,
        );
        // A finish puts the agent on "Ready to review", and what its reviews
        // find moves it there (ReviewItem.risk).
        if (agentEvent.kind === T.AgentFinished || agentEvent.kind === T.AgentReviewed || agentEvent.kind === T.AgentAdversarialReviewed) {
          reviewsMoved(queryClient, agentEvent.project);
        }
        break;
      }
      case T.EventHooks: {
        // A hook was made, changed or removed, or one of them ran.
        const change = event.data as T.ScheduleChange;
        void queryClient.invalidateQueries({ queryKey: ['hooks', change.project] });
        break;
      }
      case T.EventSchedule: {
        // A schedule was made, changed or removed, or one of them ran.
        const change = event.data as T.ScheduleChange;
        void queryClient.invalidateQueries({ queryKey: ['schedules', change.project] });
        void queryClient.invalidateQueries({ queryKey: ['scheduleRuns', change.project] });
        break;
      }
      case T.EventTodo: {
        // A todo was added, changed, moved, deleted or handed to an agent.
        const change = event.data as T.TodoChange;
        void queryClient.invalidateQueries({ queryKey: ['todos', change.project] });
        void queryClient.invalidateQueries({ queryKey: ['quotaPlan', change.project] });
        break;
      }
      case T.EventQuestion: {
        // A question was asked, escalated or answered: the avatars wave while
        // one waits on you, and the credential cards show what it came to.
        const question = event.data as T.Question;
        void queryClient.invalidateQueries({ queryKey: ['questions', question.project] });
        break;
      }
      case T.EventConnector: {
        // A connector was added, changed or removed, or a sign-in finished.
        // Every list it can be in is refetched: its project's, and each of
        // the project's agents', which carry the project's connectors too —
        // and for an AgentBox-wide one (project ''), every list.
        const connector = event.data as T.Connector;
        for (const key of ['connectors', 'pages']) {
          void queryClient.invalidateQueries({
            queryKey: [key],
            predicate: (query) => connector.project === '' || String(query.queryKey[1]).split('/')[0] === connector.project,
          });
        }
        break;
      }
      case T.EventSettings:
        // The daemon changed what Settings holds: the Claude model menu after
        // an update, or because another window added or hid a model.
        void queryClient.invalidateQueries({ queryKey: ['settings'] });
        // Turning Settings.chatReadMarker on or off forgets every position.
        void queryClient.invalidateQueries({ queryKey: ['chatRead'] });
        void queryClient.invalidateQueries({ queryKey: chatsUnreadKey });
        // A Claude organization's skills came after the list was answered.
        void queryClient.invalidateQueries({ queryKey: ['orgSkills'] });
        break;
      case T.EventTheme:
        // The desktop this machine runs changed its theme, or the setting
        // that decides whether to follow it did. The query holds it; the
        // hook on it (useHostTheme) is what restyles the window.
        queryClient.setQueryData(['theme'], event.data as T.Theme);
        break;
      case T.EventCustomization:
        // The user's customization changed — usually a chat's appearance
        // tool, at their asking. The hook on the query (useCustomization)
        // restyles the window, while the chat is still answering.
        queryClient.setQueryData(['customization'], event.data as T.CustomizationStatus);
        break;
      case T.EventProfiles:
        // An account profile or where projects' agents may run changed: here,
        // or a chat's profiles tool at the user's asking.
        for (const key of ['accountProfiles', 'places', 'projects', 'pools']) void queryClient.invalidateQueries({ queryKey: [key] });
        break;
      case T.EventSpeech:
        // A model's download moved on, or a speech setting changed.
        queryClient.setQueryData(['speech'], event.data as T.SpeechStatus);
        break;
      case T.EventUpdate:
        // The daily update check found something, or was turned on or off.
        queryClient.setQueryData(['update'], event.data as T.UpdateStatus);
        break;
      case T.EventUsage:
        queryClient.setQueryData(['usage'], event.data as T.Usage);
        break;
      case T.EventAgentResources: {
        // A live sample of an agent whose Resources view is open
        // (components/v2/AgentResources.tsx), onto the history it fetched.
        const { ref, point, pod } = event.data as T.AgentResourcesEvent;
        queryClient.setQueryData<T.AgentResourceHistory>(['agentResources', ref], (h) => (h ? { ...appendResourcePoint(h, point), ...(pod ? { pod } : {}) } : h));
        break;
      }
      case T.EventDisk:
        // The disk guard: a disk came near its floor, reached it or has room
        // again, or it paused or resumed an agent.
        queryClient.setQueryData(['disk'], event.data as T.DiskGuard);
        break;
      case T.EventRestartHold:
        // What waits for you after AgentBox stopped unexpectedly changed:
        // held as it started, or resumed (RestartHoldNotice).
        queryClient.setQueryData(['restartHold'], event.data as T.RestartHold);
        break;
      case T.EventLAN:
        // Phones: turned on or off, one paired or revoked (Settings → Places).
        // Other apps without a hub too: their local port and the tunnel
        // (Settings, Other apps).
        void queryClient.invalidateQueries({ queryKey: ['lan'] });
        void queryClient.invalidateQueries({ queryKey: ['mcp-apps'] });
        // Pairing another AgentBox needs the phone page's address.
        void queryClient.invalidateQueries({ queryKey: ['share'] });
        break;
      case T.EventConnect:
        // AgentBox Connect: signed in or out, its tunnel, a device waiting
        // for approval (Settings, Connect).
        void queryClient.invalidateQueries({ queryKey: ['connect'] });
        // And the account's computers, read again behind the list shown.
        void queryClient.invalidateQueries({ queryKey: ['connect-machines'] });
        void queryClient.invalidateQueries({ queryKey: ['connect-hubs'] });
        void queryClient.invalidateQueries({ queryKey: ['places'] });
        break;
      case T.EventShare:
        // Another AgentBox paired, unpaired or given projects (Settings,
        // Share), or one this one paired with came or went.
        void queryClient.invalidateQueries({ queryKey: ['share'] });
        break;
      case T.EventShareOutbox:
        // What waits for a shared project's owner to be back changed
        // (lib/outbox.ts): kept, sent, refused or taken back.
        applyOutbox(queryClient, (event.data as T.ShareQueued[] | null) ?? []);
        break;
      case T.EventHere:
        // Who is in a project, and what they have open (lib/here.ts).
        applyHere(event.data as T.ProjectHere);
        break;
      case T.EventShareActivity: {
        // A paired AgentBox did something here: its feed, and what it
        // spent, in Settings → Other AgentBoxes.
        const peer = (event.data as T.ShareActivityEvent).peer;
        void queryClient.invalidateQueries({ queryKey: ['shareActivity', peer] });
        void queryClient.invalidateQueries({ queryKey: ['share'] });
        break;
      }
      case T.EventProject: {
        void queryClient.invalidateQueries({ queryKey: ['projects'] });
        void queryClient.invalidateQueries({ queryKey: ['prSteering'] });
        // A project just added has its first chat session once this is
        // sent: a list read before that, empty or not found, is read again.
        const change = event.data as T.ProjectChange | undefined;
        if (change?.name && !change.removed) void queryClient.invalidateQueries({ queryKey: ['leadSessions', change.name] });
        // The project's notes change with it: the lead writes them too.
        void queryClient.invalidateQueries({ queryKey: ['notes'] });
        // So do its secrets: its lead shares and changes them, with the
        // user's approval (internal/daemon/secretshares.go).
        void queryClient.invalidateQueries({ queryKey: ['secrets'] });
        // A change with no project named is the list itself: a section made,
        // renamed or deleted, or the projects reordered (D79).
        void queryClient.invalidateQueries({ queryKey: ['sections'] });
        // And v2's sidebar's hidden projects.
        void queryClient.invalidateQueries({ queryKey: ['sidebarLayout'] });
        break;
      }
      case T.EventPulls: {
        // The daemon re-read GitHub behind an answer it had already given,
        // and something moved. Refetching here is what lets both views poll
        // slowly without going stale.
        // A re-read that found nothing new still says it ended, so the tab
        // stops showing "refreshing"; the fleet has nothing to redraw.
        const { project, unchanged, number } = event.data as T.PullsChange;
        if (number) {
          // Only this one's view, or its files: what was last read showed
          // meanwhile (LastRead).
          void queryClient.invalidateQueries({ queryKey: ['pull', project, number] });
          void queryClient.invalidateQueries({ queryKey: ['pullFiles', project, number] });
          void queryClient.invalidateQueries({ queryKey: ['pullDiff', project, number] });
          break;
        }
        void queryClient.invalidateQueries({ queryKey: ['projectPullRequests', project] });
        void queryClient.invalidateQueries({ queryKey: ['pulls', project] });
        void queryClient.invalidateQueries({ queryKey: ['sessionOutput', project] });
        if (!unchanged) {
          void queryClient.invalidateQueries({ queryKey: ['fleet', project] });
          // A past agent's shows its state too.
          void queryClient.invalidateQueries({ queryKey: pastAgentsKey });
          // A pull request fixed brings its agent back to "Ready to review".
          reviewsMoved(queryClient, project);
        }
        break;
      }
      case T.EventIssues:
        // A project's issues were read again behind the list shown.
        void queryClient.invalidateQueries({ queryKey: ['issues', (event.data as T.IssuesChange).project] });
        break;
      case T.EventRemoteAgents: {
        // One of the lead's agents on another machine moved, or its machine
        // went off or came back: the fleet carries them, and what the agents
        // of one that is off ask waits with them.
        const { project } = event.data as T.RemoteAgentsChange;
        void queryClient.invalidateQueries({ queryKey: ['fleet', project] });
        void queryClient.invalidateQueries({ queryKey: ['questions', project] });
        void queryClient.invalidateQueries({ queryKey: ['synced-agents', project] });
        void queryClient.invalidateQueries({ queryKey: ['awayAgent'] });
        break;
      }
      case T.EventGroup: {
        // A group of agents moved: made, one finished, a pick, a decision.
        const { id } = event.data as T.GroupChange;
        void queryClient.invalidateQueries({ queryKey: ['groups'] });
        void queryClient.invalidateQueries({ queryKey: ['group', id] });
        break;
      }
      case T.EventReview:
        // A verdict, from this window or another. The event names its project,
        // but for another computer's agents, which can be in any.
        reviewsMoved(queryClient, typeof event.data === 'string' ? event.data : undefined);
        void queryClient.invalidateQueries({ queryKey: ['reviewed'] });
        break;
      case T.EventAgent: {
        const change = event.data as T.AgentChange;
        const agents = queryClient.getQueryData<T.Agent[]>(['agents']);
        if (!change.removed && agents?.some((a) => a.ref === change.ref)) {
          queryClient.setQueryData<T.Agent[]>(
            ['agents'],
            agents.map((a) => (a.ref === change.ref ? { ...a, state: change.state, ip: change.ip ?? '', memory: change.memory, reclaimed: change.reclaimed, waitingForImage: change.waitingForImage, poolQueue: change.poolQueue, poolRunner: change.poolRunner, unreachable: change.unreachable, queuePosition: change.queuePosition, waiting: change.waiting, overlaps: change.overlaps } : a)),
          );
        } else {
          void queryClient.invalidateQueries({ queryKey: ['agents'] });
        }
        // An agent whose machine was removed is a past agent now.
        if (change.removed) {
          void queryClient.invalidateQueries({ queryKey: pastAgentsKey });
          void queryClient.invalidateQueries({ queryKey: workKey });
        }
        if (change.state !== 'running') {
          void queryClient.invalidateQueries({ queryKey: ['browser', change.ref] });
          void queryClient.invalidateQueries({ queryKey: ['android', change.ref] });
        }
        break;
      }
      case T.EventJob: {
        const job = event.data as T.Job;
        queryClient.setQueryData(['job', job.id], job);
        queryClient.setQueryData<T.Job[]>(['jobs'], (jobs) => upsert(jobs, job));
        if (job.status !== T.JobRunning) {
          for (const key of ['agents', 'projects', 'snapshots', 'base', 'diff', 'image', 'setup', 'browser']) {
            void queryClient.invalidateQueries({ queryKey: [key] });
          }
        }
        break;
      }
      case T.EventJobLog: {
        const { job, n, line } = event.data as T.JobLogLine;
        const lines = (logs.get(job) ?? []).slice();
        lines[n] = line;
        logs.set(job, lines);
        notify();
        break;
      }
      case T.EventMedia: {
        const item = event.data as T.MediaItem;
        queryClient.setQueryData<T.MediaItem[]>(['media', item.agent], (items) =>
          item.removed ? items?.filter((i) => i.id !== item.id) : upsert(items, item),
        );
        if (item.kind === 'recording') void queryClient.invalidateQueries({ queryKey: ['recording', item.agent] });
        for (const fn of mediaListeners) fn(item);
        applyMediaEvent(queryClient, item);
        break;
      }
      case T.EventNotification: {
        const n = event.data as T.Notification;
        if (n.kind === T.NotifyMedia) {
          // Only the Media views' unseen mark: no inbox item, no toast.
          if (n.media && !n.seen) {
            setMediaUnseen(queryClient, true, new Set([n.media.id]));
            void queryClient.invalidateQueries({ queryKey: ['mediaCounts'] });
          }
          break;
        }
        // The inbox is questions; a finish or failure of an agent you asked
        // for in a shared project is only a toast.
        if (!n.seen && n.kind === T.NotifyQuestion) queryClient.setQueryData<InfiniteData<T.NotificationPage, string>>(questionsKey, (data) => withQuestion(data, n));
        for (const fn of notificationListeners) fn(n);
        break;
      }
      case T.EventNotificationsSeen:
        // Another window, or the Media view, marked some seen.
        applySeen(queryClient, event.data as T.SeeNotificationsRequest);
        void queryClient.invalidateQueries({ queryKey: questionsKey });
        break;
      case T.EventSnap:
        // agentbox snap took one: the composer (SnapComposer) opens on it.
        void queryClient.invalidateQueries({ queryKey: ['snaps'] });
        break;
    }
  });

  // A window that has just opened saw none of the events a stream resumed
  // with is spared.
  let wasConnected = false;
  const setConnection = (state: ConnectionState) => {
    const reconnected = state.state === 'connected' && connection.state !== 'connected';
    connection = state;
    notify();
    if (reconnected) {
      if (state.resumed && wasConnected) {
        // Every event since it broke is on its way here: what is shown will
        // be right, but for what was asked for meanwhile and couldn't be had,
        // or is still being asked for over the link that broke, and for what
        // the daemon only follows while the app keeps asking (leasedKeys).
        void queryClient.invalidateQueries({
          predicate: ({ queryKey, state: q }) =>
            q.status === 'error' || q.fetchStatus !== 'idle' || q.fetchFailureCount > 0 || q.errorUpdatedAt > q.dataUpdatedAt || leasedKeys.has(String(queryKey[0])),
        });
      } else {
        // What was sent while the stream was away is only in what is read from
        // now on, and a restarted daemon numbers chat events from the start again.
        resetChatEvents();
        overview.forget();
        void queryClient.invalidateQueries();
      }
      loadHere();
    }
    wasConnected ||= state.state === 'connected';
  };
  window.agentbox.onConnection(setConnection);
  void window.agentbox.connection().then(setConnection);
}
