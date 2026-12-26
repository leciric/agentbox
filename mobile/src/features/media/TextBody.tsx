// A media item as text in the viewer: a note, or the start of a log, a test
// report or a file that is text, read when it comes on screen. Drawn a few
// lines at a time (textBlocks), as a log is thousands.
import { useQuery } from '@tanstack/react-query';
import { ActivityIndicator, FlatList, StyleSheet, Text, View } from 'react-native';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import type * as T from '../../shared/api.ts';
import { humanBytes } from '../../shared/machine.ts';
import { Note } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { textBlocks, textLimit } from './media.ts';
import { kindIcons, kindOf } from './MediaTile.tsx';

export function TextBody({ item, active }: { item: T.MediaItem; active: boolean }) {
  const t = useT();
  const note = item.kind === 'note';
  const cut = !note && item.size > textLimit;
  const read = useQuery({
    queryKey: ['mediaText', item.id],
    queryFn: () => api.mediaText(item.id, textLimit).then((text) => textBlocks(text, cut)),
    enabled: active && !note,
    staleTime: Infinity,
  });
  const blocks = note ? textBlocks(item.text ?? '', false) : read.data;
  if (!blocks) return <View style={styles.wait}>{read.error ? <Note tone="error">{read.error.message}</Note> : <ActivityIndicator color={colors.muted} />}</View>;
  return (
    <FlatList
      data={blocks}
      keyExtractor={(_, i) => String(i)}
      style={styles.root}
      contentContainerStyle={styles.content}
      renderItem={({ item: block }) => (
        <Text selectable style={note ? styles.note : [mono, styles.code]}>
          {block}
        </Text>
      )}
      ListFooterComponent={cut ? <Text style={styles.cut}>{t('mobile.media.cut', { read: humanBytes(textLimit), size: humanBytes(item.size) })}</Text> : null}
      testID="media-text"
    />
  );
}

// Elsewhere is an item the phone leaves to the computer: a report that is a
// web page, or a file it can't draw.
export function Elsewhere({ item, page }: { item: T.MediaItem; page: boolean }) {
  const t = useT();
  const Icon = kindIcons[kindOf(item.kind)];
  return (
    <View style={styles.elsewhere} testID="media-elsewhere">
      <Icon size={30} color={colors.faint} />
      <Text style={styles.name}>{item.name}</Text>
      {item.size > 0 && <Text style={styles.size}>{humanBytes(item.size)}</Text>}
      <Text style={styles.body}>{t(page ? 'web.phone.mediaReportElsewhere' : 'mobile.media.fileElsewhere')}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, width: '100%' },
  content: { padding: 16 },
  wait: { padding: 24 },
  note: { color: colors.secondary, fontSize: 15, lineHeight: 23 },
  code: { color: colors.secondary, fontSize: 11.5, lineHeight: 17 },
  cut: { color: colors.subtle, fontSize: 12, lineHeight: 17, paddingTop: 14 },
  elsewhere: { alignItems: 'center', gap: 8, padding: 32 },
  name: { color: colors.secondary, fontSize: 15, fontWeight: '600', textAlign: 'center' },
  size: { color: colors.subtle, fontSize: 12 },
  body: { color: colors.subtle, fontSize: 13, textAlign: 'center', lineHeight: 18 },
});
