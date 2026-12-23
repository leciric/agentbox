// A project's media: what all its agents kept to show their work, newest
// first, a page at a time, narrowed to one agent or one kind, as the paired
// phone's web page has it (desktop/src/renderer/web/PhoneMedia.tsx), read
// only. A tap opens the viewer (MediaViewer), whose swipes go on through what
// the filters keep, reading the next page as they near the end. ?agent= opens
// on one agent's. Nothing of it is kept on the phone (cache/cacheRules.ts):
// the pictures seen are, by expo-image.
import { keepPreviousData, useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { useLocalSearchParams } from 'expo-router';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { ActivityIndicator, FlatList, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import { api, onceRefused, refusedHere } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { mediaPageSize, mediaQuery, pageItems, scopeKey } from '../../shared/media.ts';
import { ProjectIcon } from '../../ui/icons.tsx';
import { Images, type LucideIcon } from '../../ui/lucide.tsx';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { since } from './media.ts';
import { kindIcons, kinds, MediaTile } from './MediaTile.tsx';
import { MediaViewer } from './MediaViewer.tsx';

export function ProjectMediaScreen({ project }: { project: string }) {
  const t = useT();
  const params = useLocalSearchParams<{ agent?: string }>();
  const [agent, setAgent] = useState(params.agent ?? '');
  const [kind, setKind] = useState('');
  const scope = scopeKey({ project, agent, only: kind });
  const p = useQuery({ queryKey: ['projects'], queryFn: api.projects }).data?.find((x) => x.name === project);
  const pages = useInfiniteQuery({
    queryKey: ['mediaPages', scope],
    queryFn: ({ pageParam }: { pageParam: string }) => {
      const q = mediaQuery(scope, pageParam);
      q.set('limit', String(mediaPageSize));
      return api.projectMedia(project, q);
    },
    initialPageParam: '',
    getNextPageParam: (last) => last.next,
    // Another filter keeps the last one's items until its own come.
    placeholderData: keepPreviousData,
    retry: onceRefused,
  });
  // The agents counted across every kind; the kinds within the agent chosen.
  const byAgent = useQuery({ queryKey: ['mediaCounts', { project }], queryFn: () => api.projectMediaCounts(project, new URLSearchParams()), retry: onceRefused });
  const byKind = useQuery({ queryKey: ['mediaCounts', scopeKey({ project, agent })], queryFn: () => api.projectMediaCounts(project, mediaQuery({ project, agent })), retry: onceRefused, placeholderData: keepPreviousData });
  const items = useMemo(() => (pages.data?.pages ?? []).flatMap(pageItems).filter((m) => !m.removed), [pages.data]);

  // The viewer follows its item, not its place: a page read again moves it.
  const [open, setOpen] = useState<{ id: string; first?: string } | null>(null);
  const viewed = useMemo(() => since(items, open?.first), [items, open?.first]);
  const index = open ? viewed.findIndex((m) => m.id === open.id) : -1;
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = pages;
  const next = () => {
    if (hasNextPage && !isFetchingNextPage) void fetchNextPage();
  };
  // One that failed waits for the list to be scrolled or pulled, not again at once.
  const near = index >= 0 && index >= viewed.length - 3 && !pages.isFetchNextPageError;
  useEffect(() => {
    if (near && hasNextPage && !isFetchingNextPage) void fetchNextPage();
  }, [near, hasNextPage, isFetchingNextPage, fetchNextPage]);

  const [refreshing, setRefreshing] = useState(false);
  const refresh = () => {
    setRefreshing(true);
    void Promise.all([pages.refetch(), byAgent.refetch(), byKind.refetch()]).finally(() => setRefreshing(false));
  };
  // Two columns, a tile each half of the list's width less its gaps.
  const [wide, setWide] = useState(0);
  const tile = wide ? (wide - 24 - 12) / 2 : undefined;
  const agents = byAgent.data?.agents ?? [];
  const chosen = agents.find((a) => a.name === agent);
  const kindCounts = byKind.data?.kinds ?? {};
  const total = (kind ? kindCounts[kind] : byKind.data?.total) ?? items.length;
  const kept = kinds.filter((k) => (kindCounts[k] ?? 0) > 0 || kind === k);

  return (
    <View style={styles.root} testID="project-media">
      <ScreenHeader title={t('web.phone.mediaTitle')} subtitle={p?.displayName || project} icon={p && <ProjectIcon project={p} size={26} />} />
      <View style={[styles.filters, kept.length === 0 && agents.length < 2 && !agent && { paddingVertical: 0 }]}>
        {/* Shown while an agent is chosen, even one whose last item went, so the filter can always be cleared. */}
        {(agents.length > 1 || !!agent) && (
          <Chips label={t('media.view.scope')}>
            <Chip on={!agent} count={byAgent.data?.total} onPress={() => setAgent('')}>
              {t('web.phone.mediaAllAgents')}
            </Chip>
            {agent && !chosen ? (
              <Chip on onPress={() => setAgent('')}>
                {agent}
              </Chip>
            ) : null}
            {agents.map((a) => (
              <Chip key={a.agent} on={agent === a.name} count={a.count} dim={a.gone} onPress={() => setAgent(a.name)}>
                {a.title || a.name}
              </Chip>
            ))}
          </Chips>
        )}
        {kept.length > 0 && (
          <Chips label={t('agent.mediaTab.filter')}>
            <Chip on={!kind} onPress={() => setKind('')}>
              {t('web.phone.mediaAllKinds')}
            </Chip>
            {kept.map((k) => (
              <Chip key={k} icon={kindIcons[k]} on={kind === k} count={kindCounts[k] ?? 0} onPress={() => setKind(k)}>
                {t(`agent.media.kind.${k}`)}
              </Chip>
            ))}
          </Chips>
        )}
      </View>
      <FlatList
        data={items}
        keyExtractor={(m) => m.id}
        numColumns={2}
        onLayout={(e) => setWide(e.nativeEvent.layout.width)}
        columnWrapperStyle={styles.row}
        contentContainerStyle={styles.list}
        style={pages.isPlaceholderData && { opacity: 0.6 }}
        refreshControl={<RefreshControl refreshing={refreshing} onRefresh={refresh} tintColor={colors.muted} />}
        onEndReached={next}
        onEndReachedThreshold={1}
        ListHeaderComponent={pages.error && items.length > 0 ? <Note tone="error">{pages.error.message}</Note> : null}
        ListEmptyComponent={
          pages.isPending ? (
            <ActivityIndicator color={colors.muted} style={{ marginTop: 24 }} />
          ) : pages.error ? (
            refusedHere(pages.error) ? <Note>{t('mobile.tooOld')}</Note> : <Note tone="error">{pages.error.message}</Note>
          ) : (
            <View style={styles.empty}>
              <Images size={30} color={colors.faint} />
              <Text style={styles.emptyText}>{t(agent || kind ? 'web.phone.mediaNoMatch' : 'web.phone.mediaEmpty')}</Text>
            </View>
          )
        }
        ListFooterComponent={isFetchingNextPage ? <ActivityIndicator color={colors.muted} /> : null}
        renderItem={({ item: m }) => <MediaTile item={m} width={tile} label={agent ? undefined : m.agentTitle || m.agentName} onPress={() => setOpen({ id: m.id, first: items[0]?.id })} />}
      />
      <MediaViewer items={viewed} total={total - (items.length - viewed.length)} index={index < 0 ? null : index} onIndex={(i) => setOpen((o) => o && viewed[i] && { ...o, id: viewed[i].id })} onClose={() => setOpen(null)} />
    </View>
  );
}

// Chips is a row of filters that scrolls sideways when it doesn't fit.
function Chips({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} accessibilityLabel={label} contentContainerStyle={styles.chips}>
      {children}
    </ScrollView>
  );
}

function Chip({ on, count, dim, icon: Icon, onPress, children }: { on: boolean; count?: number; dim?: boolean; icon?: LucideIcon; onPress: () => void; children: string }) {
  const color = on ? colors.title : dim ? colors.subtle : colors.secondary;
  return (
    <Pressable onPress={onPress} accessibilityRole="button" accessibilityState={{ selected: on }} accessibilityLabel={count === undefined ? children : `${children}, ${count}`} hitSlop={{ top: 4, bottom: 4 }} style={({ pressed }) => [styles.chip, on && styles.chipOn, pressed && { opacity: 0.7 }]}>
      {Icon && <Icon size={14} color={color} />}
      <Text style={[styles.chipText, { color }]} numberOfLines={1}>
        {children}
      </Text>
      {count !== undefined && <Text style={styles.chipCount}>{count}</Text>}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  filters: { gap: 8, paddingVertical: 10, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
  chips: { gap: 6, paddingHorizontal: 12 },
  chip: { flexDirection: 'row', alignItems: 'center', gap: 6, minHeight: 36, maxWidth: 220, borderRadius: 999, paddingHorizontal: 12, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  chipOn: { borderColor: colors.brand400, backgroundColor: colors.brandSoft },
  chipText: { flexShrink: 1, fontSize: 13 },
  chipCount: { color: colors.subtle, fontSize: 12, fontVariant: ['tabular-nums'] },
  list: { padding: 12, gap: 12, flexGrow: 1 },
  row: { gap: 12 },
  empty: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 10, paddingVertical: 60, paddingHorizontal: 24 },
  emptyText: { color: colors.subtle, fontSize: 13, textAlign: 'center', lineHeight: 19 },
});
