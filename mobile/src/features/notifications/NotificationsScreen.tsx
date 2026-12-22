// What needs you, across projects, newest first under Today / Yesterday
// (GET /v1/notifications), after the desktop's inbox (Notifications.tsx and
// renderer/lib/notifications.ts). Tapping one opens its agent's chat, or the
// project's. Read-only: marking them seen is the computer's.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useRouter } from 'expo-router';
import { useState } from 'react';
import { ActivityIndicator, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { chatPath } from '../home/HomeScreen.tsx';
import { byDay, noticeRef, noticeVerb } from './notices.ts';

const LIMIT = 50;

export function NotificationsScreen() {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const queryClient = useQueryClient();
  const page = useQuery({ queryKey: ['notifications', LIMIT], queryFn: () => api.notifications(LIMIT) });
  const [refreshing, setRefreshing] = useState(false);
  const items = (page.data?.items ?? []).filter((n) => n.kind !== 'media');
  const total = page.data?.total ?? 0;

  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.glance.notifications')} />
      <ScrollView
        contentContainerStyle={[styles.content, { paddingBottom: insets.bottom + 24 }]}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void queryClient.invalidateQueries({ queryKey: ['notifications'] }).finally(() => setRefreshing(false));
            }}
          />
        }
      >
        {page.isPending && <ActivityIndicator color={colors.muted} />}
        {page.error && !page.data && <Note tone="error">{page.error.message}</Note>}
        {page.isSuccess && items.length === 0 && <Note>{t('mobile.glance.noNotifications')}</Note>}
        {byDay(items, (n) => n.at).map(([day, group]) => (
          <View key={day} style={{ gap: 2 }}>
            <Text style={styles.day}>{day}</Text>
            {group.map((n) => (
              <Notice key={n.id} notice={n} onOpen={() => router.push(chatPath(noticeRef(n)))} />
            ))}
          </View>
        ))}
        {total > items.length && <Text style={styles.more}>{t('mobile.notifications.more', { shown: items.length, total })}</Text>}
      </ScrollView>
    </View>
  );
}

function Notice({ notice: n, onOpen }: { notice: T.Notification; onOpen: () => void }) {
  const error = n.kind === 'error';
  return (
    <Pressable onPress={onOpen} accessibilityRole="button" style={({ pressed }) => [styles.row, !n.seen && { backgroundColor: colors.amberSoft }, pressed && { backgroundColor: colors.raised }]}>
      <View style={[styles.art, { backgroundColor: error ? colors.roseSoft : colors.amberSoft }]}>
        <Text style={{ color: error ? colors.rose : colors.amber, fontSize: 16, fontWeight: '700' }}>{error ? '!' : '?'}</Text>
      </View>
      <View style={styles.text}>
        <Text style={styles.headline} numberOfLines={1}>
          {n.agent} <Text style={styles.verb}>{noticeVerb(n)}</Text>
        </Text>
        {!!n.text && (
          <Text style={styles.body} numberOfLines={2}>
            {n.text}
          </Text>
        )}
        <Text style={styles.from} numberOfLines={1}>
          {[n.project, n.title].filter(Boolean).join(' · ')}
        </Text>
      </View>
      <Text style={styles.chevron}>›</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 10, gap: 16 },
  day: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, paddingHorizontal: 8, paddingBottom: 6 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 12, borderRadius: 16, paddingHorizontal: 10, paddingVertical: 10 },
  art: { width: 36, height: 36, borderRadius: 10, alignItems: 'center', justifyContent: 'center' },
  text: { flex: 1, minWidth: 0, gap: 2 },
  headline: { color: colors.primary, fontSize: 14, fontWeight: '500' },
  verb: { color: colors.muted, fontWeight: '400' },
  body: { color: colors.muted, fontSize: 13 },
  from: { color: colors.subtle, fontSize: 11 },
  chevron: { color: colors.faint, fontSize: 22 },
  more: { color: colors.subtle, fontSize: 12, textAlign: 'center' },
});
