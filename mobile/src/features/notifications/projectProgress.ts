// Android's progress notification of each project (progress.ts says what it
// shows), posted by modules/project-progress. Each push about a project
// updates it: in the app, and in the background through expo-notifications'
// task, which Android runs for every push while the app is alive. A push
// that arrives while the app was swiped away shows as usual but can't update
// it (only data-only pushes start the app's JavaScript then): it is updated
// by the next one, put right when the home opens (settleProgress), and goes
// by itself two hours after its last update.
//
// The task is defined here, in a module index.ts loads before the app, as
// expo-task-manager needs it to be.
import { Platform } from 'react-native';
import * as Notifications from 'expo-notifications';
import * as TaskManager from 'expo-task-manager';
import { ProjectProgress } from '../../../modules/project-progress/index.ts';
import { t } from '../../shared/i18n.ts';
import { active, progressContent, progressURL, projectUpdate, type ProjectUpdate } from './progress.ts';

const TASK = 'agentbox-project-progress';

const summaryFor = (count: number) => t('mobile.progress.summary', { count });

function show(u: ProjectUpdate) {
  if (!ProjectProgress) return;
  if (!active(u.status)) return clear(u.project);
  const count = new Set([...ProjectProgress.shown(), u.project]).size;
  ProjectProgress.show({
    tag: u.project,
    ...progressContent(u),
    url: progressURL(u.project),
    channelName: t('mobile.progress.channel'),
    channelDescription: t('mobile.progress.channelDescription'),
    summary: summaryFor(count),
  });
}

function clear(project: string) {
  if (!ProjectProgress) return;
  const shown = ProjectProgress.shown();
  if (!shown.includes(project)) return;
  ProjectProgress.clear(project, summaryFor(shown.length - 1));
}

// applyPush updates the progress of the project a push is about.
export function applyPush(data: Record<string, unknown> | undefined): void {
  try {
    const u = projectUpdate(data);
    if (u) show(u);
  } catch (err) {
    console.warn('[progress]', err);
  }
}

// settleProgress clears the progress of every project the home shows with
// nothing going on: a push that would have said so may not have come.
export function settleProgress(activeProjects: string[]): void {
  if (!ProjectProgress) return;
  for (const project of ProjectProgress.shown()) if (!activeProjects.includes(project)) clear(project);
}

if (Platform.OS === 'android' && ProjectProgress) {
  TaskManager.defineTask<Notifications.NotificationTaskPayload>(TASK, async ({ data }) => {
    if (!data || 'actionIdentifier' in data) return;
    const raw = data.data?.dataString;
    if (typeof raw !== 'string') return;
    try {
      applyPush(JSON.parse(raw) as Record<string, unknown>);
    } catch {
      // not ours
    }
  });
  Notifications.registerTaskAsync(TASK).catch((err: unknown) => console.warn('[progress] registering the task:', err));
}
