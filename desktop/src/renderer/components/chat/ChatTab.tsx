import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { View } from '../../App';
import { ChatPeople } from '../People';
import { AppWindow, ArrowDown, Archive, CloudOff, Ellipsis, EyeOff, FolderTree, LoaderCircle, MessageSquarePlus, Play, RefreshCw, RotateCcw, Search, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../../shared/api';
import { api, isHomeChat, isProjectChat } from '../../lib/api';
import { displayName } from '../../lib/agentName';
import { canOpenWindows, openWindow } from '../../lib/windows';
import type { Wake } from '../v2/ReviewV2';
import { keepPlace, placeOf, type Place } from '../../lib/keepPlace';
import { asleep, chatKey, chatLoadRetry, loadErrorMessage, dropWindow, fetchThread, isSilent, loadOlder, loadWindowNewer, loadWindowOlder, sessionShown, takesMessages, toolsReload } from '../../lib/chat';
import { useT, type MessageKey } from '../../lib/i18n';
import { settleSending, useSending, withSending } from '../../lib/sending';
import { isRemoteRef, useChatOutbox, withQueued } from '../../lib/outbox';
import { useProjectName } from '../../lib/useProjectName';
import { cn, errorMessage, shortcut } from '../../lib/utils';
import { ConfirmDialog } from '../ConfirmDialog';
import { ProjectCredentialCards } from '../CredentialCard';
import { AIIcon, aiLabel } from '../state';
import { Button } from '../ui/button';
import { Notice } from '../ui/card';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from '../ui/menu';
import { Tip } from '../ui/tooltip';
import { PageStack, pileRoom } from '../pages/PageStack';
import { Composer } from './Composer';
import { leadOn } from '../../lib/leadRunner';
import { FindBar } from './FindBar';
import { FileLinksProvider } from '../files/FilePanel';
import { hasFiles, requestFind } from '../../lib/files';
import { openPanelOn } from '../../lib/rightPanel';
import { useChatWindow, useRevealItem, type ChatOpenAt } from './reveal';
import { ReadOnlyChatContext } from './chatRef';
import { useReadMarker } from './useReadMarker';
import { Timeline } from './Timeline';
import { ImageWait } from '../ImageWait';
import { isNotOnServer } from '../../lib/server';

// requestChatFind opens the find bar on a chat, as Ctrl+F (⌘F) does, for its
// ⋯ menu: after the menu has closed and handed focus back to its trigger, so
// the bar's field keeps it.
const findEvent = 'agentbox:chat-find';
export function requestChatFind(ref: string): void {
  setTimeout(() => window.dispatchEvent(new CustomEvent(findEvent, { detail: ref })), 50);
}

// ownerAway says a chat is a shared project's whose owner can't be reached
// now: reading it failed on the way there (shareremote.go answers 502).
function ownerAway(ref: string, error: unknown): boolean {
  const status = (error as { status?: number } | null | undefined)?.status ?? 0;
  // A server's 501 not-on-server is an answer, which says why (lib/server.ts).
  return isRemoteRef(ref) && status >= 500 && !isNotOnServer(error);
}

// emptyThread stands in for a shared project's chat never read before its
// owner went away: nothing in it but what is kept for the owner.
const emptyThreads = new Map<string, T.ChatThread>();
function emptyThread(agent: T.Agent): T.ChatThread {
  let th = emptyThreads.get(agent.ref);
  if (!th) {
    th = { agent: agent.ref, seq: 0, session: { state: 'off', tool: agent.ai, options: [], commands: [] }, items: [] };
    emptyThreads.set(agent.ref, th);
  }
  return th;
}

// OwnerAway heads a shared project's chat while its owner is offline.
function OwnerAway({ project }: { project: string }) {
  const t = useT();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const owner = projects.data?.find((p) => p.name === project)?.remote?.owner ?? '';
  return (
    <div className="mb-4 flex items-start gap-2 rounded-xl border border-amber-500/20 bg-amber-500/[0.06] px-3.5 py-2.5 text-ui text-amber-100" role="status" data-chat-owner-away>
      <CloudOff className="mt-0.5 size-4 shrink-0 text-amber-300" />
      <p className="min-w-0 break-words leading-relaxed">{t('chat.outbox.away', { owner })}</p>
    </div>
  );
}

// ChatTab is the conversation with an agent's AI tool: the timeline, with the
// composer floating over its end.
// autoStart is off only where nothing should start, like the dev preview.
// openAt brings an item into view, reading the chat back to it if need be,
// with the find bar open on openAt.query when there is one; a new object
// does it again, so pass one per opening.
// readOnly is a past agent's chat (components/PastAgents.tsx), or a closed
// session's (chat/SessionHistory.tsx): it never starts, and a bar to continue
// or delete it, and for a session to reopen it, takes the composer's place;
// note and continueLabel say what it is in place of a past agent's words.
// offlineNote is a chat mounted from another computer that is offline now
// (lib/agentName.ts): its last synced copy, read-only, with the note in the
// composer's place.
export function ChatTab({
  agent: given,
  starting,
  onStart,
  autoStart = true,
  onOpenAgent,
  openAt,
  readOnly,
  aboveComposer,
  offlineNote,
}: {
  agent: T.Agent;
  starting: boolean;
  onStart: () => void;
  autoStart?: boolean;
  onOpenAgent?: (ref: string) => void;
  openAt?: ChatOpenAt;
  readOnly?: { onContinue?: () => void; onDelete?: () => void; onReopen?: () => void; reopenLabel?: string; note?: string; continueLabel?: string };
  // Something to show over the composer, such as the review card.
  // A function gets the wake button's state while the agent sleeps, to merge
  // it into its own bar.
  aboveComposer?: ReactNode | ((wake?: Wake) => ReactNode);
  offlineNote?: string;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const thread = useQuery({
    queryKey: chatKey(given.ref),
    queryFn: () => fetchThread(queryClient, given.ref),
    ...chatLoadRetry,
    // A shared project's chat its owner couldn't answer is read again now
    // and then, so it is all there again once the owner is back.
    refetchInterval: (query) => (ownerAway(given.ref, query.state.error) ? 10_000 : false),
  });
  const session = thread.data?.session;
  // A lead runs the tool and account its composer chose, which its session
  // says (RunnerPicker).
  const agent = leadOn(given, session);
  const running = agent.state === 'running';
  // A stopped or paused agent's chat is still all there to read, with the
  // button that starts it on the composer, which also wakes it by sending.
  const sleeping = asleep(agent);
  // A search result older than the chat's latest page opens a window on it,
  // which the timeline shows instead of the chat's end until you go back
  // there (lib/chat's openWindow). The session is the chat's own, as of now.
  const win = useChatWindow(agent.ref);
  // What you sent shows at the chat's end before the daemon has it
  // (lib/sending.ts), until the chat's own copy arrives.
  const sending = useSending(agent.ref);
  useEffect(() => {
    if (thread.data) settleSending(agent.ref, thread.data);
  }, [agent.ref, thread.data]);
  // In a shared project whose owner was away, what this AgentBox keeps for
  // it until it is back (lib/outbox.ts), before what is on its way.
  const queued = useChatOutbox(agent.ref);
  // Such an owner's chat can't be read while it's away: the chat as it was
  // last read stays, or an empty one if it never was, with what is kept for
  // the owner at its end and a note saying why (OwnerAway).
  const away = ownerAway(agent.ref, thread.error);
  const shown = thread.data ?? (away ? emptyThread(agent) : undefined);
  const live = shown && withSending(withQueued(shown, queued, agent.ref), sending);
  const view = win && live ? { ...win, session: live.session } : live;
  useEffect(() => () => dropWindow(queryClient, agent.ref), [queryClient, agent.ref]);
  const start = useMutation({
    mutationFn: () => api.startChat(agent.ref),
    // Starting a project's chat for the first time makes its lead, with a
    // worktree of its own: read the project's chat again to have it.
    onSuccess: () => {
      if (isProjectChat(agent.ref)) void queryClient.invalidateQueries({ queryKey: ['projectChat', agent.project] });
    },
  });

  // Start the AI tool when the chat opens, so its settings — model, effort,
  // mode — are there before you type. They are the tool's own menus, and only
  // a running session has them. A project's chat starts here too, on its
  // first opening: a project that's never opened still costs nothing.
  const sessionState = session?.state;
  const past = readOnly !== undefined || offlineNote !== undefined;
  useEffect(() => {
    if (!past && autoStart && running && sessionState === 'off' && !start.isPending) start.mutate();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [past, autoStart, running, sessionState, agent.ref]);

  // Follow the conversation while you're at its end.
  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const composer = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const lastTop = useRef(0);
  // When you last touched, wheeled, keyed or grabbed the scroller: only a
  // scroll up you made stops following. Content that got shorter as it laid
  // out — a diagram drawn smaller than its placeholder — pulls the scroll up
  // too, and on a phone that left a chat short of its end.
  const touched = useRef(0);
  const touch = () => {
    touched.current = Date.now();
  };
  // Where a finger went down, to tell which way it drags.
  const fingerY = useRef(0);
  const [atEnd, setAtEnd] = useState(true);
  const [composerHeight, setComposerHeight] = useState(120);

  // Where you stopped reading, while Settings.chatReadMarker is on: the chat
  // opens there, and its position moves on with what is on screen.
  const root = useRef<HTMLDivElement>(null);
  const unfollow = () => {
    following.current = false;
    setAtEnd(false);
  };
  const marker = useReadMarker({
    chatRef: agent.ref,
    past,
    openAt: !!openAt,
    live: thread.data,
    win,
    root,
    scroller,
    covered: composerHeight,
    following,
    touched,
    jump: unfollow,
    toEnd: () => {
      following.current = true;
      setAtEnd(true);
      const box = scroller.current;
      if (box) box.scrollTop = box.scrollHeight;
    },
  });
  // Dragging or wheeling on down with the end already in view scrolls
  // nothing, and follows it: opening at the line didn't.
  const pullDown = () => {
    const box = scroller.current;
    if (!box || win || !marker.pinned() || box.scrollHeight - box.scrollTop - box.clientHeight >= 48) return;
    following.current = true;
    marker.ended();
  };

  const scrollToEnd = () => {
    following.current = true;
    setAtEnd(true);
    marker.ended();
    // Out of a window, the chat's end replaces it, and is followed as it lays out.
    if (win) return dropWindow(queryClient, agent.ref);
    const box = scroller.current;
    if (box) box.scrollTo({ top: box.scrollHeight, behavior: 'smooth' });
  };
  // A quiet lead's work opening or closing stays on the line clicked, where
  // following the end would take it out of sight: whether the chat is still at
  // its end is worked out again once it has.
  const openWork = useCallback(() => {
    following.current = false;
    requestAnimationFrame(() => {
      const box = scroller.current;
      if (!box) return;
      // A window's end isn't the chat's, as in onScroll.
      const end = !win && box.scrollHeight - box.scrollTop - box.clientHeight < 48;
      following.current = end;
      setAtEnd(end);
    });
  }, [win]);
  useLayoutEffect(() => {
    const box = scroller.current;
    if (box && !win && following.current) box.scrollTop = box.scrollHeight;
  }, [win]);

  const { hold } = marker;
  useLayoutEffect(() => {
    const box = scroller.current;
    const inner = content.current;
    const bottom = composer.current;
    if (!box || !inner || !bottom) return;
    const follow = () => {
      if (following.current) box.scrollTop = box.scrollHeight;
      hold();
    };
    // The pages stack sits above the composer, out of its flow: its room is
    // added, and a stack arriving or leaving measures again.
    const measure = () => {
      setComposerHeight(bottom.offsetHeight + (bottom.querySelector('[data-page-stack]') ? pileRoom : 0));
      follow();
    };
    const observer = new ResizeObserver(measure);
    // The room left for the composer is padding, which only the border box includes.
    observer.observe(inner, { box: 'border-box' });
    observer.observe(bottom);
    // And the view itself, which a row arriving above the chat makes shorter.
    observer.observe(box);
    const holder = bottom.firstElementChild;
    const stackWatch = new MutationObserver(measure);
    if (holder) stackWatch.observe(holder, { childList: true });
    measure();
    return () => {
      observer.disconnect();
      stackWatch.disconnect();
    };
  }, [hold]);

  // A banner on the composer, like a permission request, takes room at the end: keep the end in view.
  useLayoutEffect(() => {
    const box = scroller.current;
    if (box && following.current) box.scrollTop = box.scrollHeight;
  }, [composerHeight]);

  // Older messages come a page at a time as you get near the top. A page put
  // in front would push what you are reading down by its height, so the
  // first of what is on screen is kept where it was (lib/keepPlace.ts). It is
  // measured as the page goes in, not as it is asked for: you may scroll until
  // then. (The scroller has overflow-anchor off, for following the end.)
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [loadingNewer, setLoadingNewer] = useState(false);
  const place = useRef<Place | null>(null);
  const older = view?.older ?? false;
  const loadMore = () => {
    const box = scroller.current;
    if (!box || !older || loadingOlder || loadingNewer) return;
    setLoadingOlder(true);
    (win ? loadWindowOlder : loadOlder)(queryClient, agent.ref, () => {
      place.current = placeOf(box);
    })
      .catch(() => {})
      .finally(() => setLoadingOlder(false));
  };
  // A window reads on towards the chat's end the same way, as you get near
  // its bottom. What goes on after what you are reading doesn't move it.
  const newer = win?.newer ?? false;
  const loadNewer = () => {
    if (!newer || loadingNewer || loadingOlder) return;
    setLoadingNewer(true);
    loadWindowNewer(queryClient, agent.ref)
      .catch(() => {})
      .finally(() => setLoadingNewer(false));
  };
  const firstId = view?.items[0]?.id;
  const lastId = view?.items.at(-1)?.id;
  useLayoutEffect(() => {
    const box = scroller.current;
    if (!box || !place.current) return;
    if (!following.current) keepPlace(box, place.current);
    place.current = null;
  }, [firstId]);
  // A first page too short to scroll has no top to get near: keep reading
  // back until the chat fills its view, or there is nothing older, and a
  // window on forward too.
  useEffect(() => {
    const box = scroller.current;
    if (!box || box.scrollHeight > box.clientHeight + 200) return;
    if (older) loadMore();
    else loadNewer();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [older, loadingOlder, newer, loadingNewer, firstId, lastId]);

  // A chat with a worktree has its files in the right-hand panel
  // (components/v2/RightPanel.tsx), and links to them in its messages.
  const files = hasFiles(agent.ref, past);

  // Ctrl+F (⌘F) finds in the chat on screen. Every chat open in the app
  // listens, and only one is visible.
  const [finding, setFinding] = useState(false);
  const [findFocus, setFindFocus] = useState(0);
  const [findStart, setFindStart] = useState<ChatOpenAt>();
  const [openings, setOpenings] = useState(0);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const key = event.key.toLowerCase();
      if ((key !== 'f' && key !== 'p') || !(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return;
      if (!root.current?.checkVisibility()) return;
      // Ctrl+P (⌘P) finds a file in the panel beside the chat.
      if (key === 'p') {
        if (!files) return;
        event.preventDefault();
        requestFind(agent.ref);
        return;
      }
      event.preventDefault();
      setFinding(true);
      setFindFocus((n) => n + 1);
    };
    // The ⋯ menu's Find in chat (requestChatFind).
    const onFind = (event: Event) => {
      if ((event as CustomEvent<string>).detail !== agent.ref) return;
      setFinding(true);
      setFindFocus((n) => n + 1);
    };
    window.addEventListener('keydown', onKey);
    window.addEventListener(findEvent, onFind);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener(findEvent, onFind);
    };
  }, [files, agent.ref]);

  const jumped = () => {
    unfollow();
    marker.jumped();
  };
  const { reveal } = useRevealItem(agent.ref, thread.data, scroller, jumped);
  useEffect(() => {
    if (!openAt) return;
    if (openAt.query) {
      // A fresh bar, on the query, starting at the item.
      setFindStart(openAt);
      setOpenings((n) => n + 1);
      setFinding(true);
      setFindFocus((n) => n + 1);
    } else reveal(openAt.item);
  }, [openAt, reveal]);

  // A conversation of nothing but notices — a project's chat whose only agent
  // finished without waking it — has items and still nothing to show, so the
  // hero belongs there too.
  const empty = !view?.items.some((it) => !isSilent(it));
  const chat = (
    <div ref={root} className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col bg-chat" data-chat={agent.ref}>
      {finding && (
        <FindBar
          key={openings}
          chatRef={agent.ref}
          thread={thread.data}
          scroller={scroller}
          focus={findFocus}
          start={findStart}
          onJump={jumped}
          onClose={() => {
            setFinding(false);
            setFindStart(undefined);
          }}
        />
      )}
      <div
        ref={scroller}
        className="chat-scroller min-h-0 flex-1 overflow-y-auto overscroll-contain [overflow-anchor:none]"
        onWheel={(event) => {
          touch();
          if (event.deltaY > 0) pullDown();
        }}
        onTouchStart={(event) => {
          fingerY.current = event.touches[0].clientY;
        }}
        onTouchMove={(event) => {
          touch();
          if (event.touches[0].clientY < fingerY.current - 8) pullDown();
        }}
        onKeyDown={touch}
        onPointerDown={touch}
        onScroll={(event) => {
          const box = event.currentTarget;
          const end = box.scrollHeight - box.scrollTop - box.clientHeight < 48;
          // Scrolling up stops following, and getting back to the end follows again.
          // A smooth scroll down to the end passes the middle, which doesn't count.
          // A window's end isn't the chat's: it reads on instead.
          // Nor is the end that opening at the "New messages" line put in view.
          marker.scrolled(Math.abs(box.scrollTop - lastTop.current) > 1);
          if (end && !win && !marker.pinned()) following.current = true;
          else if (box.scrollTop < lastTop.current - 1 && Date.now() - touched.current < 1500) following.current = false;
          lastTop.current = box.scrollTop;
          setAtEnd(!win && (end || following.current));
          if (box.scrollTop < 400) loadMore();
          if (win && box.scrollHeight - box.scrollTop - box.clientHeight < 400) loadNewer();
        }}
      >
        <div ref={content} className="mx-auto w-full max-w-4xl px-4 pt-6 md:px-6" style={{ paddingBottom: composerHeight + 28 }}>
          {thread.isPending || marker.waiting ? (
            <div className="grid gap-3 pt-2" aria-label={t('chat.tab.loading')}>
              <div className="skeleton ml-auto h-10 w-2/5 rounded-2xl" />
              <div className="skeleton h-4 w-3/4 rounded-md" />
              <div className="skeleton h-4 w-2/3 rounded-md" />
            </div>
          ) : thread.error && !away ? (
            <Notice>{loadErrorMessage(thread.error, errorMessage(thread.error))}</Notice>
          ) : !view || (empty && !away) ? (
            <Hero agent={agent} />
          ) : (
            <>
              {away && <OwnerAway project={agent.project} />}
              {view.older && (
                <div className="flex h-8 items-center justify-center gap-1.5 pb-4 text-caption text-subtle" data-chat-older>
                  {loadingOlder && <LoaderCircle className="size-3.5 animate-spin" />}
                  {loadingOlder ? t('chat.tab.loadingOlder') : ''}
                </div>
              )}
              <ReadOnlyChatContext value={past}>
                <Timeline agent={agent} thread={view} onOpenAgent={onOpenAgent} onReveal={reveal} onOpenWork={openWork} newFrom={marker.divider} />
              </ReadOnlyChatContext>
              {view.newer && (
                <div className="flex h-8 items-center justify-center gap-1.5 pt-4 text-caption text-subtle" data-chat-newer>
                  {loadingNewer && <LoaderCircle className="size-3.5 animate-spin" />}
                  {loadingNewer ? t('chat.tab.loadingNewer') : ''}
                </div>
              )}
            </>
          )}
          {/* What the project's agents are waiting on you for, at the end of
              the project's chat where you are: cards, not messages the lead reads. */}
          {isProjectChat(agent.ref) && !isHomeChat(agent.ref) && !thread.isPending && <ProjectCredentialCards project={agent.ref.split('/')[0]} />}
        </div>
      </div>

      {(win || !atEnd) && (
        <button
          className="absolute left-1/2 z-20 flex -translate-x-1/2 animate-fade-in items-center gap-1.5 rounded-full bg-overlay px-3 py-1.5 text-caption text-tertiary shadow-pop backdrop-blur-xl transition hover:text-title"
          style={{ bottom: composerHeight + 18 }}
          onClick={scrollToEnd}
          data-chat-to-end={win ? 'latest' : 'end'}
        >
          <ArrowDown className="size-3.5" />
          {marker.below > 0 ? <span data-chat-new-below={marker.below}>{t('chat.tab.newBelow', { count: marker.below })}</span> : t(win ? 'chat.tab.jumpToLatest' : 'chat.tab.scrollToEnd')}
        </button>
      )}

      {/* While one of its popups is open, the composer comes over a files
          panel floating over the chat (components/files), so the popup can be used. */}
      <div ref={composer} className="pointer-events-none absolute inset-x-0 bottom-0 px-3 pb-3 has-[[role=listbox]]:z-40 md:px-6 md:pb-5">
        {/* Every notice over the composer is a child of this column or of
            the composer's own: the gap alone spaces them, so none has a margin. */}
        <div className="pointer-events-auto relative mx-auto flex w-full max-w-4xl flex-col gap-2">
          {offlineNote !== undefined ? (
            <div className="flex items-center gap-3 rounded-2xl border border-line-strong bg-overlay px-4 py-2.5 shadow-pop backdrop-blur-xl" data-chat-computer-offline>
              <CloudOff className="size-4 shrink-0 text-subtle" />
              <span className="min-w-0 flex-1 text-ui text-muted">{offlineNote}</span>
            </div>
          ) : readOnly ? (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-2xl border border-line-strong bg-overlay px-4 py-2.5 shadow-pop backdrop-blur-xl" data-chat-read-only>
              {/* Delete is quiet and at the other end from Continue, so a
                  slip of the mouse doesn't lose an agent's history. */}
              {readOnly.onDelete && (
                <>
                  <Button size="sm" variant="ghost" className="shrink-0 text-subtle hover:text-rose-300" onClick={readOnly.onDelete} data-past-delete>
                    <Trash2 />
                    {t('common.delete')}
                  </Button>
                  <span className="h-5 w-px shrink-0 bg-line" aria-hidden />
                </>
              )}
              <Archive className="size-4 shrink-0 text-subtle" />
              <span className="min-w-0 flex-1 text-ui text-muted">{readOnly.note ?? t('pastAgents.readOnly')}</span>
              {readOnly.onReopen && (
                <Button size="sm" variant="secondary" className="shrink-0" onClick={readOnly.onReopen} data-past-reopen>
                  <RotateCcw />
                  {readOnly.reopenLabel ?? t('sessions.reopen')}
                </Button>
              )}
              {readOnly.onContinue && (
                <Button size="sm" variant="primary" className="shrink-0" onClick={readOnly.onContinue} data-past-continue>
                  <Play />
                  {readOnly.continueLabel ?? t('pastAgents.continue')}
                </Button>
              )}
            </div>
          ) : (
            <>
              <ChatPeople chatRef={agent.ref} />
              {agent.waitingForImage && <ImageWait agent={agent} />}
              {typeof aboveComposer === 'function' ? aboveComposer(sleeping ? { state: sleeping, starting, onStart } : undefined) : aboveComposer}
              <PageStack agent={agent} />
              <Composer
                key={agent.ref}
                agent={agent}
                thread={thread.data}
                disabled={!takesMessages(agent)}
                asleep={sleeping ? { state: sleeping, starting, onStart } : undefined}
                onSent={() => {
                  scrollToEnd();
                  marker.sent();
                }}
              />
            </>
          )}
        </div>
      </div>

    </div>
  );
  return (
    <div className="relative flex h-full min-h-0">
      {files ? <FileLinksProvider agent={agent}>{chat}</FileLinksProvider> : chat}
    </div>
  );
}

// chatRoute is the page a chat is on: the Home chat's, a project's lead's
// (its project's chat), or an agent's.
function chatRoute(ref: string): View {
  if (isHomeChat(ref)) return { kind: 'homeChat' };
  if (isProjectChat(ref)) return { kind: 'project', project: ref.split('/')[0], tab: 'chat' };
  return { kind: 'agent', ref, tab: 'chat' };
}

// The chat's controls live in its page's ⋯ menu, not in a row of buttons over
// it: useChatMenu gives a caller (AgentView, ProjectView, HomeChatPanel) the
// chat's items for its menu — Find in chat, Files, New chat, Reload tools —
// and the dialogs they open, which stay mounted outside the menu. What's left
// in view is ChatStatus, and only when the tool isn't simply ready.
// It's null without an agent, for a page whose agent is still loading: its
// hooks run all the same.
// buttons is New chat as the chat header's icon, on an agent's page instead
// of in a menu (its Find is ⌘F, its Files the panel's); newChat is the same
// as an item, for the lead's header, whose ⋯ has it
// (ProjectMenu), with untracked, the warning that stays beside it. reload is
// Reload tools as an item for the page's ⋯, under More: it's rarely needed.
export function useChatMenu(agent: T.Agent | undefined): { items: ReactNode; buttons: ReactNode; newChat: ReactNode; untracked: ReactNode; reload: ReactNode; dialogs: ReactNode } | null {
  const t = useT();
  const queryClient = useQueryClient();
  const ref = agent?.ref ?? '';
  const projectName = useProjectName(agent?.project ?? '');
  const thread = useQuery({ queryKey: chatKey(ref), queryFn: () => fetchThread(queryClient, ref), enabled: !!agent });
  const session = thread.data?.session;
  const empty = (thread.data?.items ?? []).length === 0;
  const [clearing, setClearing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const reload = useMutation({ mutationFn: () => api.reloadChatTools(ref), onError: (err) => toast.error(errorMessage(err)) });
  if (!agent) return null;
  // The tool it runs on: a lead's is the one picked, not agent.ai.
  const tool = aiLabel(session?.tool || agent.ai);
  const can = toolsReload(session);
  const reloadWhy = can === 'busy' ? t('chat.tab.reloadToolsBusy', { tool }) : can === 'off' ? t('chat.tab.reloadToolsOff', { tool }) : undefined;
  const reloadItem = (
    <MenuItem
      icon={RefreshCw}
      disabled={can !== 'ready' || reload.isPending}
      title={reloadWhy ?? t(session?.noResume ? 'chat.tab.reloadToolsNoResumeTip' : 'chat.tab.reloadToolsTip', { tool })}
      onSelect={() => (session?.noResume ? setConfirming(true) : reload.mutate())}
      data-chat-reload-tools
    >
      {t('chat.tab.reloadTools')}
    </MenuItem>
  );
  const newChatItem = (
    <MenuItem icon={MessageSquarePlus} disabled={empty} onSelect={() => setClearing(true)} data-chat-new>
      {t('chat.tab.newChat')}
    </MenuItem>
  );
  const items = (
    <>
      <MenuLabel>{t('chat.menu.label')}</MenuLabel>
      <MenuItem icon={Search} hint={shortcut('F')} onSelect={() => requestChatFind(agent.ref)} data-chat-find>
        {t('chat.menu.find')}
      </MenuItem>
      {hasFiles(agent.ref) && (
        <MenuItem icon={FolderTree} hint={shortcut('P')} onSelect={() => openPanelOn(agent.ref, 'files', agent.ref)} data-files-toggle>
          {t('files.panel.files')}
        </MenuItem>
      )}
      {canOpenWindows() && (
        <MenuItem icon={AppWindow} onSelect={() => openWindow(chatRoute(agent.ref))} data-chat-new-window>
          {t('window.openInNew')}
        </MenuItem>
      )}
      {newChatItem}
      {reloadItem}
      {/* Only Claude Code's adapter reports background tasks: elsewhere an
          agent waiting on one reads as finished, and never wakes for it. */}
      {(agent.ai === 'codex' || agent.ai === 'opencode' || agent.ai === 'cursor' || agent.ai === 'gemini' || agent.ai === 'copilot') && (
        <p className="flex max-w-64 gap-2 px-2.5 py-1.5 text-caption leading-snug text-amber-300/80" data-chat-background-untracked>
          <EyeOff className="mt-0.5 size-3.5 shrink-0" />
          {t('chat.background.untrackedTip', { tool })}
        </p>
      )}
    </>
  );
  const untracked = agent.ai === 'codex' || agent.ai === 'opencode' || agent.ai === 'cursor' || agent.ai === 'gemini' || agent.ai === 'copilot';
  const untrackedMark = untracked && (
    <Tip label={t('chat.background.untrackedTip', { tool })}>
      <span className="flex size-8 items-center justify-center text-amber-300/80" data-chat-background-untracked>
        <EyeOff className="size-4" />
      </span>
    </Tip>
  );
  const buttons = (
    <>
      {untrackedMark}
      <Tip label={t('chat.tab.newChat')}>
        <Button size="icon" variant="ghost" aria-label={t('chat.tab.newChat')} disabled={empty} onClick={() => setClearing(true)} data-chat-new>
          <MessageSquarePlus />
        </Button>
      </Tip>
    </>
  );
  const dialogs = (
    <>
      <ConfirmDialog
        open={clearing}
        onOpenChange={setClearing}
        title={t('chat.tab.newChatTitle')}
        description={t('chat.tab.newChatDescription', {
          scope: isHomeChat(agent.ref) ? 'home' : isProjectChat(agent.ref) ? 'project' : 'agent',
          tool,
          project: projectName,
          name: agent.title || displayName(agent),
        })}
        confirmLabel={t('chat.tab.newChat')}
        onConfirm={() => api.clearChat(agent.ref)}
      />
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('chat.tab.reloadToolsTitle')}
        description={t('chat.tab.reloadToolsDescription', { tool })}
        confirmLabel={t('chat.tab.reloadToolsConfirm')}
        onConfirm={() => api.reloadChatTools(agent.ref)}
      />
    </>
  );
  return { items, buttons, newChat: newChatItem, untracked: untrackedMark, reload: reloadItem, dialogs };
}

// ChatMenu is a ⋯ of the chat's own, for a page with no menu to fold it into
// (the Home chat).
export function ChatMenu({ agent }: { agent: T.Agent }) {
  const t = useT();
  const menu = useChatMenu(agent);
  if (!menu) return null;
  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <Button size="icon-sm" variant="ghost" aria-label={t('chat.menu.label')} data-chat-menu>
            <Ellipsis />
          </Button>
        </MenuTrigger>
        <MenuContent>{menu.items}</MenuContent>
      </Menu>
      {menu.dialogs}
    </>
  );
}

function ChatMachines({ ai }: { ai: T.Agent['ai'] }) {
  return (
    <div className="chat-machines mb-5 flex h-12 w-40 items-center justify-center pt-2">
      <AIIcon ai={ai} className="size-5 text-on-bright" />
    </div>
  );
}

function Hero({ agent }: { agent: T.Agent }) {
  const t = useT();
  const projectName = useProjectName(agent.project);
  if (!isProjectChat(agent.ref)) return <AgentHero agent={agent} />;
  if (isHomeChat(agent.ref)) return <HomeHero agent={agent} />;
  return (
    <div className="flex min-h-[42vh] animate-slide-up flex-col items-center justify-center pt-6 text-center" data-chat-hero>
      <ChatMachines ai={agent.ai} />
      <h2 className="text-balance text-display font-semibold tracking-tight text-primary">{t('chat.hero.title', { project: projectName })}</h2>
      <p className="mt-2 max-w-md text-balance text-sm leading-relaxed text-subtle">
        {t.rich('chat.hero.project', {
          project: projectName,
          branch: <span className="font-mono text-ui text-muted">{agent.baseRef || t('chat.hero.itsBranch')}</span>,
        })}
      </p>
    </div>
  );
}

function HomeHero({ agent }: { agent: T.Agent }) {
  const t = useT();
  return (
    <div className="flex min-h-[42vh] animate-slide-up flex-col items-center justify-center pt-6 text-center" data-chat-hero>
      <ChatMachines ai={agent.ai} />
      <h2 className="text-balance text-display font-semibold tracking-tight text-primary">{t('chat.hero.homeTitle')}</h2>
      <p className="mt-2 max-w-md text-balance text-sm leading-relaxed text-subtle">
        {t('chat.hero.home')}
      </p>
    </div>
  );
}

function AgentHero({ agent }: { agent: T.Agent }) {
  const t = useT();
  const projectName = useProjectName(agent.project);
  return (
    <div className="flex min-h-[42vh] animate-slide-up flex-col items-center justify-center pt-6 text-center" data-chat-hero>
      <ChatMachines ai={agent.ai} />
      <h2 className="text-balance text-display font-semibold tracking-tight text-primary">{t('chat.hero.title', { project: projectName })}</h2>
      <p className="mt-2 max-w-md text-balance text-sm leading-relaxed text-subtle">
        {t.rich('chat.hero.agent', { tool: aiLabel(agent.ai), branch: <span className="font-mono text-ui text-muted">{agent.branch}</span> })}
      </p>
    </div>
  );
}

const statusStyles: Record<string, { dot: string; label: MessageKey }> = {
  off: { dot: 'bg-faint', label: 'chat.status.off' },
  starting: { dot: 'bg-muted', label: 'chat.status.starting' },
  ready: { dot: 'bg-emerald-400', label: 'chat.status.ready' },
  running: { dot: 'bg-sky-400 animate-working', label: 'chat.status.running' },
  waiting: { dot: 'bg-amber-400', label: 'chat.status.waiting' },
  // Ready, with work it left running in the background: not the session's own
  // state, but what a ready session with ChatSession.background is.
  awaiting: { dot: 'bg-violet-400', label: 'chat.status.awaiting' },
  error: { dot: 'bg-rose-400', label: 'chat.status.error' },
};

// ChatStatus is the chat's AI tool when it isn't simply ready (lib/chat.ts
// sessionShown): starting, signing in, stopped on an error, or awaiting work
// it left in the background. Ready says nothing.
export function ChatStatus({ agent }: { agent: T.Agent }) {
  const t = useT();
  const queryClient = useQueryClient();
  const thread = useQuery({ queryKey: chatKey(agent.ref), queryFn: () => fetchThread(queryClient, agent.ref) });
  const session = thread.data?.session;
  const state = sessionShown(session);
  if (!state) return null;
  const background = session?.background ?? [];
  const style = statusStyles[state] ?? statusStyles.off;
  const tool = aiLabel(session?.tool || agent.ai);
  const tip = state === 'awaiting' ? t('chat.status.awaitingTip', { tasks: background.join(', ') }) : session?.error || session?.detail || session?.adapter || t('chat.status.adapter', { tool });
  return (
    <Tip label={tip}>
      <span className="flex min-w-0 items-center gap-2 text-ui text-muted" data-chat-state={state}>
        {state === 'starting' ? <LoaderCircle className="size-3 animate-spin text-muted" /> : <span className={cn('size-1.5 shrink-0 rounded-full', style.dot)} />}
        <span className="hidden truncate sm:inline">{t(style.label, { tool })}</span>
      </span>
    </Tip>
  );
}
