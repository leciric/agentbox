// The daemon's events, live: its server-sent stream at /api/v1/events, the
// one the web phone app follows (desktop/src/renderer/web/bridge.ts), read
// with react-native-sse since React Native has no EventSource, and with the
// token in a header, which a browser's EventSource can't send.
//
// It is followed again from scratch when it can't be trusted: when it fails,
// never opens, goes silent, the app comes back to the foreground or the
// network comes back (reconnect.ts says when), always over the route the
// computer's connection supervisor picked, and again when it picks another. Each time it opens again
// everything is read again, so nothing sent meanwhile is lost. t3code's
// equivalents are packages/client-runtime's session state and
// apps/mobile/src/connection/app-state-wakeups.ts.
import { notifyManager, type QueryClient } from '@tanstack/react-query';
import { useSyncExternalStore } from 'react';
import * as Network from 'expo-network';
import { AppState } from 'react-native';
import EventSource from 'react-native-sse';
import * as T from '../shared/api.ts';
import { sourceKey } from '../features/changes/diff.ts';
import { applyHere, hereKey } from '../features/people/here.ts';
import { applyChatEvents, reread, resetChatEvents, type ChatEvent } from '../features/threads/thread.ts';
import { confirmOpenChats, readOpenChats } from '../features/threads/useThread.ts';
import * as P from './parse.ts';
import { reconnector, type Reconnector } from './reconnect.ts';
import type { ConnectionState } from '../shared/computers.ts';
import { abandon } from './api.ts';
import { refreshPhone, session, supervisor } from './session.ts';

export type Connection = 'connecting' | 'connected' | 'disconnected';

const types = [T.EventAgent, T.EventProject, T.EventChat, T.EventLeadSessions, T.EventLeadSessionStatus, T.EventQuestion, T.EventPulls, T.EventReview, T.EventAgentEvent, T.EventMedia, T.EventHere, T.EventLAN, T.EventTodo, T.EventSchedule, T.EventJob, 'ping'] as const;
type Type = (typeof types)[number];

let state: Connection = 'connecting';
const listeners = new Set<() => void>();
function setState(next: Connection) {
  if (next === state) return;
  state = next;
  for (const fn of listeners) fn();
}

// When the stream last opened (ms): what was sent before is only in what is
// read since.
let openedAt = 0;
export const streamOpenedAt = (): number => openedAt;

export function useConnection(): Connection {
  return useSyncExternalStore(
    (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    () => state,
    () => state,
  );
}

let source: EventSource<Type> | undefined;
let client: QueryClient | undefined;
let again: Reconnector | undefined;

// scoped is a query's key for the project an event is about, or for every
// project when it doesn't say which.
function scoped(query: string, data: unknown): string[] {
  const project = (data as { project?: unknown } | null)?.project;
  return typeof project === 'string' && project ? [query, project] : [query];
}

// Chat events are applied a few times a second, all those that came at once
// (applyChatEvents): a turn streams its answer a few words an event, and each
// one, applied as it came, drew the chat and the list under it again, every
// row of them, on the JS thread the scrolling waits on.
const chatBatchMs = 120;
let chatQueue: ChatEvent[] = [];
let chatTimer: ReturnType<typeof setTimeout> | undefined;

function queueChatEvent(queryClient: QueryClient, ev: ChatEvent) {
  chatQueue.push(ev);
  chatTimer ??= setTimeout(() => {
    const events = chatQueue;
    chatQueue = [];
    chatTimer = undefined;
    notifyManager.batch(() => applyChatEvents(queryClient, events));
  }, chatBatchMs);
}

// Lists an event says to read again, read once for all the events that came
// together: a stream that opens starts with one for each agent, and each one
// read the whole list again while the phone had none.
const soonMs = 300;
const soon = new Set<string>();
let soonTimer: ReturnType<typeof setTimeout> | undefined;
function readSoon(queryClient: QueryClient, key: string) {
  soon.add(key);
  soonTimer ??= setTimeout(() => {
    const keys = [...soon];
    soon.clear();
    soonTimer = undefined;
    for (const k of keys) void queryClient.invalidateQueries({ queryKey: [k] });
  }, soonMs);
}

// apply is what an event does to the queries the screens read. What it puts
// in them is made safe first (parse.ts), as the API's answers are.
export function apply(queryClient: QueryClient, type: string, data: unknown): void {
  switch (type) {
    case T.EventChat: {
      const ev = P.chatEvent(data);
      if (ev) queueChatEvent(queryClient, ev);
      break;
    }
    case T.EventAgent: {
      const change = P.agentChange(data);
      if (!change) break;
      const agents = queryClient.getQueryData<T.Agent[]>(['agents']);
      if (!change.removed && agents?.some((a) => a.ref === change.ref)) {
        queryClient.setQueryData<T.Agent[]>(['agents'], agents.map((a) => (a.ref === change.ref ? { ...a, state: change.state, queuePosition: change.queuePosition, waiting: change.waiting } : a)));
      } else readSoon(queryClient, 'agents');
      break;
    }
    case T.EventProject:
      readSoon(queryClient, 'projects');
      // The sidebar's folders and hidden projects say so with it too.
      readSoon(queryClient, 'sections');
      readSoon(queryClient, 'sidebarLayout');
      break;
    case T.EventLeadSessions:
    case T.EventSessionsSettled:
      void queryClient.invalidateQueries({ queryKey: scoped('leadSessions', data) });
      void queryClient.invalidateQueries({ queryKey: scoped('leadSessionGroups', data) });
      void queryClient.invalidateQueries({ queryKey: scoped('closedLeadSessions', data) });
      void queryClient.invalidateQueries({ queryKey: scoped('sessionOutput', data) });
      break;
    case T.EventLeadSessionStatus: {
      // Where each of a project's sessions stands, the whole open list.
      const change = P.leadSessionStatus(data);
      if (change) queryClient.setQueryData(['leadSessions', change.project], change.sessions);
      break;
    }
    case T.EventQuestion:
      void queryClient.invalidateQueries({ queryKey: scoped('questions', data) });
      break;
    case T.EventPulls: {
      const { project, number } = (data ?? {}) as Partial<T.PullsChange>;
      if (project && number) {
        // Only this one, or its files: what was last read showed meanwhile.
        void queryClient.invalidateQueries({ queryKey: ['pull', project, number] });
        void queryClient.invalidateQueries({ queryKey: ['changes', sourceKey({ project, pr: number })] });
        break;
      }
      void queryClient.invalidateQueries({ queryKey: scoped('pulls', data) });
      void queryClient.invalidateQueries({ queryKey: scoped('sessionOutput', data) });
      void queryClient.invalidateQueries({ queryKey: ['review'] });
      break;
    }
    case T.EventReview:
      // A merge when green set, taken back or given up is on the project's
      // pull requests too.
      void queryClient.invalidateQueries({ queryKey: ['review'] });
      void queryClient.invalidateQueries({ queryKey: ['pulls'] });
      break;
    case T.EventAgentEvent:
      void queryClient.invalidateQueries({ queryKey: ['review'] });
      break;
    case T.EventTodo:
      void queryClient.invalidateQueries({ queryKey: scoped('todos', data) });
      void queryClient.invalidateQueries({ queryKey: ['todoCounts'] });
      break;
    case T.EventSchedule:
      // One was added, changed, deleted or ran.
      void queryClient.invalidateQueries({ queryKey: scoped('schedules', data) });
      void queryClient.invalidateQueries({ queryKey: scoped('scheduleRuns', data) });
      break;
    case T.EventJob: {
      // How the making of an agent goes (shared/jobs.ts): a phone may not read a job.
      const job = P.job(data);
      if (job) queryClient.setQueryData(['job', job.id], job);
      break;
    }
    case T.EventMedia:
      void queryClient.invalidateQueries({ queryKey: ['media'] });
      void queryClient.invalidateQueries({ queryKey: ['mediaPages'] });
      void queryClient.invalidateQueries({ queryKey: ['mediaCounts'] });
      break;
    case T.EventHere: {
      // Who is in one project now: its people replace what was held.
      const ph = P.hereEvent(data);
      if (ph) queryClient.setQueryData<T.ProjectHere[]>(hereKey, (held) => applyHere(held, ph));
      break;
    }
  }
}

// forgetQueued drops what waits to be applied: it is one computer's, and
// another's queries may be next.
function forgetQueued() {
  clearTimeout(soonTimer);
  soonTimer = undefined;
  soon.clear();
  clearTimeout(chatTimer);
  chatTimer = undefined;
  chatQueue = [];
}

function close() {
  source?.removeAllEventListeners();
  source?.close();
  source = undefined;
}

// followed is the route the stream was last followed over.
let followed: string | undefined;
// opened says a stream opened since the app connected (reread).
let opened = false;

function follow() {
  close();
  const s = session();
  if (!s || !client) return;
  const queryClient = client;
  if (state !== 'disconnected') setState('connecting');
  followed = s.origin;
  // lean: chat items without their outputs (chat.Lean); slim: a session's
  // options and commands only when they change (sessionSlimmer).
  const es = new EventSource<Type>(`${s.origin}/api/v1/events?ping=1&lean=1&slim=1`, {
    headers: { Authorization: `Bearer ${s.token}` },
    // Never ends a long-lived stream on its own; followed again by us.
    pollingInterval: 0,
    // The library waits half a second before it connects otherwise.
    timeoutBeforeConnection: 0,
  });
  source = es;
  // The chat on screen first, beside the stream rather than after it opened:
  // a round trip less until it is up to date.
  const since = Date.now();
  readOpenChats(queryClient);
  es.addEventListener('open', () => {
    again?.opened();
    openedAt = Date.now();
    setState('connected');
    // What was sent while it was away: read it again.
    void queryClient.invalidateQueries({ predicate: reread(!opened, Date.now(), since) });
    void confirmOpenChats(queryClient);
    opened = true;
  });
  es.addEventListener('error', () => {
    if (source !== es) return;
    close();
    setState('disconnected');
    // Unpaired on the computer (401) too: connecting again asks the computer
    // itself, and only its word forgets the pairing (session.ts's refused).
    again?.failed();
  });
  for (const type of types) {
    es.addEventListener(type, (ev) => {
      again?.heard();
      if (type === 'ping' || !('data' in ev) || !ev.data) return;
      // The computer's addresses may have changed: learn them again.
      if (type === T.EventLAN) void refreshPhone();
      try {
        // The stream's data is a T.Event: its type, time and data.
        apply(queryClient, type, (JSON.parse(ev.data) as T.Event).data);
      } catch {
        // not an event we understand
      }
    });
  }
}

// ended says the stream finished without an error, as when the daemon
// restarts: react-native-sse then only stops (pollingInterval 0), with no
// event, and the stream would look connected until it went silent.
const ended = () => (source as unknown as { _xhr?: XMLHttpRequest } | undefined)?._xhr?.readyState === XMLHttpRequest.DONE;

let unwatch: (() => void) | undefined;

// connect follows the open computer's events into queryClient, from now on,
// over the route its supervisor picks: each time it connects, or switches to
// a better route, the stream is followed again there.
export function connect(queryClient: QueryClient): () => void {
  const sup = supervisor();
  if (!sup) return () => {};
  client = queryClient;
  opened = false;
  resetChatEvents();
  again?.stopped();
  again = reconnector({
    link: {
      wakeup: (reason) => sup.wakeup(reason),
      offline: () => sup.offline(),
      transportFailed: (error) => sup.transportFailed(error),
      linked: () => sup.route !== undefined,
    },
    follow,
    drop: () => {
      close();
      setState('disconnected');
    },
    connected: () => state === 'connected',
    ended,
    appState: AppState,
    network: (fn) => {
      networkListener?.remove();
      networkListener = Network.addNetworkStateListener(({ isConnected, type }) => fn({ online: isConnected !== false, kind: type }));
    },
  });
  const r = again;
  r.started();
  const onState = (st: ConnectionState) => {
    if (st.phase === 'connected') {
      // Connected again, or moved to another route: follow there.
      if (st.route.url !== followed || !source) r.follow();
      return;
    }
    // What was asked over the connection that went is asked again over the
    // next, rather than waited for.
    abandon();
    if (st.phase === 'connecting') {
      if (!source) setState('connecting');
      return;
    }
    close();
    setState('disconnected');
  };
  unwatch?.();
  unwatch = sup.subscribe(onState);
  sup.start();
  onState(sup.current);
  return stop;
}

let networkListener: { remove: () => void } | undefined;

function stop() {
  forgetQueued();
  unwatch?.();
  unwatch = undefined;
  networkListener?.remove();
  networkListener = undefined;
  again?.stopped();
  again = undefined;
  close();
  followed = undefined;
  client = undefined;
}

// reconnectNow looks again at once (the bar's "Retry now").
export function reconnectNow(): void {
  again?.now();
}
