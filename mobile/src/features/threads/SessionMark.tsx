// Where a session stands, in the chips' and the sheets' marks: the desktop's
// SessionStatusMark, GroupSumMark and GroupDot.
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { needsYouCount, sessionStatus, type GroupSum } from '../../shared/sessions.ts';
import { useT } from '../../lib/i18n.tsx';
import { Pin, TriangleAlert } from '../../ui/lucide.tsx';
import { colors, personColors } from '../../ui/theme.ts';

// SumMark is an amber count of what waits on you, a red mark when a chat
// stopped or stalled, a spinner while a lead works, a dot when one said
// something unseen; nothing for none of these.
export function SumMark({ sum }: { sum: GroupSum }) {
  const t = useT();
  if (sum.needsYou > 0) {
    return (
      <View accessibilityLabel={t('sessions.needsYou', { count: sum.needsYou })} style={styles.needs}>
        <Text style={styles.needsText}>{sum.needsYou}</Text>
      </View>
    );
  }
  if (sum.failed) return <TriangleAlert accessibilityLabel={t('sessions.failed')} size={13} color={colors.rose} />;
  if (sum.working) return <ActivityIndicator size="small" color={colors.brand300} style={styles.spin} />;
  if (sum.unread) return <View accessibilityLabel={t('sessions.unread')} style={styles.dot} />;
  return null;
}

// SessionMark is one session's, and a pin when it has no more to say.
export function SessionMark({ session: s, unread }: { session: T.LeadSession; unread: boolean }) {
  const t = useT();
  const status = sessionStatus(s);
  if (status === 'idle' && !unread) return s.pinned ? <Pin size={12} color={colors.muted} accessibilityLabel={t('sessions.pinned')} /> : null;
  return <SumMark sum={{ needsYou: needsYouCount(s), failed: status === 'failed', working: status === 'working', unread }} />;
}

// ColorDot is a tab group's colour, or a session's: one of the session hues.
export const ColorDot = ({ color }: { color: string }) => <View style={[styles.color, { backgroundColor: (personColors as Record<string, string>)[color] ?? colors.subtle }]} />;

const styles = StyleSheet.create({
  spin: { transform: [{ scale: 0.7 }] },
  needs: { minWidth: 16, height: 16, borderRadius: 8, paddingHorizontal: 4, alignItems: 'center', justifyContent: 'center', backgroundColor: colors.amber },
  needsText: { color: '#000', fontSize: 10, fontWeight: '700' },
  dot: { width: 6, height: 6, borderRadius: 3, backgroundColor: colors.brand400 },
  color: { width: 9, height: 9, borderRadius: 5 },
});
