// The sessions of a project's chat, as a row of chips under its header, as
// the paired phone's web page has them (desktop/src/renderer/web/
// PhoneSessions.tsx) and in the desktop's order: the pinned, then the tab
// groups, then the rest, each with where it stands before its name
// (SessionMark.tsx). A group is one chip, whose sheet lists its sessions; the
// session on screen, when it is one of them, is the chip after it, and a
// group spread on the desktop is spread here too. + opens a new session at
// once, untitled until its first turn names it, and the snoozed wait behind
// the clock at the row's end.
//
// What the desktop does by dragging and right-clicking a tab is behind the ⋯
// of the chip on screen (SessionSheet.tsx). The daemon takes those changes
// from a phone with the "chat" scope; one without it (manage) chooses a
// session to read, and sees none of them.
import { useQuery } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type * as T from '../../shared/api.ts';
import { groupSum, type RowItem } from '../../shared/sessions.ts';
import { api } from '../../connection/api.ts';
import { useT } from '../../lib/i18n.tsx';
import { AlarmClock, ChevronDown, Ellipsis, History, Plus } from '../../ui/lucide.tsx';
import { colors } from '../../ui/theme.ts';
import { ColorDot, SessionMark, SumMark } from './SessionMark.tsx';
import { topicOf } from './sessionRules.ts';
import { SessionSheet, type SheetView } from './SessionSheet.tsx';

export interface SessionBarProps {
  project: string;
  // open is every open session, the snoozed ones too; row and sessions are
  // those the row shows (sessionRules.ts' rowOf).
  open: T.LeadSession[];
  row: RowItem[];
  sessions: T.LeadSession[];
  groups: T.LeadSessionGroup[];
  snoozed: T.LeadSession[];
  current?: string;
  manage: boolean;
  adding: boolean;
  onChoose: (id: string) => void;
  onAdd: () => void;
}

export function SessionBar(props: SessionBarProps) {
  const { project, row, sessions, snoozed, current, manage, onChoose } = props;
  const t = useT();
  const [view, setView] = useState<SheetView>();
  const here = sessions.some((s) => s.id === current);
  // With a session on screen, the closed ones are in its ⋯.
  const closed = useQuery({ queryKey: ['closedLeadSessions', project], queryFn: () => api.closedLeadSessions(project), enabled: manage && !here });

  // The chip on screen is kept in view, as another is chosen and as the row
  // changes around it. It is measured then: where it was laid out isn't said
  // again on the web when only the chips before it change.
  const scroll = useRef<ScrollView>(null);
  const content = useRef<View>(null);
  const chip = useRef<View>(null);
  const seen = useRef({ x: 0, width: 0 });
  const reveal = useCallback(() => {
    if (!chip.current || !content.current) return;
    chip.current.measureLayout(content.current, (left, _top, width) => {
      const { x, width: view } = seen.current;
      if (!view) return;
      if (left < x + edge) scroll.current?.scrollTo({ x: Math.max(0, left - edge) });
      else if (left + width > x + view - edge) scroll.current?.scrollTo({ x: left + width - view + edge });
    });
  }, []);
  const order = row.map((it) => (it.kind === 'tab' ? it.session.id : `${it.group.id}:${it.sessions.map((s) => s.id).join()}`)).join(' ');
  useEffect(reveal, [reveal, current, order]);

  const session = (s: T.LeadSession) => {
    const on = s.id === current;
    return (
      <View
        key={s.id}
        ref={on ? chip : undefined}
        style={[styles.chip, on && styles.chipOn]}
        collapsable={false}
      >
        <Pressable accessibilityRole="tab" accessibilityState={{ selected: on }} onPress={() => !on && onChoose(s.id)} hitSlop={slop} style={[styles.chipPress, on && manage && styles.beforeMore]} testID={`session-${s.id}`}>
          <SessionMark session={s} unread={!on && !!s.unread} />
          <Text style={[styles.chipText, on && styles.chipTextOn]} numberOfLines={1}>
            {topicOf(s)}
          </Text>
        </Pressable>
        {on && manage && (
          <Pressable accessibilityRole="button" accessibilityLabel={t('web.phone.agent.actions', { name: topicOf(s) })} onPress={() => setView({ kind: 'menu', session: s.id })} hitSlop={slop} style={styles.more} testID="session-actions">
            <Ellipsis size={18} color={colors.secondary} />
          </Pressable>
        )}
      </View>
    );
  };

  const chips = row.flatMap((it) => {
    if (it.kind === 'tab') return [session(it.session)];
    const { group: g, sessions: members } = it;
    return [
      <Pressable
        key={`group ${g.id}`}
        accessibilityRole="button"
        accessibilityLabel={t('sessions.group.label', { name: g.name || t('sessions.group.unnamed'), count: members.length })}
        onPress={() => setView({ kind: 'members', group: g.id })}
        hitSlop={slop}
        style={[styles.chip, styles.group]}
        testID={`session-group-${g.id}`}
      >
        <ColorDot color={g.color} />
        {g.name ? (
          <Text style={[styles.chipText, styles.groupName]} numberOfLines={1}>
            {g.name}
          </Text>
        ) : null}
        <Text style={styles.count}>{members.length}</Text>
        <SumMark sum={groupSum(members, g.collapsed ? current : undefined, {})} />
        <ChevronDown size={14} color={colors.subtle} />
      </Pressable>,
      ...(g.collapsed ? members.filter((s) => s.id === current) : members).map(session),
    ];
  });

  // One session, and nothing to do to it: the header names it.
  if (!manage && snoozed.length === 0 && row.length < 2 && row[0]?.kind !== 'group') return null;
  return (
    <>
      <ScrollView
        ref={scroll}
        horizontal
        showsHorizontalScrollIndicator={false}
        style={styles.scroll}
        keyboardShouldPersistTaps="handled"
        accessibilityLabel={t('sessions.label')}
        onLayout={(ev) => {
          seen.current.width = ev.nativeEvent.layout.width;
          reveal();
        }}
        onScroll={(ev) => {
          seen.current.x = ev.nativeEvent.contentOffset.x;
        }}
        scrollEventThrottle={50}
      >
        <View ref={content} style={styles.bar} onLayout={reveal}>
          {chips}
          {manage && (
            <Pressable accessibilityRole="button" accessibilityLabel={t('sessions.new')} disabled={props.adding} onPress={props.onAdd} hitSlop={slop} style={[styles.tool, props.adding && { opacity: 0.5 }]} testID="session-new">
              <Plus size={16} color={colors.muted} />
              {sessions.length === 0 && <Text style={styles.chipText}>{t('sessions.new')}</Text>}
            </Pressable>
          )}
          {snoozed.length > 0 && (
            <Pressable accessibilityRole="button" accessibilityLabel={t('sessions.snoozed.count', { count: snoozed.length })} onPress={() => setView({ kind: 'snoozed' })} hitSlop={slop} style={styles.tool} testID="sessions-snoozed">
              <AlarmClock size={16} color={colors.muted} />
              <Text style={styles.count}>{snoozed.length}</Text>
            </Pressable>
          )}
          {manage && !here && !!closed.data?.length && (
            <Pressable accessibilityRole="button" accessibilityLabel={t('sessions.historyCount', { count: closed.data.length })} onPress={() => setView({ kind: 'closed' })} hitSlop={slop} style={styles.tool} testID="sessions-closed">
              <History size={16} color={colors.muted} />
            </Pressable>
          )}
        </View>
      </ScrollView>
      <SessionSheet {...props} view={view} go={setView} />
    </>
  );
}

const edge = 12;
// A chip is 36 high, and a fingertip's 44 to touch.
const slop = { top: 4, bottom: 4 };

const styles = StyleSheet.create({
  // Its own height, however long the chat under it is.
  scroll: { flexGrow: 0, flexShrink: 0, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.lineStrong },
  bar: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: edge, paddingVertical: 6 },
  chip: { flexDirection: 'row', alignItems: 'center', height: 36, maxWidth: 230, borderRadius: 18, backgroundColor: colors.surface },
  chipOn: { backgroundColor: colors.brandSoft },
  chipPress: { flexShrink: 1, height: 36, flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 13 },
  beforeMore: { paddingRight: 2 },
  chipText: { flexShrink: 1, color: colors.muted, fontSize: 13 },
  chipTextOn: { color: colors.title, fontWeight: '600' },
  more: { width: 40, height: 36, alignItems: 'center', justifyContent: 'center' },
  group: { gap: 6, paddingHorizontal: 12, backgroundColor: 'transparent', borderWidth: StyleSheet.hairlineWidth, borderColor: colors.faint },
  groupName: { color: colors.secondary },
  count: { color: colors.subtle, fontSize: 12, fontVariant: ['tabular-nums'] },
  tool: { flexDirection: 'row', alignItems: 'center', justifyContent: 'center', gap: 5, minWidth: 40, height: 36, borderRadius: 18, paddingHorizontal: 10 },
});
