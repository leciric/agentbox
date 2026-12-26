// A chat, a lead's or an agent's: the conversation live, what it's doing in
// the header (#303's states), the cards that wait on you, and the composer.
// The list is inverted, so it opens on the latest and older pages load as
// you scroll up to them. After t3code's features/threads/ThreadDetailScreen.tsx
// and ThreadFeed.tsx (which uses LegendList; FlatList is enough here).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useFocusEffect, useLocalSearchParams, useRouter } from 'expo-router';
import { Image } from 'expo-image';
import { ArrowRightLeft, Brain, ChevronRight, CircleAlert, Eye, FileDiff, Globe, Images, Play, RotateCw, Search, ShieldCheck, ShieldX, SquarePen, SquareTerminal, Trash2, Wrench, type LucideIcon } from '../../ui/lucide.tsx';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ActivityIndicator, Alert, FlatList, Linking, Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import * as T from '../../shared/api.ts';
import { pickSession, snoozedOf } from '../../shared/sessions.ts';
import { api, chatImagePath, isLead, sessionOf, sessionRef } from '../../connection/api.ts';
import { can, useSession } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { ErrorBoundary } from '../../ui/ErrorBoundary.tsx';
import { AgentAvatar, LeadAvatar } from '../../ui/icons.tsx';
import { Button, Dot, ScreenHeader } from '../../ui/parts.tsx';
import { RemoteImage } from '../../ui/RemoteImage.tsx';
import { colors, mono } from '../../ui/theme.ts';
import { AgentActionsButton } from '../agent/AgentActions.tsx';
import { mediaRoute } from '../media/media.ts';
import { changesHref } from '../changes/diff.ts';
import { AuthorName, ChatPeople, HerePeople, personHue } from '../people/People.tsx';
import { agentStatus, avatarMood, isWaiting, leadMood, leadStatus, liveStatus, workLabel } from './activity.ts';
import { AgentPermissionCard, PermissionCard, QuestionCard } from './cards.tsx';
import { Composer } from './Composer.tsx';
import { EditSheet, type Editing } from './EditSheet.tsx';
import { QueuedBar } from './QueuedBar.tsx';
import { SessionBar } from './SessionBar.tsx';
import { SessionOutput } from './SessionOutput.tsx';
import { rowOf, topicOf } from './sessionRules.ts';
import { Markdown } from './Markdown.tsx';
import { leadingOwn, stableRows, timelineRows, type Row } from './timeline.ts';
import { fillGap, loadOlder, useThread } from './useThread.ts';
import { ownWords } from '../../shared/chatWords.ts';
import { Action, WaitingFoot } from './WaitingFoot.tsx';
import { cancel, hold, retry as sendAgain, useOutbox, useUnsaved } from './outbox.ts';
import { hideChat, showChat } from './lastChat.ts';
import type { Outgoing } from './outboxRules.ts';
import { chatLoad, gapOf } from './thread.ts';
import { canEditHere } from './waiting.ts';

export function ChatScreen() {
  const t = useT();
  const params = useLocalSearchParams<{ ref: string[] }>();
  const parts = (Array.isArray(params.ref) ? params.ref : [params.ref]).filter(Boolean).map(decodeURIComponent);
  const project = parts[0];
  const lead = isLead(parts.join('/'));
  // The Home chat (T.HomeProject) is a lead's chat in sessions too, of no
  // project.
  const home = project === T.HomeProject;
  const agentRef = lead ? undefined : `${parts[0]}/${parts[1]}`;
  const session = useSession();
  const queryClient = useQueryClient();
  const router = useRouter();

  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  // A project's chat is one of its sessions: the one the link named
  // (/chat/web/lead.prod), the one chosen here since, or else the most
  // recently active.
  const sessions = useQuery({ queryKey: ['leadSessions', project], queryFn: () => api.leadSessions(project), enabled: lead });
  const [chosen, setChosen] = useState(() => (parts[1] && parts[1] !== T.LeadName ? sessionOf(parts.join('/')) : undefined));
  // Their tab groups; a computer that has none, or won't say, leaves every
  // session loose. The snoozed ones are off the row until their time.
  const groupsRead = useQuery({ queryKey: ['leadSessionGroups', project], queryFn: () => api.leadSessionGroups(project), enabled: lead });
  const open = sessions.data ?? noSessions;
  const groups = groupsRead.data ?? noGroups;
  const { row, sessions: list } = rowOf(open, groups);
  // Until the sessions are read, the project's own answer says which was
  // active last, held from the first screen: a round trip less.
  const latest = queryClient.getQueryData<T.ProjectChat>(['projectChat', project]);
  const shown = pickSession(list, chosen) ?? (lead && !sessions.data ? sessionFrom(project, latest, chosen) : undefined);
  // The one shown first stays, the one kept from before included: another that
  // became active meanwhile doesn't take its place when the sessions are read.
  const shownID = shown?.id;
  // A session chosen that a list from before doesn't have is waited for.
  const listed = sessions.isFetchedAfterMount && !sessions.isFetching && !sessions.isError;
  useEffect(() => {
    if (shownID) setChosen((was) => (was && !listed ? was : shownID));
  }, [shownID, listed]);
  // The session on screen is read, on the desktop too.
  const shownLast = shown?.last?.at;
  useEffect(() => {
    if (lead && shown?.id) void api.seeLeadSession(project, shown.id).catch(() => undefined);
  }, [lead, project, shown?.id, shownLast]);
  const openSession = useMutation({
    // Untitled, on the settings of the session shown (NewLeadSessionRequest.from).
    mutationFn: () => api.newLeadSession(project, { from: shown?.id }),
    onSuccess: (s) => {
      setChosen(s.id);
      void queryClient.invalidateQueries({ queryKey: ['leadSessions', project] });
    },
    onError: (err) => Alert.alert(t('sessions.new'), err instanceof Error ? err.message : String(err)),
  });
  const info = useQuery({ queryKey: ['projectChat', project, shown?.id], queryFn: () => api.projectChat(project, shown!.id), enabled: lead && !!shown });
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: !lead });
  const agent = agents.data?.find((a) => a.ref === agentRef);
  // A session's chat is read as soon as the session is known, beside its
  // info rather than after it: one round trip less over a phone's tunnel.
  const ref = lead ? (info.data && !info.data.started ? undefined : shown?.ref) : agent && agent.state !== 'initializing' ? agent.ref : undefined;
  const thread = useThread(ref);
  const questions = useQuery({ queryKey: ['questions', project], queryFn: () => api.questions(project), enabled: !home });
  const waiting = (questions.data ?? []).filter((q) => isWaiting(q) && (lead || q.ref === agentRef));

  const p = projects.data?.find((x) => x.name === project);
  const title = lead ? (shown && topicOf(shown)) || t(home ? 'chat.home.title' : 'web.phone.projectChat') : agent?.title || parts[1];
  const subtitle = home ? t('chat.home.title') : lead ? p?.displayName || project : agent?.title ? agent.name : undefined;
  const status = lead ? (info.data ? leadStatus(info.data.chat, thread.data) : undefined) : agent ? agentStatus(agent, thread.data) : undefined;
  const live = thread.data ? liveStatus(thread.data) : undefined;
  const asleep = agent && (agent.state === 'stopped' || agent.state === 'paused') ? agent.state : undefined;
  const wake = useMutation({ mutationFn: () => api.startAgent(agentRef!, asleep === 'paused'), onError: (err) => Alert.alert(t('web.phone.couldntStart', { agent: agentRef ?? '' }), err instanceof Error ? err.message : String(err)) });

  const held = useRef<Row[]>(undefined);
  // The quiet turns whose work you opened (timeline.ts's fold).
  const [openTurns, setOpenTurns] = useState<ReadonlySet<string>>(() => new Set());
  const toggleTurn = useCallback(
    (turn: string) =>
      setOpenTurns((open) => {
        const next = new Set(open);
        if (!next.delete(turn)) next.add(turn);
        return next;
      }),
    [],
  );
  const rows = useMemo(() => (held.current = stableRows(held.current, thread.data ? timelineRows(thread.data, openTurns).reverse() : [])), [thread.data, openTurns]);
  const tools = useMemo(() => new Map((thread.data?.items ?? []).flatMap((it) => (it.tool ? [[it.tool.callId, it.tool] as const] : []))), [thread.data]);
  const [loadingOlder, setLoadingOlder] = useState(false);
  // A page that didn't come says so, with Retry, and scrolling to the end
  // asks for it again only after Retry: before, the history just stopped
  // there, each scroll asking again unseen over a tunnel that dropped it.
  const [olderError, setOlderError] = useState<string>();
  // One that failed for want of a connection is asked for again once there is one.
  const route = session?.route?.url;
  useEffect(() => {
    if (route) setOlderError(undefined);
  }, [route]);
  const older = async (retry = false) => {
    if (!ref || !thread.data?.older || loadingOlder || (olderError && !retry)) return;
    setLoadingOlder(true);
    setOlderError(undefined);
    await loadOlder(queryClient, ref)
      .catch((err: unknown) => setOlderError(err instanceof Error ? err.message : String(err)))
      .finally(() => setLoadingOlder(false));
  };
  // More happened while the phone was away than a page holds: at the chat's
  // end what is between is read by itself, out of sight.
  const [atEnd, setAtEnd] = useState(true);
  const gap = thread.data?.items[gapOf(thread.data)]?.id;
  useEffect(() => {
    if (ref && gap && atEnd) void fillGap(queryClient, ref).catch(() => undefined);
  }, [queryClient, ref, gap, atEnd]);
  // Held here rather than in its row, which is another as the gap moves.
  const { mutate: fill, reset: forgetFill, isPending: filling, error: fillError } = useMutation({ mutationFn: (chat: string) => fillGap(queryClient, chat, 10) });
  useEffect(() => forgetFill(), [ref, forgetFill]);
  const needs = lead ? [sessions, info] : [agents];
  const load = chatLoad(thread, needs);
  const retry = () => {
    for (const q of [...needs, thread]) if (q.error) void q.refetch();
  };
  const chatRef = lead ? (shown ? sessionRef(project, shown.id) : `${project}/${T.LeadName}`) : agentRef!;
  // On focus: a chat opened over this one, and left, gives its place back.
  // Until the screen goes, not only while in front: its media or changes, over
  // it, are still this chat's.
  useFocusEffect(useCallback(() => void showChat(chatRef), [chatRef]));
  useEffect(() => () => hideChat(chatRef), [chatRef]);
  // Held here rather than in its row, which goes as the list scrolls and is
  // another once the message arrives.
  const [editing, setEditing] = useState<Editing>();
  const editItem = useCallback((it: T.ChatItem) => setEditing({ ref: chatRef, id: it.id, text: it.text ?? '', here: false }), [chatRef]);
  const doneEditing = useCallback(() => setEditing(undefined), []);
  const mayChat = can(session, 'chat');
  const renderRow = useCallback(
    ({ item: row }: { item: ShownRow }) => {
      if (row.kind === 'sending') return <SendingRow message={row.message} unkept={row.unkept} onEdit={mayChat ? setEditing : undefined} />;
      if (row.kind === 'gap') return <GapRow busy={filling} error={fillError} onFill={() => fill(chatRef)} />;
      if (row.kind === 'fold') return <FoldRow open={row.open} onToggle={() => toggleTurn(row.turn)} />;
      return <RowView row={row} chatRef={chatRef} tools={tools} label={t('mobile.error.row')} onEdit={editItem} />;
    },
    [chatRef, tools, t, filling, fillError, fill, editItem, mayChat, toggleTurn],
  );

  const outbox = useOutbox();
  const unkept = useUnsaved();
  // On their way, after everything the chat has. Each is a row under its
  // message's ID, which is the chat's once it arrives: the same row then, so
  // what you read further up stays where it is.
  const shownRows = useMemo((): ShownRow[] => {
    const held = new Set(thread.data?.items.map((it) => it.id));
    const sending = outbox.filter((m) => m.ref === chatRef && !held.has(m.id));
    return sending.length > 0 ? [...sending.reverse().map((m) => ({ kind: 'sending' as const, id: m.id, message: m, unkept: unkept.has(m.id) })), ...rows] : rows;
  }, [outbox, unkept, rows, thread.data, chatRef]);
  // The list keeps its place by watching one row, and what is missed in a drop
  // comes in behind the messages sent meanwhile: it watches the first after
  // them. It can only watch one that is always drawn (initialNumToRender).
  const own = leadingOwn(shownRows, thread.data);
  const keepPlace = useMemo(() => ({ minIndexForVisible: Math.min(own, firstRows - 1), autoscrollToTopThreshold: nearEnd }), [own]);

  const missing = home ? false : lead ? projects.data && !p : agents.data && !agent;
  return (
    <View style={styles.root}>
      <ScreenHeader
        title={title}
        subtitle={subtitle}
        status={status}
        icon={lead ? <LeadAvatar mood={leadMood(info.data?.chat, waiting.length > 0)} size={32} /> : agent ? <AgentAvatar ai={agent.ai} mood={avatarMood(agent, waiting.length > 0)} size={32} /> : undefined}
        // Who else is in the project, or on this agent (a shared project's).
        right={
          home ? undefined : (
            <>
              <HerePeople project={project} agent={lead ? undefined : parts[1]} />
              {agent && <MediaButton agent={agent.ref} />}
              {agent && (
                <Pressable
                  accessibilityRole="button"
                  accessibilityLabel={t('mobile.changes.agentChanges', { name: agent.title || agent.name })}
                  onPress={() => router.push(changesHref({ project: agent.project, agent: agent.name }))}
                  style={styles.headerButton}
                  hitSlop={6}
                >
                  <FileDiff size={20} color={colors.secondary} />
                </Pressable>
              )}
              {agent && can(session, 'chat') && <AgentActionsButton agent={agent} />}
            </>
          )
        }
      />
      {lead && sessions.data && (
        <SessionBar
          key={project}
          project={project}
          open={open}
          row={row}
          sessions={list}
          groups={groups}
          snoozed={snoozedOf(open)}
          current={shown?.id}
          manage={can(session, 'chat')}
          adding={openSession.isPending}
          onChoose={setChosen}
          onAdd={() => openSession.mutate()}
        />
      )}
      {lead && !home && shown && <SessionOutput project={project} session={shown.id} />}
      {lead && sessions.data && !shown ? (
        <Text style={styles.empty}>{t('sessions.none')}</Text>
      ) : missing ? (
        <Text style={styles.empty}>{lead ? t('web.phone.missingProject', { name: project }) : t('web.phone.missingAgent', { name: agentRef ?? '' })}</Text>
      ) : (
        <FlatList
          inverted
          data={shownRows}
          keyExtractor={(row) => row.id}
          renderItem={renderRow}
          contentContainerStyle={styles.list}
          onEndReached={() => void older()}
          onEndReachedThreshold={0.3}
          // What is on screen comes first, the rest of the page after it.
          initialNumToRender={firstRows}
          // Messages that come while you read further up don't move what you read.
          maintainVisibleContentPosition={keepPlace}
          onScroll={(ev) => {
            // The same value draws nothing again.
            setAtEnd(ev.nativeEvent.contentOffset.y < nearEnd);
          }}
          scrollEventThrottle={100}
          keyboardDismissMode="interactive"
          keyboardShouldPersistTaps="handled"
          ListHeaderComponent={
            <View>
              {live && live.tone === 'live' && (
                <View style={styles.liveRow}>
                  <Dot status={live} />
                  <Text style={styles.liveText} numberOfLines={1}>
                    {live.text}
                    {live.command ? <Text style={[mono, { color: colors.secondary }]}> {live.command}</Text> : null}
                  </Text>
                </View>
              )}
              {waiting.map((q) => (
                <ErrorBoundary key={q.id} label={t('mobile.error.row')} resetKey={q}>
                  <QuestionCard question={q} />
                </ErrorBoundary>
              ))}
            </View>
          }
          ListFooterComponent={
            loadingOlder || load.kind === 'loading' ? (
              <ActivityIndicator color={colors.muted} style={{ marginVertical: 16 }} />
            ) : olderError ? (
              <View style={styles.loadError} accessibilityRole="alert">
                <Text selectable style={styles.errorText}>
                  {t('mobile.chat.olderFailed', { error: olderError })}
                </Text>
                <Button label={t('mobile.crash.retry')} icon={RotateCw} kind="secondary" onPress={() => void older(true)} />
              </View>
            ) : null
          }
          ListEmptyComponent={
            load.kind === 'error' ? (
              <View style={[styles.loadError, styles.flip]} accessibilityRole="alert">
                <Text selectable style={styles.errorText}>
                  {t('mobile.chat.couldntLoad', { error: load.error })}
                </Text>
                <Button label={t('mobile.crash.retry')} icon={RotateCw} kind="secondary" onPress={retry} />
              </View>
            ) : load.kind === 'ready' ? (
              <Text style={[styles.empty, styles.flip]}>{lead && !info.data?.started ? t('mobile.chat.notStarted') : t('mobile.chat.empty')}</Text>
            ) : null
          }
        />
      )}
      {!home && !missing && (!lead || shown) && <ChatPeople project={project} on={{ session: lead ? shown?.id : undefined, agent: lead ? undefined : parts[1] }} />}
      {agent?.state === 'queued' && <QueuedBar agent={agent} />}
      {asleep && (
        <View style={styles.asleep}>
          <Text style={styles.asleepText}>{t('mobile.chat.asleep', { name: agent?.name ?? '', state: asleep })}</Text>
          {can(session, 'chat') && <Button label={t('mobile.chat.wake')} icon={Play} kind="secondary" busy={wake.isPending} onPress={() => wake.mutate()} />}
        </View>
      )}
      {!missing && !asleep && (!lead || shown) && (
        <Composer
          chatRef={chatRef}
          lead={lead && shown ? { project, session: shown.id, sessions: open } : undefined}
          name={lead ? t('web.phone.projectChat') : agent?.name ?? ''}
          running={!!live}
          chat={thread.data?.session}
          tool={lead ? '' : (agent?.ai ?? '')}
          project={lead ? project : undefined}
          starts={lead && !!info.data && !info.data.started}
        />
      )}
      {editing && (
        <EditSheet
          key={editing.id}
          editing={editing}
          item={editing.ref === chatRef ? thread.data?.items.findLast((it) => it.id === editing.id) : undefined}
          message={outbox.find((m) => m.id === editing.id)}
          onClose={doneEditing}
        />
      )}
    </View>
  );
}

// Within a few lines of the end, new messages scroll into view.
const nearEnd = 80;
const firstRows = 6;

const noSessions: T.LeadSession[] = [];
const noGroups: T.LeadSessionGroup[] = [];

// sessionFrom is as much of a session as its chat needs to be read, before
// the sessions are: the one chosen, or the project's most recently active.
function sessionFrom(project: string, latest: T.ProjectChat | undefined, chosen: string | undefined): T.LeadSession | undefined {
  const ref = chosen ? sessionRef(project, chosen) : latest?.started ? latest.ref : undefined;
  const id = ref && sessionOf(ref);
  return ref && id ? ({ project, id, ref, topic: '', chat: latest?.ref === ref ? latest.chat : '', activeAt: '', createdAt: '' } as T.LeadSession) : undefined;
}

// ShownRow is a row of the chat, or a message on its way to it.
type ShownRow = Row | { kind: 'sending'; id: string; message: Outgoing; unkept: boolean };

// RowView is a row drawn again only when it changed (stableRows); a
// permission's card also when the tool it asks about did.
const RowView = memo(
  function RowView({ row, chatRef, tools, label, onEdit }: { row: Row; chatRef: string; tools: Map<string, T.ChatTool>; label: string; onEdit: (item: T.ChatItem) => void }) {
    return (
      <ErrorBoundary label={label} resetKey={row}>
        <TimelineRow row={row} chatRef={chatRef} tools={tools} onEdit={onEdit} />
      </ErrorBoundary>
    );
  },
  (a, b) => a.row === b.row && a.chatRef === b.chatRef && a.label === b.label && a.onEdit === b.onEdit && (a.row.kind !== 'permission' || a.tools === b.tools),
);

function TimelineRow({ row, chatRef, tools, onEdit }: { row: Row; chatRef: string; tools: Map<string, T.ChatTool>; onEdit: (item: T.ChatItem) => void }) {
  const t = useT();
  switch (row.kind) {
    case 'user': {
      // Someone else's message (from another AgentBox sharing the project) sits
      // on the other side, under their avatar and name, in their colour.
      const { author, steer } = row.item;
      const words = ownWords(row.item);
      if (row.item.delivery === 'withdrawn') return <Text style={styles.withdrawn}>{t('chat.delivery.withdrawn')}</Text>;
      return (
        <View style={[styles.userRow, author && styles.authorRow]}>
          {author && <AuthorName person={author} />}
          {steer && (
            <Pressable onPress={() => void Linking.openURL(steer.url)} hitSlop={8} accessibilityRole="link" testID="steer-link">
              <Text style={styles.steerLink}>{t('chat.steer.from', { number: steer.number })}</Text>
            </Pressable>
          )}
          {row.item.to ? <Text style={[styles.toldTag, author && styles.toldTagAuthor]}>→ {row.item.to}</Text> : null}
          <View style={[styles.userBubble, author && [styles.authorBubble, { borderLeftColor: `${personHue(author)}b3` }]]}>
            {row.item.images?.map((img) => (
              <RemoteImage key={img.id} path={chatImagePath(chatRef, img.id)} style={styles.image} contentFit="cover" />
            ))}
            {words ? (
              <Text selectable style={styles.userText}>
                {words}
              </Text>
            ) : null}
          </View>
          {row.item.delivery ? <WaitingFoot item={row.item} chatRef={chatRef} onEdit={onEdit} /> : null}
        </View>
      );
    }
    case 'assistant':
      return (
        <View style={[styles.assistant, row.item.work && styles.ownWork]}>
          <Markdown text={row.item.text ?? ''} />
        </View>
      );
    case 'work':
      return <WorkRow items={row.items} live={row.live} chatRef={chatRef} />;
    case 'permission':
      return row.item.permission?.outcome ? null : <PermissionCard chatRef={chatRef} item={row.item} tool={tools.get(row.item.permission?.callId ?? '')} />;
    case 'agentPermission':
      return <AgentPermissionCard item={row.item} />;
    case 'error':
      return (
        <View style={styles.error} accessibilityRole="alert">
          <Text selectable style={styles.errorText}>
            {row.item.text}
          </Text>
        </View>
      );
    case 'note':
      return <Text style={styles.note}>{row.item.text}</Text>;
    case 'status':
      return <StatusRow item={row.item} chatRef={chatRef} />;
    case 'gap':
    case 'fold':
      return null; // GapRow and FoldRow, drawn by the list
  }
}

// FoldRow opens and closes what a quiet lead did in a turn, beside the
// messages it sent you (T.ChatItem.quiet).
function FoldRow({ open, onToggle }: { open: boolean; onToggle: () => void }) {
  const t = useT();
  return (
    <Pressable onPress={onToggle} style={[styles.workHead, styles.fold]} hitSlop={8} accessibilityRole="button" accessibilityState={{ expanded: open }} testID="show-work">
      <Text style={styles.foldText}>{t(open ? 'chat.fold.hideWork' : 'chat.fold.showWork')}</Text>
      <ChevronRight size={13} color={colors.faint} style={open ? { transform: [{ rotate: '90deg' }] } : undefined} />
    </Pressable>
  );
}

// GapRow stands for the messages between two stretches of the chat that
// aren't read yet. It reads them when tapped: whoever sees it is reading
// there, and rows that come by themselves would push the text away. At the
// chat's end they are read unasked (ChatScreen).
function GapRow({ busy, error, onFill }: { busy: boolean; error: Error | null; onFill: () => void }) {
  const t = useT();
  return (
    <View style={styles.gap}>
      <Text style={styles.note}>{error ? t('mobile.chat.olderFailed', { error: error.message }) : t('mobile.chat.gap')}</Text>
      <Button label={t(error ? 'mobile.crash.retry' : 'mobile.chat.gapLoad')} kind="secondary" busy={busy} onPress={onFill} />
    </View>
  );
}

// SendingRow is a message on its way (outbox.ts): sent as soon as there is a
// connection, and taken back until then; one that failed says why.
// unkept is one the phone couldn't keep: closing the app loses it. One still
// on the phone is edited here, held meanwhile (EditSheet.tsx).
function SendingRow({ message: m, unkept, onEdit }: { message: Outgoing; unkept: boolean; onEdit?: (e: Editing) => void }) {
  const t = useT();
  const failed = m.state === 'failed';
  return (
    <View style={styles.userRow} testID="sending">
      {m.to ? <Text style={styles.toldTag}>→ {m.to}</Text> : null}
      <View style={[styles.userBubble, styles.sendingBubble]}>
        {m.images?.map((img, i) => (
          <Image key={i} source={{ uri: `data:${img.mimeType};base64,${img.data}` }} style={styles.image} contentFit="cover" />
        ))}
        {/* Pictures for a tool that can't read them go as files. */}
        {m.files?.map((f, i) =>
          f.mimeType?.startsWith('image/') ? (
            <Image key={`f${i}`} source={{ uri: `data:${f.mimeType};base64,${f.data}` }} style={styles.image} contentFit="cover" accessibilityLabel={f.name} />
          ) : (
            <Text key={`f${i}`} style={styles.userText}>
              {f.name}
            </Text>
          ),
        )}
        {m.text ? <Text style={styles.userText}>{m.text}</Text> : null}
      </View>
      {m.state !== 'sent' && (<View style={styles.sendingFoot}>
        <Text style={failed ? styles.sendingFailed : styles.sendingText}>
          {failed ? t('mobile.chat.couldntSend', { error: m.error ?? '' }) : t(m.state === 'sending' ? 'mobile.chat.sending' : unkept ? 'mobile.chat.waitingUnkept' : 'mobile.chat.waitingToSend')}
        </Text>
        {failed && <Action label={t('mobile.crash.retry')} onPress={() => sendAgain(m.id)} />}
        {onEdit && canEditHere(m) && <Action label={t('chat.waiting.edit')} onPress={() => hold(m.id) && onEdit({ ref: m.ref, id: m.id, text: m.text, here: true })} />}
        {m.state !== 'sending' && <Action label={t(failed ? 'mobile.chat.discard' : 'common.cancel')} onPress={() => cancel(m.id)} />}
      </View>)}
    </View>
  );
}

// StatusRow is a status question and AgentBox's answer to it (the side
// responder): the agent never saw either, until "Send to agent".
function StatusRow({ item, chatRef }: { item: T.ChatItem; chatRef: string }) {
  const t = useT();
  const session = useSession();
  const status = item.status!;
  const send = useMutation({ mutationFn: () => api.sendStatusToAgent(chatRef, item.id), onError: (err) => Alert.alert(err instanceof Error ? err.message : String(err)) });
  const sent = !!status.sentItem || send.isSuccess;
  const asOf = status.asOf ? new Date(status.asOf).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : undefined;
  return (
    <View style={styles.status}>
      <View style={styles.userRow}>
        <View style={[styles.userBubble, styles.statusQuestion]}>
          <Text selectable style={styles.userText}>
            {item.text}
          </Text>
        </View>
      </View>
      <View style={styles.statusCard} accessibilityRole="summary">
        <Text style={styles.statusFrom}>
          {t('chat.status.from')}
          {asOf ? ` · ${t('chat.status.asOf', { time: asOf, age: formatAge(status.asOf!) })}` : ''}
        </Text>
        {status.state === 'answering' ? (
          <Text style={styles.statusMuted}>{t('chat.status.answering')}</Text>
        ) : status.state === 'failed' ? (
          <Text style={styles.errorText}>{t('chat.status.failed', { error: status.error ?? '' })}</Text>
        ) : (
          <Markdown text={status.answer ?? ''} />
        )}
        <View style={styles.statusFoot}>
          <Text style={[styles.statusMuted, { flex: 1 }]}>{t('chat.status.notSeen')}</Text>
          {sent ? (
            <Text style={styles.statusSent}>{t('chat.status.sent')}</Text>
          ) : can(session, 'chat') ? (
            <Pressable accessibilityRole="button" onPress={() => send.mutate()} disabled={send.isPending || status.state === 'answering'} style={[styles.statusSend, (send.isPending || status.state === 'answering') && { opacity: 0.5 }]}>
              <Text style={styles.statusSendText}>{t('chat.status.send')}</Text>
            </Pressable>
          ) : null}
        </View>
      </View>
    </View>
  );
}

// formatAge is how long ago a time was, the way the desktop's chat says it.
function formatAge(at: string): string {
  const s = Math.max(0, Math.round((Date.now() - Date.parse(at)) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

// Each step's icon by what it does, the desktop's (chat/Work.tsx).
const toolIcons: Record<string, LucideIcon> = {
  read: Eye,
  edit: SquarePen,
  delete: Trash2,
  move: ArrowRightLeft,
  search: Search,
  execute: SquareTerminal,
  think: Brain,
  fetch: Globe,
};

function iconOf(it: T.ChatItem): LucideIcon {
  if (it.kind === 'thought') return Brain;
  if (it.kind === 'permission') return it.permission?.options.find((o) => o.id === it.permission?.outcome)?.kind.startsWith('allow') ? ShieldCheck : ShieldX;
  if (it.tool?.status === 'failed') return CircleAlert;
  return toolIcons[it.tool?.kind ?? ''] ?? Wrench;
}

// WorkRow is a run of work folded into one line, what it did last; tapped,
// every step.
function WorkRow({ items, live, chatRef }: { items: T.ChatItem[]; live: boolean; chatRef: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const last = items.at(-1)!;
  const Icon = iconOf(last);
  return (
    // Only the head folds and unfolds: a step that opens is a button of its
    // own, never one inside another.
    <View style={styles.work}>
      <Pressable onPress={() => setOpen((o) => !o)} style={styles.workHead} accessibilityRole="button" accessibilityLabel={[workLabel(last), items.length > 1 ? t('mobile.chat.steps', { count: items.length }) : ''].filter(Boolean).join(', ')} accessibilityState={{ expanded: open }}>
        <Icon size={15} color={live ? colors.secondary : colors.subtle} strokeWidth={1.8} />
        <Text style={[styles.workText, live && { color: colors.secondary }]} numberOfLines={1}>
          {workLabel(last)}
        </Text>
        {items.length > 1 && <Text style={styles.workCount}>{t('mobile.chat.steps', { count: items.length })}</Text>}
        <ChevronRight size={13} color={colors.faint} style={open ? { transform: [{ rotate: '90deg' }] } : undefined} />
      </Pressable>
      {open && items.map((it) => <WorkStep key={it.id} item={it} chatRef={chatRef} />)}
    </View>
  );
}

// WorkStep is one step of a run; one the chat's lean page left something
// out of (its output, its diffs, a thought) opens to read it, fetched then.
function WorkStep({ item: it, chatRef }: { item: T.ChatItem; chatRef: string }) {
  const [open, setOpen] = useState(false);
  const StepIcon = iconOf(it);
  const head = (
    <View style={styles.workStepRow}>
      <StepIcon size={13} color={colors.faint} strokeWidth={1.8} />
      <Text style={[styles.workStep, it.kind === 'tool' && it.tool?.kind === 'execute' && mono]} numberOfLines={open ? undefined : 2}>
        {workLabel(it)}
      </Text>
    </View>
  );
  if (!it.trimmed) return head;
  return (
    <Pressable onPress={() => setOpen((o) => !o)} accessibilityRole="button" accessibilityState={{ expanded: open }}>
      {head}
      {open && <StepDetail chatRef={chatRef} id={it.id} />}
    </Pressable>
  );
}

// stepLines is how much of a step's output the phone shows: its end.
const stepLines = 40;

function StepDetail({ chatRef, id }: { chatRef: string; id: string }) {
  const t = useT();
  const q = useQuery({ queryKey: ['chatItem', chatRef, id], queryFn: () => api.chatItem(chatRef, id), staleTime: 30_000 });
  if (q.isPending) return <ActivityIndicator color={colors.muted} style={{ marginVertical: 6 }} />;
  if (q.error && !q.data) return <Text style={[styles.stepDetail, { color: colors.rose }]}>{t('mobile.chat.stepFailed', { error: q.error.message })}</Text>;
  const text = stepText(q.data);
  return (
    <Text selectable style={[styles.stepDetail, mono]}>
      {text || t('mobile.chat.noOutput')}
    </Text>
  );
}

// stepText is what a step opened shows: a thought's text, the end of a
// tool's output, or the files it changed.
function stepText(it: T.ChatItem): string {
  if (it.kind === 'thought') return it.text ?? '';
  const out = it.tool?.output?.trimEnd();
  if (out) return out.split('\n').slice(-stepLines).join('\n');
  return (it.tool?.diffs ?? []).map((d) => `${d.created ? '+ ' : '~ '}${d.path}`).join('\n');
}

// MediaButton opens the agent's Media screen: its screenshots and recordings.
function MediaButton({ agent }: { agent: string }) {
  const t = useT();
  const router = useRouter();
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={t('agent.tab.media')} onPress={() => router.push(mediaRoute(agent))} style={styles.headerButton} hitSlop={8} testID="chat-media">
      <Images size={20} color={colors.secondary} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.bg },
  headerButton: { width: 40, height: 40, alignItems: 'center', justifyContent: 'center', borderRadius: 20 },
  list: { paddingHorizontal: 14, paddingVertical: 12 },
  // As an inverted list turns its rows back: on Android it is turned both ways.
  flip: { transform: [Platform.OS === 'android' ? { scale: -1 } : { scaleY: -1 }] },
  empty: { color: colors.subtle, fontSize: 14, textAlign: 'center', padding: 24 },
  userRow: { alignItems: 'flex-end', marginVertical: 8 },
  steerLink: { color: colors.subtle, fontSize: 12, textDecorationLine: 'underline' },
  authorRow: { alignItems: 'flex-start' },
  toldTag: { color: colors.brand300, fontSize: 11.5, fontWeight: '600', marginBottom: 3, marginRight: 4 },
  toldTagAuthor: { marginRight: 0, marginLeft: 4 },
  userBubble: { maxWidth: '85%', backgroundColor: colors.brandSoft, borderRadius: 18, borderBottomRightRadius: 6, paddingHorizontal: 14, paddingVertical: 9, gap: 6 },
  // Another person's message: a plain surface with their colour down its edge.
  authorBubble: { backgroundColor: colors.surface, borderLeftWidth: 2, borderTopLeftRadius: 6, borderBottomLeftRadius: 6, borderBottomRightRadius: 18 },
  gap: { marginVertical: 14, gap: 4, alignItems: 'center' },
  sendingBubble: { opacity: 0.65 },
  sendingFoot: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'flex-end', gap: 12, marginTop: 4, marginRight: 4, maxWidth: '85%' },
  sendingText: { color: colors.subtle, fontSize: 12 },
  sendingFailed: { color: colors.rose, fontSize: 12, flexShrink: 1 },
  withdrawn: { color: colors.subtle, fontSize: 12, fontStyle: 'italic', textAlign: 'right', marginVertical: 8, marginRight: 4 },
  userText: { color: colors.title, fontSize: 15, lineHeight: 21 },
  image: { width: 180, height: 120, borderRadius: 10 },
  assistant: { marginVertical: 6 },
  // A quiet lead's text among its work, not a message to you, reads quieter.
  ownWork: { opacity: 0.65 },
  fold: { alignSelf: 'flex-start', gap: 4, marginVertical: 3, paddingVertical: 4 },
  foldText: { color: colors.subtle, fontSize: 13 },
  work: { marginVertical: 3, paddingVertical: 4, gap: 4 },
  workHead: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  workText: { flex: 1, color: colors.subtle, fontSize: 13 },
  workCount: { color: colors.faint, fontSize: 12 },
  workStepRow: { flexDirection: 'row', alignItems: 'flex-start', gap: 6, paddingLeft: 2 },
  workStep: { flex: 1, color: colors.subtle, fontSize: 12 },
  stepDetail: { color: colors.secondary, fontSize: 11, lineHeight: 15, marginLeft: 21, marginTop: 4, marginBottom: 6 },
  loadError: { gap: 12, alignItems: 'center', padding: 24 },
  error: { borderRadius: 12, backgroundColor: colors.roseSoft, padding: 10, marginVertical: 6 },
  errorText: { color: colors.rose, fontSize: 13, lineHeight: 18 },
  note: { color: colors.subtle, fontSize: 12.5, textAlign: 'center', marginVertical: 6 },
  status: { marginVertical: 4 },
  statusQuestion: { backgroundColor: colors.surface, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, borderStyle: 'dashed' },
  statusCard: { borderRadius: 12, borderWidth: StyleSheet.hairlineWidth, borderColor: 'rgba(56,189,248,0.3)', backgroundColor: 'rgba(56,189,248,0.06)', padding: 10, gap: 6, marginRight: 24 },
  statusFrom: { color: '#7dd3fc', fontSize: 12, fontWeight: '600' },
  statusMuted: { color: colors.subtle, fontSize: 12 },
  statusFoot: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  statusSent: { color: colors.emerald, fontSize: 12 },
  statusSend: { borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong, paddingHorizontal: 10, paddingVertical: 4 },
  statusSendText: { color: colors.secondary, fontSize: 12.5 },
  liveRow: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingVertical: 8 },
  liveText: { flex: 1, color: colors.emerald, fontSize: 13 },
  asleep: { flexDirection: 'row', alignItems: 'center', gap: 10, padding: 12, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: colors.lineStrong, backgroundColor: colors.overlay },
  asleepText: { flex: 1, color: colors.muted, fontSize: 13 },
});
