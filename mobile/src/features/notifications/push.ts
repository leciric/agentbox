// Push notifications, after t3code's apps/mobile/src/features/agent-awareness/
// (remoteRegistration.ts, notificationPermissions.ts,
// foregroundNotificationBehavior.ts, notificationResponseConsumer.ts).
//
// Once paired, the app asks for permission, gets the phone's Expo push token
// for the app's EAS project and registers it with the daemon (PUT /lan/push),
// beside which kinds this phone wants and its quiet hours, chosen in
// Settings. The daemon posts to Expo's push service itself
// (internal/daemon/phonepush.go): no hub, wherever the phone is. It registers
// again when the token changes, when permission is given in the phone's
// settings, and when the computer is reached after a failure (pushRules.ts). A
// tap opens what the notification is about, on the computer it is from; one
// about the screen already open isn't shown over it.
//
// The EAS project is app.json's extra.eas.projectId. A build without it, or an
// Android one without Firebase's file (app.config.js), can't get a token:
// Settings says so, keeps what is chosen, and its test notification is shown
// by the phone itself.
import { useEffect, useState, useSyncExternalStore } from 'react';
import { AppState, Platform } from 'react-native';
import Constants from 'expo-constants';
import { getCalendars } from 'expo-localization';
import * as Notifications from 'expo-notifications';
import { router, usePathname } from 'expo-router';
import { api } from '../../connection/api.ts';
import { activeKey, helloDeps, setActive, store } from '../../connection/computers.ts';
import { useSession } from '../../connection/session.ts';
import { t } from '../../lib/i18n.tsx';
import { preflight } from '../../shared/computers.ts';
import { subscribe } from '../../shared/i18n.ts';
import { statusLabels } from './progress.ts';
import { applyPush } from './projectProgress.ts';
import { opens, Registration, shownOver, tellOthers, type PushState, type PushStatus } from './pushRules.ts';

let state: PushState = { status: Platform.OS === 'web' ? 'unavailable' : 'pending' };
const listeners = new Set<() => void>();

function setState(next: PushState) {
  state = next;
  for (const fn of listeners) fn();
}

export function usePushStatus(): PushState {
  return useSyncExternalStore(
    (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    () => state,
  );
}

// easProjectId is the app's EAS project, or undefined when app.json has none.
export function easProjectId(): string | undefined {
  const extra = Constants.expoConfig?.extra as { eas?: { projectId?: unknown } } | undefined;
  const id = extra?.eas?.projectId ?? Constants.easConfig?.projectId;
  return typeof id === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id) ? id : undefined;
}

// timeZone is the phone's, which its quiet hours are read in.
export const timeZone = () => getCalendars()[0]?.timeZone ?? undefined;

// The screen open, which a notification about it isn't shown over.
let pathname = '';

if (Platform.OS !== 'web') {
  Notifications.setNotificationHandler({
    handleNotification: async (n) => {
      // What came of answering from a notification shows over its chat too
      // (answer.ts).
      const show = shownOver(n.request.content.data, store.list(), activeKey(), pathname);
      return { shouldShowBanner: show, shouldShowList: show, shouldPlaySound: show, shouldSetBadge: false };
    },
  });
}

// registration gets the phone's token and gives it to its computers. Asking
// may show the phone's own question, once.
const registration = new Registration(
  {
    channel: async () => {
      if (Platform.OS === 'android') await Notifications.setNotificationChannelAsync('default', { name: t('mobile.push.channel'), importance: Notifications.AndroidImportance.HIGH });
    },
    granted: async (ask) => {
      let perm = await Notifications.getPermissionsAsync();
      if (!perm.granted && perm.canAskAgain && ask) perm = await Notifications.requestPermissionsAsync();
      return perm.granted;
    },
    projectId: easProjectId,
    deviceToken: async () => {
      await stopping;
      return String((await Notifications.getDevicePushTokenAsync()).data);
    },
    expoToken: async (projectId, data) => (await Notifications.getExpoPushTokenAsync({ projectId, devicePushToken: { type: Platform.OS as 'android' | 'ios', data } })).data,
    register: async (token) => {
      const key = activeKey();
      const current = await api.push();
      // With the words of the line on where each project stands, in this
      // app's language, for the daemon to fill in (progress.ts).
      await api.setPush({ ...current, token, timeZone: timeZone() ?? current.timeZone, platform: Platform.OS, labels: statusLabels() });
      if (key && key === activeKey()) await given(key, token);
      void tellOthers(store.list().filter((c) => c.key !== key), token, (url, init) => fetch(url, init), async (c, r) => (await preflight(helloDeps, c, r)).result === 'ready')
        .then((told) => Promise.all(told.map((k) => given(k, token))))
        .catch(() => {});
    },
  },
  setState,
);

// given keeps which token a computer has for this phone, so that a new one is
// told to those that aren't open too.
async function given(key: string, token: string): Promise<void> {
  if (store.get(key) && store.get(key)?.extra?.pushToken !== token) await store.update(key, (c) => ({ ...c, extra: { ...c.extra, pushToken: token } }));
}

export async function registerPush(ask: boolean): Promise<void> {
  if (Platform.OS !== 'web') await registration.run(ask);
}

// When the last computer goes (unpaired, signed out), so does the phone's
// token, and what was shown: a computer that was off couldn't be told, and
// would go on sending. Pairing again gets a new one.
let stopping: Promise<unknown> = Promise.resolve();
if (Platform.OS !== 'web') {
  let had = false;
  store.subscribe(() => {
    const has = store.list().length > 0;
    if (had && !has) stopping = Promise.allSettled([Notifications.unregisterForNotificationsAsync(), Notifications.dismissAllNotificationsAsync()]);
    had = has;
  });
}

// showHere shows a notification from the phone itself: the test one, when
// it couldn't be pushed. Expo's web build has the browser's.
export async function showHere(test: { title: string; body: string; data: Record<string, string> }): Promise<void> {
  if (Platform.OS === 'web') {
    if (typeof Notification === 'undefined') return;
    if (Notification.permission !== 'granted' && (await Notification.requestPermission()) !== 'granted') return;
    new Notification(test.title, { body: test.body });
    return;
  }
  await Notifications.scheduleNotificationAsync({ content: { title: test.title, body: test.body, data: test.data }, trigger: Platform.OS === 'android' ? { channelId: 'default' } : null });
}

// openedByNotification says a notification's tap opened a screen since the
// app started: that one is what the user wants, not the chat they left.
let opened = false;
export const openedByNotification = (): boolean => opened;

function useNativePush(): PushStatus {
  const path = usePathname();
  const session = useSession();
  useEffect(() => {
    pathname = path;
  }, [path]);
  // A QR code's pairing and a Connect session are two phones to the computer:
  // when the route changes from one's to the other's, the token goes along, as
  // what Settings changes is that phone's.
  const phone = session?.phone.id;
  useEffect(() => {
    void registerPush(true);
  }, [phone]);
  // It failed for want of the computer, say, which now answers.
  const route = session?.route?.url;
  useEffect(() => {
    if (route && state.status === 'failed') void registerPush(false);
  }, [route]);
  useEffect(() => {
    // The token changes now and then (a restore, an update): register again.
    const sub = Notifications.addPushTokenListener((token) => void registration.rolled(String(token.data)));
    // The line's words change with the language.
    const unsubscribe = subscribe(() => void registerPush(false));
    // A push about a project updates its progress (Android).
    const received = Notifications.addNotificationReceivedListener((n) => applyPush(n.request.content.data));
    // Back from the phone's settings, where notifications go on and off.
    const back = AppState.addEventListener('change', (next) => {
      if (next !== 'active') return;
      if (state.status !== 'registered') void registerPush(false);
      else void Notifications.getPermissionsAsync().then((p) => !p.granted && setState({ status: 'denied' }), () => {});
    });
    return () => {
      sub.remove();
      unsubscribe();
      received.remove();
      back.remove();
    };
  }, []);
  return usePushStatus().status;
}

// usePushRegistration registers this phone for pushes once paired. Expo's web
// build gets none.
export const usePushRegistration: () => PushStatus = Platform.OS === 'web' ? () => 'unavailable' : useNativePush;

// useNativeTaps opens what a tapped notification is about, including the one
// that started the app, on the computer it is from: that one is opened first,
// also when none is.
function useNativeTaps(): void {
  const response = Notifications.useLastNotificationResponse();
  const session = useSession();
  const [to, setTo] = useState<{ computer: string; target: string }>();
  useEffect(() => {
    // Until the computers are read, none is known.
    if (session === undefined || !response || response.actionIdentifier !== Notifications.DEFAULT_ACTION_IDENTIFIER) return;
    const next = opens(response.notification.request.content.data, store.list(), activeKey());
    Notifications.clearLastNotificationResponse();
    if (!next) return;
    opened = true;
    setTo(next);
    if (next.computer !== activeKey()) void setActive(next.computer).catch(() => setTo(undefined));
  }, [response, session]);
  const here = session?.key;
  useEffect(() => {
    if (!to || to.computer !== here) return;
    setTo(undefined);
    router.push(to.target as never);
  }, [to, here]);
}

export const useNotificationTaps: () => void = Platform.OS === 'web' ? () => {} : useNativeTaps;
