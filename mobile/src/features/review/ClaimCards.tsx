// The case on the phone (L5 of the Case Review): the agent's claims as
// cards, one at a time, each with its proof as large as the screen allows
// (a tap opens it full screen), how we know it, and Right and Wrong, as the
// desktop's review walks them. A sideways swipe moves between cards; Right
// goes on to the next. A claim nothing shows says so. The marks are the
// desktop's too: the daemon keeps them against the finish they're on, and
// what's marked wrong goes back with Send back from either.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Image } from 'expo-image';
import { Check, CircleAlert, Play, X } from 'lucide-react-native';
import { useRef, useState } from 'react';
import { Alert, Modal, PanResponder, Pressable, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api, mediaFilePath, mediaSource } from '../../connection/api.ts';
import { useT, type MessageKey } from '../../lib/i18n.tsx';
import { Button } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { clamp, firstToMark, proofOf, standingOf, withMark, type Standing } from './claims.ts';

const standingKey: Record<Standing, MessageKey> = {
  yes: 'review.claims.yes',
  no: 'review.claims.no',
  checked: 'review.claims.checked',
  shown: 'review.claims.shown',
  said: 'review.claims.said',
  failed: 'review.claims.failed',
};
const standingColor: Record<Standing, string> = { yes: colors.emerald, no: colors.rose, checked: colors.emerald, shown: colors.muted, said: colors.amber, failed: colors.rose };

export function ClaimCards({ item, media, mayAnswer }: { item: T.ReviewItem; media: readonly T.MediaItem[]; mayAnswer: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const key = ['case', item.ref];
  // An older AgentBox doesn't let a phone read the case: the review is then
  // the one without claims, as before.
  const theCase = useQuery({ queryKey: key, queryFn: () => api.reviewCase(item.ref), retry: false });
  const claims = theCase.data?.claims ?? [];
  const [at, setAt] = useState<number | null>(null);
  const i = clamp(at ?? firstToMark(claims), claims.length);
  const go = (by: number) => setAt(clamp(i + by, claims.length));
  const goRef = useRef(go);
  goRef.current = go;
  const across = (g: { dx: number; dy: number }) => Math.abs(g.dx) > 12 && Math.abs(g.dx) > Math.abs(g.dy);
  const swipe = useRef(
    PanResponder.create({
      onMoveShouldSetPanResponder: (_, g) => across(g),
      onMoveShouldSetPanResponderCapture: (_, g) => across(g),
      onPanResponderRelease: (_, g) => {
        if (Math.abs(g.dx) > 50) goRef.current(g.dx < 0 ? 1 : -1);
      },
    }),
  ).current;
  const mark = useMutation({
    mutationFn: ({ id, value }: { id: string; value: string }) => api.markClaim(item.ref, { finish: theCase.data?.finish ?? '', claim: id, mark: value }),
    onMutate: ({ id, value }) => {
      const was = queryClient.getQueryData<T.ReviewCase>(key);
      if (was) queryClient.setQueryData<T.ReviewCase>(key, { ...was, claims: withMark(was.claims, id, value) });
      return was;
    },
    onError: (err, _, was) => {
      if (was) queryClient.setQueryData(key, was);
      Alert.alert(t('review.failed', { error: err instanceof Error ? err.message : String(err) }));
    },
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ['review', item.project] }),
  });
  const [full, setFull] = useState<T.MediaItem | null>(null);
  if (!claims.length) return null;
  const claim = claims[i];
  const standing = standingOf(claim);
  const proof = proofOf(claim, media);
  const shown = proof[0];
  const set = (value: 'y' | 'n') => {
    const next = claim.mark === value ? '' : value;
    mark.mutate({ id: claim.id, value: next });
    if (next === 'y' && i < claims.length - 1) go(1);
  };
  const gaps = theCase.data?.gaps ?? [];
  return (
    <View style={styles.deck} {...swipe.panHandlers} testID="review-claims">
      <View style={styles.head}>
        <Text style={styles.section}>{t('review.claims.title')}</Text>
        <Text style={styles.sub}>{t('review.claims.marked', { marked: claims.filter((c) => c.mark).length, count: claims.length })}</Text>
      </View>
      <View style={styles.card} testID={`review-claim-${claim.id}`}>
        <Text style={styles.sub}>
          {t('review.claims.position', { n: i + 1, count: claims.length })} · <Text style={{ color: standingColor[standing] }}>{t(standingKey[standing])}</Text>
        </Text>
        <Text style={styles.text}>{claim.text}</Text>
        {shown ? (
          <Pressable onPress={() => setFull(shown)} accessibilityRole="imagebutton" accessibilityLabel={`${shown.name}. ${t('mobile.review.claims.full')}`}>
            <Proof m={shown} style={styles.proof} />
            {proof.length > 1 && (
              <View style={styles.more}>
                <Text style={styles.moreText}>+{proof.length - 1}</Text>
              </View>
            )}
          </Pressable>
        ) : (
          <View style={styles.gap}>
            <CircleAlert size={18} color={colors.amber} />
            <Text style={styles.gapText}>{t(claim.status === 'checked' || claim.status === 'failed' ? 'mobile.review.claims.inCode' : 'mobile.review.claims.nothing')}</Text>
          </View>
        )}
        {claim.reviewer ? (
          <Text style={styles.reviewer}>
            <Text style={styles.sub}>{t('review.claims.reviewerSaid')} </Text>
            {claim.reviewer}
          </Text>
        ) : null}
        <Text style={styles.sub}>{t(claim.by === 'agent' ? 'review.claims.byAgent' : claim.by === 'reviewer' || theCase.data?.source === 'reviewer' ? 'review.claims.byReviewer' : 'review.claims.byInferred')}</Text>
        {mayAnswer && (
          <View style={styles.row}>
            <Button kind={claim.mark === 'n' ? 'danger' : 'secondary'} label={t('review.claims.wrong')} icon={X} onPress={() => set('n')} style={styles.flex} />
            <Button kind={claim.mark === 'y' ? 'primary' : 'secondary'} label={t('review.claims.right')} icon={Check} onPress={() => set('y')} style={styles.flex} />
          </View>
        )}
      </View>
      <View style={styles.dots} accessibilityLabel={t('mobile.review.claims.swipe')}>
        {claims.map((c, n) => (
          <Pressable key={c.id} onPress={() => setAt(n)} hitSlop={6} accessibilityRole="button" accessibilityLabel={t('review.claims.position', { n: n + 1, count: claims.length })}>
            <View style={[styles.dot, { backgroundColor: standingColor[standingOf(c)] }, n === i && styles.dotOn]} />
          </Pressable>
        ))}
      </View>
      {gaps.length > 0 && (
        <View style={styles.gaps}>
          <Text style={[styles.section, { color: colors.amber }]}>{t('review.claims.gaps')}</Text>
          {gaps.map((g) => (
            <Text key={g} style={styles.gapText}>
              {g}
            </Text>
          ))}
        </View>
      )}
      <Modal visible={!!full} transparent animationType="fade" onRequestClose={() => setFull(null)}>
        <Pressable style={styles.full} onPress={() => setFull(null)} accessibilityRole="button" accessibilityLabel={t('common.close')}>
          {full && <Proof m={full} style={styles.fullImage} />}
          {full && <Text style={styles.fullName}>{full.name}</Text>}
        </Pressable>
      </Modal>
    </View>
  );
}

// Proof is one piece of media: a screenshot as it is, a recording as its
// poster with a play mark (the Media screen plays it).
function Proof({ m, style }: { m: T.MediaItem; style: object }) {
  const aspect = m.meta?.width && m.meta?.height ? m.meta.width / m.meta.height : 16 / 10;
  if (m.kind === 'recording')
    return (
      <View style={[style, styles.recording, { aspectRatio: aspect }]}>
        <Play size={26} color={colors.secondary} />
      </View>
    );
  return <Image source={mediaSource(mediaFilePath(m.id))} style={[style, { aspectRatio: aspect }]} contentFit="contain" accessibilityLabel={m.name} />;
}

const styles = StyleSheet.create({
  deck: { gap: 8 },
  head: { flexDirection: 'row', alignItems: 'baseline', justifyContent: 'space-between', paddingHorizontal: 4 },
  section: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3 },
  sub: { color: colors.subtle, fontSize: 12 },
  card: { borderRadius: 16, backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.line, padding: 14, gap: 10 },
  text: { color: colors.title, fontSize: 16, fontWeight: '600' },
  proof: { width: '100%', borderRadius: 10, backgroundColor: colors.raised },
  recording: { alignItems: 'center', justifyContent: 'center' },
  more: { position: 'absolute', right: 8, bottom: 8, borderRadius: 6, backgroundColor: 'rgba(0,0,0,0.7)', paddingHorizontal: 6, paddingVertical: 2 },
  moreText: { color: '#fff', fontSize: 11, fontWeight: '600' },
  gap: { flexDirection: 'row', gap: 8, alignItems: 'center', borderRadius: 10, borderWidth: 1, borderStyle: 'dashed', borderColor: colors.line, padding: 14 },
  gapText: { flex: 1, color: colors.secondary, fontSize: 13 },
  reviewer: { color: colors.secondary, fontSize: 13 },
  row: { flexDirection: 'row', gap: 10 },
  flex: { flex: 1 },
  dots: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, justifyContent: 'center' },
  dot: { width: 8, height: 8, borderRadius: 4, opacity: 0.5 },
  dotOn: { opacity: 1, transform: [{ scale: 1.4 }] },
  gaps: { gap: 4, paddingHorizontal: 4 },
  full: { flex: 1, backgroundColor: 'rgba(0,0,0,0.95)', justifyContent: 'center', padding: 8, gap: 8 },
  fullImage: { width: '100%', backgroundColor: 'transparent' },
  fullName: { color: '#fff', fontSize: 12, textAlign: 'center' },
});
