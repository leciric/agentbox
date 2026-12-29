// The Home chat first, the one across every project, whose sessions its
// screen shows as chips. Then projects, each led by its chat, as UI v2 is:
// the lead's row with its live state, then its agents in the rail's order
// (what needs you first) and New agent, which the computer has to allow this
// phone, the project's review, its pull requests and its todos. Each row's line says what that chat is doing now
// (#303's states), from its latest turn only (peekThread). After t3code's
// features/home/HomeScreen.tsx, a list of threads under a header. A search
// field narrows the projects by name, and the order button beside it puts the
// ones needing you, then the latest to answer, first (projectList.ts). The
// projects are under the user's folders, the computer's sidebar's, each folded
// or open on this phone, with the hidden ones last (homeRows.ts).
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRouter } from 'expo-router';
import { Bell, CalendarClock, ChevronRight, CircleCheck, Gauge, GitPullRequest, Globe, Images, ListTodo, MessageCircleQuestion, Plus, Smartphone, Wifi } from '../../ui/lucide.tsx';
import { memo, useCallback, useEffect, useState, type ReactNode } from 'react';
import { ActivityIndicator, FlatList, Pressable, RefreshControl, StyleSheet, Text, TextInput, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import * as T from '../../shared/api.ts';
import { api, background, onceRefused } from '../../connection/api.ts';
import { reconnectNow } from '../../connection/events.ts';
import { useSession } from '../../connection/session.ts';
import { chatPath } from '../../lib/chatPath.ts';
import { useT } from '../../lib/i18n.tsx';
import { bootState } from '../../connection/boot.ts';
import { NoticeLine, useNotice } from '../../ui/ConnectionNotice.tsx';
import { ErrorBoundary } from '../../ui/ErrorBoundary.tsx';
import { AgentMonitor, LeadAvatar, PrChip, ProjectIcon, StuckChip } from '../../ui/icons.tsx';
import { Note, StatusLine, useTopInset } from '../../ui/parts.tsx';
import { colors } from '../../ui/theme.ts';
import { monitorScreen, moodSt } from '../../shared/monitor.ts';
import { Avatars, usePeopleIn } from '../people/People.tsx';
import { agentStatus, avatarMood, isWaiting, leadMood, leadStatus, rank, type ChatStatus } from '../threads/activity.ts';
import { NewAgentSheet } from '../start/NewAgentSheet.tsx';
import { useMayStart } from '../start/start.ts';
import { settleProgress } from '../notifications/projectProgress.ts';
import { chatKey } from '../threads/thread.ts';
import { peekThread } from '../threads/useThread.ts';
import { mediaRoute } from '../media/media.ts';
import { FolderHeader } from './FolderHeader.tsx';
import { asksUser, homeRows, needYou, standing } from './homeRows.ts';
import { useFolds } from './useFolds.ts';
import { useGrace } from './useGrace.ts';
import { lastReply, matchesQuery, orderProjects } from './projectList.ts';
import { rememberProjectOrder, useProjectOrder } from './projectOrder.ts';

// The chats whose conversation can be read: a machine that is, or was, up.
const readable = (a: T.Agent) => a.state === 'running' || a.state === 'stopped' || a.state === 'paused';

export { chatPath };

const projectLabel = (p: T.Project) => p.displayName || p.name;

const startedAt = Date.now();

const leadQuery = (name: string) => ({ queryKey: ['projectChat', name], queryFn: () => background(`projectChat:${name}`, () => api.projectChat(name)) });
// Each of its sessions' states: one that asks may not be the one last active.
const sessionsQuery = (name: string) => ({ queryKey: ['leadSessions', name], queryFn: () => background(`leadSessions:${name}`, () => api.leadSessions(name)) });
const questionsQuery = (name: string) => ({ queryKey: ['questions', name], queryFn: () => background(`questions:${name}`, () => api.questions(name)) });

export function HomeScreen() {
  const t = useT();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const top = useTopInset();
  const session = useSession();
  const notice = useNotice();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const list = (projects.data ?? []).filter((p) => p.name !== T.HomeProject);
  const home = useQuery({ queryKey: ['projectChat', T.HomeProject], queryFn: () => api.projectChat(T.HomeProject) });
  const homeRef = home.data?.started ? home.data.ref : undefined;
  // The projects' own reads go behind whatever is opened meanwhile (lanes.ts).
  const leads = useQueries({ queries: list.map((p) => leadQuery(p.name)) });
  const questions = useQueries({ queries: list.map((p) => questionsQuery(p.name)) });
  const sessions = useQueries({ queries: list.map((p) => sessionsQuery(p.name)) });
  // The user's folders and hidden projects. A computer whose AgentBox is
  // older refuses them, and every project is then in one list.
  const sections = useQuery({ queryKey: ['sections'], queryFn: api.sections, retry: onceRefused });
  const layout = useQuery({ queryKey: ['sidebarLayout'], queryFn: api.sidebarLayout, retry: onceRefused });
  const reviewing = useQuery({ queryKey: ['review'], queryFn: api.reviewing });
  const { toggled, toggle } = useFolds();
  // How many todos each project has open, for its Todos row.
  const todoCounts = useQuery({ queryKey: ['todoCounts'], queryFn: api.todoCounts });
  const unseen = useQuery({ queryKey: ['notifications', 'unseen'], queryFn: () => api.notifications(1, true) });
  const [query, setQuery] = useState('');
  const order = useProjectOrder();
  // Each project's section reads what it shows as it comes near the screen
  // (Section). Only the order by activity needs every agent's latest answer.
  const refs = [...(homeRef ? [homeRef] : []), ...(order === 'recent' ? [...leads.flatMap((c) => (c.data?.started ? [c.data.ref] : [])), ...(agents.data ?? []).filter(readable).map((a) => a.ref)] : [])];
  const threads = useQueries({ queries: refs.map((ref) => ({ queryKey: chatKey(ref), queryFn: () => peekThread(queryClient, ref), staleTime: Infinity })) });
  // A thread its section read counts too, whatever the order.
  const threadOf = (ref: string | undefined) => (ref ? (threads[refs.indexOf(ref)]?.data ?? queryClient.getQueryData<T.ChatThread>(chatKey(ref))) : undefined);
  // What the filter and the order need of each project; its section works the rest out.
  const entries = list.map((p, i) => {
    const lead = leads[i]?.data;
    const leadRef = lead?.started ? lead.ref : undefined;
    const own = (agents.data ?? []).filter((a) => a.project === p.name);
    const urgent = own.filter((a) => safeStatus(a, threadOf(a.ref))?.tone === 'urgent').map((a) => a.ref);
    const working = own.filter((a) => safeStatus(a, threadOf(a.ref))?.tone === 'live').length;
    // The lead's last line counts too: its peeked thread may end on your message.
    const leadLine = lead?.last?.kind === 'assistant' ? Date.parse(lead.last.at) || 0 : 0;
    const lastActivity = Math.max(leadLine, lastReply(threadOf(leadRef)), ...own.map((a) => lastReply(threadOf(a.ref))));
    return { p, i, needYou: needYou(urgent, questions[i]?.data ?? []), working, lastActivity };
  });
  // Android's progress notifications follow what this shows, once it is
  // read: a project with nothing going on has none.
  // Read since the app started, not kept from before it.
  const settled = [agents, ...questions].every((q) => q.isSuccess && q.dataUpdatedAt >= startedAt);
  const busy = entries
    .filter((e) => e.needYou > 0 || e.working > 0)
    .map((e) => e.p.name)
    .join('\n');
  useEffect(() => {
    if (settled) settleProgress(busy ? busy.split('\n') : []);
  }, [settled, busy]);
  const shown = orderProjects(
    entries.filter((e) => matchesQuery(e.p, query)),
    order,
  );
  const stand = standing({
    agents: agents.data ?? noAgents,
    questions: questions.flatMap((q) => q.data ?? []),
    review: reviewing.data?.items ?? [],
    names: list.map((p) => p.name),
    chats: leads.map((l) => l.data?.chat),
    sessions: sessions.map((s) => s.data),
  });
  const active = useGrace(stand.active);
  const rows = homeRows({
    projects: list,
    sections: sections.data,
    hidden: layout.data?.hidden,
    active,
    needs: stand.needs,
    shown: shown.map((e) => e.p.name),
    searching: !!query.trim(),
    sidebarOrder: order === 'default',
    toggled,
  });
  const recovered = bootState().mode === 'recovered';
  const mayStart = useMayStart();
  // The project a new agent is being written for: here rather than in its
  // section, which the list may drop as the keyboard opens.
  const [startIn, setStartIn] = useState<string>();
  const onNew = useCallback((name: string) => setStartIn(name), []);
  const [refreshing, setRefreshing] = useState(false);
  const refresh = async () => {
    setRefreshing(true);
    await queryClient.invalidateQueries().finally(() => setRefreshing(false));
  };

  return (
    <View style={styles.root}>
      <View style={[styles.top, { paddingTop: top + 10 }]}>
        {/* The connection's notice in the title's place, which keeps its size. */}
        <Pressable onPress={reconnectNow} disabled={notice !== 'lost'} accessible={notice === 'lost'} accessibilityRole={notice === 'lost' ? 'button' : undefined} accessibilityLabel={notice === 'lost' ? `${t('web.phone.reconnecting')} ${t('web.phone.retryNow')}` : undefined} style={styles.headingBox}>
          <Text style={[styles.heading, notice !== 'none' && { opacity: 0 }]} numberOfLines={1}>
            {t('mobile.home.title')}
          </Text>
          {notice !== 'none' && (
            <View style={styles.notice}>
              <NoticeLine size={14} />
            </View>
          )}
        </Pressable>
        <Pressable onPress={() => router.push('/settings')} hitSlop={{ top: 10, bottom: 10, left: 8, right: 8 }} accessibilityRole="button" accessibilityLabel={[`${t('mobile.settings.title')}: ${session?.phone.name ?? ''}`, ...(session?.route ? [t(`computers.route.${session.route.kind}`)] : [])].join(', ')} style={styles.phoneChip}>
          <Smartphone size={13} color={colors.muted} />
          <Text numberOfLines={1} style={styles.phoneChipText}>
            {session?.phone.name}
          </Text>
          {/* The route in use: the local network, or through the internet (a tunnel, Connect, a hub). Settings names it. */}
          {/* Its place stays without one: the name beside it doesn't move. */}
          {session?.route ? session.route.kind === 'lan' ? <Wifi size={12} color={colors.faint} /> : <Globe size={12} color={colors.faint} /> : <View style={styles.noRoute} />}
        </Pressable>
      </View>
      {list.length > 0 && (
        <View style={styles.tools}>
          <TextInput
            value={query}
            onChangeText={setQuery}
            placeholder={t('mobile.home.search')}
            placeholderTextColor={colors.faint}
            style={styles.search}
            autoCapitalize="none"
            autoCorrect={false}
            clearButtonMode="while-editing"
            returnKeyType="search"
            accessibilityLabel={t('mobile.home.search')}
          />
          <Pressable
            onPress={() => void rememberProjectOrder(order === 'recent' ? 'default' : 'recent')}
            hitSlop={6}
            accessibilityRole="button"
            accessibilityLabel={t('mobile.home.order')}
            accessibilityValue={{ text: order === 'recent' ? t('mobile.home.orderRecent') : t('mobile.home.orderDefault') }}
            style={({ pressed }) => [styles.orderChip, order === 'recent' && { backgroundColor: colors.brandSoft }, pressed && { opacity: 0.7 }]}
          >
            <Text style={[styles.orderText, order === 'recent' && { color: colors.brand300 }]} numberOfLines={1}>
              ⇅ {order === 'recent' ? t('mobile.home.orderRecent') : t('mobile.home.orderDefault')}
            </Text>
          </Pressable>
        </View>
      )}
      <FlatList
        data={rows}
        keyExtractor={(r) => r.key}
        renderItem={({ item: r }) =>
          r.kind === 'folder' ? (
            <FolderHeader group={r.group} folded={r.folded} toggle={r.toggle} count={r.count} needs={r.needs} onToggle={toggle} />
          ) : (
            <Section project={r.project} agents={agents.data ?? noAgents} todos={todoCounts.data?.open[r.project.name]} brief={r.brief} onNew={mayStart ? onNew : undefined} />
          )
        }
        // A few projects around the screen, not all of them at once: forty
        // held up the app's first seconds, and whatever was tapped in them.
        initialNumToRender={3}
        maxToRenderPerBatch={2}
        windowSize={5}
        keyboardShouldPersistTaps="handled"
        contentContainerStyle={[styles.content, { paddingBottom: insets.bottom + 24 }]}
        refreshControl={<RefreshControl refreshing={refreshing} onRefresh={() => void refresh()} tintColor={colors.muted} />}
        // Once, for every project's agents.
        ListFooterComponent={!mayStart && list.length > 0 ? <Text style={styles.off}>{t('mobile.start.agentsOff')}</Text> : null}
        ListHeaderComponent={
          <View style={styles.head}>
            <View style={styles.section}>
              <Row
                icon={<LeadAvatar mood={leadMood(home.data?.chat, false)} />}
                title={t('chat.home.title')}
                status={leadStatus(home.data?.chat, threadOf(homeRef))}
                onPress={() => router.push(chatPath(T.HomeProject))}
              />
            </View>
            {projects.isPending && <ActivityIndicator color={colors.muted} style={{ marginTop: 24 }} />}
            {projects.error && !projects.data && <Text style={styles.error}>{projects.error.message}</Text>}
            {projects.data && list.length === 0 && <Text style={styles.empty}>{t('web.phone.noProjects')}</Text>}
            {projects.data && (
              <View style={styles.section}>
                <Row
                  icon={<Tile><Gauge size={20} color={colors.subtle} /></Tile>}
                  title={t('mobile.glance.usage')}
                  status={{ text: t('web.phone.usageHint'), tone: 'muted', live: false }}
                  plain
                  onPress={() => router.push('/usage')}
                />
                <Row
                  icon={<Tile><Bell size={20} color={colors.subtle} /></Tile>}
                  title={t('mobile.glance.notifications')}
                  status={{ text: unseen.data?.total ? t('mobile.glance.unseen', { count: unseen.data.total }) : t('mobile.glance.noNotifications'), tone: unseen.data?.total ? 'urgent' : 'muted', live: false }}
                  plain
                  onPress={() => router.push('/notifications')}
                />
              </View>
            )}
            {list.length > 0 && shown.length === 0 && <Text style={styles.empty}>{t('mobile.home.noMatch', { query: query.trim() })}</Text>}
            {recovered && <Note tone="warning">{t('mobile.crash.recovered')}</Note>}
          </View>
        }
      />
      <NewAgentSheet project={startIn} onClose={() => setStartIn(undefined)} />
    </View>
  );
}

const noAgents: T.Agent[] = [];

// Section is a project's section with what it shows, read as it comes near
// the screen, and drawn again only when that changes. A project that can't be
// shown is a line saying so; the rest show.
const Section = memo(function Section({ project: p, agents, todos, brief, onNew }: { project: T.Project; agents: T.Agent[]; todos: number | undefined; brief: boolean; onNew?: (project: string) => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const lead = useQuery(leadQuery(p.name));
  const questions = useQuery(questionsQuery(p.name));
  const review = useQuery({ queryKey: ['review', p.name], queryFn: () => background(`review:${p.name}`, () => api.readyToReview(p.name)) });
  // For the agents' pull request chips, as the desktop's rows have.
  const pulls = useQuery({ queryKey: ['pulls', p.name], queryFn: () => background(`pulls:${p.name}`, () => api.pulls(p.name)) });
  const schedules = useQuery({ queryKey: ['schedules', p.name], queryFn: () => background(`schedules:${p.name}`, () => api.schedules(p.name)) });
  const refs = [...(lead.data?.started ? [lead.data.ref] : []), ...agents.filter((a) => a.project === p.name && readable(a)).map((a) => a.ref)];
  const threads = useQueries({ queries: refs.map((ref) => ({ queryKey: chatKey(ref), queryFn: () => peekThread(queryClient, ref), staleTime: Infinity })) });
  const threadOf = (ref: string | undefined) => (ref ? threads[refs.indexOf(ref)]?.data : undefined);
  return (
    // A row that failed renders again when what it shows is read again.
    <ErrorBoundary label={`${t('mobile.error.row')} (${projectLabel(p)})`} resetKey={Math.max(lead.dataUpdatedAt, questions.dataUpdatedAt)}>
      <ProjectSection
        project={p}
        lead={lead.data}
        agents={agents}
        questions={questions.data ?? []}
        toReview={review.data?.total ?? 0}
        reviewing={review.data?.items.map((r) => r.ref) ?? []}
        pulls={pulls.data?.pullRequests ?? []}
        schedules={schedules.data?.length ?? 0}
        todos={todos}
        onNew={onNew}
        threadOf={threadOf}
        brief={brief}
      />
    </ErrorBoundary>
  );
});

function ProjectSection({
  project: p,
  lead,
  agents,
  questions,
  toReview,
  reviewing,
  pulls,
  todos,
  schedules,
  onNew,
  threadOf,
  brief,
}: {
  project: T.Project;
  lead?: T.ProjectChat;
  agents: T.Agent[];
  questions: T.Question[];
  toReview: number;
  reviewing: string[];
  pulls: T.PullRequest[];
  // todos is how many are open, undefined until read.
  todos: number | undefined;
  schedules: number;
  // onNew writes a task for a new agent, on a phone that may.
  onNew?: (project: string) => void;
  threadOf: (ref: string | undefined) => T.ChatThread | undefined;
  // brief is only its chat and what asks for you or failed: its folder is folded.
  brief: boolean;
}) {
  const t = useT();
  const router = useRouter();
  const leadRef = lead?.started ? lead.ref : undefined;
  const people = usePeopleIn(p.name);
  const own = agents
    .filter((a) => a.project === p.name)
    .map((a) => ({ a, status: safeStatus(a, threadOf(a.ref)) }))
    .sort((x, y) => safeRank(x.a) - safeRank(y.a) || x.a.name.localeCompare(y.a.name));
  const waiting = questions.filter(isWaiting).length;
  const working = own.filter((o) => o.status?.tone === 'live').length;
  const needing = needYou(own.filter((o) => o.status?.tone === 'urgent').map((o) => o.a.ref), questions);
  // An agent whose question or credential request waits on the user says so,
  // whatever its chat does meanwhile.
  const asks = new Set(questions.filter(asksUser).map((q) => q.ref));
  const said = own.map(({ a, status }) => ({ a, status: asks.has(a.ref) && status?.tone !== 'urgent' ? { text: t('agent.status.needsYou'), tone: 'urgent' as const, live: true } : status }));
  const rows = brief ? said.filter(({ status }) => !status || status.tone === 'urgent' || status.tone === 'error') : said;
  const head = (
    <>
      <View style={styles.sectionHead}>
        <ProjectIcon project={p} size={20} />
        <Text style={styles.sectionTitle} numberOfLines={1}>
          {projectLabel(p)}
        </Text>
        <Text style={styles.counts} numberOfLines={1}>
          {[t('mobile.home.agents', { count: own.length }), working > 0 ? t('mobile.home.working', { count: working }) : '', needing > 0 ? t('mobile.home.needYou', { count: needing }) : '']
            .filter(Boolean)
            .join(' · ')}
        </Text>
      </View>
      <Row
        icon={<LeadAvatar mood={leadMood(lead?.chat, waiting > 0)} />}
        title={t('web.phone.projectChat')}
        status={leadStatus(lead?.chat, threadOf(leadRef))}
        // Who else is in it now, from another AgentBox sharing the project.
        extra={<Avatars people={people} size="xs" max={2} />}
        badge={waiting > 0 ? t('mobile.home.questions', { count: waiting }) : undefined}
        onPress={() => router.push(chatPath(p.name))}
      />
      {rows.map(({ a, status }) => (
        <ErrorBoundary key={a.ref} label={`${t('mobile.error.row')} (${a.name})`} resetKey={status}>
          <Row
            icon={<AgentMonitor ai={a.ai} screen={monitorScreen(moodSt(avatarMood(a, asks.has(a.ref)), reviewing.includes(a.ref)))} />}
            title={a.title || a.name}
            subtitle={a.title ? a.name : undefined}
            status={status ?? { text: t('mobile.error.row'), tone: 'error', live: false }}
            extra={
              (a.stuck || prOf(pulls, a.name)) && (
                <>
                  {a.stuck && <StuckChip stuck={a.stuck} />}
                  {prOf(pulls, a.name) && <PrChip pr={prOf(pulls, a.name)!} />}
                </>
              )
            }
            onPress={() => router.push(chatPath(a.ref))}
          />
        </ErrorBoundary>
      ))}
    </>
  );
  if (brief) return <View style={styles.section}>{head}</View>;
  return (
    <View style={styles.section}>
      {head}
      {onNew && (
        <Row icon={<Tile><Plus size={20} color={colors.brand300} /></Tile>} title={t('web.phone.newAgent')} status={{ text: t('mobile.start.newAgentNote'), tone: 'muted', live: false }} plain onPress={() => onNew(p.name)} />
      )}
      <Row
        icon={<Tile><CalendarClock size={20} color={colors.subtle} /></Tile>}
        title={t('mobile.glance.schedules')}
        status={{ text: t('mobile.glance.schedulesCount', { count: schedules }), tone: 'muted', live: false }}
        plain
        onPress={() => router.push(`/schedules/${encodeURIComponent(p.name)}`)}
      />
      <Row
        icon={
          <View style={[styles.reviewTile, toReview > 0 && { backgroundColor: colors.amberSoft }]}>
            <CircleCheck size={20} color={toReview > 0 ? colors.amber : colors.subtle} />
          </View>
        }
        title={t('mobile.review.title')}
        status={{ text: toReview > 0 ? t('mobile.home.toReview', { count: toReview }) : t('mobile.review.nothing'), tone: toReview > 0 ? 'urgent' : 'muted', live: false }}
        plain
        onPress={() => router.push(`/review/${encodeURIComponent(p.name)}`)}
      />
      <Row
        icon={
          <View style={styles.reviewTile}>
            <GitPullRequest size={20} color={colors.subtle} />
          </View>
        }
        title={t('mobile.pulls.title')}
        status={{ text: t('mobile.home.openPulls', { count: pulls.filter((pr) => pr.state === 'open').length }), tone: 'muted', live: false }}
        plain
        onPress={() => router.push(`/pulls/${encodeURIComponent(p.name)}`)}
      />
      <Row
        icon={<Tile><Images size={20} color={colors.subtle} /></Tile>}
        title={t('web.phone.mediaTitle')}
        status={{ text: t('web.phone.mediaHint'), tone: 'muted', live: false }}
        plain
        onPress={() => router.push(mediaRoute(p.name))}
      />
      <Row
        icon={
          <View style={styles.reviewTile}>
            <ListTodo size={20} color={colors.subtle} />
          </View>
        }
        title={t('mobile.todos.title')}
        status={{ text: todos === undefined ? '' : t('mobile.home.todos', { count: todos }), tone: 'muted', live: false }}
        plain
        onPress={() => router.push(`/todos/${encodeURIComponent(p.name)}`)}
      />
    </View>
  );
}

function Tile({ children }: { children: ReactNode }) {
  return <View style={styles.reviewTile}>{children}</View>;
}

// An agent's status, or undefined when its data can't be summed up: its row
// says so, and the list still sorts and counts the others.
function safeStatus(a: T.Agent, thread: T.ChatThread | undefined): ChatStatus | undefined {
  try {
    return agentStatus(a, thread);
  } catch (err) {
    console.error('[home] status of', a.ref, err);
    return undefined;
  }
}

function safeRank(a: T.Agent): number {
  try {
    return rank(a);
  } catch {
    return 1;
  }
}

// prOf is an agent's pull request, its open one before any it closed.
export function prOf(pulls: T.PullRequest[], agent: string): T.PullRequest | undefined {
  const own = pulls.filter((pr) => pr.agent === agent);
  return own.find((pr) => pr.state === 'open') ?? own[0];
}

function Row({
  icon,
  title,
  subtitle,
  status,
  badge,
  extra,
  plain,
  onPress,
}: {
  icon: ReactNode;
  title: string;
  subtitle?: string;
  status: ChatStatus;
  badge?: string;
  extra?: ReactNode;
  plain?: boolean;
  onPress: () => void;
}) {
  const t = useT();
  const label = [title, status.text, status.command, subtitle, badge].filter(Boolean).join(', ');
  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityLabel={label}
      accessibilityHint={t('mobile.a11y.openHint')}
      style={({ pressed }) => [styles.row, status.tone === 'urgent' && !plain && { backgroundColor: colors.amberSoft }, pressed && { backgroundColor: colors.raised }]}
    >
      <View accessibilityElementsHidden importantForAccessibility="no-hide-descendants">{icon}</View>
      <View style={styles.rowText}>
        <Text style={styles.rowTitle} numberOfLines={1}>
          {title}
        </Text>
        {plain ? (
          <Text style={[styles.rowPlain, status.tone === 'urgent' && { color: colors.amber }]} numberOfLines={1}>
            {status.text}
          </Text>
        ) : (
          <StatusLine status={status} after={subtitle} />
        )}
      </View>
      {extra}
      {badge && (
        <View style={styles.badge}>
          <MessageCircleQuestion size={12} color={colors.amber} strokeWidth={2.2} />
          <Text style={styles.badgeText}>{badge}</Text>
        </View>
      )}
      <ChevronRight size={18} color={colors.faint} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  top: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 18, paddingBottom: 10, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
  headingBox: { flex: 1, minWidth: 0 },
  notice: { position: 'absolute', top: 0, bottom: 0, left: 0, right: 0, justifyContent: 'center' },
  heading: { color: colors.title, fontSize: 24, fontWeight: '700', letterSpacing: -0.3 },
  tools: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 14, paddingVertical: 10 },
  search: { flex: 1, minWidth: 0, height: 38, borderRadius: 12, paddingHorizontal: 12, backgroundColor: colors.raised, color: colors.primary, fontSize: 15 },
  orderChip: { maxWidth: 170, height: 38, justifyContent: 'center', borderRadius: 12, paddingHorizontal: 12, backgroundColor: colors.raised },
  orderText: { color: colors.muted, fontSize: 13, fontWeight: '500' },
  phoneChip: { flexDirection: 'row', alignItems: 'center', gap: 5, maxWidth: 170, borderRadius: 999, paddingHorizontal: 10, paddingVertical: 5, backgroundColor: colors.raised },
  noRoute: { width: 12, height: 12 },
  phoneChipText: { flexShrink: 1, color: colors.muted, fontSize: 12 },
  content: { paddingHorizontal: 10, paddingTop: 14, gap: 22 },
  head: { gap: 22 },
  section: { gap: 2 },
  sectionHead: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 8, paddingBottom: 6 },
  sectionTitle: { color: colors.faint, fontSize: 11, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 1.3, flexShrink: 1 },
  counts: { color: colors.subtle, fontSize: 11, flexShrink: 1 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 58, borderRadius: 16, paddingHorizontal: 10, paddingVertical: 8 },
  rowText: { flex: 1, minWidth: 0, gap: 3 },
  rowTitle: { color: colors.primary, fontSize: 15, fontWeight: '500' },
  rowPlain: { color: colors.subtle, fontSize: 12 },
  reviewTile: { width: 40, height: 40, borderRadius: 12, backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, alignItems: 'center', justifyContent: 'center' },
  badge: { flexDirection: 'row', alignItems: 'center', gap: 4, borderRadius: 999, paddingHorizontal: 8, paddingVertical: 2, backgroundColor: colors.amberSoft },
  badgeText: { color: colors.amber, fontSize: 11, fontWeight: '600' },
  error: { color: colors.rose, paddingHorizontal: 8 },
  empty: { color: colors.subtle, paddingHorizontal: 8, fontSize: 14 },
  off: { color: colors.subtle, paddingHorizontal: 12, paddingTop: 16, fontSize: 13, lineHeight: 18 },
});
