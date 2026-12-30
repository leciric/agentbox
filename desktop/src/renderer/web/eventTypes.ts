// The daemon's events the page in a browser follows (bridge.ts). An
// EventSource gives only the types it is asked for, so one that keeps
// something on screen current (lib/events.ts) has to be named here.
import * as T from '../../shared/api.ts';

export const eventTypes: readonly string[] = [
  T.EventJob, T.EventJobLog, T.EventAgent, T.EventUsage, T.EventProject, T.EventMedia, T.EventPulls, T.EventIssues, T.EventTheme, T.EventUpdate, T.EventLAN,
  T.EventChat, T.EventChatCache, T.EventChatRead, T.EventSettings, T.EventLeadSessions, T.EventQuestion, T.EventAgentEvent, T.EventTodo, T.EventSchedule,
  // The bell and its list, and what waits for Resume all after a crash.
  T.EventNotification, T.EventNotificationsSeen, T.EventRestartHold,
];
