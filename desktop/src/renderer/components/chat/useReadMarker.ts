import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import type * as T from '../../../shared/api';
import { api } from '../../lib/api';
import { chatKey, dropWindow, holds, openWindow } from '../../lib/chat';
import { applyChatRead, chatReadKey, newBelow, readChatRead, readThrough, readToEnd, unreadFrom, unreadIn } from '../../lib/chatRead';
import { useConnection } from '../../lib/events';
import { isRemoteRef } from '../../lib/outbox';

// How long a chat waits for its position before opening at its end anyway: a
// phone with a slow connection has the chat itself to show.
const readWait = 500;
// Positions are said this long after what was on screen moved, once for all
// that did meanwhile.
const writeAfter = 700;
// How often what is on screen is looked at while the chat scrolls.
const lookEvery = 120;
// How long coming back to a chat waits for what was said meanwhile.
const backWait = 3000;
// Room over the "New messages" line, which shows the end of what was read.
const dividerRoom = 56;
// A scroll this soon after you touched the scroller is yours.
const yours = 1500;

// useChatReadMarker is whether Settings.chatReadMarker is on, for chatRef: a
// shared project's chats are its owner's daemon's, which keeps its owner's
// place alone.
export function useChatReadMarker(chatRef: string): boolean {
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  return !!settings.data?.chatReadMarker && !isRemoteRef(chatRef);
}

const newVisit = (land: boolean, picked: boolean) => ({
  opening: true,
  // land says it opens at the line, rather than showing it where it is.
  land,
  // returning waits for what was said meanwhile; fetching, for the page the
  // line is on; asked, once, for a position that may be out of date.
  returning: false,
  fetching: false,
  asked: false,
  pinned: false,
  held: false,
  picked,
  epoch: undefined as number | undefined,
  start: Date.now(),
  seen: new Set<string>(),
  away: false,
});

interface Chat {
  chatRef: string;
  // past is a chat only looked back at, which keeps no position.
  past: boolean;
  // openAt says the chat was opened at a message, which it shows instead.
  openAt: boolean;
  live: T.ChatThread | undefined;
  win: T.ChatThread | null;
  root: RefObject<HTMLDivElement | null>;
  scroller: RefObject<HTMLDivElement | null>;
  // covered is how much of the scroller's end the composer is over.
  covered: number;
  following: RefObject<boolean>;
  touched: RefObject<number>;
  // jump is the chat no longer following its end; toEnd is it there again.
  jump: () => void;
  toEnd: () => void;
}

export interface ReadMarker {
  // waiting is the chat not opened yet: where it opens isn't known.
  waiting: boolean;
  // divider is the item the "New messages" line is above.
  divider?: string;
  // below is how many new messages are below what is in view.
  below: number;
  // pinned says the line is being kept near the top of the view, which is not
  // following the end even when the end is in view.
  pinned: () => boolean;
  // hold puts the line back where it is kept, after what is around it was
  // laid out again.
  hold: () => void;
  // scrolled is told of each scroll, and jumped of one to a message picked.
  scrolled: (moved: boolean) => void;
  jumped: () => void;
  ended: () => void;
  sent: () => void;
}

// useReadMarker keeps how far you read a chat (T.ChatRead), and opens it where
// you stopped (Settings.chatReadMarker). Off, it does nothing at all.
//
// A visit is from opening the chat, or coming back to its page, to leaving it:
// the line stays where the visit found it while the position moves on with
// what is on screen.
export function useReadMarker(chat: Chat): ReadMarker {
  const { chatRef, past, openAt, live, win, root, covered, following } = chat;
  const queryClient = useQueryClient();
  const on = useChatReadMarker(chatRef) && !past;
  const query = useQuery({
    queryKey: chatReadKey(chatRef),
    queryFn: () => readChatRead(queryClient, chatRef, () => api.chatRead(chatRef)),
    enabled: on,
    staleTime: Infinity,
    retry: 1,
  });
  const read = on && query.data?.on ? query.data : undefined;

  // The groups whose cards the timeline draws (GroupCard), undefined until read.
  // One that can't be read draws none.
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups, enabled: on });
  const listed = useMemo(() => (groups.data || groups.isError ? new Set(groups.data?.map((g) => g.id)) : undefined), [groups.data, groups.isError]);

  const [visit, setVisit] = useState(0);
  const [divider, setDivider] = useState<string>();
  const [bottom, setBottom] = useState<string>();
  const [late, setLate] = useState(false);
  // opening is a visit that hasn't found its place yet: nothing on screen is
  // taken as read. held is one the chat was marked unread in: nothing is
  // until the next. picked is one taken to a message past unread ones, which
  // only being on screen makes read.
  const state = useRef(newVisit(!openAt, openAt));
  const now = useRef({ ...chat, read, on, listed });
  now.current = { ...chat, read, on, listed };

  // ——— Saying how far it was read ———

  const pending = useRef<{ item: string; epoch: number } | undefined>(undefined);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const flush = useCallback(() => {
    clearTimeout(timer.current);
    timer.current = undefined;
    const req = pending.current;
    pending.current = undefined;
    // One that fails is said again with the next, or on the next visit.
    if (req) api.readChat(chatRef, req).then((next) => next.on && applyChatRead(queryClient, next)).catch(() => undefined);
  }, [chatRef, queryClient]);
  const say = useCallback(
    (item: string) => {
      const r = now.current.read;
      if (!r) return;
      pending.current = { item, epoch: r.epoch };
      timer.current ??= setTimeout(flush, writeAfter);
    },
    [flush],
  );
  useEffect(() => flush, [flush]);

  // ——— What is on screen ———

  const looking = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const look = useCallback(function look() {
    const { read, live, win, scroller, covered, root, following, listed } = now.current;
    const box = scroller.current;
    const s = state.current;
    if (!read || !live || !box || !root.current || s.opening || s.away) return;
    const view = box.getBoundingClientRect();
    const floor = view.bottom - covered + 4;
    const rows = [...box.querySelectorAll<HTMLElement>('[data-chat-id]')];
    const k = rows.findLastIndex((row) => row.getBoundingClientRect().bottom <= floor);
    setBottom(rows[k]?.dataset.chatId);
    if (s.held || document.visibilityState !== 'visible' || !document.hasFocus()) return;
    // Behind a dialog or a sheet it isn't being read.
    if (!root.current.contains(document.elementFromPoint(view.left + view.width / 2, (view.top + floor) / 2))) {
      looking.current ??= setTimeout(() => ((looking.current = undefined), look()), 1000);
      return;
    }
    if (following.current && !win) s.picked = false;
    if (!s.picked) s.seen = new Set(rows.slice(0, k + 1).map((row) => row.dataset.chatId!));
    else for (let i = k; i >= 0 && rows[i].getBoundingClientRect().bottom > view.top; i--) s.seen.add(rows[i].dataset.chatId!);
    const items = (win ?? live).items;
    if (!read.known) return void (pending.current?.item !== readToEnd(items) && say(readToEnd(items)));
    // At the chat's end by its own way there, everything before it is read.
    const from = unreadFrom(items, read, (win ?? live).older) ?? (win || s.picked ? undefined : 0);
    const shown = new Set(rows.map((row) => row.dataset.chatId));
    const drawn = (it: T.ChatItem) => shown.has(it.id) || (!!it.group && !listed);
    const to = from === undefined ? undefined : readThrough(items, from, read.marked, (id) => s.seen.has(id), drawn, listed);
    if (to && to !== pending.current?.item) say(to);
  }, [say]);
  const lookSoon = useCallback(() => {
    if (now.current.read) looking.current ??= setTimeout(() => ((looking.current = undefined), look()), lookEvery);
  }, [look]);
  useEffect(
    () => () => {
      clearTimeout(looking.current);
      looking.current = undefined;
    },
    // Another chat in this one's place says its own place, not to this one.
    [look],
  );
  // Whatever changed what the chat shows, or how far it is read.
  useEffect(lookSoon, [lookSoon, live, win, read, divider, covered, listed]);

  // ——— Opening the chat where you stopped ———

  const hold = useCallback(() => {
    const box = now.current.scroller.current;
    const line = state.current.pinned && box?.querySelector('[data-chat-new-divider]');
    if (box && line) box.scrollTop += line.getBoundingClientRect().top - box.getBoundingClientRect().top - dividerRoom;
    lookSoon();
  }, [lookSoon]);

  const begin = useCallback(
    (land: boolean) => {
      flush();
      // Taken to a message past unread ones, it still is until it lands
      // somewhere else: those above were never on screen.
      const { picked, seen } = state.current;
      state.current = { ...newVisit(land, picked), seen: picked ? seen : new Set(), returning: true };
    },
    [flush],
  );

  useLayoutEffect(() => {
    const s = state.current;
    if (!s.opening || !read || !live) return;
    if (s.returning || s.fetching) return;
    const open = (first?: string) => {
      s.opening = false;
      s.epoch = read.epoch;
      setDivider(first);
      lookSoon();
    };
    const from = unreadFrom(live.items, read, live.older);
    const first = from === undefined ? read.first : unreadIn(live.items, from, read.marked, listed)[0]?.id;
    if (!first) {
      // Nothing unread that is held, and maybe some that isn't: ask once.
      if (from === undefined && !s.asked) {
        s.asked = true;
        void query.refetch().finally(() => setVisit((n) => n + 1));
        return;
      }
      if (s.land) now.current.toEnd();
      return open();
    }
    // Scrolled before the position came: the line shows, and nothing moves.
    if (!s.land || now.current.touched.current > s.start) return open(first);
    s.pinned = true;
    s.picked = false;
    now.current.jump();
    if (holds(win ?? live, first)) return open(first);
    // Its page isn't the one shown: this comes back here once it is.
    if (win && holds(live, first)) return dropWindow(queryClient, chatRef);
    s.fetching = true;
    // You went somewhere else meanwhile (stay), or left.
    const wanted = () => state.current === s && s.fetching;
    openWindow(queryClient, chatRef, first, wanted)
      .catch(() => false)
      .then((ok) => {
        if (!wanted()) return;
        s.fetching = false;
        if (ok) return setVisit((n) => n + 1);
        // It is gone, or can't be read now: the end, as ever.
        s.pinned = false;
        open();
        now.current.toEnd();
      });
    // The rest is read as it is when one of these moves.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [read, live, win, visit]);
  // The chat closed: the page it was reading isn't wanted any more.
  useEffect(() => () => void (state.current.fetching = false), []);
  useLayoutEffect(hold, [hold, divider, live, win, visit]);

  // Marked unread from a message, here or in another window: the line goes
  // there, and nothing is read until the next visit.
  const epoch = read?.epoch;
  const marked = read?.marked;
  useEffect(() => {
    const s = state.current;
    if (s.opening || epoch === undefined || s.epoch === epoch) return;
    s.epoch = epoch;
    if (!marked) return;
    s.held = true;
    s.pinned = false;
    pending.current = undefined;
    setDivider(marked);
  }, [epoch, marked]);

  // ——— Leaving the chat, and coming back ———

  // back starts a visit once what was said meanwhile is here, staying where
  // the chat was left until then.
  const back = useCallback(
    (land: boolean) => {
      if (!now.current.on) return;
      begin(land);
      const s = state.current;
      const go = () => {
        if (state.current !== s || !s.returning) return;
        s.returning = false;
        setVisit((n) => n + 1);
      };
      const wait = setTimeout(go, backWait);
      void Promise.allSettled([
        queryClient.refetchQueries({ queryKey: chatKey(chatRef), exact: true }),
        queryClient.refetchQueries({ queryKey: chatReadKey(chatRef), exact: true }),
      ]).then(() => {
        clearTimeout(wait);
        go();
      });
    },
    [begin, chatRef, queryClient],
  );
  useEffect(() => {
    if (!on) return;
    // At the chat's end you come back to what is new. Up in it, you stay.
    let wasFollowing = true;
    const leave = () => {
      if (state.current.away) return;
      wasFollowing = following.current || state.current.pinned;
      flush();
      state.current.away = true;
    };
    const visible = () => {
      if (document.visibilityState === 'hidden') leave();
      else if (state.current.away) back(wasFollowing);
    };
    const focused = () => {
      // Behind another window it was still in view: what came shows a line,
      // and nothing moves.
      const { read, live, win, listed } = now.current;
      if (!state.current.away && !state.current.opening && read && live && !win) {
        const from = unreadFrom(live.items, read, live.older);
        const first = from === undefined ? undefined : unreadIn(live.items, from, read.marked, listed)[0]?.id;
        if (first && following.current) setDivider((is) => is ?? first);
      }
      look();
    };
    document.addEventListener('visibilitychange', visible);
    window.addEventListener('pagehide', flush);
    window.addEventListener('focus', focused);
    window.addEventListener('blur', flush);
    // A chat kept mounted while another is on screen.
    const watch = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) leave();
      else if (state.current.away && document.visibilityState === 'visible') back(true);
    });
    if (root.current) watch.observe(root.current);
    return () => {
      document.removeEventListener('visibilitychange', visible);
      window.removeEventListener('pagehide', flush);
      window.removeEventListener('focus', focused);
      window.removeEventListener('blur', flush);
      watch.disconnect();
    };
  }, [on, back, flush, following, look, root]);
  // What came while the connection was down is new too, for somebody at the
  // chat's end; anywhere else nothing moves.
  const connected = useConnection().state === 'connected';
  const was = useRef(connected);
  useEffect(() => {
    const again = connected && !was.current;
    was.current = connected;
    if (again && following.current && !state.current.opening && !state.current.away) back(true);
  }, [connected, back, following]);

  // Another chat in this one's place is another visit.
  const shown = useRef(chatRef);
  if (shown.current !== chatRef) {
    shown.current = chatRef;
    state.current = newVisit(!openAt, openAt);
    if (divider) setDivider(undefined);
    if (late) setLate(false);
  }

  useEffect(() => {
    if (!on || read) return;
    const wait = setTimeout(() => setLate(true), readWait);
    return () => clearTimeout(wait);
  }, [on, read, chatRef]);

  const pinned = useCallback(() => now.current.on && (state.current.pinned || state.current.returning), []);
  const scrolled = useCallback((moved: boolean) => {
    if (moved && state.current.pinned && Date.now() - now.current.touched.current < yours) state.current.pinned = false;
    lookSoon();
  }, [lookSoon]);
  // stay is you going somewhere yourself: a visit that hasn't opened yet shows
  // its line where it is, and takes you nowhere.
  const stay = useCallback(() => {
    const s = state.current;
    s.pinned = false;
    s.land = false;
    if (!s.fetching) return;
    s.fetching = false;
    setVisit((n) => n + 1);
  }, []);
  const jumped = useCallback(() => {
    stay();
    state.current.picked = true;
    state.current.seen = new Set();
  }, [stay]);
  const ended = useCallback(() => {
    stay();
    state.current.picked = false;
    lookSoon();
  }, [stay, lookSoon]);
  const sent = useCallback(() => {
    const { read, live } = now.current;
    if (!read) return;
    state.current = { ...state.current, opening: false, returning: false, fetching: false, pinned: false, picked: false, held: false, epoch: read.epoch };
    setDivider(undefined);
    if (!live) return;
    say(readToEnd(live.items));
    flush();
  }, [say, flush]);

  return {
    waiting: on && !openAt && !read && !late && query.isPending,
    divider: read ? divider : undefined,
    below: read && live ? (newBelow(live, win, read, bottom, listed) ?? 0) : 0,
    pinned,
    hold,
    scrolled,
    jumped,
    ended,
    sent,
  };
}
