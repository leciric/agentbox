// Where a project stands, as its push notifications carry it
// (internal/daemon/phonestatus.go), and the Android progress notification
// made from it: kept out of push.ts, which needs the phone's native
// modules, so Node's test runner can read it.
//
// Every push about a project carries its counts ("status", the ones the
// home shows), its name and the line the daemon wrote from this phone's
// words. While something goes on in the project (an agent working, or
// waiting on you) Android shows one quiet notification for it with a
// progress bar, updated by each push; once nothing does, it goes. iOS has
// none: a Live Activity would need APNs pushes Expo's service doesn't send
// (see the pull request that added this).
import type * as T from '../../shared/api.ts';
import { rawMessage, t, type MessageKey } from '../../shared/i18n.ts';

// The words of the status line, by the daemon's key (api.PushStatusLabels).
export const statusLabelKeys = ['needYou', 'checksRed', 'toReview', 'working', 'failed', 'finished', 'todos'] as const;

// statusLabels are this phone's words for the line, as its catalog writes
// them, for the daemon to fill in.
export function statusLabels(): Record<string, string> {
  return Object.fromEntries(statusLabelKeys.map((k) => [k, rawMessage(`mobile.pushStatus.${k}` as MessageKey)]));
}

export interface ProjectUpdate {
  project: string;
  title: string;
  line: string;
  status: T.PushStatus;
}

// projectUpdate reads a push's data; undefined for one with no status (an
// older daemon, the test notification, a project it doesn't know).
export function projectUpdate(data: Record<string, unknown> | undefined): ProjectUpdate | undefined {
  const ref = typeof data?.ref === 'string' ? data.ref : '';
  const project = ref.split('/')[0];
  if (!project || typeof data?.status !== 'string') return undefined;
  let status: unknown;
  try {
    status = JSON.parse(data.status);
  } catch {
    return undefined;
  }
  if (!status || typeof status !== 'object' || Array.isArray(status)) return undefined;
  const counts: T.PushStatus = {};
  for (const [k, v] of Object.entries(status)) if (typeof v === 'number' && Number.isFinite(v) && v >= 0) (counts as Record<string, number>)[k] = Math.floor(v);
  return {
    project,
    title: typeof data.projectTitle === 'string' && data.projectTitle ? data.projectTitle : project,
    line: typeof data.line === 'string' ? data.line : '',
    status: counts,
  };
}

// active says something goes on in the project: an agent working, or one
// waiting on you.
export const active = (s: T.PushStatus) => (s.working ?? 0) + (s.needYou ?? 0) > 0;

// progressOf is how far the project is: its todos when it keeps them and
// some are open, else its agents done of those at work.
export function progressOf(s: T.PushStatus): { done: number; total: number; unit: 'todos' | 'agents' } {
  const todos = s.todosTotal ?? 0;
  if (todos > 0 && (s.todosDone ?? 0) < todos) return { done: s.todosDone ?? 0, total: todos, unit: 'todos' };
  const done = (s.finished ?? 0) + (s.failed ?? 0);
  return { done, total: done + (s.working ?? 0) + (s.needYou ?? 0), unit: 'agents' };
}

// progressContent is what the project's progress notification says: its
// name, the line, and how far along it is beside the app's name.
export function progressContent(u: ProjectUpdate): { title: string; text: string; subText: string; done: number; total: number } {
  const p = progressOf(u.status);
  return {
    title: u.title,
    text: u.line,
    subText: p.total > 0 ? t(p.unit === 'todos' ? 'mobile.progress.todos' : 'mobile.progress.agents', { done: p.done, total: p.total }) : '',
    done: p.done,
    total: p.total,
  };
}

// progressURL opens the project's chat, where the lead says how it goes.
export const progressURL = (project: string) => `agentbox://chat/${encodeURIComponent(project)}`;
