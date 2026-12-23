// A piece of media as a picture: a screenshot as it is, a recording as its
// poster frame with a play mark and its length, as the desktop's tiles
// (MediaParts.tsx Thumbnail, VideoStill). Without a poster (no ffmpeg where
// the daemon runs) the play mark stands alone.
import { Camera, File, FileChartColumn, Play, ScrollText, StickyNote, Video, type LucideIcon } from '../../ui/lucide.tsx';
import { useState } from 'react';
import { Pressable, StyleSheet, Text, View, type StyleProp, type ViewStyle } from 'react-native';
import type * as T from '../../shared/api.ts';
import { mediaFilePath, mediaThumbPath } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { RemoteImage } from '../../ui/RemoteImage.tsx';
import { colors } from '../../ui/theme.ts';
import { aspectOf, bodyOf, clock } from './media.ts';

// Poster is a recording's still: its poster frame under a play mark.
export function Poster({ item, style, small }: { item: T.MediaItem; style?: StyleProp<ViewStyle>; small?: boolean }) {
  const [failed, setFailed] = useState(false);
  const length = clock(item.meta?.duration);
  return (
    <View style={[styles.poster, style]}>
      {!failed && <RemoteImage path={mediaThumbPath(item.id)} style={StyleSheet.absoluteFill} contentFit="cover" onMissing={() => setFailed(true)} accessibilityLabel={item.name} />}
      <View style={[styles.play, small && styles.playSmall]}>
        <Play size={small ? 14 : 20} color="#fff" fill="#fff" style={styles.playIcon} />
      </View>
      {length ? (
        <View style={styles.length}>
          <Text style={styles.lengthText}>{length}</Text>
        </View>
      ) : null}
    </View>
  );
}

// Still is any item as a picture filling its box: a screenshot's small
// picture (the full file if the daemon has none), a recording's poster.
export function Still({ item, style, fit = 'cover', small }: { item: T.MediaItem; style?: StyleProp<ViewStyle>; fit?: 'cover' | 'contain'; small?: boolean }) {
  const [full, setFull] = useState(fit === 'contain');
  if (item.kind === 'recording') return <Poster item={item} style={style} small={small} />;
  return (
    <View style={[styles.poster, style]}>
      <RemoteImage
        path={full ? mediaFilePath(item.id) : mediaThumbPath(item.id)}
        style={StyleSheet.absoluteFill}
        contentFit={fit}
        contentPosition="top"
        onMissing={() => setFull(true)}
        accessibilityLabel={item.name}
      />
    </View>
  );
}

// The kinds of media in their filter's order, each with its icon, as the
// desktop's lib/media.ts mediaKinds.
export const kinds = ['screenshot', 'recording', 'report', 'log', 'note', 'file'] as const;
export type Kind = (typeof kinds)[number];
export const kindIcons: Record<Kind, LucideIcon> = { screenshot: Camera, recording: Video, report: FileChartColumn, log: ScrollText, note: StickyNote, file: File };
export const kindOf = (kind: string): Kind => kinds.find((k) => k === kind) ?? 'file';

// MediaTile is an item in a grid: its picture, or a note's first lines, or
// its kind's icon, over its name and, with label, whose it is.
export function MediaTile({ item, width, label, onPress }: { item: T.MediaItem; width?: number; label?: string; onPress: () => void }) {
  const t = useT();
  const side = item.meta?.side;
  const kind = kindOf(item.kind);
  const Icon = kindIcons[kind];
  const body = bodyOf(item);
  const box = [styles.still, { aspectRatio: item.kind === 'screenshot' || item.kind === 'recording' ? Math.max(aspectOf(item), 1) : 1.6 }];
  const does = body === 'video' ? 'mobile.media.play' : body === 'image' ? 'mobile.review.claims.full' : `agent.media.kind.${kind}` as const;
  return (
    <Pressable onPress={onPress} style={[styles.tile, width ? { width } : styles.half]} accessibilityRole="imagebutton" accessibilityLabel={[item.name, label, t(does)].filter(Boolean).join('. ')} testID={`media-tile-${item.id}`}>
      {item.kind === 'screenshot' || item.kind === 'recording' ? (
        <Still item={item} style={box} />
      ) : (
        <View style={[styles.poster, box, item.text ? styles.note : null]}>
          {item.text ? (
            <Text style={styles.noteText} numberOfLines={5}>
              {item.text}
            </Text>
          ) : (
            <Icon size={26} color={colors.subtle} />
          )}
        </View>
      )}
      <View>
        <View style={styles.caption}>
          <Text style={styles.name} numberOfLines={1}>
            {item.name}
          </Text>
          {side ? <Text style={styles.side}>{t(side === 'before' ? 'review.compare.before' : 'review.compare.after')}</Text> : null}
        </View>
        {label ? (
          <Text style={styles.label} numberOfLines={1}>
            {label}
          </Text>
        ) : null}
      </View>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  tile: { gap: 6 },
  half: { flex: 1 },
  still: { width: '100%', borderRadius: 10 },
  caption: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  name: { flex: 1, color: colors.secondary, fontSize: 12.5 },
  side: { color: colors.subtle, fontSize: 10.5, textTransform: 'uppercase', letterSpacing: 0.6 },
  label: { color: colors.subtle, fontSize: 11.5, marginTop: 1 },
  note: { alignItems: 'flex-start', justifyContent: 'flex-start', padding: 10 },
  noteText: { color: colors.muted, fontSize: 11.5, lineHeight: 16 },
  poster: { overflow: 'hidden', alignItems: 'center', justifyContent: 'center', backgroundColor: colors.raised },
  play: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center', backgroundColor: 'rgba(0,0,0,0.6)', borderWidth: 1, borderColor: 'rgba(255,255,255,0.18)' },
  playSmall: { width: 32, height: 32, borderRadius: 16 },
  playIcon: { marginLeft: 2 },
  length: { position: 'absolute', right: 6, bottom: 6, borderRadius: 5, backgroundColor: 'rgba(0,0,0,0.7)', paddingHorizontal: 5, paddingVertical: 1 },
  lengthText: { color: '#fff', fontSize: 10.5, fontWeight: '600', fontVariant: ['tabular-nums'] },
});
