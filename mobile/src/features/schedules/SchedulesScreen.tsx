// A project's scheduled tasks and their recent runs, read-only, after the
// desktop's SchedulesPanel (renderer/components/SchedulesPanel.tsx): each with
// when it runs and how the last run went, and the runs newest first, each
// opening the agent it gave the task to. Changing them stays on the computer.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { useState } from 'react';
import { ActivityIndicator, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { formatDateTime } from '../../shared/i18n.ts';
import { useT } from '../../lib/i18n.tsx';
import { ago, until } from '../../lib/time.ts';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { chatPath } from '../home/HomeScreen.tsx';

export function SchedulesScreen() {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const queryClient = useQueryClient();
  const { project } = useLocalSearchParams<{ project: string }>();
  const schedules = useQuery({ queryKey: ['schedules', project], queryFn: () => api.schedules(project) });
  const runs = useQuery({ queryKey: ['scheduleRuns', project], queryFn: () => api.scheduleRuns(project) });
  const [refreshing, setRefreshing] = useState(false);
  const list = schedules.data ?? [];
  const history = runs.data ?? [];
  const open = (run: T.ScheduleRun) => {
    if (run.agent) router.push(chatPath(`${project}/${run.agent}`));
    else if (run.chatItem) router.push(chatPath(project));
  };

  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.glance.schedules')} subtitle={project} />
      <ScrollView
        contentContainerStyle={[styles.content, { paddingBottom: insets.bottom + 24 }]}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void queryClient.invalidateQueries({ queryKey: ['schedules', project] }).then(() => queryClient.invalidateQueries({ queryKey: ['scheduleRuns', project] })).finally(() => setRefreshing(false));
            }}
          />
        }
      >
        {schedules.isPending && <ActivityIndicator color={colors.muted} />}
        {schedules.error && !schedules.data && <Note tone="error">{schedules.error.message}</Note>}
        {schedules.isSuccess && list.length === 0 && <Note>{t('mobile.schedules.none')}</Note>}
        {list.map((s) => (
          <View key={s.id} style={[styles.card, s.paused && { opacity: 0.7 }]}>
            <View style={styles.titleRow}>
              <Text style={styles.title} numberOfLines={1}>
                {s.title}
              </Text>
              <Text style={styles.badge}>{s.target === 'agent' ? (s.session === 'reuse' ? t('schedules.target.reuse') : t('schedules.target.agent')) : t('schedules.target.lead')}</Text>
            </View>
            <Text style={styles.task} numberOfLines={2}>
              {s.task}
            </Text>
            <Text style={styles.meta}>
              {[s.describe, s.paused ? t('schedules.paused') : s.nextRun ? t('schedules.next', { when: until(s.nextRun) }) : t('schedules.noNext'), s.lastRun ? `${outcome(s.lastRun, t)} · ${ago(s.lastRun.ranAt)}` : '']
                .filter(Boolean)
                .join(' · ')}
            </Text>
            {s.precheck && <Text style={styles.faint}>{`${t('schedules.precheckBadge')}: ${s.precheck}`}</Text>}
            {s.createdBy === 'lead' && <Text style={styles.faint}>{t('schedules.byLead')}</Text>}
          </View>
        ))}
        {history.length > 0 && <Text style={styles.sectionTitle}>{t('mobile.schedules.recent')}</Text>}
        {history.slice(0, 20).map((run) => {
          const bad = run.outcome === 'failed' || run.outcome === 'skipped';
          const target = run.agent || run.chatItem;
          return (
            <Pressable key={run.id} disabled={!target} onPress={() => open(run)} accessibilityRole={target ? 'button' : undefined} style={({ pressed }) => [styles.run, pressed && { backgroundColor: colors.raised }]}>
              <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
                <Text style={styles.runTitle} numberOfLines={1}>
                  {run.title}
                </Text>
                <Text style={[styles.meta, bad && { color: colors.rose }]} numberOfLines={2}>
                  {[outcome(run, t), ago(run.ranAt), run.trigger === 'manual' ? t('schedules.run.manual') : '', run.late ? t('schedules.run.late') : '', run.error ?? ''].filter(Boolean).join(' · ')}
                </Text>
                <Text style={styles.faint}>{formatDateTime(run.ranAt)}</Text>
              </View>
              {target && <Text style={styles.chevron}>›</Text>}
            </Pressable>
          );
        })}
        <Text style={styles.faint}>{t('mobile.schedules.readOnly')}</Text>
      </ScrollView>
    </View>
  );
}

function outcome(run: T.ScheduleRun, t: ReturnType<typeof useT>): string {
  switch (run.outcome) {
    case 'sent':
      return t('schedules.run.sent');
    case 'agent':
      return run.agent ? t('schedules.run.agent', { agent: run.agent }) : t('schedules.run.agentPending');
    case 'failed':
      return t('schedules.run.failed');
    case 'skipped':
      return t('schedules.run.skipped');
    default:
      return t('schedules.run.running');
  }
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 16, gap: 12 },
  sectionTitle: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, marginTop: 10 },
  card: { gap: 6, borderRadius: 16, padding: 14, backgroundColor: colors.surface },
  titleRow: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  title: { flex: 1, color: colors.primary, fontSize: 15, fontWeight: '500' },
  badge: { color: colors.brand300, fontSize: 11, fontWeight: '600' },
  task: { color: colors.muted, fontSize: 13 },
  meta: { color: colors.subtle, fontSize: 12 },
  faint: { color: colors.faint, fontSize: 11 },
  run: { flexDirection: 'row', alignItems: 'center', gap: 10, borderRadius: 12, paddingHorizontal: 8, paddingVertical: 8 },
  runTitle: { color: colors.secondary, fontSize: 14, fontWeight: '500' },
  chevron: { color: colors.faint, fontSize: 22 },
});
