// What a paired phone does to the sessions of a project's chat, in one bottom
// sheet: the menu of the session on screen (rename, pin, snooze, move a
// place, group, close) and the choices behind its rows, the closed sessions
// to reopen, the snoozed ones to wake, and a tab group's to go to. The web
// page's sheets (desktop/src/renderer/web/PhoneSessions.tsx) in this app's.
//
// Nothing here waits for a connection: a change made without one is refused
// where it was tapped, and what the computer refuses is said there too
// (sessionRules.ts). The lists change once it has answered.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { ActivityIndicator, Alert, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { afterClose, isUnread, sessionMoves, sessionStatus, snoozeChoices, wakeTime } from '../../shared/sessions.ts';
import { api, ApiError, Unsent } from '../../connection/api.ts';
import { refreshPhone, session as computer } from '../../connection/session.ts';
import { useT } from '../../lib/i18n.tsx';
import { ago } from '../../lib/time.ts';
import { AlarmClock, ChevronLeft, ChevronRight, FolderPlus, History, Layers, LogOut, Pencil, Pin, PinOff, Plus, RotateCcw, RotateCw, X, type LucideIcon } from '../../ui/lucide.tsx';
import { Button, Note } from '../../ui/parts.tsx';
import { Sheet, SheetRow } from '../../ui/Sheet.tsx';
import { colors } from '../../ui/theme.ts';
import { useTextHold } from '../updates/hold.ts';
import type { SessionBarProps } from './SessionBar.tsx';
import { ColorDot, SessionMark } from './SessionMark.tsx';
import { placed, refusalOf, refusalText, reordered, topicOf } from './sessionRules.ts';
import { chatKey } from './thread.ts';

type OfSession = 'menu' | 'rename' | 'snooze' | 'group' | 'newGroup';
// session is the one the sheet was opened on: were another to take its place
// on the screen, what is tapped would be done to that one.
export type SheetView = { kind: OfSession; session: string } | { kind: 'closed'; session?: string } | { kind: 'snoozed' } | { kind: 'members'; group: string };

type Go = (view: SheetView | undefined) => void;

// useChanges is asking the computer for one change at a time: busy is the row
// it was asked from, error why it wasn't made.
function useChanges(project: string, isOpen: () => boolean) {
  const t = useT();
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const asking = useRef(false);

  const refuse = (text: string) => {
    if (isOpen()) setError(text);
    else Alert.alert(t('sessions.label'), text);
  };
  // ask answers whether it was done.
  const ask = async <R,>(row: string, change: () => Promise<R>, done: (answer: R) => void): Promise<boolean> => {
    if (asking.current) return false;
    setError(undefined);
    const name = computer()?.name ?? '';
    if (!computer()?.route) {
      refuse(refusalText('offline', name, ''));
      return false;
    }
    asking.current = true;
    setBusy(row);
    try {
      done(await change());
      return true;
    } catch (err) {
      const why = refusalOf(err instanceof ApiError ? err : { message: err instanceof Error ? err.message : String(err) }, err instanceof Unsent);
      // Its scopes are other than the phone thought.
      if (why === 'noScope') void refreshPhone();
      refuse(refusalText(why, name, err instanceof Error ? err.message : String(err)));
      return false;
    } finally {
      asking.current = false;
      setBusy(undefined);
      for (const list of ['leadSessions', 'leadSessionGroups', 'closedLeadSessions']) void queryClient.invalidateQueries({ queryKey: [list, project] });
    }
  };
  return { busy, error, ask, clear: () => setError(undefined) };
}

export function SessionSheet({ view, go, ...bar }: SessionBarProps & { view: SheetView | undefined; go: Go }) {
  const { project, open, sessions, groups, snoozed, current, manage, onChoose } = bar;
  const t = useT();
  const queryClient = useQueryClient();
  const viewNow = useRef(view);
  viewNow.current = view;
  const { busy, error, ask, clear } = useChanges(project, () => !!viewNow.current);
  const show: Go = (v) => {
    clear();
    go(v);
  };
  const shut = () => show(undefined);

  // What it showed stays while it slides away.
  const held = useRef(view);
  if (view) held.current = view;
  const v = view ?? held.current;
  const there = v && 'session' in v ? sessions.find((x) => x.id === v.session) : undefined;
  const was = useRef(there);
  if (there) was.current = there;
  const s = there ?? (view ? undefined : was.current);
  const members = v?.kind === 'members' ? sessions.filter((x) => x.group === v.group && !x.pinned) : [];
  // Closed, snoozed or emptied meanwhile, here or on the computer: nothing to
  // act on, unless that is still to be said.
  const gone = !!view && !busy && !error && (view.kind === 'snoozed' ? snoozed.length === 0 : view.kind === 'members' ? members.length === 0 : view.kind !== 'closed' && !s);
  useEffect(() => {
    if (gone) go(undefined);
  }, [gone, go]);
  // The menu counts the closed ones, which the sheet lists.
  const closed = useQuery({ queryKey: ['closedLeadSessions', project], queryFn: () => api.closedLeadSessions(project), enabled: manage && (view?.kind === 'menu' || view?.kind === 'closed') });

  if (!v) return null;

  const setOpen = (change: (held: T.LeadSession[]) => T.LeadSession[]) => queryClient.setQueryData<T.LeadSession[]>(['leadSessions', project], (h) => change(h ?? []));
  const keep = (x: T.LeadSession) => setOpen((h) => placed(h, x, groups));
  // change does one thing and shuts the sheet; one that fails stays, and says why.
  const change = async <R,>(row: string, what: () => Promise<R>, done: (answer: R) => void) => {
    if (await ask(row, what, done)) go(undefined);
  };
  // leave is change for what takes the session off the row: the one beside it
  // comes on screen first, as the draft of a session that goes by itself
  // follows to the next (Composer.tsx), and this one's is its own.
  const leave = async (x: T.LeadSession, row: string, what: () => Promise<T.LeadSession>, done: (answer: T.LeadSession) => void) => {
    const next = x.id === current && computer()?.route ? afterClose(sessions, x.id) : undefined;
    if (next) onChoose(next.id);
    if (await ask(row, what, done)) go(undefined);
    else if (next) onChoose(x.id);
  };
  const patch = (x: T.LeadSession, row: string, p: T.LeadSessionPatch) => void change(row, () => api.patchLeadSession(project, x.id, p), keep);
  const snooze = (x: T.LeadSession, row: string, until: Date) => void leave(x, row, () => api.snoozeLeadSession(project, x.id, until), keep);
  const close = (x: T.LeadSession) =>
    void leave(
      x,
      'close',
      () => api.closeLeadSession(project, x.id),
      (gone) => {
        setOpen((h) => h.filter((y) => y.id !== gone.id));
        // Its chat stopped: read again when it is next shown.
        queryClient.removeQueries({ queryKey: chatKey(gone.ref), exact: true });
      },
    );
  const back = (x: T.LeadSession) => {
    keep(x);
    onChoose(x.id);
  };
  const wake = (x: T.LeadSession) => void change(x.id, () => api.snoozeLeadSession(project, x.id), back);
  const reopen = (x: T.LeadSession) => void change(x.id, () => api.reopenLeadSession(project, x.id), back);
  // The sheet stays open, to move it again.
  const move = (x: T.LeadSession, row: string, before: string | undefined) =>
    void ask(
      row,
      () => api.orderLeadSessions(project, reordered(open, sessions, x.id, before, groups).ids),
      (list) => setOpen(() => list),
    );
  const newGroup = (x: T.LeadSession, name: string) =>
    void change(
      'save',
      () => api.newLeadSessionGroup(project, { name, sessions: [x.id] }),
      (g) => {
        queryClient.setQueryData<T.LeadSessionGroup[]>(['leadSessionGroups', project], (h) => [...(h ?? []), g]);
        setOpen((h) => h.map((y) => (y.id === x.id ? { ...y, group: g.id } : y)));
      },
    );
  const addTo = (group: string) => void change('new', () => api.newLeadSession(project, { from: current, group }), back);

  const row = (id: string, Icon: LucideIcon, label: string, onPress: () => void, more: { detail?: string; note?: string } = {}) => (
    <SheetRow key={id} label={label} {...more} icon={busy === id ? <Busy /> : <Icon size={18} color={colors.secondary} />} disabled={!!busy} onPress={onPress} testID={`session-do-${id}`} />
  );

  const content = (): { title: string; onBack?: () => void; body: ReactNode } => {
    if (v.kind === 'snoozed') {
      return {
        title: t('sessions.snoozed.title'),
        body: snoozed.map((x) => (
          <Line key={x.id} topic={topicOf(x)} detail={t('sessions.snoozed.back', { when: wakeTime(x.snoozedUntil!) })}>
            {manage && <LineButton icon={AlarmClock} label={t('sessions.snoozed.wake')} topic={topicOf(x)} busy={busy === x.id} disabled={!!busy} onPress={() => wake(x)} />}
          </Line>
        )),
      };
    }
    if (v.kind === 'members') {
      return {
        title: groups.find((g) => g.id === v.group)?.name || t('sessions.group.unnamed'),
        body: (
          <>
            {members.map((x) => {
              const unread = x.id !== current && isUnread(x);
              return (
                <SheetRow
                  key={x.id}
                  icon={unread || sessionStatus(x) !== 'idle' ? <SessionMark session={x} unread={unread} /> : <ColorDot color={x.color} />}
                  label={topicOf(x)}
                  detail={x.agents > 0 ? t('sessions.agentCount', { count: x.agents }) : undefined}
                  selected={x.id === current}
                  onPress={() => {
                    shut();
                    onChoose(x.id);
                  }}
                  testID={`session-member-${x.id}`}
                />
              );
            })}
            {manage && row('new', Plus, t('sessions.group.newSession'), () => addTo(v.group))}
          </>
        ),
      };
    }
    if (v.kind === 'closed') {
      const from = v.session;
      return {
        title: t('web.phone.session.closed'),
        onBack: from ? () => show({ kind: 'menu', session: from }) : undefined,
        body: closed.data ? (
          closed.data.length === 0 ? (
            <Text style={styles.empty}>{t('sessions.historyEmpty')}</Text>
          ) : (
            closed.data.map((x) => (
              <Line key={x.id} topic={topicOf(x)} detail={x.closedAt ? t(x.settled ? 'sessions.settledAgo' : 'sessions.closedAgo', { when: ago(x.closedAt) }) : t('sessions.activeAgo', { when: ago(x.activeAt) })}>
                {/* One of a computer that is off is here until it is back. */}
                {x.computer?.online !== false && <LineButton icon={RotateCcw} label={t('sessions.reopen')} topic={topicOf(x)} busy={busy === x.id} disabled={!!busy} onPress={() => reopen(x)} />}
              </Line>
            ))
          )
        ) : closed.error ? (
          <View style={styles.form}>
            <Note tone="error">{closed.error.message}</Note>
            <Button label={t('mobile.crash.retry')} icon={RotateCw} kind="secondary" busy={closed.isFetching} onPress={() => void closed.refetch()} />
          </View>
        ) : (
          <ActivityIndicator color={colors.muted} style={styles.loading} />
        ),
      };
    }
    if (!s) return { title: '', body: null };
    const to = (kind: OfSession) => () => show({ kind, session: s.id });
    switch (v.kind) {
      case 'rename':
        return { title: t('sessions.rename'), onBack: to('menu'), body: <NameForm initial={topicOf(s)} label={t('sessions.rename')} maxLength={200} busy={busy === 'save'} onDone={(topic) => (topic === topicOf(s) ? shut() : patch(s, 'save', { topic }))} /> };
      case 'snooze':
        return {
          title: t('sessions.snooze.until'),
          onBack: to('menu'),
          body: snoozeChoices(new Date()).map((c) => row(c.key, AlarmClock, t(`sessions.snooze.${c.key}`), () => snooze(s, c.key, c.until), { detail: wakeTime(c.until.toISOString()) })),
        };
      case 'group':
        return {
          title: t('sessions.group.moveTo'),
          onBack: to('menu'),
          body: (
            <>
              {groups
                .filter((g) => g.id !== s.group)
                .map((g) => (
                  <SheetRow key={g.id} icon={busy === g.id ? <Busy /> : <ColorDot color={g.color} />} label={g.name || t('sessions.group.unnamed')} disabled={!!busy} onPress={() => patch(s, g.id, { group: g.id })} testID={`session-to-${g.id}`} />
                ))}
              {row('new-group', FolderPlus, t('sessions.group.new'), to('newGroup'))}
              {s.group ? row('no-group', LogOut, t('sessions.group.remove'), () => patch(s, 'no-group', { group: '' })) : null}
            </>
          ),
        };
      case 'newGroup':
        return { title: t('sessions.group.name'), onBack: to('group'), body: <NameForm initial="" label={t('sessions.group.name')} maxLength={60} busy={busy === 'save'} onDone={(name) => newGroup(s, name)} /> };
      case 'menu': {
        // Another computer's session is that one's to rename, pin, move and
        // group: here it is snoozed, and closed on this computer alone.
        const mounted = !!s.computer;
        const { before, after } = sessionMoves(sessions, s.id);
        return {
          title: topicOf(s),
          body: (
            <>
              {!mounted && row('rename', Pencil, t('sessions.rename'), to('rename'))}
              {!mounted && row('pin', s.pinned ? PinOff : Pin, t(s.pinned ? 'sessions.unpin' : 'sessions.pin'), () => patch(s, 'pin', { pinned: !s.pinned }))}
              {row('snooze', AlarmClock, t('sessions.snooze.label'), to('snooze'), { note: t('sessions.snooze.hint') })}
              {before && row('before', ChevronLeft, t('web.phone.session.before', { topic: topicOf(before.past) }), () => move(s, 'before', before.before))}
              {after && row('after', ChevronRight, t('web.phone.session.after', { topic: topicOf(after.past) }), () => move(s, 'after', after.before))}
              {!mounted && !s.pinned && row('group', Layers, t('sessions.group.moveTo'), to('group'), { detail: groups.find((g) => g.id === s.group)?.name })}
              {row('close', X, t(mounted ? 'sessions.closeHere' : 'sessions.close'), () => close(s))}
              {row('closed', History, t('web.phone.session.closed'), () => show({ kind: 'closed', session: s.id }), { detail: closed.data ? String(closed.data.length) : undefined })}
            </>
          ),
        };
      }
    }
  };
  const { title, onBack, body } = content();
  return (
    <Sheet open={!!view} onClose={shut} label={title || t('sessions.label')} title={title} onBack={onBack}>
      {error ? (
        <View style={styles.error} accessibilityRole="alert" testID="session-error">
          <Note tone="error">{error}</Note>
        </View>
      ) : null}
      {body}
    </Sheet>
  );
}

const Busy = () => <ActivityIndicator size="small" color={colors.muted} />;

function NameForm({ initial, label, maxLength, busy, onDone }: { initial: string; label: string; maxLength: number; busy: boolean; onDone: (name: string) => void }) {
  const t = useT();
  const [name, setName] = useState(initial);
  useTextHold(name === initial ? '' : name);
  const submit = () => {
    if (name.trim() && !busy) onDone(name.trim());
  };
  return (
    <View style={styles.form}>
      <TextInput
        autoFocus
        selectTextOnFocus
        accessibilityLabel={label}
        value={name}
        onChangeText={setName}
        maxLength={maxLength}
        returnKeyType="done"
        submitBehavior="submit"
        onSubmitEditing={submit}
        style={styles.input}
        testID="session-name"
      />
      <Button label={t('common.save')} busy={busy} disabled={!name.trim()} onPress={submit} />
    </View>
  );
}

// Line is a session in a sheet with a button of its own beside it.
function Line({ topic, detail, children }: { topic: string; detail: string; children?: ReactNode }) {
  return (
    <View style={styles.line}>
      <View style={styles.lineText}>
        <Text style={styles.topic} numberOfLines={1}>
          {topic}
        </Text>
        <Text style={styles.detail} numberOfLines={1}>
          {detail}
        </Text>
      </View>
      {children}
    </View>
  );
}

function LineButton({ icon: Icon, label, topic, busy, disabled, onPress }: { icon: LucideIcon; label: string; topic: string; busy: boolean; disabled: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={`${label}: ${topic}`} accessibilityState={{ disabled, busy }} disabled={disabled} onPress={onPress} style={({ pressed }) => [styles.lineButton, pressed && { backgroundColor: colors.raised }, disabled && !busy && { opacity: 0.5 }]}>
      {busy ? <Busy /> : <Icon size={15} color={colors.title} />}
      <Text style={styles.lineButtonText}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  error: { paddingHorizontal: 18, paddingVertical: 6 },
  empty: { color: colors.subtle, fontSize: 14, lineHeight: 20, paddingHorizontal: 18, paddingVertical: 12 },
  loading: { marginVertical: 20 },
  form: { gap: 10, paddingHorizontal: 18, paddingVertical: 8 },
  input: { minHeight: 48, borderRadius: 12, paddingHorizontal: 12, backgroundColor: colors.raised, color: colors.primary, fontSize: 16 },
  line: { flexDirection: 'row', alignItems: 'center', gap: 10, minHeight: 56, paddingHorizontal: 18, paddingVertical: 6 },
  lineText: { flex: 1, minWidth: 0, gap: 2 },
  topic: { color: colors.primary, fontSize: 15 },
  detail: { color: colors.subtle, fontSize: 12 },
  lineButton: { flexDirection: 'row', alignItems: 'center', gap: 6, minHeight: 44, borderRadius: 22, paddingHorizontal: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.lineStrong },
  lineButtonText: { color: colors.title, fontSize: 14, fontWeight: '500' },
});
