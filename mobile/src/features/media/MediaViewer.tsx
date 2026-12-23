// The phone's media viewer, read only as the desktop's is on the phone
// (components/media/MediaParts.tsx MediaViewer without onDelete): the whole
// screen, one item at a time, a sideways swipe or the arrows to the others,
// a screenshot as large as it fits and a recording playing (expo-video, with
// the player's own controls) as soon as it's the one on screen. Only that one
// has a player: the others show their poster, so a swipe away stops it. A
// recording cut off before it finished has no index to play from, and says so
// rather than spinning, as the desktop's Recording does. A note and a log are
// their text (TextBody.tsx), and what the phone can't draw says so.
import { useEvent } from 'expo';
import { useVideoPlayer, VideoView } from 'expo-video';
import { ChevronLeft, ChevronRight, CircleAlert, X } from '../../ui/lucide.tsx';
import { useEffect, useRef, useState } from 'react';
import { FlatList, Modal, Pressable, StyleSheet, Text, View, useWindowDimensions } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import type * as T from '../../shared/api.ts';
import { mediaFilePath, useMediaSource, type MediaSource } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { RemoteImage } from '../../ui/RemoteImage.tsx';
import { colors } from '../../ui/theme.ts';
import { aspectOf, bodyOf, pageAt } from './media.ts';
import { kindOf, Poster } from './MediaTile.tsx';
import { Elsewhere, TextBody } from './TextBody.tsx';

// total is how many there are, when items is only what was read so far.
export function MediaViewer({ items, total = items.length, index, onIndex, onClose }: { items: readonly T.MediaItem[]; total?: number; index: number | null; onIndex: (index: number) => void; onClose: () => void }) {
  const t = useT();
  const insets = useSafeAreaInsets();
  const { width } = useWindowDimensions();
  const list = useRef<FlatList<T.MediaItem>>(null);
  // A page is as tall as the list, no taller: a long text scrolls in it.
  const [height, setHeight] = useState<number>();
  const open = index !== null && index >= 0 && index < items.length;
  const at = open ? index : 0;
  const item = open ? items[at] : undefined;
  // The arrows scroll the list; a swipe moves it itself, and says where it
  // rests (onMomentumScrollEnd).
  const go = (to: number) => {
    if (to < 0 || to >= items.length) return;
    onIndex(to);
    list.current?.scrollToIndex({ index: to, animated: true });
  };
  return (
    <Modal visible={open} animationType="fade" onRequestClose={onClose} statusBarTranslucent supportedOrientations={['portrait', 'landscape']}>
      {item && (
        <View style={styles.root} testID="media-viewer">
          <View style={[styles.head, { paddingTop: insets.top + 6 }]}>
            <Pressable onPress={onClose} hitSlop={8} style={styles.icon} accessibilityRole="button" accessibilityLabel={t('common.close')}>
              <X size={22} color={colors.secondary} />
            </Pressable>
            <View style={styles.headText}>
              <Text style={styles.name} numberOfLines={1}>
                {item.name}
              </Text>
              <Text style={styles.sub} numberOfLines={1}>
                {upper(t(`agent.media.noun.${kindOf(item.kind)}`, { count: 1 }))}
                {item.meta?.side ? ` · ${t(item.meta.side === 'before' ? 'review.compare.before' : 'review.compare.after')}` : ''} · {when(item.createdAt)} · {item.agentTitle || item.agentName || t(item.source === 'agent' ? 'agent.mediaTab.fromAgent' : 'agent.mediaTab.fromYou')}
              </Text>
            </View>
            <Text style={styles.count}>{t('mobile.media.position', { n: at + 1, count: Math.max(total, items.length) })}</Text>
            <Pressable onPress={() => go(at - 1)} disabled={at === 0} hitSlop={6} style={[styles.icon, at === 0 && styles.off]} accessibilityRole="button" accessibilityLabel={t('agent.mediaTab.previous')}>
              <ChevronLeft size={22} color={colors.secondary} />
            </Pressable>
            <Pressable
              onPress={() => go(at + 1)}
              disabled={at === items.length - 1}
              hitSlop={6}
              style={[styles.icon, at === items.length - 1 && styles.off]}
              accessibilityRole="button"
              accessibilityLabel={t('common.next')}
            >
              <ChevronRight size={22} color={colors.secondary} />
            </Pressable>
          </View>
          <FlatList
            ref={list}
            onLayout={(e) => setHeight(e.nativeEvent.layout.height)}
            data={items}
            keyExtractor={(m) => m.id}
            horizontal
            pagingEnabled
            showsHorizontalScrollIndicator={false}
            initialScrollIndex={at}
            getItemLayout={(_, i) => ({ length: width, offset: width * i, index: i })}
            onMomentumScrollEnd={(e) => onIndex(pageAt(e.nativeEvent.contentOffset.x, width, items.length))}
            windowSize={3}
            renderItem={({ item: m, index: i }) => (
              <View style={[styles.page, { width, height }]}>
                <Body item={m} active={i === at} />
              </View>
            )}
          />
          <View style={[styles.foot, { paddingBottom: insets.bottom + 10 }]}>
            {item.meta?.url ? (
              <Text style={styles.url} numberOfLines={1}>
                {item.meta.url}
              </Text>
            ) : null}
            {items.length > 1 && <Text style={styles.sub}>{t('mobile.media.swipe')}</Text>}
          </View>
        </View>
      )}
    </Modal>
  );
}

// Body is one item, as large as the screen allows.
function Body({ item, active }: { item: T.MediaItem; active: boolean }) {
  const aspect = aspectOf(item);
  const body = bodyOf(item);
  if (body === 'note') return <TextBody item={item} active />;
  if (body === 'text') return <TextBody item={item} active={active} />;
  if (body === 'page' || body === 'elsewhere') return <Elsewhere item={item} page={body === 'page'} />;
  if (body === 'video') return active ? <Player key={item.id} item={item} /> : <Poster item={item} style={[styles.media, { aspectRatio: aspect }]} />;
  return <RemoteImage path={mediaFilePath(item.id)} style={[styles.media, { aspectRatio: aspect }]} contentFit="contain" accessibilityLabel={item.name} />;
}

// Player plays a recording from the daemon, with the token a phone's request
// carries (a phone build's player sends it; Expo's web build has none). It
// keeps the address it began with: another would start it over, and a drop or
// a change of route isn't one. Opened with no connection, it begins when there
// is one.
function Player({ item }: { item: T.MediaItem }) {
  const now = useMediaSource(mediaFilePath(item.id));
  const [src, setSrc] = useState(now);
  if (!src?.headers && now?.headers) setSrc(now);
  return <Playing key={src?.headers ? 'reached' : 'waiting'} src={src?.headers ? src : undefined} aspect={aspectOf(item)} />;
}

function Playing({ src, aspect }: { src: MediaSource | undefined; aspect: number }) {
  const t = useT();
  const player = useVideoPlayer(src ? { uri: src.uri, headers: src.headers } : null, (p) => {
    p.loop = false;
    p.play();
  });
  const { status } = useEvent(player, 'statusChange', { status: player.status });
  const [broken, setBroken] = useState(false);
  useEffect(() => {
    if (status === 'error') setBroken(true);
  }, [status]);
  if (broken) {
    return (
      <View style={styles.broken} testID="media-unplayable">
        <CircleAlert size={30} color={colors.faint} />
        <Text style={styles.brokenTitle}>{t('agent.mediaTab.unplayable')}</Text>
        <Text style={styles.brokenBody}>{t('agent.mediaTab.unplayableBody')}</Text>
      </View>
    );
  }
  // A texture, not Android's default surface: a SurfaceView draws in a
  // window of its own behind the Modal's, which shows only black.
  return <VideoView player={player} nativeControls surfaceType="textureView" contentFit="contain" style={[styles.media, { aspectRatio: aspect }]} testID="media-player" />;
}

const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// when is the item's time as the phone's language writes it.
function when(at: string): string {
  const d = new Date(at);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: '#000' },
  head: { flexDirection: 'row', alignItems: 'center', gap: 4, paddingHorizontal: 6, paddingBottom: 8, backgroundColor: colors.overlay, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.lineStrong },
  icon: { width: 38, height: 38, alignItems: 'center', justifyContent: 'center', borderRadius: 19 },
  off: { opacity: 0.35 },
  headText: { flex: 1, minWidth: 0, gap: 2, marginLeft: 2 },
  name: { color: colors.title, fontSize: 15, fontWeight: '600' },
  sub: { color: colors.subtle, fontSize: 11.5 },
  count: { color: colors.muted, fontSize: 12, fontVariant: ['tabular-nums'], marginHorizontal: 4 },
  page: { flex: 1, justifyContent: 'center', alignItems: 'center' },
  media: { width: '100%', maxHeight: '100%', backgroundColor: '#000' },
  foot: { alignItems: 'center', gap: 4, paddingTop: 8, paddingHorizontal: 16 },
  url: { color: colors.subtle, fontSize: 11, fontFamily: 'monospace' },
  broken: { alignItems: 'center', gap: 8, padding: 32 },
  brokenTitle: { color: colors.secondary, fontSize: 15, fontWeight: '600' },
  brokenBody: { color: colors.subtle, fontSize: 13, textAlign: 'center', lineHeight: 18 },
});
