// What an agent changed, or a pull request, read only: its changed files,
// then one file's diff, a file at a time as the desktop's review reads a big
// change (ReadyToReview.tsx's DiffByFile, #963): only the file on screen is
// fetched, and each stays cached once read. The diff is unified, one line
// number beside each line, and wraps to the screen unless Wrap is turned off,
// when it scrolls sideways. After the desktop's chat/ChangedFiles.tsx (the
// list), DiffTable.tsx (the lines) and PullRequestModal.tsx (a pull
// request's files from GitHub). No highlighting, notes or editing: those are
// the computer's.
//
//   /changes/<project>?agent=<name>[&path=<file>]  an agent's, live from its worktree
//   /changes/<project>?pr=<number>[&path=<file>]   a pull request's, from GitHub
import { useQuery } from '@tanstack/react-query';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { ChevronLeft, ChevronRight, WrapText } from '../../ui/lucide.tsx';
import { memo, useMemo, useState } from 'react';
import { ActivityIndicator, FlatList, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View, useWindowDimensions, type ListRenderItem } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { Note, ScreenHeader } from '../../ui/parts.tsx';
import { colors, mono } from '../../ui/theme.ts';
import {
  around,
  changesHref,
  fromPullFiles,
  gutterDigits,
  isPull,
  lineNumber,
  longest,
  parseNumstat,
  parsePatch,
  patchOf,
  shown,
  sourceKey,
  sourceOf,
  splitPath,
  totals,
  type ChangedFile,
  type DiffLine,
  type Source,
} from './diff.ts';

export function ChangesScreen() {
  const t = useT();
  const params = useLocalSearchParams<{ project: string; agent?: string; pr?: string; path?: string }>();
  const source = sourceOf(params);
  const path = Array.isArray(params.path) ? params.path[0] : params.path;
  if (!source) {
    return (
      <View style={styles.root}>
        <ScreenHeader title={t('mobile.changes.title')} />
        <Text style={styles.empty}>{t('review.diffEmpty')}</Text>
      </View>
    );
  }
  return path ? <FileDiffScreen source={source} path={path} /> : <FilesScreen source={source} />;
}

// useChangedFiles is the source's changed files, read once and shared by the
// list and each file's screen (its counts, and the files before and after it).
function useChangedFiles(source: Source) {
  return useQuery({
    queryKey: ['changes', sourceKey(source), 'files'],
    queryFn: async (): Promise<{ files: ChangedFile[]; truncated: boolean }> => {
      if (isPull(source)) {
        const r = await api.pullFiles(source.project, source.pr);
        return { files: fromPullFiles(r.files), truncated: !!r.truncated };
      }
      const files = parseNumstat(await api.diffFiles(`${source.project}/${source.agent}`));
      // A daemon from before ?files=true would send the whole diff, but it
      // refuses a phone its agents' diffs altogether.
      if (!files) throw new Error('not a list of files');
      return { files, truncated: false };
    },
    staleTime: 30_000,
  });
}

// useTitle is what the header names: the agent, or the pull request.
function useTitle(source: Source): { title: string; subtitle?: string } {
  const t = useT();
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: !isPull(source) });
  const pulls = useQuery({ queryKey: ['pulls', source.project], queryFn: () => api.pulls(source.project), enabled: isPull(source) });
  if (isPull(source)) {
    const pr = pulls.data?.pullRequests.find((p) => p.number === source.pr);
    return { title: t('mobile.changes.pullTitle', { number: source.pr }), subtitle: pr?.title || source.project };
  }
  const agent = agents.data?.find((a) => a.ref === `${source.project}/${source.agent}`);
  return { title: t('mobile.changes.agentChanges', { name: agent?.title || source.agent }), subtitle: agent?.title ? `${source.project} · ${source.agent}` : source.project };
}

function FilesScreen({ source }: { source: Source }) {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { title, subtitle } = useTitle(source);
  const query = useChangedFiles(source);
  const [refreshing, setRefreshing] = useState(false);
  const files = query.data?.files;
  const sum = files ? totals(files) : undefined;
  const failed = isPull(source) ? 'pulls.detail.filesFailed' : 'review.diffUnavailable';
  return (
    <View style={styles.root}>
      <ScreenHeader title={title} subtitle={subtitle} />
      <FlatList
        data={files ?? []}
        keyExtractor={(f) => f.path}
        contentContainerStyle={[styles.list, { paddingBottom: insets.bottom + 24 }]}
        refreshControl={
          <RefreshControl
            refreshing={refreshing}
            tintColor={colors.muted}
            onRefresh={() => {
              setRefreshing(true);
              void query.refetch().finally(() => setRefreshing(false));
            }}
          />
        }
        ListHeaderComponent={
          <View style={styles.listHead}>
            {query.isPending && <ActivityIndicator color={colors.muted} />}
            {query.error && !query.data && <Note tone="error">{t(failed, { error: query.error.message })}</Note>}
            {files && sum && (
              <Text style={styles.summary}>
                {t('pulls.detail.files', { count: files.length })} <Text style={styles.added}>+{sum.added}</Text> <Text style={styles.removed}>−{sum.removed}</Text>
              </Text>
            )}
            {query.data?.truncated && <Note>{t('pulls.detail.filesTruncated', { count: files?.length ?? 0 })}</Note>}
          </View>
        }
        ListEmptyComponent={files ? <Text style={styles.empty}>{t('review.diffEmpty')}</Text> : null}
        renderItem={({ item }) => <FileRow file={item} onPress={() => router.push(changesHref(source, item.path))} />}
      />
    </View>
  );
}

// Counts is a file's +/−, or that it's binary.
function Counts({ file }: { file: ChangedFile }) {
  const t = useT();
  if (file.binary) return <Text style={styles.binary}>{t('review.diffBinary')}</Text>;
  return (
    <Text style={styles.counts}>
      <Text style={styles.added}>+{file.added}</Text> <Text style={styles.removed}>−{file.removed}</Text>
    </Text>
  );
}

function FileRow({ file, onPress }: { file: ChangedFile; onPress: () => void }) {
  const { dir, name } = splitPath(file.path);
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={file.path} onPress={onPress} style={({ pressed }) => [styles.file, pressed && { backgroundColor: colors.raised }]}>
      <View style={styles.fileText}>
        <Text style={[mono, styles.fileName]} numberOfLines={1}>
          {name}
        </Text>
        {dir ? (
          <Text style={[mono, styles.fileDir]} numberOfLines={1} ellipsizeMode="head">
            {dir}
          </Text>
        ) : null}
      </View>
      <Counts file={file} />
      <ChevronRight size={16} color={colors.faint} />
    </Pressable>
  );
}

// wrapLines is whether diffs wrap, kept while the app runs as a reader goes
// from file to file.
let wrapLines = true;

function FileDiffScreen({ source, path }: { source: Source; path: string }) {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const [wrap, setWrap] = useState(wrapLines);
  const list = useChangedFiles(source);
  const files = list.data?.files ?? [];
  const { index, prev, next } = around(files, path);
  const file = files[index];
  const { dir, name } = splitPath(path);
  // A file with no patch to show isn't asked for.
  const skip = !!file?.noDiff;
  const diff = useQuery({
    queryKey: ['changes', sourceKey(source), 'file', path],
    queryFn: async () => (isPull(source) ? (await api.pullFileDiff(source.project, source.pr, path)).patch : patchOf(await api.diffFile(`${source.project}/${source.agent}`, path))),
    enabled: !skip,
    staleTime: 30_000,
  });
  const lines = useMemo(() => (diff.data === undefined ? undefined : parsePatch(diff.data)), [diff.data]);
  const go = (to?: ChangedFile) => to && router.replace(changesHref(source, to.path));
  return (
    <View style={styles.root}>
      <ScreenHeader title={name} subtitle={dir || source.project} />
      <View style={styles.bar}>
        <View style={styles.barText}>
          {file && <Counts file={file} />}
          {index >= 0 && <Text style={styles.position}>{t('mobile.changes.position', { n: index + 1, count: files.length })}</Text>}
        </View>
        <Pressable
          accessibilityRole="switch"
          accessibilityState={{ checked: wrap }}
          accessibilityLabel={t('mobile.changes.wrapHint')}
          onPress={() => {
            wrapLines = !wrap;
            setWrap(!wrap);
          }}
          style={[styles.toggle, wrap && styles.toggleOn]}
          hitSlop={6}
        >
          <WrapText size={15} color={wrap ? colors.brand300 : colors.muted} />
          <Text style={[styles.toggleText, wrap && { color: colors.brand300 }]}>{t('mobile.changes.wrap')}</Text>
        </Pressable>
      </View>
      {file?.previousPath && <Text style={[mono, styles.renamed]}>{t('mobile.changes.renamed', { path: file.previousPath })}</Text>}
      <View style={styles.flex}>
        {skip ? (
          <View style={styles.pad}>
            <Note>{file.binary ? t('mobile.changes.binary') : t('pulls.detail.noDiff')}</Note>
          </View>
        ) : diff.error && diff.data === undefined ? (
          <View style={styles.pad}>
            <Note tone="error">{t(isPull(source) ? 'pulls.detail.diffFailed' : 'review.diffUnavailable', { error: diff.error.message })}</Note>
          </View>
        ) : !lines ? (
          <ActivityIndicator color={colors.muted} style={styles.pad} />
        ) : lines.length === 0 ? (
          <Text style={styles.empty}>{file?.binary ? t('mobile.changes.binary') : t('review.diffEmpty')}</Text>
        ) : (
          <DiffLines key={path} lines={lines} wrap={wrap} />
        )}
      </View>
      {files.length > 1 && (
        <View style={[styles.footer, { paddingBottom: insets.bottom + 8 }]}>
          <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.changes.previous')} disabled={!prev} onPress={() => go(prev)} style={[styles.step, !prev && styles.off]}>
            <ChevronLeft size={18} color={colors.secondary} />
            <Text style={[mono, styles.stepText]} numberOfLines={1}>
              {prev ? splitPath(prev.path).name : t('mobile.changes.previous')}
            </Text>
          </Pressable>
          <Pressable accessibilityRole="button" accessibilityLabel={t('mobile.changes.next')} disabled={!next} onPress={() => go(next)} style={[styles.step, styles.stepNext, !next && styles.off]}>
            <Text style={[mono, styles.stepText, styles.stepTextNext]} numberOfLines={1}>
              {next ? splitPath(next.path).name : t('mobile.changes.next')}
            </Text>
            <ChevronRight size={18} color={colors.secondary} />
          </Pressable>
        </View>
      )}
    </View>
  );
}

// The code's font size and about how wide each character is, for how wide
// the diff is when its lines don't wrap.
const codeSize = 12;
const charWidth = 7.25;
const signWidth = 14;

// DiffLines is a file's lines as a list, so a long file renders only what's
// on screen. Wrapped, each line fits the screen's width; unwrapped, the whole
// list is as wide as its longest line and scrolls sideways, every row as wide
// so their tints line up.
function DiffLines({ lines, wrap }: { lines: DiffLine[]; wrap: boolean }) {
  const screen = useWindowDimensions().width;
  const gutter = gutterDigits(lines) * (charWidth - 0.5) + 10;
  const width = wrap ? undefined : Math.max(screen, Math.ceil(gutter + signWidth + (longest(lines) + 2) * charWidth + 16));
  const renderItem: ListRenderItem<DiffLine> = ({ item }) => <Line line={item} gutter={gutter} wrap={wrap} width={width} />;
  const body = (
    <FlatList
      data={lines}
      keyExtractor={(_, i) => String(i)}
      renderItem={renderItem}
      initialNumToRender={60}
      maxToRenderPerBatch={80}
      windowSize={15}
      contentContainerStyle={styles.lines}
      style={width ? { width } : undefined}
    />
  );
  if (wrap) return body;
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator contentContainerStyle={{ width }}>
      {body}
    </ScrollView>
  );
}

const tint: Record<DiffLine['kind'], object | undefined> = {
  add: { backgroundColor: 'rgba(16,185,129,0.12)' },
  del: { backgroundColor: 'rgba(244,63,94,0.12)' },
  hunk: { backgroundColor: 'rgba(14,165,233,0.1)' },
  context: undefined,
  note: undefined,
};
const signs: Record<DiffLine['kind'], string> = { add: '+', del: '−', hunk: '', context: '', note: '' };

const Line = memo(function Line({ line, gutter, wrap, width }: { line: DiffLine; gutter: number; wrap: boolean; width?: number }) {
  if (line.kind === 'hunk' || line.kind === 'note') {
    return (
      <View style={[styles.line, tint[line.kind], width ? { width } : undefined]}>
        <Text style={[mono, styles.code, line.kind === 'hunk' ? styles.hunk : styles.note, wrap && styles.wrap]}>
          {line.text}
        </Text>
      </View>
    );
  }
  return (
    <View style={[styles.line, tint[line.kind], width ? { width } : undefined]}>
      <Text style={[mono, styles.number, { width: gutter }]}>{lineNumber(line) ?? ''}</Text>
      <Text style={[mono, styles.sign, line.kind === 'add' ? styles.added : line.kind === 'del' ? styles.removed : undefined]}>{signs[line.kind]}</Text>
      {/* Unwrapped, the row is as wide as the longest line, so nothing wraps:
          numberOfLines would also collapse the indentation on the web. */}
      <Text selectable style={[mono, styles.code, wrap && styles.wrap]}>
        {shown(line.text) || ' '}
      </Text>
    </View>
  );
});

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  flex: { flex: 1 },
  pad: { padding: 16 },
  empty: { color: colors.subtle, fontSize: 14, textAlign: 'center', padding: 24 },
  list: { paddingHorizontal: 8, paddingTop: 8 },
  listHead: { gap: 8, paddingHorizontal: 8, paddingBottom: 8 },
  summary: { color: colors.muted, fontSize: 13 },
  added: { color: colors.emerald },
  removed: { color: colors.rose },
  counts: { ...mono, fontSize: 12, color: colors.muted },
  binary: { fontSize: 12, color: colors.subtle },
  file: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 10, paddingVertical: 10, borderRadius: 10, minHeight: 48 },
  fileText: { flex: 1, minWidth: 0, gap: 2 },
  fileName: { color: colors.primary, fontSize: 13.5 },
  fileDir: { color: colors.subtle, fontSize: 11.5 },
  bar: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 12, paddingVertical: 8, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
  barText: { flex: 1, flexDirection: 'row', alignItems: 'center', gap: 10, minWidth: 0 },
  position: { color: colors.subtle, fontSize: 12 },
  toggle: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 10, height: 30, borderRadius: 15, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  toggleOn: { backgroundColor: colors.brandSoft, borderColor: 'rgba(139,92,246,0.4)' },
  toggleText: { color: colors.muted, fontSize: 12.5, fontWeight: '600' },
  renamed: { color: colors.subtle, fontSize: 11.5, paddingHorizontal: 12, paddingTop: 6 },
  lines: { paddingVertical: 6 },
  line: { flexDirection: 'row', alignItems: 'flex-start', minHeight: 18 },
  number: { color: colors.faint, fontSize: 11, lineHeight: 18, textAlign: 'right', paddingRight: 6 },
  sign: { width: signWidth, color: colors.subtle, fontSize: codeSize, lineHeight: 18, textAlign: 'center' },
  code: { color: colors.secondary, fontSize: codeSize, lineHeight: 18, paddingRight: 8 },
  wrap: { flex: 1, flexShrink: 1 },
  hunk: { color: '#7dd3fc', paddingHorizontal: 8, paddingVertical: 2 },
  note: { color: colors.faint, fontStyle: 'italic', paddingHorizontal: 8 },
  footer: { flexDirection: 'row', gap: 8, paddingHorizontal: 10, paddingTop: 8, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong, backgroundColor: colors.overlay },
  step: { flex: 1, minWidth: 0, flexDirection: 'row', alignItems: 'center', gap: 4, height: 40, paddingHorizontal: 8, borderRadius: 12, backgroundColor: colors.raised },
  stepNext: { justifyContent: 'flex-end' },
  stepText: { flexShrink: 1, color: colors.secondary, fontSize: 12.5 },
  stepTextNext: { textAlign: 'right' },
  off: { opacity: 0.4 },
});
