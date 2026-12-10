// ChangesLink opens the Changes screen from a card: an agent's in the review,
// a pull request's under it. It says what changed in counts, as the card did
// before it could show the files.
import { useRouter } from 'expo-router';
import { ChevronRight, FileDiff } from '../../ui/lucide.tsx';
import { Pressable, StyleSheet, Text } from 'react-native';
import { colors } from '../../ui/theme.ts';
import { changesHref, type Source } from './diff.ts';

export function ChangesLink({ source, label, added, removed }: { source: Source; label: string; added?: number; removed?: number }) {
  const router = useRouter();
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={label} onPress={() => router.push(changesHref(source))} style={({ pressed }) => [styles.link, pressed && { opacity: 0.7 }]}>
      <FileDiff size={15} color={colors.brand300} />
      <Text style={styles.text} numberOfLines={1}>
        {label}
        {added !== undefined && (
          <>
            {'  '}
            <Text style={{ color: colors.emerald }}>+{added}</Text> <Text style={{ color: colors.rose }}>−{removed ?? 0}</Text>
          </>
        )}
      </Text>
      <ChevronRight size={16} color={colors.subtle} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  link: { flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 40, paddingHorizontal: 12, borderRadius: 12, backgroundColor: colors.raised, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  text: { flex: 1, color: colors.secondary, fontSize: 13, fontWeight: '500' },
});
