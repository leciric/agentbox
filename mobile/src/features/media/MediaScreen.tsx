// An agent's Media screen: its screenshots and recordings, newest first, as
// the desktop's Media tab lists them (components/media/MediaView.tsx), read
// only: recording, deleting, starring and exporting stay the computer's
// (lanRefused in internal/daemon/lan.go). Under the header, where they came
// from, as the desktop's MediaPlace.tsx says it: the project, the agent (to
// its chat) and its pull request. A tap opens one full screen (MediaViewer),
// a swipe goes to the others, and a recording plays. ?open=<id> opens on one,
// as the review's tiles do.
import { useQuery } from '@tanstack/react-query';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { ChevronRight, Images } from '../../ui/lucide.tsx';
import { useState } from 'react';
import { FlatList, Pressable, RefreshControl, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { PrChip, ProjectIcon } from '../../ui/icons.tsx';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { chatPath, prOf } from '../home/HomeScreen.tsx';
import { aspectOf, elsewhere, indexOf, viewable } from './media.ts';
import { MediaViewer } from './MediaViewer.tsx';
import { Still } from './MediaTile.tsx';

export function MediaScreen() {
  const t = useT();
  const router = useRouter();
  const params = useLocalSearchParams<{ ref: string[]; open?: string }>();
  const [project, name] = Array.isArray(params.ref) ? params.ref : String(params.ref ?? '').split('/');
  const ref = `${project}/${name}`;
  const media = useQuery({ queryKey: ['media', ref], queryFn: () => api.agentMedia(ref) });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const agent = agents.data?.find((a) => a.ref === ref);
  // Removed only when the list says so: a list that can't be read says nothing.
  const gone = !!agents.data && !agent;
  const p = useQuery({ queryKey: ['projects'], queryFn: api.projects }).data?.find((x) => x.name === project);
  const pr = prOf(useQuery({ queryKey: ['pulls', project], queryFn: () => api.pulls(project) }).data?.pullRequests ?? [], name);
  const items = viewable(media.data ?? []);
  const others = elsewhere(media.data ?? []);
  // The viewer opens on ?open= once its item is there, then on what's tapped.
  const [at, setAt] = useState<number | null | undefined>(undefined);
  const shown = at === undefined ? (params.open && items.some((m) => m.id === params.open) ? indexOf(items, params.open) : null) : at;
  const [refreshing, setRefreshing] = useState(false);
  // Two columns, a tile each half of the list's width less its gaps.
  const [wide, setWide] = useState(0);
  const tile = wide ? (wide - 24 - 12) / 2 : undefined;
  const refresh = () => {
    setRefreshing(true);
    void media.refetch().finally(() => setRefreshing(false));
  };
  return (
    <View style={styles.root} testID="media-screen">
      <ScreenHeader title={t('agent.tab.media')} subtitle={agent?.title ? `${name} · ${agent.title}` : name} />
      <View style={styles.place}>
        {p && <ProjectIcon project={p} size={16} />}
        <Text style={styles.placeText} numberOfLines={1}>
          {p?.displayName || project}
        </Text>
        <ChevronRight size={14} color={colors.faint} />
        {!gone ? (
          <Pressable onPress={() => router.push(chatPath(ref))} style={styles.agent} hitSlop={6} accessibilityRole="link" accessibilityLabel={t('shell.mediaPlace.open', { name })}>
            <Text style={[mono, styles.agentName]}>{name}</Text>
            {agent?.title ? (
              <Text style={styles.placeText} numberOfLines={1}>
                · {agent.title}
              </Text>
            ) : null}
          </Pressable>
        ) : (
          <Text style={styles.placeText} numberOfLines={1}>
            <Text style={mono}>{name}</Text> {t('shell.mediaPlace.agentRemoved')}
          </Text>
        )}
        {pr && <PrChip pr={pr} />}
      </View>
      <FlatList
        data={items}
        keyExtractor={(m) => m.id}
        numColumns={2}
        onLayout={(e) => setWide(e.nativeEvent.layout.width)}
        columnWrapperStyle={styles.row}
        contentContainerStyle={styles.list}
        refreshControl={<RefreshControl refreshing={refreshing} onRefresh={refresh} tintColor={colors.muted} />}
        ListEmptyComponent={
          media.isPending ? null : media.error && !media.data ? (
            <Note tone="error">{media.error instanceof Error ? media.error.message : String(media.error)}</Note>
          ) : (
            <View style={styles.empty}>
              <Images size={30} color={colors.faint} />
              <Text style={styles.emptyTitle}>{t('mobile.media.empty')}</Text>
              <Text style={styles.emptyBody}>{t('agent.mediaTab.emptyBody')}</Text>
            </View>
          )
        }
        ListFooterComponent={others > 0 ? <Text style={styles.elsewhere}>{t('mobile.media.elsewhere', { count: others })}</Text> : null}
        renderItem={({ item: m, index }) => <Tile item={m} width={tile} onPress={() => setAt(index)} />}
      />
      <MediaViewer items={items} index={shown} onIndex={setAt} onClose={() => setAt(null)} />
    </View>
  );
}

function Tile({ item, width, onPress }: { item: T.MediaItem; width?: number; onPress: () => void }) {
  const t = useT();
  const side = item.meta?.side;
  return (
    <Pressable
      onPress={onPress}
      style={[styles.tile, width ? { width } : styles.half]}
      accessibilityRole="imagebutton"
      accessibilityLabel={`${item.name}. ${t(item.kind === 'recording' ? 'mobile.media.play' : 'mobile.review.claims.full')}`}
      testID={`media-tile-${item.id}`}
    >
      <Still item={item} style={[styles.still, { aspectRatio: Math.max(aspectOf(item), 1) }]} />
      <View style={styles.caption}>
        <Text style={styles.name} numberOfLines={1}>
          {item.name}
        </Text>
        {side ? <Text style={styles.side}>{t(side === 'before' ? 'review.compare.before' : 'review.compare.after')}</Text> : null}
      </View>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  place: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 14, paddingVertical: 8, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
  placeText: { color: colors.muted, fontSize: 12.5, flexShrink: 1 },
  agent: { flexDirection: 'row', alignItems: 'center', gap: 4, flexShrink: 1, minWidth: 0 },
  agentName: { color: colors.secondary, fontSize: 12 },
  list: { padding: 12, gap: 12, flexGrow: 1 },
  row: { gap: 12 },
  tile: { gap: 6 },
  half: { flex: 1 },
  still: { width: '100%', borderRadius: 10 },
  caption: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  name: { flex: 1, color: colors.secondary, fontSize: 12.5 },
  side: { color: colors.subtle, fontSize: 10.5, textTransform: 'uppercase', letterSpacing: 0.6 },
  empty: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 8, paddingVertical: 60 },
  emptyTitle: { color: colors.secondary, fontSize: 15, fontWeight: '600' },
  emptyBody: { color: colors.subtle, fontSize: 13, textAlign: 'center' },
  elsewhere: { color: colors.subtle, fontSize: 12, textAlign: 'center', paddingTop: 8 },
});
