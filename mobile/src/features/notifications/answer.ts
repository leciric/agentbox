// Answering a question or a permission request from its notification,
// without opening the app (internal/daemon/phonepushanswer.go says what the
// push carries; answerRules.ts is the logic).
//
// The app registers two notification categories, whose buttons don't bring
// it to the foreground: Reply, which takes text, for a question; Allow and
// Deny for a permission request. Both ask for the phone to be unlocked on an
// iPhone, so nobody answers from a locked screen. A button pressed while the
// app isn't open reaches it:
//   - on Android, as the background notification task (expo-task-manager),
//     which starts the app's JavaScript without its screens;
//   - on an iPhone, as a notification response, iOS starting the app in the
//     background to take it.
// Either way the answer goes to the computer the push came from, on the
// pairing it names, over that computer's routes in turn, and the
// notification is replaced by what came of it: answered, answered already
// (on the computer, or by an earlier tap), or not sent, which plays a sound
// and opens the agent's chat when tapped.
//
// This module is imported by the app's entry (index.ts), before the router,
// as the task must be defined before the app's JavaScript finishes loading.
import { Platform } from 'react-native';
import * as Notifications from 'expo-notifications';
import * as TaskManager from 'expo-task-manager';
import { helloDeps, store } from '../../connection/computers.ts';
import { preflight } from '../../shared/computers.ts';
import { language, subscribe, t } from '../../shared/i18n.ts';
import { speakPhoneLanguage } from '../../lib/i18n.tsx';
import {
  afterAnswer,
  allowAction,
  answerOf,
  dataOf,
  denyAction,
  Once,
  permissionCategory,
  questionCategory,
  replyAction,
  sendAnswer,
  targetsFor,
  type Answer,
  type Outcome,
  type Target,
} from './answerRules.ts';

const task = 'agentbox-notification-answer';
const once = new Once();

// registerCategories (re)registers the buttons, in the app's language now.
export async function registerCategories(): Promise<void> {
  const background = { opensAppToForeground: false, isAuthenticationRequired: true };
  await Notifications.setNotificationCategoryAsync(questionCategory, [
    {
      identifier: replyAction,
      buttonTitle: t('mobile.push.answer.reply'),
      textInput: { submitButtonTitle: t('mobile.push.answer.send'), placeholder: t('mobile.push.answer.placeholder') },
      options: background,
    },
  ]);
  await Notifications.setNotificationCategoryAsync(permissionCategory, [
    { identifier: allowAction, buttonTitle: t('mobile.push.answer.allow'), options: background },
    { identifier: denyAction, buttonTitle: t('mobile.push.answer.deny'), options: { ...background, isDestructive: true } },
  ]);
}

function outcomeBody(a: Answer, outcome: Outcome): string {
  if (outcome === 'already') return t('mobile.push.answer.already');
  if (outcome === 'failed') return t('mobile.push.answer.failed');
  if (a.choice === 'reply') return t('mobile.push.answer.replied', { text: a.text ?? '' });
  return a.choice === 'allow' ? t('mobile.push.answer.allowed') : t('mobile.push.answer.denied');
}

// handle sends the answer a button gives, once, and replaces the
// notification with what came of it.
export async function handle(response: Notifications.NotificationResponse): Promise<void> {
  const n = response.notification;
  const data = dataOf(n?.request?.content?.data);
  const a = answerOf(data, response.actionIdentifier, response.userText);
  if (!a || !once.first(`${n.request.identifier}/${response.actionIdentifier}`)) return;
  if (!store.list().length) await store.load().catch(() => {});
  const proven = async (t: Target) => (await preflight(helloDeps, t.computer, t.route)).result === 'ready';
  const { outcome } = await sendAnswer(a, targetsFor(store.list(), a.phone), (url, init) => fetch(url, init), proven);
  const id = n.request.identifier;
  await Notifications.dismissNotificationAsync(id).catch(() => {});
  await Notifications.scheduleNotificationAsync({
    identifier: id,
    content: {
      title: n.request.content.title ?? 'AgentBox',
      body: outcomeBody(a, outcome),
      data: afterAnswer(data),
      // Only a failure asks to be looked at.
      sound: outcome === 'failed',
    },
    trigger: Platform.OS === 'android' ? { channelId: 'default' } : null,
  }).catch(() => {});
}

if (Platform.OS !== 'web') {
  speakPhoneLanguage();
  void registerCategories().catch(() => {});
  let lang = language();
  subscribe(() => {
    if (language() === lang) return;
    lang = language();
    void registerCategories().catch(() => {});
  });

  TaskManager.defineTask<Notifications.NotificationTaskPayload>(task, async ({ data }) => {
    if (data && 'actionIdentifier' in data) await handle(data);
    return Notifications.BackgroundNotificationTaskResult.NoData;
  });
  void Notifications.registerTaskAsync(task).catch(() => {});
  // In the foreground on either, and on an iPhone in the background.
  Notifications.addNotificationResponseReceivedListener((r) => void handle(r));
  // An iPhone that started the app for the button sent it before this
  // listener was there: it is the last response.
  const last = Notifications.getLastNotificationResponse();
  if (last && last.actionIdentifier !== Notifications.DEFAULT_ACTION_IDENTIFIER) {
    Notifications.clearLastNotificationResponse();
    void handle(last);
  }
}
