// What an update puts over the app: a small "Update ready" that can be
// tapped or closed, and the two full screens of a required update. Mounted
// once, at the root, outside its error boundary, so that a version that
// can't draw itself can still be replaced (app/_layout.tsx).
import { useIsMutating } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { ActivityIndicator, BackHandler, Keyboard, Linking, Modal, Platform, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { useT } from '../../lib/i18n.tsx';
import { Logo } from '../../ui/Logo.tsx';
import { Download, ExternalLink, RotateCw, X } from '../../ui/lucide.tsx';
import { Button } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { useOutbox } from '../threads/outbox.ts';
import { sendingNow } from '../threads/outboxRules.ts';
import { useHold, useTyping } from './hold.ts';
import { check, restart, running, startUpdates, useUpdates, type Required } from './updates.ts';

// The check starts with the screens; or without them, if they never come: a
// version that hangs on start is then replaced at the next one.
setTimeout(startUpdates, 5_000);

export function UpdateGate() {
  const { required } = useUpdates();
  useEffect(startUpdates, []);
  // Pictures, answers and merges on their way to the computer.
  useHold(useIsMutating() > 0);
  // And a chat message being sent, which goes through the outbox instead.
  useHold(sendingNow(useOutbox()));
  return (
    <>
      <UpdatePill />
      <Modal visible={!!required} animationType="fade" onRequestClose={() => BackHandler.exitApp()} statusBarTranslucent navigationBarTranslucent>
        {required && <Full required={required} />}
      </Modal>
    </>
  );
}

const shownFor = 20_000;
// Below a screen's header and the field some have right under it (the search
// of projects, a new to-do), with room for a title on two lines.
const belowFields = 150;

function useKeyboard(): boolean {
  const [up, setUp] = useState(() => Keyboard.isVisible());
  useEffect(() => {
    const subs = [Keyboard.addListener('keyboardDidShow', () => setUp(true)), Keyboard.addListener('keyboardDidHide', () => setUp(false))];
    return () => subs.forEach((s) => s.remove());
  }, []);
  return up;
}

function UpdatePill() {
  const t = useT();
  const insets = useSafeAreaInsets();
  const { ready, unmet, phase, required } = useUpdates();
  const [closed, setClosed] = useState<string>();
  const what = ready?.id ?? (unmet ? 'unmet' : undefined);
  // It never covers what is being typed: it waits, and then has its time.
  const keyboard = useKeyboard();
  const typing = useTyping();
  const hidden = keyboard || typing;
  // Left alone, it goes by itself rather than cover what is under it:
  // Settings keeps the offer, and the next start takes it.
  useEffect(() => {
    if (!what || required || hidden || phase === 'restarting') return;
    const timer = setTimeout(() => setClosed(what), shownFor);
    return () => clearTimeout(timer);
  }, [what, required, hidden, phase]);
  if (!what || required || hidden || closed === what) return null;
  const waiting = phase === 'restarting';
  const working = phase !== 'idle';
  return (
    <View pointerEvents="box-none" style={[styles.place, { top: insets.top + belowFields }]}>
      <View style={styles.pill} accessibilityLiveRegion="polite" testID="update-pill">
        <Text style={styles.pillText}>{t(waiting ? 'mobile.updates.waiting' : ready ? 'mobile.updates.ready' : 'mobile.updates.unmet')}</Text>
        {working ? (
          <ActivityIndicator size="small" color={colors.brand300} />
        ) : (
          <Pressable accessibilityRole="button" onPress={() => void (ready ? restart() : check(true))} hitSlop={{ top: 12, bottom: 12, left: 6, right: 6 }}>
            <Text style={styles.pillAction}>{t(ready ? 'mobile.updates.restart' : 'mobile.crash.retry')}</Text>
          </Pressable>
        )}
        <Pressable accessibilityRole="button" accessibilityLabel={t('common.close')} onPress={() => setClosed(what)} hitSlop={12}>
          <X size={14} color={colors.subtle} />
        </Pressable>
      </View>
    </View>
  );
}

function Full({ required }: { required: Required }) {
  const t = useT();
  const insets = useSafeAreaInsets();
  const { phase } = useUpdates();
  const message = required.message?.[t.lang] ?? required.message?.['en-US'];
  const pad = { paddingTop: insets.top + 24, paddingBottom: insets.bottom + 24 };
  if (required.kind === 'update') {
    return (
      <View style={[styles.full, styles.center, pad]} accessibilityLiveRegion="polite" testID="update-updating">
        <Logo size={56} />
        <Text style={styles.title}>{t('mobile.updates.updating')}</Text>
        <Text style={styles.body}>{message ?? t('mobile.updates.updatingBody')}</Text>
        <ActivityIndicator color={colors.brand400} style={{ marginTop: 8 }} />
      </View>
    );
  }
  const sideloaded = running.distribution === 'sideload';
  return (
    <ScrollView style={styles.full} contentContainerStyle={[styles.center, pad]} testID="update-required">
      <Logo size={56} />
      <Text style={styles.title}>{t('mobile.updates.required')}</Text>
      <Text style={styles.body}>{message ?? t('mobile.updates.requiredBody')}</Text>
      {sideloaded && (
        <View style={styles.steps}>
          <Text style={styles.step}>{t('mobile.updates.step.download')}</Text>
          <Text style={styles.step}>{t('mobile.updates.step.allow')}</Text>
          <Text style={styles.step}>{t('mobile.updates.step.install')}</Text>
        </View>
      )}
      <Button
        label={t(!sideloaded ? (Platform.OS === 'ios' ? 'mobile.updates.openStore' : 'mobile.updates.openPlay') : required.version ? 'mobile.updates.downloadVersion' : 'mobile.updates.download', { version: required.version ?? '', size: Math.max(1, Math.round((required.size ?? 0) / 1e6)) })}
        icon={sideloaded ? Download : ExternalLink}
        style={styles.wide}
        onPress={() => void Linking.openURL(required.url).catch(() => {})}
      />
      <Button label={t('mobile.updates.checkAgain')} icon={RotateCw} kind="secondary" style={styles.wide} busy={phase !== 'idle'} onPress={() => void check(true)} />
      <Text style={styles.small}>{t('mobile.updates.keeps')}</Text>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  place: { position: 'absolute', left: 0, right: 0, alignItems: 'center' },
  pill: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    maxWidth: '92%',
    minHeight: 40,
    paddingHorizontal: 14,
    paddingVertical: 8,
    borderRadius: 20,
    backgroundColor: '#1d1a2b',
    borderWidth: StyleSheet.hairlineWidth,
    borderColor: 'rgba(139,92,246,0.45)',
    elevation: 6,
    shadowColor: '#000',
    shadowOpacity: 0.4,
    shadowRadius: 10,
    shadowOffset: { width: 0, height: 4 },
  },
  pillText: { flexShrink: 1, color: colors.primary, fontSize: 13 },
  pillAction: { color: colors.brand300, fontSize: 13, fontWeight: '700' },
  full: { flex: 1, backgroundColor: colors.bg },
  center: { flexGrow: 1, alignItems: 'center', justifyContent: 'center', gap: 14, paddingHorizontal: 28 },
  title: { color: colors.title, fontSize: 22, fontWeight: '700', textAlign: 'center' },
  body: { color: colors.muted, fontSize: 15, lineHeight: 22, textAlign: 'center' },
  steps: { alignSelf: 'stretch', gap: 10, padding: 16, borderRadius: 14, backgroundColor: colors.surface },
  step: { color: colors.secondary, fontSize: 14, lineHeight: 20 },
  small: { color: colors.subtle, fontSize: 12.5, lineHeight: 18, textAlign: 'center' },
  wide: { alignSelf: 'stretch' },
});
