// The connection's notice: the phone lost AgentBox and is getting it back.
// It takes the place of a line of the screen's header (parts.tsx's
// ScreenHeader, the first screen's title), so it covers no control and moves
// nothing; tapped there, it tries again now. A drop that heals within a few
// seconds isn't shown (connection/noticeRules.ts): everything on screen stays
// as it was meanwhile. After one that was, getting back says so for a moment.
import { useEffect, useSyncExternalStore } from 'react';
import { Wifi, WifiOff } from './lucide.tsx';
import { AppState, StyleSheet, Text, View } from 'react-native';
import { useConnection } from '../connection/events.ts';
import { calm, heard, nextLook, noticeOf, woke, type Notice, type NoticeState } from '../connection/noticeRules.ts';
import { useSession } from '../connection/session.ts';
import { useT } from '../lib/i18n.tsx';
import { colors } from './theme.ts';

// One for the app: a screen opened during a drop shows it as the one under
// it does, not from its own beginning.
let state: NoticeState = calm;
let notice: Notice = 'none';
let timer: ReturnType<typeof setTimeout> | undefined;
const listeners = new Set<() => void>();

function look(next: NoticeState = state) {
  state = next;
  const now = Date.now();
  const wait = nextLook(state, now);
  clearTimeout(timer);
  timer = wait === undefined ? undefined : setTimeout(look, wait + 20);
  const was = notice;
  notice = noticeOf(state, now);
  if (notice !== was) for (const fn of listeners) fn();
}

// ConnectionWatch keeps the notice while a computer is open. It draws nothing.
export function ConnectionWatch(): null {
  const connected = useConnection() === 'connected';
  useEffect(() => look(heard(state, connected, Date.now())), [connected]);
  useEffect(() => {
    const sub = AppState.addEventListener('change', (next) => {
      if (next === 'active') look(woke(state, Date.now()));
    });
    return () => {
      sub.remove();
      look(calm);
    };
  }, []);
  return null;
}

const subscribe = (fn: () => void) => {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
};

export const useNotice = (): Notice => useSyncExternalStore(subscribe, () => notice, () => notice);

// useNoticeText is what the notice says, for the control it is shown in.
export function useNoticeText(): string {
  const t = useT();
  const route = useSession()?.route;
  const now = useNotice();
  if (now === 'none') return '';
  if (now === 'lost') return t('web.phone.reconnecting');
  return route ? `${t('web.phone.backOnline')} · ${t(`computers.route.${route.kind}`)}` : t('web.phone.backOnline');
}

// NoticeLine is the notice as a header's line.
export function NoticeLine({ size = 11.5 }: { size?: number }) {
  const t = useT();
  const text = useNoticeText();
  const lost = useNotice() === 'lost';
  const color = lost ? colors.amber : colors.emerald;
  const Icon = lost ? WifiOff : Wifi;
  return (
    <View style={styles.line} accessibilityLiveRegion="polite" testID="connection-notice">
      <Icon size={size + 1.5} color={color} />
      <Text style={[styles.text, { color, fontSize: size }]} numberOfLines={1}>
        {text}
      </Text>
      {lost && <Text style={[styles.text, styles.retry, { fontSize: size }]}>{t('web.phone.retryNow')}</Text>}
    </View>
  );
}

const styles = StyleSheet.create({
  line: { flexDirection: 'row', alignItems: 'center', gap: 6, minWidth: 0 },
  text: { flexShrink: 1, fontWeight: '500' },
  retry: { flexShrink: 0, color: colors.primary, textDecorationLine: 'underline' },
});
