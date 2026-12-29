// A project's pull requests on the phone, beyond the review queue, as the
// desktop's Pull requests tab shows them (PullRequestsPanel.tsx): open,
// closed and merged, or all, and the ones the project's GitHub account
// opened; each with its state, checks, labels in GitHub's colours, and
// whether it waits to be merged when green (MergeWhenGreen.tsx). Tapping one
// opens it in place: its check runs, its labels to change, what it changes,
// and merging it, at once or when green, with the review's own confirmation
// (MergeControls.tsx). Labels and merging are the "merge" scope's.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocalSearchParams } from 'expo-router';
import { ChevronDown, ChevronUp, CircleAlert, CircleCheck, CircleDot, CircleMinus, Clock, GitPullRequest, Tag } from '../../ui/lucide.tsx';
import { useState } from 'react';
import { ActivityIndicator, Alert, Linking, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import * as T from '../../shared/api.ts';
import { api } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { formatDateTime, useT } from '../../lib/i18n.tsx';
import { ErrorBoundary } from '../../ui/ErrorBoundary.tsx';
import { PrChip, ProjectIcon } from '../../ui/icons.tsx';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { Sheet, SheetRow } from '../../ui/Sheet.tsx';
import { colors } from '../../ui/theme.ts';
import { ChangesLink } from '../changes/ChangesLink.tsx';
import { MergeControls } from '../review/MergeControls.tsx';
import { checkCounts, labelColors, runTone, shown, toggled, waitKey, whenGreen, type PullsState, type RunTone } from './pullRules.ts';

const filters: { state: PullsState; key: 'memory.pulls.filter.open' | 'memory.pulls.filter.closed' | 'memory.pulls.filter.all' }[] = [
  { state: 'open', key: 'memory.pulls.filter.open' },
  { state: 'closed', key: 'memory.pulls.filter.closed' },
  { state: 'all', key: 'memory.pulls.filter.all' },
];

export function PullsScreen() {
  const t = useT();
  const { project } = useLocalSearchParams<{ project: string }>();
  const queryClient = useQueryClient();
  const session = useSession();
  const mayMerge = can(session, 'merge');
  const pulls = useQuery({ queryKey: ['pulls', project], queryFn: () => api.pulls(project) });
  const review = useQuery({ queryKey: ['review', project], queryFn: () => api.readyToReview(project) });
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const p = useQuery({ queryKey: ['projects'], queryFn: api.projects }).data?.find((x) => x.name === project);
  const [refreshing, setRefreshing] = useState(false);
  const [state, setState] = useState<PullsState>('open');
  const [mine, setMine] = useState(false);
  const [open, setOpen] = useState<number | null>(null);
  const login = pulls.data?.githubLogin;
  const list = shown(pulls.data?.pullRequests ?? [], state, mine, login);
  // As last read until GitHub answers; that it can't be reached needs no second note.
  const readAt = pulls.data?.stale ? pulls.data.fetchedAt : undefined;
  const error = readAt && pulls.data?.githubError?.kind === T.GitHubOtherErr ? undefined : pulls.data?.githubError;
  return (
    <View style={styles.root}>
      <ScreenHeader title={t('mobile.pulls.title')} subtitle={p?.displayName || project} icon={p && <ProjectIcon project={p} size={28} />} />
      <ScrollView
        contentContainerStyle={styles.content}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void Promise.all([
                api.pulls(project, true).then((next) => queryClient.setQueryData(['pulls', project], next)),
                queryClient.invalidateQueries({ queryKey: ['pull', project] }),
                queryClient.invalidateQueries({ queryKey: ['review', project] }),
              ]).finally(() => setRefreshing(false));
            }}
          />
        }
      >
        <View style={styles.filters}>
          {filters.map((f) => (
            <Chip key={f.state} label={t(f.key)} on={state === f.state} onPress={() => setState(f.state)} />
          ))}
          {login ? <Chip label={t('memory.pulls.filter.mine')} on={mine} onPress={() => setMine(!mine)} /> : null}
        </View>
        {!mayMerge && <Note>{t('mobile.review.noMergeScope')}</Note>}
        {pulls.isPending && <ActivityIndicator color={colors.muted} />}
        {pulls.error && !pulls.data && <Note tone="error">{pulls.error.message}</Note>}
        {error && <Note tone="error">{t('mobile.pulls.unavailable', { error: error.message || error.kind })}</Note>}
        {readAt && <Note>{t('lastRead.note', { date: formatDateTime(readAt), source: 'GitHub' })}</Note>}
        {pulls.data && list.length === 0 && (
          <View style={styles.emptyBox}>
            <GitPullRequest size={28} color={colors.faint} />
            <Text style={styles.empty}>{t('mobile.pulls.empty')}</Text>
          </View>
        )}
        {list.map((pr) => {
          const item = review.data?.items.find((i) => i.pr?.number === pr.number);
          return (
            <ErrorBoundary key={pr.number} label={t('mobile.error.row')} resetKey={pr}>
              <PullCard
                project={project}
                pr={pr}
                pulls={pulls.data}
                mayMerge={mayMerge}
                open={open === pr.number}
                onToggle={() => setOpen(open === pr.number ? null : pr.number)}
                green={whenGreen(pr, pulls.data, !!settings.data?.mergeWhenGreen, mayMerge) ? { agent: item?.agent ?? '', fingerprint: item?.fingerprint ?? '' } : undefined}
              />
            </ErrorBoundary>
          );
        })}
      </ScrollView>
    </View>
  );
}

function Chip({ label, on, onPress }: { label: string; on: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" accessibilityState={{ selected: on }} onPress={onPress} style={[styles.chip, on && styles.chipOn]}>
      <Text style={[styles.chipText, on && { color: colors.title }]}>{label}</Text>
    </Pressable>
  );
}

function PullCard({
  project,
  pr,
  pulls,
  mayMerge,
  open,
  onToggle,
  green,
}: {
  project: string;
  pr: T.PullRequest;
  pulls?: T.ProjectPullRequests;
  mayMerge: boolean;
  open: boolean;
  onToggle: () => void;
  green?: { agent: string; fingerprint: string };
}) {
  const t = useT();
  const [picking, setPicking] = useState(false);
  // From a stranger's fork, which only the desktop app allows.
  const untrusted = pr.state === 'open' && pr.from?.trust === 'untrusted';
  const facts = [
    pr.author ? t('mobile.pulls.by', { author: pr.author }) : '',
    pr.draft ? t('memory.pulls.draft') : t(`memory.pulls.state.${pr.state as 'open' | 'merged' | 'closed'}`),
    pr.checks ? t('memory.pulls.checks', { state: t(`memory.pulls.checks.${pr.checks as 'passing' | 'failing' | 'pending'}`) }) : '',
    pr.additions !== undefined ? `+${pr.additions} −${pr.deletions ?? 0}` : '',
  ].filter(Boolean);
  return (
    <View style={styles.card} testID={`pull-${pr.number}`}>
      <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} onPress={onToggle} style={styles.cardHead}>
        <PrChip pr={pr} />
        <Text style={styles.title} numberOfLines={open ? undefined : 2}>
          {pr.title}
        </Text>
        {open ? <ChevronUp size={18} color={colors.faint} /> : <ChevronDown size={18} color={colors.faint} />}
      </Pressable>
      <Text style={styles.sub}>{facts.join(' · ')}</Text>
      {(pr.conflict || pr.review === 'changes_requested' || untrusted) && (
        <View style={styles.badges}>
          {untrusted && <Text style={[styles.badge, { color: colors.amber, backgroundColor: colors.amberSoft }]}>{t('pulls.fork.untrusted')}</Text>}
          {pr.conflict && <Text style={[styles.badge, { color: colors.rose, backgroundColor: colors.roseSoft }]}>{t('memory.pulls.conflicts')}</Text>}
          {pr.review === 'changes_requested' && <Text style={[styles.badge, { color: colors.amber, backgroundColor: colors.amberSoft }]}>{t('memory.pulls.changesRequested')}</Text>}
        </View>
      )}
      {(pr.labels?.length ?? 0) > 0 && (
        <View style={styles.labels}>
          {pr.labels!.map((l) => (
            <LabelPill key={l.name} label={l} />
          ))}
        </View>
      )}
      {pr.mergeWhenGreen && <MergeWhenGreenNote project={project} mark={pr.mergeWhenGreen} mayMerge={mayMerge} />}
      {open && (
        <View style={styles.more}>
          <Checks project={project} pr={pr} />
          {mayMerge ? (
            <Pressable accessibilityRole="button" onPress={() => setPicking(true)} style={({ pressed }) => [styles.link, pressed && { opacity: 0.7 }]} testID={`pull-${pr.number}-labels`}>
              <Tag size={15} color={colors.brand300} />
              <Text style={styles.linkText}>{pr.labels?.length ? t('memory.pulls.labels.edit') : t('memory.pulls.labels.add')}</Text>
            </Pressable>
          ) : null}
          <ChangesLink source={{ project, pr: pr.number }} label={t('mobile.changes.openPull')} />
          <MergeControls project={project} pr={pr} pulls={pulls} mayMerge={mayMerge} whenGreen={green} />
        </View>
      )}
      {picking && <LabelSheet project={project} pr={pr} onClose={() => setPicking(false)} />}
    </View>
  );
}

function LabelPill({ label }: { label: T.Label }) {
  const c = labelColors(label.color);
  return (
    <Text style={[styles.label, { backgroundColor: c.bg, borderColor: c.border, color: c.text }]} numberOfLines={1}>
      {label.name}
    </Text>
  );
}

// MergeWhenGreenNote is what a pull request waiting to merge when green waits
// on, or why it was given up, and the way out of each: Cancel or Dismiss.
function MergeWhenGreenNote({ project, mark, mayMerge }: { project: string; mark: T.MergeWhenGreen; mayMerge: boolean }) {
  const t = useT();
  const queryClient = useQueryClient();
  const cancel = useMutation({
    mutationFn: () => api.cancelMergeWhenGreen(project, mark.number),
    onSuccess: () => {
      if (!mark.error) Alert.alert(t('review.mergeWhenGreen.cancelled', { number: mark.number }));
    },
    onError: (err) => Alert.alert(err.message),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ['pulls', project] });
      void queryClient.invalidateQueries({ queryKey: ['review', project] });
    },
  });
  const failed = !!mark.error;
  const wait = waitKey(mark);
  const waitText = wait ? (mark.detail && mark.waiting !== 'conflict' ? `${t(wait)} (${mark.detail})` : t(wait)) : undefined;
  const text = failed
    ? t('review.mergeWhenGreen.notMerged', { error: mark.error ?? '' })
    : waitText
      ? t('review.mergeWhenGreen.waiting', { number: mark.number, wait: waitText })
      : t('review.mergeWhenGreen.pending', { number: mark.number });
  const Icon = failed ? CircleAlert : Clock;
  return (
    <View style={[styles.mark, { backgroundColor: failed ? colors.roseSoft : colors.amberSoft }]}>
      <Icon size={15} color={failed ? colors.rose : colors.amber} />
      <Text style={[styles.markText, { color: failed ? colors.rose : colors.amber }]}>{text}</Text>
      {mayMerge && (
        <Pressable accessibilityRole="button" disabled={cancel.isPending} onPress={() => cancel.mutate()} hitSlop={6} style={styles.markButton}>
          {cancel.isPending ? <ActivityIndicator size="small" color={colors.secondary} /> : <Text style={styles.markButtonText}>{t(failed ? 'review.mergeWhenGreen.dismiss' : 'review.mergeWhenGreen.cancel')}</Text>}
        </Pressable>
      )}
    </View>
  );
}

const runIcon: Record<RunTone, { Icon: typeof CircleCheck; color: string }> = {
  failing: { Icon: CircleAlert, color: colors.rose },
  pending: { Icon: CircleDot, color: colors.amber },
  passing: { Icon: CircleCheck, color: colors.emerald },
  skipped: { Icon: CircleMinus, color: colors.subtle },
};

// Checks are a pull request's check runs, read when it's opened: failing
// first, each opening on GitHub.
function Checks({ project, pr }: { project: string; pr: T.PullRequest }) {
  const t = useT();
  const detail = useQuery({ queryKey: ['pull', project, pr.number, pr.headSha ?? ''], queryFn: () => api.pull(project, pr.number) });
  const runs = detail.data?.checkRuns ?? [];
  const { sorted, counts } = checkCounts(runs);
  return (
    <View style={styles.checks}>
      <Text style={styles.section}>{t('mobile.pulls.checks')}</Text>
      {detail.isPending && <Text style={styles.sub}>{t('mobile.pulls.checksLoading')}</Text>}
      {detail.error && !detail.data && <Text style={[styles.sub, { color: colors.rose }]}>{detail.error.message}</Text>}
      {detail.data?.stale && detail.data.fetchedAt && <Text style={styles.sub}>{t('lastRead.note', { date: formatDateTime(detail.data.fetchedAt), source: 'GitHub' })}</Text>}
      {detail.data && runs.length === 0 && <Text style={styles.sub}>{t('mobile.pulls.noChecks')}</Text>}
      {runs.length > 0 && <Text style={styles.sub}>{t('mobile.pulls.checkCounts', counts)}</Text>}
      {sorted.map((run) => {
        const { Icon, color } = runIcon[runTone(run)];
        return (
          <Pressable key={run.name} accessibilityRole="link" disabled={!run.url} onPress={() => run.url && void Linking.openURL(run.url)} style={styles.run}>
            <Icon size={15} color={color} />
            <Text style={styles.runName} numberOfLines={1}>
              {run.name}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}

// LabelSheet lists the repository's labels, each put on or taken off with a
// tap: shown at once, put right by what GitHub answers.
function LabelSheet({ project, pr, onClose }: { project: string; pr: T.PullRequest; onClose: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const all = useQuery({ queryKey: ['labels', project], queryFn: () => api.labels(project), staleTime: 5 * 60_000 });
  const setLabels = (labels: T.Label[]) =>
    queryClient.setQueryData<T.ProjectPullRequests>(['pulls', project], (d) => d && { ...d, pullRequests: d.pullRequests.map((x) => (x.number === pr.number ? { ...x, labels } : x)) });
  const edit = useMutation({
    mutationFn: ({ label, on }: { label: T.Label; on: boolean }) => api.editLabels(project, pr.number, on ? { add: [label.name] } : { remove: [label.name] }),
    onMutate: ({ label, on }) => setLabels(toggled(pr.labels ?? [], label, on)),
    onSuccess: (labels) => setLabels(labels),
    onError: (err) => {
      Alert.alert(t('memory.pulls.labels.failed', { number: pr.number, error: err.message }));
      void queryClient.invalidateQueries({ queryKey: ['pulls', project] });
    },
  });
  const has = (l: T.Label) => (pr.labels ?? []).some((a) => a.name === l.name);
  const labels = all.data?.labels ?? [];
  return (
    <Sheet open onClose={onClose} label={t('memory.pulls.labels.edit')} title={`${t('memory.pulls.labels.edit')} · #${pr.number}`}>
      {all.isPending && <SheetRow label={t('memory.pulls.labels.loading')} disabled onPress={() => {}} />}
      {all.error && <SheetRow label={t('memory.pulls.labels.unavailable', { error: all.error.message })} disabled onPress={() => {}} />}
      {all.data && labels.length === 0 && <SheetRow label={t('memory.pulls.labels.none')} disabled onPress={() => {}} />}
      {labels.map((l) => (
        <SheetRow
          key={l.name}
          label={l.name}
          note={l.description}
          selected={has(l)}
          icon={<View style={[styles.swatch, { backgroundColor: labelColors(l.color).border }]} />}
          onPress={() => edit.mutate({ label: l, on: !has(l) })}
          testID={`label-${l.name}`}
        />
      ))}
    </Sheet>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  content: { padding: 12, gap: 12, paddingBottom: 40 },
  filters: { flexDirection: 'row', flexWrap: 'wrap', gap: 6 },
  chip: { borderRadius: 999, paddingHorizontal: 12, paddingVertical: 6, backgroundColor: colors.raised, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  chipOn: { backgroundColor: colors.brandSoft, borderColor: colors.brand400 },
  chipText: { color: colors.muted, fontSize: 13, fontWeight: '500' },
  emptyBox: { alignItems: 'center', gap: 8, padding: 24 },
  empty: { color: colors.subtle, fontSize: 14, textAlign: 'center' },
  card: { borderRadius: 16, backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.line, padding: 14, gap: 8 },
  cardHead: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  title: { flex: 1, color: colors.primary, fontSize: 15, fontWeight: '500' },
  sub: { color: colors.subtle, fontSize: 12 },
  badges: { flexDirection: 'row', flexWrap: 'wrap', gap: 6 },
  badge: { fontSize: 11, fontWeight: '600', borderRadius: 6, paddingHorizontal: 6, paddingVertical: 2, overflow: 'hidden' },
  labels: { flexDirection: 'row', flexWrap: 'wrap', gap: 4 },
  label: { maxWidth: '100%', fontSize: 11, fontWeight: '500', borderRadius: 999, borderWidth: 1, paddingHorizontal: 8, paddingVertical: 2, overflow: 'hidden' },
  mark: { flexDirection: 'row', alignItems: 'center', gap: 8, borderRadius: 10, paddingHorizontal: 10, paddingVertical: 8 },
  markText: { flex: 1, fontSize: 12 },
  markButton: { paddingHorizontal: 8, paddingVertical: 4, borderRadius: 8, backgroundColor: colors.raised },
  markButtonText: { color: colors.secondary, fontSize: 12, fontWeight: '600' },
  more: { gap: 10, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.line, paddingTop: 10 },
  checks: { gap: 4 },
  section: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3 },
  run: { flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 28 },
  runName: { flex: 1, color: colors.secondary, fontSize: 13 },
  link: { flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 40, paddingHorizontal: 12, borderRadius: 12, backgroundColor: colors.raised, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  linkText: { flex: 1, color: colors.secondary, fontSize: 13, fontWeight: '500' },
  swatch: { width: 14, height: 14, borderRadius: 7 },
});
