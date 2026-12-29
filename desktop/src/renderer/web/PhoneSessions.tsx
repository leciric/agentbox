// A chat's sessions on the phone, in the place of the desktop's tabs
// (components/chat/SessionTabs.tsx) and on the same changes, which
// SessionChatPanel makes: a chip for each, the pinned first, then the tab
// groups, then the rest. A group is one chip, whose sheet lists its sessions;
// the session on screen, when it is one of them, is the chip after it, and a
// group spread on the desktop is spread here too.
//
// What the desktop does by dragging, double-clicking and right-clicking a tab
// is behind the ⋯ of the chip on screen (SessionSheet): rename, pin, snooze,
// move a place, group, close, and the closed sessions to reopen. The daemon
// takes these from a phone with the "chat" scope (internal/daemon/lan.go's
// lanWrites); one without it chooses a session and reads the history, and
// sees none of them.
import { AlarmClock, ArrowLeft, ChevronDown, ChevronLeft, ChevronRight, FolderPlus, History, Layers, LogOut, Pencil, Pin, PinOff, Plus, RotateCcw, X } from 'lucide-react';
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import type * as T from '../../shared/api';
import type { PhoneSessionRowProps } from '../components/ProjectChatPanel';
import { useClosedSessions } from '../components/chat/SessionHistory';
import { SessionStatusMark } from '../components/chat/SessionStatusMark';
import { GroupDot, GroupSumMark } from '../components/chat/SessionTabs';
import { offline } from '../lib/agentName';
import { useT } from '../lib/i18n';
import { isUnread, sessionColor, sessionStatus, snoozeChoices, useSeenAt, wakeTime } from '../lib/sessions';
import { useChatsUnread } from '../lib/useChatsUnread';
import { groupSum, tabRow } from '../../shared/tabGroups';
import { cn, timeAgo } from '../lib/utils';
import { BottomSheet, MoreButton, SheetButton, SheetRow, type SheetItem } from './PhoneSheet';
import { sessionMoves } from '../../shared/sessionMoves';

type RowProps = PhoneSessionRowProps & { manage: boolean };

const chip = 'flex h-9 shrink-0 scroll-mx-3 items-center rounded-full';
// A chip's buttons are a fingertip's 44 px, over its 36.
const chipButton = 'flex h-11 min-w-11 items-center justify-center gap-1.5 rounded-full px-3 text-body';

// PhoneSessionRow is the row of chips under the project's tabs.
export function PhoneSessionRow(props: RowProps) {
  const { sessions, groups = [], current, snoozed = [], manage } = props;
  const t = useT();
  const seen = useSeenAt();
  const marked = useChatsUnread();
  const row = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<'session' | 'snoozed' | { group: string } | null>(null);
  const shut = (o: boolean) => !o && setOpen(null);
  const items = tabRow(sessions, groups);
  const on = sessions.find((s) => s.id === current);
  // The chip on screen, its ⋯ included, is kept in view as the row changes
  // around it (the groups are read after the sessions) and as a rename
  // widens it.
  const shape = items.map((it) => (it.kind === 'tab' ? `${it.session.id} ${it.session.topic}` : `${it.group.id} ${it.group.name} ${it.group.collapsed} ${it.sessions.map((s) => `${s.id} ${s.topic}`).join(' ')}`)).join('|');
  useEffect(() => {
    row.current?.querySelector('[data-phone-session-on]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [current, shape]);

  const session = (s: T.LeadSession) => {
    const here = s.id === current;
    const color = sessionColor(sessions, s);
    const unread = marked.has(s.ref) || (!here && isUnread(s, seen[s.ref]));
    return (
      <div key={s.id} className={cn(chip, here ? 'bg-surface-strong text-primary' : 'bg-surface-faint text-muted')} data-phone-session={s.id} data-phone-session-on={here || undefined}>
        <button type="button" aria-current={here || undefined} onClick={() => !here && props.onChoose(s.id)} className={cn(chipButton, here && manage && 'pr-0')}>
          <SessionStatusMark session={s} unread={unread} />
          {s.pinned && !unread && sessionStatus(s) === 'idle' && <Pin aria-label={t('sessions.pinned')} className="size-3 shrink-0 -rotate-45 text-subtle" />}
          <span className={cn('max-w-40 truncate', color && (here ? 'session-line' : 'session-line-quiet'))} data-session-color={color}>
            {s.topic}
          </span>
        </button>
        {here && manage && <MoreButton label={t('web.phone.agent.actions', { name: s.topic })} onClick={() => setOpen('session')} data-phone-session-actions={s.id} />}
      </div>
    );
  };

  const group = (g: T.LeadSessionGroup, members: T.LeadSession[]) => {
    const here = members.find((s) => s.id === current);
    return (
      <div key={g.id} className="flex shrink-0 items-center gap-1" data-phone-session-group={g.id}>
        <button
          type="button"
          aria-haspopup="dialog"
          aria-label={t('sessions.group.label', { name: g.name || t('sessions.group.unnamed'), count: members.length })}
          onClick={() => setOpen({ group: g.id })}
          className="flex h-11 shrink-0 items-center rounded-full"
        >
          <span className={cn(chip, 'gap-1.5 border border-line px-3 text-body text-secondary')}>
            <GroupDot color={g.color} />
            {g.name && <span className="max-w-32 truncate">{g.name}</span>}
            <span className="text-caption tabular-nums text-subtle">{members.length}</span>
            <GroupSumMark sum={groupSum(members, g.collapsed ? current : undefined, seen, marked)} />
            <ChevronDown className="size-3.5 text-subtle" />
          </span>
        </button>
        {g.collapsed ? here && session(here) : members.map(session)}
      </div>
    );
  };

  const opened = typeof open === 'object' && open ? items.find((it) => it.kind === 'group' && it.group.id === open.group) : undefined;
  const icon = 'flex h-11 min-w-11 shrink-0 items-center justify-center gap-1 rounded-full px-2 text-secondary active:bg-surface-raised disabled:opacity-50';
  return (
    <>
      <div ref={row} role="group" aria-label={t('sessions.label')} className="flex min-w-0 shrink-0 items-center gap-1 overflow-x-auto px-3 py-1 [scrollbar-width:none]" data-phone-sessions>
        {items.map((it) => (it.kind === 'group' ? group(it.group, it.sessions) : session(it.session)))}
        {manage && (
          <button type="button" aria-label={t('sessions.new')} disabled={props.adding} onClick={props.onAdd} className={icon} data-session-new>
            <Plus className="size-4" />
          </button>
        )}
        {snoozed.length > 0 && (
          <button type="button" aria-haspopup="dialog" aria-label={t('sessions.snoozed.count', { count: snoozed.length })} onClick={() => setOpen('snoozed')} className={icon} data-phone-session-snoozed>
            <AlarmClock className="size-4" />
            <span className="text-caption tabular-nums">{snoozed.length}</span>
          </button>
        )}
        {/* With the ⋯, the closed sessions are in it. */}
        {(!manage || !on) && props.closedCount > 0 && (
          <button type="button" aria-label={t('sessions.historyCount', { count: props.closedCount })} onClick={props.onHistory} className={icon} data-session-history-open>
            <History className="size-4" />
          </button>
        )}
      </div>
      {on && manage && <SessionSheet {...props} session={on} open={open === 'session'} onOpenChange={shut} />}
      <GroupSheet {...props} item={opened?.kind === 'group' ? opened : undefined} seen={seen} onOpenChange={shut} />
      <BottomSheet open={open === 'snoozed' && snoozed.length > 0} onOpenChange={shut} title={t('sessions.snoozed.title')}>
        <div className="grid gap-1.5">
          {snoozed.map((s) => (
            <Line key={s.id} topic={s.topic} detail={t('sessions.snoozed.back', { when: wakeTime(s.snoozedUntil!) })} data-phone-snoozed={s.id}>
              {manage && (
                <LineButton
                  onClick={() => {
                    setOpen(null);
                    props.onWake?.(s.id);
                  }}
                  data-phone-session-wake={s.id}
                >
                  {t('sessions.snoozed.wake')}
                </LineButton>
              )}
            </Line>
          ))}
        </div>
      </BottomSheet>
    </>
  );
}

// GroupSheet is a tab group's sessions, to go to one.
function GroupSheet({ item, current, seen, manage, onChoose, onAddToGroup, onOpenChange }: RowProps & { item?: { group: T.LeadSessionGroup; sessions: T.LeadSession[] }; seen: Record<string, string>; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const marked = useChatsUnread();
  const pick = (fn: () => void) => () => {
    onOpenChange(false);
    fn();
  };
  return (
    <BottomSheet open={!!item} onOpenChange={onOpenChange} title={item?.group.name || t('sessions.group.unnamed')}>
      <div className="grid gap-1.5">
        {item?.sessions.map((s) => {
          const unread = marked.has(s.ref) || (s.id !== current && isUnread(s, seen[s.ref]));
          return (
            <SheetRow
              key={s.id}
              icon={unread || sessionStatus(s) !== 'idle' ? <SessionStatusMark session={s} unread={unread} /> : <GroupDot color={s.color} />}
              hint={s.agents > 0 ? t('sessions.agentCount', { count: s.agents }) : undefined}
              aria-current={s.id === current || undefined}
              onClick={pick(() => onChoose(s.id))}
              data-phone-group-session={s.id}
            >
              {s.topic}
            </SheetRow>
          );
        })}
        {manage && item && (
          <SheetRow icon={<Plus className="size-4" />} onClick={pick(() => onAddToGroup?.(item.group.id))} data-phone-group-new>
            {t('sessions.group.newSession')}
          </SheetRow>
        )}
      </div>
    </BottomSheet>
  );
}

type View = 'menu' | 'rename' | 'snooze' | 'group' | 'newGroup' | 'closed';

// SessionSheet is what can be done to the session on screen: a menu, and the
// choices behind some of its rows in the same sheet. Moving keeps it open, to
// move again; what else is chosen closes it.
function SessionSheet({ session: s, open, onOpenChange, ...row }: RowProps & { session: T.LeadSession; open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const [view, setView] = useState<View>('menu');
  useEffect(() => {
    if (open) setView('menu');
  }, [open, s.id]);
  const shut = () => onOpenChange(false);
  const groups = row.groups ?? [];
  // Another computer's session is that one's to rename, pin, move and group,
  // as on the desktop: here it is snoozed, and closed on this computer alone.
  const mounted = !!s.computer;
  const moves = sessionMoves(row.sessions, s.id);
  const title: Record<View, string> = {
    menu: s.topic,
    rename: t('sessions.rename'),
    snooze: t('sessions.snooze.until'),
    group: t('sessions.group.moveTo'),
    newGroup: t('sessions.group.name'),
    closed: t('web.phone.session.closed'),
  };
  const back = view !== 'menu' && (
    <button type="button" aria-label={t('common.back')} onClick={() => setView(view === 'newGroup' ? 'group' : 'menu')} className="-mr-2 flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised" data-phone-session-back>
      <ArrowLeft className="size-5" />
    </button>
  );
  const does = (id: string, icon: SheetItem['icon'], label: string, onSelect: () => void, hint?: string): SheetItem => ({ id, icon, label, onSelect, hint });
  const menu: SheetItem[] = [];
  if (!mounted) {
    menu.push(does('rename', Pencil, t('sessions.rename'), () => setView('rename')));
    menu.push(does('pin', s.pinned ? PinOff : Pin, t(s.pinned ? 'sessions.unpin' : 'sessions.pin'), () => (shut(), row.onPin(s.id, !s.pinned))));
  }
  menu.push(does('snooze', AlarmClock, t('sessions.snooze.label'), () => setView('snooze'), t('sessions.snooze.hint')));
  if (moves.before) menu.push(does('before', ChevronLeft, t('web.phone.session.before', { topic: moves.before.past.topic }), () => row.onMove(s.id, moves.before!.before)));
  if (moves.after) menu.push(does('after', ChevronRight, t('web.phone.session.after', { topic: moves.after.past.topic }), () => row.onMove(s.id, moves.after!.before)));
  if (!mounted && !s.pinned) menu.push(does('group', Layers, t('sessions.group.moveTo'), () => setView('group'), groups.find((g) => g.id === s.group)?.name));
  menu.push(does('close', X, t(mounted ? 'sessions.closeHere' : 'sessions.close'), () => (shut(), row.onClose(s.id))));
  menu.push(does('closed', History, t('web.phone.session.closed'), () => setView('closed'), t('sessions.historyCount', { count: row.closedCount })));

  return (
    <BottomSheet open={open} onOpenChange={onOpenChange} title={title[view]} action={back || undefined} data-phone-session-sheet={view}>
      {view === 'menu' && <Rows items={menu} />}
      {view === 'rename' && (
        <NameForm
          initial={s.topic}
          label={t('sessions.rename')}
          maxLength={200}
          onDone={(topic) => {
            shut();
            if (topic !== s.topic) row.onRename(s.id, topic);
          }}
        />
      )}
      {view === 'snooze' && <Rows items={snoozeChoices(new Date()).map((c) => does(c.key, AlarmClock, t(`sessions.snooze.${c.key}`), () => (shut(), row.onSnooze(s.id, c.until)), wakeTime(c.until.toISOString())))} />}
      {view === 'group' && (
        <div className="grid gap-1.5">
          {groups
            .filter((g) => g.id !== s.group)
            .map((g) => (
              <SheetRow key={g.id} icon={<GroupDot color={g.color} />} onClick={() => (shut(), row.onGroup?.(s.id, g.id))} data-phone-session-to={g.id}>
                {g.name || t('sessions.group.unnamed')}
              </SheetRow>
            ))}
          <Rows
            items={[
              does('new-group', FolderPlus, t('sessions.group.new'), () => setView('newGroup')),
              ...(s.group ? [does('no-group', LogOut, t('sessions.group.remove'), () => (shut(), row.onGroup?.(s.id, '')))] : []),
            ]}
          />
        </div>
      )}
      {view === 'newGroup' && <NameForm initial="" label={t('sessions.group.name')} maxLength={60} onDone={(name) => (shut(), void row.onNewGroup?.([s.id], name))} />}
      {view === 'closed' && (
        <ClosedSessions
          project={row.project}
          onRead={(id) => (shut(), row.onRead(id))}
          onReopen={(id) => (shut(), row.onReopen(id))}
        />
      )}
    </BottomSheet>
  );
}

// Rows is SheetMenu's rows for a sheet with more than one list: choosing one
// leaves the sheet to the row.
function Rows({ items }: { items: SheetItem[] }) {
  return (
    <div className="grid gap-1.5">
      {items.map(({ id, icon: Icon, label, hint, onSelect }) => (
        <SheetRow key={id} icon={<Icon className="size-4" />} hint={hint} onClick={onSelect} data-phone-sheet-item={id}>
          {label}
        </SheetRow>
      ))}
    </div>
  );
}

function NameForm({ initial, label, maxLength, onDone }: { initial: string; label: string; maxLength: number; onDone: (name: string) => void }) {
  const t = useT();
  const [name, setName] = useState(initial);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (name.trim()) onDone(name.trim());
  };
  return (
    <form className="grid gap-3" onSubmit={submit}>
      {/* text-heading: under 16 px, Safari zooms the page in on the focus. */}
      <input
        autoFocus
        aria-label={label}
        value={name}
        maxLength={maxLength}
        enterKeyHint="done"
        onFocus={(e) => e.target.select()}
        onChange={(e) => setName(e.target.value)}
        className="h-12 w-full min-w-0 rounded-2xl border border-line bg-surface-faint px-3 text-heading text-primary focus:border-focus focus:outline-none"
        data-phone-session-name
      />
      <SheetButton type="submit" primary disabled={!name.trim()} data-phone-session-save>
        {t('common.save')}
      </SheetButton>
    </form>
  );
}

// ClosedSessions is the chat's history (SessionHistory) in the sheet: a tap
// reads one there, and Reopen brings it back among the chips.
function ClosedSessions({ project, onRead, onReopen }: { project: string; onRead: (id: string) => void; onReopen: (id: string) => void }) {
  const t = useT();
  const closed = useClosedSessions(project);
  if (!closed.data) return <p className="px-1 text-body text-subtle">{t(closed.error ? 'chat.unavailable' : 'common.loading')}</p>;
  if (closed.data.length === 0) return <p className="px-1 text-body text-subtle">{t('sessions.historyEmpty')}</p>;
  return (
    <div className="grid gap-1.5">
      {closed.data.map((s) => (
        <Line
          key={s.id}
          topic={s.topic}
          detail={s.closedAt ? t(s.settled ? 'sessions.settledAgo' : 'sessions.closedAgo', { when: timeAgo(s.closedAt) }) : t('sessions.activeAgo', { when: timeAgo(s.activeAt) })}
          onClick={() => onRead(s.id)}
          data-phone-closed={s.id}
        >
          {/* One of a computer that is off is here until it is back. */}
          {!offline(s) && (
            <LineButton onClick={() => onReopen(s.id)} aria-label={`${t('sessions.reopen')}: ${s.topic}`} data-phone-session-reopen={s.id}>
              <RotateCcw className="size-4" />
              {t('sessions.reopen')}
            </LineButton>
          )}
        </Line>
      ))}
    </div>
  );
}

// Line is a session in a sheet with a button of its own beside it.
function Line({ topic, detail, onClick, children, ...rest }: { topic: string; detail: string; onClick?: () => void; children?: ReactNode; [data: `data-${string}`]: string }) {
  const text = (
    <>
      <span className="block truncate text-body font-medium text-primary">{topic}</span>
      <span className="block truncate text-caption text-subtle">{detail}</span>
    </>
  );
  return (
    <div className="flex min-h-14 min-w-0 items-center gap-2 rounded-2xl border border-line bg-surface-faint pr-2" {...rest}>
      {onClick ? (
        <button type="button" onClick={onClick} className="min-h-14 min-w-0 flex-1 rounded-2xl px-3 py-2 text-left active:bg-surface-raised">
          {text}
        </button>
      ) : (
        <span className="min-w-0 flex-1 px-3 py-2">{text}</span>
      )}
      {children}
    </div>
  );
}

function LineButton({ children, ...rest }: { children: ReactNode; onClick: () => void; 'aria-label'?: string; [data: `data-${string}`]: string }) {
  return (
    <button type="button" {...rest} className="flex min-h-11 shrink-0 items-center gap-1.5 rounded-full border border-line px-3 text-body font-medium text-primary active:bg-surface-raised">
      {children}
    </button>
  );
}
