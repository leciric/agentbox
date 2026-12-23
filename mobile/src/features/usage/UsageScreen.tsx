// Usage and limits, read-only: the VM's memory and CPU (MachineCard.tsx), each Claude and Codex account's limit windows
// (GET /v1/limits) and what the agents spent over a stretch (GET /v1/tokens),
// after the desktop's Tokens tab (renderer/components/TokensPanel.tsx).
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRouter } from 'expo-router';
import { useState } from 'react';
import { ActivityIndicator, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { ago, until } from '../../lib/time.ts';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { chatPath } from '../home/HomeScreen.tsx';
import { MachineCard } from './MachineCard.tsx';
import { humanTokens, limitTone, periods, share, usd, windowNow } from './format.ts';

export function UsageScreen() {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const queryClient = useQueryClient();
  const [period, setPeriod] = useState<(typeof periods)[number]['id']>('5h');
  const chosen = periods.find((p) => p.id === period) ?? periods[0];
  const claude = useQuery({ queryKey: ['limits', ''], queryFn: () => api.limits(), refetchInterval: 30_000 });
  const codex = useQuery({ queryKey: ['limits', 'codex'], queryFn: () => api.limits('codex'), refetchInterval: 30_000 });
  const report = useQuery({ queryKey: ['tokens', period], queryFn: () => api.tokens(chosen.since), refetchInterval: 15_000, placeholderData: keepPreviousData });
  const [refreshing, setRefreshing] = useState(false);
  const data = report.data;
  const fullest = data?.agents.reduce<T.AgentTokens | undefined>((best, a) => (!best || a.maxContext > best.maxContext ? a : best), undefined);
  const noLimits = claude.data?.length === 0 && codex.data?.length === 0;

  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.glance.usage')} />
      <ScrollView
        contentContainerStyle={[styles.content, { paddingBottom: insets.bottom + 24 }]}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void Promise.all([['limits'], ['tokens'], ['memoryUsage'], ['cpuUsage']].map((queryKey) => queryClient.invalidateQueries({ queryKey }))).finally(() => setRefreshing(false));
            }}
          />
        }
      >
        <MachineCard />
        <Limits title={t('vm.tokens.claudeLimits')} limits={claude.data ?? []} />
        <Limits title={t('mobile.usage.codex')} limits={codex.data ?? []} />
        {noLimits && <Note>{t('mobile.usage.noLimits')}</Note>}
        {((claude.error && !claude.data) || (codex.error && !codex.data)) && <Note tone="error">{(claude.error ?? codex.error)?.message}</Note>}

        <View style={styles.periods}>
          {periods.map((p) => (
            <Pressable key={p.id} onPress={() => setPeriod(p.id)} accessibilityRole="button" accessibilityState={{ selected: p.id === period }} style={[styles.period, p.id === period && styles.periodOn]}>
              <Text style={[styles.periodText, p.id === period && { color: colors.title }]}>{t(p.label)}</Text>
            </Pressable>
          ))}
        </View>
        {report.isPending && <ActivityIndicator color={colors.muted} />}
        {report.error && !report.data && <Note tone="error">{report.error.message}</Note>}
        {data && data.agents.length === 0 && <Note>{t('vm.tokens.nothingSpent', { period })}</Note>}
        {data && data.agents.length > 0 && (
          <View style={[{ gap: 18 }, report.isPlaceholderData && { opacity: 0.6 }]}>
            <View style={styles.stats}>
              <Stat label={t('vm.tokens.tokens')} value={humanTokens(data.total)} hint={t('vm.tokens.writtenByModel', { n: humanTokens(data.output) })} />
              <Stat label={t('vm.tokens.estimatedCost')} value={usd(data.costUSD)} />
              <Stat label={t('vm.tokens.cacheReads')} value={share(data.cacheRead, data.total)} />
              <Stat label={t('vm.tokens.peakContext')} value={fullest ? humanTokens(fullest.maxContext) : '—'} />
            </View>
            <Text style={styles.sectionTitle}>{t('mobile.usage.agents')}</Text>
            <View style={{ gap: 2 }}>
              {[...data.agents]
                .sort((a, b) => b.total - a.total)
                .slice(0, 30)
                .map((a) => (
                  <Pressable key={a.ref} disabled={!a.exists} onPress={() => router.push(chatPath(a.ref))} accessibilityRole="button" style={({ pressed }) => [styles.agent, pressed && { backgroundColor: colors.raised }]}>
                    <View style={styles.agentText}>
                      <Text numberOfLines={1} style={styles.agentName}>
                        {a.title || a.agent}
                      </Text>
                      <Text numberOfLines={1} style={styles.agentSub}>
                        {[a.project, t('mobile.usage.peak', { n: humanTokens(a.maxContext) })].join(' · ')}
                      </Text>
                    </View>
                    <View style={{ alignItems: 'flex-end' }}>
                      <Text style={styles.agentTotal}>{humanTokens(a.total)}</Text>
                      <Text style={styles.agentSub}>{usd(a.costUSD)}</Text>
                    </View>
                  </Pressable>
                ))}
            </View>
          </View>
        )}
      </ScrollView>
    </View>
  );
}

function Stat({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <View style={styles.stat}>
      <Text style={styles.statLabel}>{label}</Text>
      <Text style={styles.statValue}>{value}</Text>
      {hint && (
        <Text numberOfLines={2} style={styles.statHint}>
          {hint}
        </Text>
      )}
    </View>
  );
}

const toneColor = { ok: colors.brand400, warn: colors.amber, high: colors.rose } as const;

function Limits({ title, limits }: { title: string; limits: T.ClaudeLimit[] }) {
  const t = useT();
  if (!limits.length) return null;
  return (
    <View style={{ gap: 12 }}>
      <Text style={styles.sectionTitle}>{title}</Text>
      {limits.map((l) => (
        <View key={`${l.tool ?? ''}/${l.account}`} style={styles.card}>
          <View style={styles.accountRow}>
            <Text style={styles.account} numberOfLines={1}>
              {l.account}
            </Text>
            {l.default && <Text style={styles.faint}>{t('vm.tokens.default')}</Text>}
            {l.status && l.status !== 'allowed' && <Text style={[styles.badge, l.status === 'rejected' && { color: colors.rose }]}>{l.status.replace('_', ' ')}</Text>}
            {l.usingOverage && <Text style={[styles.badge, { color: colors.rose }]}>{t('mobile.usage.overage')}</Text>}
            <Text style={[styles.faint, { marginLeft: 'auto' }]}>{t('vm.tokens.asOf', { ago: ago(l.at) })}</Text>
          </View>
          {l.windows.map((w) => {
            const now = windowNow(w);
            const tone = limitTone(now);
            return (
              <View key={w.name} style={{ gap: 4 }}>
                <View style={styles.windowRow}>
                  <Text style={styles.windowLabel}>{w.label}</Text>
                  <Text style={styles.windowValue}>{now === null ? t('vm.tokens.resetSince') : `${Math.round(now * 100)}%`}</Text>
                </View>
                <View style={styles.bar}>
                  <View style={{ width: `${now === null ? 0 : Math.max(Math.min(now, 1) * 100, 2)}%`, height: '100%', borderRadius: 3, backgroundColor: toneColor[tone] }} />
                </View>
                <Text style={styles.faint}>{now === null ? t('vm.tokens.resetNoChat', { ago: ago(w.resetsAt) }) : t('vm.tokens.resetsIn', { time: until(w.resetsAt) })}</Text>
              </View>
            );
          })}
        </View>
      ))}
    </View>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 16, gap: 18 },
  sectionTitle: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3 },
  card: { gap: 12, borderRadius: 16, padding: 14, backgroundColor: colors.surface },
  accountRow: { flexDirection: 'row', alignItems: 'baseline', flexWrap: 'wrap', gap: 8 },
  account: { color: colors.secondary, fontSize: 13, fontWeight: '600', flexShrink: 1 },
  badge: { color: colors.amber, fontSize: 11, fontWeight: '600' },
  faint: { color: colors.subtle, fontSize: 11 },
  windowRow: { flexDirection: 'row', justifyContent: 'space-between' },
  windowLabel: { color: colors.muted, fontSize: 12 },
  windowValue: { color: colors.secondary, fontSize: 12, fontVariant: ['tabular-nums'] },
  bar: { height: 6, borderRadius: 3, overflow: 'hidden', backgroundColor: colors.raised },
  periods: { flexDirection: 'row', gap: 6 },
  period: { flex: 1, alignItems: 'center', borderRadius: 10, paddingVertical: 8, backgroundColor: colors.surface },
  periodOn: { backgroundColor: colors.brandSoft },
  periodText: { color: colors.muted, fontSize: 12, fontWeight: '600' },
  stats: { flexDirection: 'row', flexWrap: 'wrap', gap: 10 },
  stat: { flexGrow: 1, flexBasis: '45%', borderRadius: 14, padding: 12, backgroundColor: colors.surface },
  statLabel: { color: colors.subtle, fontSize: 11, textTransform: 'uppercase', letterSpacing: 0.8 },
  statValue: { color: colors.title, fontSize: 20, fontWeight: '600', marginTop: 4 },
  statHint: { color: colors.faint, fontSize: 11, marginTop: 2 },
  agent: { flexDirection: 'row', alignItems: 'center', gap: 12, borderRadius: 12, paddingHorizontal: 8, paddingVertical: 8 },
  agentText: { flex: 1, minWidth: 0, gap: 2 },
  agentName: { color: colors.primary, fontSize: 14 },
  agentSub: { color: colors.subtle, fontSize: 11 },
  agentTotal: { color: colors.secondary, fontSize: 14, fontVariant: ['tabular-nums'] },
});
