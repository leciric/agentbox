// A piece of media as a picture: a screenshot as it is, a recording as its
// poster frame with a play mark and its length, as the desktop's tiles
// (MediaParts.tsx Thumbnail, VideoStill). Without a poster (no ffmpeg where
// the daemon runs) the play mark stands alone.
import { Image } from 'expo-image';
import { Play } from '../../ui/lucide.tsx';
import { useState } from 'react';
import { StyleSheet, Text, View, type StyleProp, type ViewStyle } from 'react-native';
import type * as T from '../../shared/api.ts';
import { mediaFilePath, mediaSource, mediaThumbPath } from '../../connection/api.ts';
import { colors } from '../../ui/theme.ts';
import { clock } from './media.ts';

// Poster is a recording's still: its poster frame under a play mark.
export function Poster({ item, style, small }: { item: T.MediaItem; style?: StyleProp<ViewStyle>; small?: boolean }) {
  const [failed, setFailed] = useState(false);
  const length = clock(item.meta?.duration);
  return (
    <View style={[styles.poster, style]}>
      {!failed && <Image source={mediaSource(mediaThumbPath(item.id))} style={StyleSheet.absoluteFill} contentFit="cover" onError={() => setFailed(true)} accessibilityLabel={item.name} />}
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
      <Image
        source={mediaSource(full ? mediaFilePath(item.id) : mediaThumbPath(item.id))}
        style={StyleSheet.absoluteFill}
        contentFit={fit}
        contentPosition="top"
        onError={() => setFull(true)}
        accessibilityLabel={item.name}
      />
    </View>
  );
}

const styles = StyleSheet.create({
  poster: { overflow: 'hidden', alignItems: 'center', justifyContent: 'center', backgroundColor: colors.raised },
  play: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center', backgroundColor: 'rgba(0,0,0,0.6)', borderWidth: 1, borderColor: 'rgba(255,255,255,0.18)' },
  playSmall: { width: 32, height: 32, borderRadius: 16 },
  playIcon: { marginLeft: 2 },
  length: { position: 'absolute', right: 6, bottom: 6, borderRadius: 5, backgroundColor: 'rgba(0,0,0,0.7)', paddingHorizontal: 5, paddingVertical: 1 },
  lengthText: { color: '#fff', fontSize: 10.5, fontWeight: '600', fontVariant: ['tabular-nums'] },
});
