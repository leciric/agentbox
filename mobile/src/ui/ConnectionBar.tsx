// ConnectionBar says the phone lost AgentBox and is getting it back: a small
// label over the screen, below its header, that moves nothing on it. A drop
// that heals within a few seconds isn't shown (connection/noticeRules.ts):
// everything on screen stays as it was meanwhile. After one that was, getting
// back says so for a moment.
import { useEffect, useReducer, useState } from 'react';
import { Wifi, WifiOff } from './lucide.tsx';
import { AppState, Pressable, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { reconnectNow, useConnection } from '../connection/events.ts';
import { calm, heard, nextLook, noticeOf, woke } from '../connection/noticeRules.ts';
import { useSession } from '../connection/session.ts';
import { useT } from '../lib/i18n.tsx';
import { colors } from './theme.ts';

export function ConnectionBar() {
  const t = useT();
  const connected = useConnection() === 'connected';
  const route = useSession()?.route;
  const insets = useSafeAreaInsets();
  const [state, setState] = useState(calm);
  const [, look] = useReducer((n: number) => n + 1, 0);
  const now = Date.now();
  const notice = noticeOf(state, now);
  useEffect(() => setState((s) => heard(s, connected, Date.now())), [connected]);
  useEffect(() => {
    const sub = AppState.addEventListener('change', (next) => {
      if (next === 'active') setState((s) => woke(s, Date.now()));
    });
    return () => sub.remove();
  }, []);
  useEffect(() => {
    const wait = nextLook(state, Date.now());
    if (wait === undefined) return;
    const timer = setTimeout(look, wait + 20);
    return () => clearTimeout(timer);
  }, [state]);
  if (notice === 'none') return null;
  const lost = notice === 'lost';
  const color = lost ? colors.amber : colors.emerald;
  const Icon = lost ? WifiOff : Wifi;
  const text = lost ? t('web.phone.reconnecting') : route ? `${t('web.phone.backOnline')} · ${t(`computers.route.${route.kind}`)}` : t('web.phone.backOnline');
  return (
    <View pointerEvents="box-none" style={[styles.place, { top: insets.top + headerHeight }]}>
      <Pressable onPress={lost ? reconnectNow : undefined} accessibilityRole={lost ? 'button' : 'alert'} accessibilityLabel={lost ? `${text} ${t('web.phone.retryNow')}` : text} accessibilityLiveRegion="polite" hitSlop={10} style={styles.pill} testID="connection-notice">
        <Icon size={13} color={color} />
        <Text style={[styles.text, { color }]} numberOfLines={1}>
          {text}
        </Text>
        {lost && <Text style={[styles.text, styles.retry]}>{t('web.phone.retryNow')}</Text>}
      </Pressable>
    </View>
  );
}

// How far below the status bar a screen's header ends (parts.tsx's ScreenHeader).
const headerHeight = 62;

const styles = StyleSheet.create({
  place: { position: 'absolute', left: 0, right: 0, alignItems: 'center' },
  pill: { flexDirection: 'row', alignItems: 'center', gap: 7, maxWidth: '90%', borderRadius: 999, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, backgroundColor: '#27272a', paddingHorizontal: 12, paddingVertical: 6, elevation: 4 },
  text: { flexShrink: 1, fontSize: 12, fontWeight: '500' },
  retry: { flexShrink: 0, color: colors.primary, textDecorationLine: 'underline' },
});
