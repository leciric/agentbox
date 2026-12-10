// Merging a pull request from the phone, as the review and the Pull requests
// screen both offer it: what stands in the way, the split Merge button with
// the method the phone remembers (#329), and the one confirmation every merge
// from a phone goes through, at once or when green; the daemon refuses a
// phone's merge that doesn't say it was confirmed (lanAPI in
// internal/daemon/lan.go).
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ChevronDown, Clock, GitMerge } from 'lucide-react-native';
import { Alert, Pressable, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { confirmThen } from '../../ui/confirm.ts';
import { Button } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { mergeBlock, pickMethod, rememberMethod, useMergeMethod } from './merge.ts';

type Method = 'merge' | 'squash' | 'rebase';
type Translate = ReturnType<typeof useT>;

export const methodsOf = (pulls: T.ProjectPullRequests | undefined) => (pulls?.mergeMethods?.length ? pulls.mergeMethods : ['squash', 'merge', 'rebase']);

// confirmMerge asks before a merge: which pull request, how and into what.
// whenGreen asks it of a merge the daemon makes once the checks pass.
export function confirmMerge(t: Translate, pr: T.PullRequest, method: string, onYes: () => void, whenGreen = false): void {
  confirmThen(
    whenGreen ? t('mobile.pulls.whenGreenAsk', { number: pr.number }) : t('review.mergeAsk', { number: pr.number }),
    `${pr.title}\n${t(`memory.pulls.method.${method as Method}`)} → ${pr.baseBranch ?? ''}${whenGreen ? `\n\n${t('review.mergeWhenGreen.why')}` : ''}`,
    whenGreen ? t('review.mergeWhenGreen.short') : t('web.phone.merge'),
    t('common.cancel'),
    onYes,
  );
}

// MergeControls are an open pull request's Merge button, its method picker,
// and, when whenGreen is given (the caller decides it's offered, pullRules.ts
// whenGreen), Merge when green: the agent and its work it resolves, when the
// pull request is an agent's waiting in the review.
export function MergeControls({
  project,
  pr,
  pulls,
  mayMerge,
  whenGreen,
}: {
  project: string;
  pr: T.PullRequest;
  pulls?: T.ProjectPullRequests;
  mayMerge: boolean;
  whenGreen?: { agent: string; fingerprint: string };
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const remembered = useMergeMethod();
  const methods = methodsOf(pulls);
  const method = pickMethod(methods, remembered);
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['review', project] });
    void queryClient.invalidateQueries({ queryKey: ['pulls', project] });
  };
  const merge = useMutation({
    mutationFn: (m: string) => api.merge(project, pr.number, m),
    onSuccess: (_, m) => {
      void rememberMethod(m);
      Alert.alert(t('web.phone.merged', { number: pr.number }));
      refresh();
    },
    onError: (err) => Alert.alert(err instanceof Error ? err.message : String(err)),
  });
  const green = useMutation({
    mutationFn: (m: string) => api.mergeWhenGreen(project, pr.number, { method: m, agent: whenGreen?.agent ?? '', fingerprint: whenGreen?.fingerprint ?? '' }),
    onSuccess: (mark, m) => {
      void rememberMethod(m);
      Alert.alert(t('review.mergeWhenGreen.queued', { number: mark.number ?? pr.number }));
      refresh();
    },
    onError: (err) => Alert.alert(t('review.mergeWhenGreen.failed', { error: err instanceof Error ? err.message : String(err) })),
  });
  const block = mergeBlock(pr, pulls);
  const busy = merge.isPending || green.isPending;
  const chooseMethod = () =>
    Alert.alert(t('mobile.review.method'), undefined, [
      ...methods.map((m) => ({ text: t(`memory.pulls.method.${m as Method}`), onPress: () => confirmMerge(t, pr, m, () => merge.mutate(m)) })),
      { text: t('common.cancel'), style: 'cancel' as const },
    ]);
  return (
    <>
      {block && <Text style={styles.block}>{t(`review.mergeBlocked.${block}`, { base: pr.baseBranch ?? '' })}</Text>}
      {mayMerge && pr.state === 'open' && (
        <View style={styles.split}>
          <Button
            label={`${t('web.phone.merge')} · ${t(`memory.pulls.method.${method as Method}`)}`}
            icon={GitMerge}
            busy={merge.isPending}
            disabled={!!block || green.isPending}
            onPress={() => confirmMerge(t, pr, method, () => merge.mutate(method))}
            style={styles.splitMain}
          />
          {methods.length > 1 && (
            <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.review.method')} onPress={chooseMethod} disabled={!!block || busy} style={[styles.splitMore, !!block && { opacity: 0.5 }]}>
              <ChevronDown size={16} color={colors.title} />
            </Pressable>
          )}
        </View>
      )}
      {whenGreen && (
        <Button
          kind="secondary"
          label={t('review.mergeWhenGreenNumber', { number: pr.number })}
          icon={Clock}
          busy={green.isPending}
          disabled={merge.isPending}
          onPress={() => confirmMerge(t, pr, method, () => green.mutate(method), true)}
        />
      )}
    </>
  );
}

const styles = StyleSheet.create({
  block: { color: colors.amber, fontSize: 12 },
  split: { flexDirection: 'row', gap: 1, marginTop: 4 },
  splitMain: { flex: 1, borderTopRightRadius: 0, borderBottomRightRadius: 0 },
  splitMore: { width: 44, alignItems: 'center', justifyContent: 'center', backgroundColor: colors.brand500, borderTopRightRadius: 12, borderBottomRightRadius: 12 },
});
