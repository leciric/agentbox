import { AlarmClock, Archive, ArrowRight, Brain, Check, ChevronRight, CircleAlert, Clock, Copy, GitPullRequest, History, Info, LoaderCircle } from 'lucide-react';
import { personColor } from '../../lib/people';
import { onPool } from '../../lib/placement';
import { PersonAvatar } from '../People';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Fragment, memo, use, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import * as T from '../../../shared/api';
import { api, isProjectChat } from '../../lib/api';
import { formatDuration, formatTokens, timelineRows, type Row } from '../../lib/chat';
import { editSending, failed, findSending, isSending, retrySending } from '../../lib/sending';
import { cancelQueued, editQueued, isQueued, queuedOf } from '../../lib/outbox';
import { formatDateTime, formatTime, useT, type MessageKey } from '../../lib/i18n';
import { ownWords } from '../../../shared/chatWords.ts';
import { atTarget } from '../../../shared/messageTarget';
import { composeIn, getDraft } from '../../lib/drafts';
import { requestSessionFocus } from '../../lib/newTask';
import { cn } from '../../lib/utils';
import { fileLinkOf } from '../../lib/files';
import { pickImageNumber, splitPicked } from '../../lib/picks';
import { FileLinks } from '../files/FilePanel';
import { pastState } from '../../lib/pastAgents';
import { aiLabel } from '../state';
import { ChatCredentialCard } from '../CredentialCard';
import { Tip } from '../ui/tooltip';
import { ChangedFiles } from './ChangedFiles';
import { SentFiles } from './Files';
import { AgentPermissionCard } from './AgentPermissionCard';
import { FinishedCards } from './EvidenceCard';
import { GroupCard } from '../groups/GroupChip';
import { latestFinishes } from '../../lib/finished';
import { latestGroupNotes } from '../../lib/groups';
import { isLeadRef } from '../../lib/pages';
import { ScheduledRunChip } from './ScheduledRunChip';
import { ReadAloudButton } from './ReadAloud';
import { StatusAnswer } from './StatusAnswer';
import { GoalRow } from '../GoalChip';
import { ProjectMessageCard } from './ProjectMessageCard';
import { SentImages } from './Images';
import { SentPicks } from './PickChip';
import { Markdown } from './Markdown';
import { MessageMenu } from './MessageMenu';
import { TurnMarker } from './TurnMarker';
import { AsideMessage } from './WaitingMessage';
import { Shine } from '../Shine';
import { ChatRefContext } from './chatRef';
import { SubagentCard, WorkGroup } from './Work';
import { BackgroundRow } from './BackgroundTasks';

export function Timeline({
  agent,
  thread,
  onOpenAgent,
  onReveal,
  onOpenWork,
  newFrom,
}: {
  agent: T.Agent;
  thread: T.ChatThread;
  onOpenAgent?: (ref: string) => void;
  // onReveal scrolls to an item of the chat (useRevealItem's reveal).
  onReveal?: (item: string) => void;
  // onOpenWork is told as a quiet lead's work is about to open or close, for
  // the chat to stay on the line clicked instead of following its end.
  onOpenWork?: () => void;
  // newFrom is the item the "New messages" line goes above (useReadMarker).
  newFrom?: string;
}) {
  const t = useT();
  const [openTurns, setOpenTurns] = useState<ReadonlySet<string>>(() => new Set());
  // The line goes above a quiet lead's work too, marked unread: its turn opens
  // for it, once, and can be folded again.
  const [lineAt, setLineAt] = useState<string>();
  const lineItem = newFrom === lineAt ? undefined : thread.items.find((it) => it.id === newFrom);
  if (newFrom !== lineAt && (!newFrom || lineItem)) {
    setLineAt(newFrom);
    if (lineItem?.work) setOpenTurns((open) => new Set(open).add(lineItem.turn));
  }
  // An agent's turns end in checkpoints to roll back to or fork from; a
  // project's chat has no worktree of its own to put back, and a pool's
  // machine has no snapshots to take them with.
  const checkpoints = useQuery({ queryKey: ['checkpoints', agent.ref], queryFn: () => api.checkpoints(agent.ref), enabled: !isProjectChat(agent.ref) && agent.state !== pastState && !onPool(agent) });
  const byTurn = useMemo(() => new Map((checkpoints.data ?? []).filter((cp) => cp.kind === 'turn' && cp.turn).map((cp) => [cp.turn!, cp])), [checkpoints.data]);
  const latest = Math.max(0, ...Array.from(byTurn.values(), (cp) => cp.number));
  // The fold rows' labels are text, so the rows are made again when the language changes.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const rows = useMemo(() => latestGroupNotes(timelineRows(thread, openTurns, byTurn)), [thread, openTurns, byTurn, t.lang]);
  const finishes = useMemo(() => latestFinishes(thread.items), [thread.items]);
  const toggleTurn = useCallback(
    (turn: string, quiet?: boolean) => {
      if (quiet) onOpenWork?.();
      setOpenTurns((open) => {
        const next = new Set(open);
        if (!next.delete(turn)) next.add(turn);
        return next;
      });
    },
    [onOpenWork],
  );
  // A background subagent's chip goes to its card, which a settled turn
  // keeps behind its fold: that opens first, then the chat scrolls to it.
  const items = useRef(thread.items);
  items.current = thread.items;
  const revealItem = useCallback(
    (id: string) => {
      const turn = items.current.find((it) => it.id === id)?.turn;
      if (turn) setOpenTurns((open) => (open.has(turn) ? open : new Set(open).add(turn)));
      setTimeout(() => onReveal?.(id), 60);
    },
    [onReveal],
  );
  const starting = thread.session.state === 'starting' ? thread.session.detail || t('chat.timeline.startingTool', { tool: aiLabel(agent.ai) }) : undefined;
  return (
    <ChatRefContext value={agent.ref}>
      <div className="flex flex-col" data-chat-timeline>
        {rows.map((row) => (
          <Fragment key={row.key}>
            {newFrom !== undefined && row.key === newFrom && <NewMessages />}
            {row.type === 'turn' ? (
              <TurnMarker agent={agent} checkpoint={row.checkpoint} latest={row.checkpoint.number === latest} onOpenAgent={onOpenAgent} />
            ) : (
              <TimelineRow row={row} chatRef={agent.ref} ai={agent.ai} root={agent.worktree} finishes={finishes} starting={row.type === 'thinking' ? starting : undefined} onToggleTurn={toggleTurn} onRevealItem={revealItem} />
            )}
          </Fragment>
        ))}
      </div>
    </ChatRefContext>
  );
}

// NewMessages is the line above the first message you haven't read.
function NewMessages() {
  const t = useT();
  return (
    <div role="separator" className="mb-3 mt-1 flex items-center gap-2 text-caption font-medium text-brand-300" data-chat-new-divider>
      <span className="h-px min-w-4 flex-1 bg-brand-400/50" />
      {t('chat.timeline.newMessages')}
      <span className="h-px min-w-4 flex-1 bg-brand-400/50" />
    </div>
  );
}

const TimelineRow = memo(
  function TimelineRow({ row, chatRef, ai, root, finishes, starting, onToggleTurn, onRevealItem }: { row: Row; chatRef: string; ai?: string; root: string; finishes: Map<string, string>; starting?: string; onToggleTurn: (turn: string, quiet?: boolean) => void; onRevealItem?: (item: string) => void }) {
    const t = useT();
    switch (row.type) {
      case 'user': {
        // Someone else's message (from another AgentBox sharing the
        // project) sits on the other side, under their name and colour.
        const author = row.item.author;
        const message = (
          <div className={cn('group flex flex-col gap-1 pb-4 pt-1', author ? 'items-start' : 'items-end')} data-chat-item={row.item.kind === 'aside' ? 'aside' : 'user'} data-chat-id={row.item.id} data-chat-author={author?.id}>
            {author && <AuthorName person={author} steer={row.item.steer} />}
            {row.item.kind === 'aside' && row.item.delivery !== failed && !isQueued(row.item) ? (
              <AsideMessage item={row.item} chatRef={chatRef} message={<UserMessage item={row.item} chatRef={chatRef} author={author} />} delivered={<Delivered item={row.item} />} />
            ) : (
              <>
              <UserMessage item={row.item} chatRef={chatRef} author={author} />
              {row.item.delivery === failed ? <NotSent item={row.item} /> : isQueued(row.item) ? <Away item={row.item} /> : (row.item.kind === 'aside' || isSending(row.item) || row.item.delivery === 'starting') && <Delivered item={row.item} />}
              </>
            )}
            {row.item.delivery !== 'withdrawn' && !isSending(row.item) && !isQueued(row.item) && <Meta item={row.item} className={author ? 'pl-1' : 'justify-end pr-1'} />}
          </div>
        );
        // Not yet sent, it has no id the daemon knows to fork at.
        return isSending(row.item) || isQueued(row.item) || row.item.delivery === failed ? (
          message
        ) : (
          <MessageMenu chatRef={chatRef} item={row.item}>
            {message}
          </MessageMenu>
        );
      }
      case 'assistant':
        return (
          <MessageMenu chatRef={chatRef} item={row.item}>
            <div className={cn('group min-w-0 px-1', row.final ? 'pb-4' : 'pb-2.5')} data-chat-item="assistant" data-chat-id={row.item.id} data-chat-own-work={row.work}>
              <div data-chat-text>
                {/* A quiet lead's text among its work, not a message to you, reads quieter. */}
                <Markdown rich text={row.item.text ?? ''} streaming={row.item.streaming} className={row.work ? 'text-ui leading-relaxed text-subtle' : 'text-sm leading-relaxed text-tertiary'} />
              </div>
              {row.final && <Meta item={row.item} className="mt-1.5" />}
            </div>
          </MessageMenu>
        );
      case 'work':
        return <WorkGroup items={row.items} live={row.live} root={root} />;
      case 'subagent':
        return <SubagentCard item={row.item} children={row.children} root={root} />;
      case 'compaction':
        return <CompactionCard item={row.item} />;
      case 'status':
        return <StatusAnswer item={row.item} chatRef={chatRef} />;
      case 'goal':
        return <GoalRow item={row.item} ai={ai} />;
      case 'credential':
        return <ChatCredentialCard agentRef={chatRef} />;
      case 'fold':
        if (row.empty)
          return (
            <div className="mb-3 border-b border-line-faint pb-2 pt-1">
              <span className="px-1 text-sm tabular-nums text-subtle" data-chat-fold-empty>
                {row.label}
              </span>
            </div>
          );
        return (
          <div className="mb-3 border-b border-line-faint pb-2 pt-1">
            <button
              className="flex items-center gap-1 rounded-md px-1 text-left text-sm tabular-nums text-subtle transition-colors hover:text-tertiary"
              aria-expanded={row.open}
              data-chat-fold
              onClick={() => onToggleTurn(row.turn, row.quiet)}
            >
              {row.label}
              {row.quiet && <WorkLabel open={row.open} />}
              <ChevronRight className={cn('size-3.5 transition-transform', row.open && 'rotate-90')} />
            </button>
          </div>
        );
      case 'working':
        return (
          <div className="mb-3 border-b border-line-faint pb-2 pt-1" data-chat-working>
            <div className="flex h-6 items-baseline px-1 text-sm tabular-nums text-subtle">
              {t.rich('chat.timeline.working', { elapsed: <Elapsed since={row.since} /> })}
              {row.stalledSince && (
                <span className="whitespace-pre-wrap font-medium text-rose-300" data-chat-stalled>
                  {t.rich('chat.timeline.stalled', { elapsed: <Elapsed since={row.stalledSince} /> })}
                </span>
              )}
              {row.quietSince && !row.stalledSince && (
                <span className="whitespace-pre-wrap text-amber-200" data-chat-quiet>
                  {t.rich('chat.timeline.quiet', { elapsed: <Elapsed since={row.quietSince} /> })}
                </span>
              )}
              {row.work && (
                <button className="ml-1 flex items-center gap-1 rounded-md pr-1 transition-colors hover:text-tertiary" aria-expanded={row.work.open} data-chat-fold onClick={() => onToggleTurn(row.work!.turn, true)}>
                  <WorkLabel open={row.work.open} />
                  <ChevronRight className={cn('size-3.5 transition-transform', row.work.open && 'rotate-90')} />
                </button>
              )}
            </div>
          </div>
        );
      case 'woken':
        return (
          <div className="mb-3 flex items-center gap-2 px-1 pt-1 text-sm text-subtle" data-chat-woken>
            <AlarmClock className="size-4 shrink-0" />
            <span className="min-w-0 break-words">
              {row.item.text ? t('chat.timeline.wokenBy', { task: row.item.text.split('\n').join(', ') }) : t('chat.timeline.woken')}
            </span>
          </div>
        );
      case 'background':
        return <BackgroundRow chatRef={chatRef} names={row.tasks} tasks={row.items} waiting={row.waiting} onRevealItem={onRevealItem} />;
      case 'thinking':
        return (
          <div className="flex min-h-7 items-center gap-1.5 px-0.5 pb-2 text-sm" data-chat-thinking>
            <span className="flex size-6 items-center justify-center text-subtle">
              <Brain className="size-4" strokeWidth={1.8} />
            </span>
            <Shine>{starting ?? t(row.quiet ? 'chat.work.working' : 'chat.work.thinking')}</Shine>
          </div>
        );
      case 'note':
        // What an agent reported no longer reaches here — that is a thread in
        // the rail, not a grey box in the middle of the conversation. What is
        // left is an error, and the mark a rollover leaves where the session
        // changed — and a message between this project's lead and another's.
        if (row.item.projectMessage) return <ProjectMessageCard item={row.item} />;
        // And what you wrote from here to one of the project's agents.
        if (row.item.to) return <ToldMessage item={row.item} chatRef={chatRef} />;
        // And one of the project's scheduled tasks arriving.
        if (row.item.scheduledRun) return <ScheduledRunChip item={row.item} project={isLeadRef(chatRef) ? chatRef.split('/')[0] : undefined} />;
        // And agents finishing, with what they showed they checked.
        if (row.item.finished?.length) return <FinishedCards item={row.item} latest={finishes} />;
        // And a group of agents given one task: made, finished, decided.
        if (row.item.group) return <GroupCard item={row.item} />;
        // And one of the project's agents asking permission, answered here.
        if (row.item.agentPermission) return <AgentPermissionCard item={row.item} chatRef={chatRef} />;
        // And where an idle chat carried on from a summary.
        if (row.item.cacheExpired) return <ContinuedMarker item={row.item} />;
        return row.item.kind === 'error' ? (
          <div className="mb-4 flex items-start gap-2.5 rounded-xl border border-rose-500/20 bg-rose-500/[0.06] px-3.5 py-2.5 text-ui text-rose-100" role="alert" data-chat-item="error" data-chat-id={row.item.id}>
            <CircleAlert className="mt-0.5 size-4 shrink-0 text-rose-300" />
            <p className="min-w-0 break-words leading-relaxed" data-chat-text>
              {row.item.text}
            </p>
          </div>
        ) : (
          <div className="mb-4 flex items-start gap-2.5 rounded-xl border border-line bg-surface-faint px-3.5 py-2.5 text-ui text-muted" data-chat-item="notice" data-chat-id={row.item.id}>
            <Info className="mt-0.5 size-4 shrink-0 text-subtle" />
            <div className="min-w-0 flex-1 leading-relaxed">
              <p className="break-words" data-chat-text>
                {row.item.text}
              </p>
              {/* A rollback's or a fork's context transfer: what the fresh
                  session is told, in the open rather than slipped into its prompt. */}
              {row.item.handoff && (
                <details className="group/handoff mt-1" data-chat-handoff>
                  <summary className="flex cursor-default list-none items-center gap-1 text-caption text-subtle hover:text-tertiary">
                    {t('chat.timeline.handoff')}
                    <ChevronRight className="size-3.5 transition-transform group-open/handoff:rotate-90" />
                  </summary>
                  <pre className="mt-1.5 max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-surface-raised p-2.5 font-mono text-caption text-tertiary">{row.item.handoff}</pre>
                </details>
              )}
            </div>
          </div>
        );
      case 'changes':
        return <ChangedFiles files={row.files} root={root} />;
      case 'turn':
        return null; // Timeline renders it, with the agent it needs
    }
  },
  (a, b) => a.chatRef === b.chatRef && a.root === b.root && sameFinishes(a, b) && a.starting === b.starting && a.onToggleTurn === b.onToggleTurn && a.onRevealItem === b.onRevealItem && sameRow(a.row, b.row),
);

// WorkLabel is what opens and closes a quiet lead's work (ChatItem.quiet).
function WorkLabel({ open }: { open: boolean }) {
  const t = useT();
  return (
    <>
      <span aria-hidden>·</span>
      <span data-chat-show-work={open ? 'open' : 'closed'}>{t(open ? 'chat.fold.hideWork' : 'chat.fold.showWork')}</span>
    </>
  );
}

// A finish notice's card depends on whether a later notice has taken its agents.
function sameFinishes(a: { row: Row; finishes: Map<string, string> }, b: { row: Row; finishes: Map<string, string> }): boolean {
  const refs = a.row.type === 'note' ? a.row.item.finished : undefined;
  return !refs || refs.every((ref) => a.finishes.get(ref) === b.finishes.get(ref));
}

function sameRow(a: Row, b: Row): boolean {
  if (a.type !== b.type || a.key !== b.key) return false;
  switch (a.type) {
    case 'user':
    case 'woken':
    case 'note':
    case 'compaction':
    case 'status':
    case 'goal':
    case 'credential':
      return a.item === (b as typeof a).item;
    case 'assistant':
      return a.item === (b as typeof a).item && a.final === (b as typeof a).final && a.work === (b as typeof a).work;
    case 'work': {
      const other = b as typeof a;
      return a.live === other.live && a.items.length === other.items.length && a.items.every((it, i) => it === other.items[i]);
    }
    case 'subagent': {
      const other = b as typeof a;
      return a.item === other.item && a.children.length === other.children.length && a.children.every((it, i) => it === other.children[i]);
    }
    case 'fold':
      return a.label === (b as typeof a).label && a.open === (b as typeof a).open && a.empty === (b as typeof a).empty && a.quiet === (b as typeof a).quiet;
    case 'working':
      return a.since === (b as typeof a).since && a.stalledSince === (b as typeof a).stalledSince && a.quietSince === (b as typeof a).quietSince && a.work?.open === (b as typeof a).work?.open;
    case 'thinking':
      return a.quiet === (b as typeof a).quiet;
    case 'background': {
      const other = b as typeof a;
      return a.waiting === other.waiting && a.items === other.items && a.tasks.length === other.tasks.length && a.tasks.every((task, i) => task === other.tasks[i]);
    }
    case 'turn':
      return a.checkpoint === (b as typeof a).checkpoint;
    case 'changes': {
      const other = b as typeof a;
      return a.files.length === other.files.length && a.files.every((f, i) => f.path === other.files[i].path && f.added === other.files[i].added && f.removed === other.files[i].removed);
    }
  }
}

// Meta is a message's time and a copy button, shown on hover; under a reply,
// with read aloud on, a speaker that reads it again.
// Delivered says what became of a message sent while the tool was working. The
// interesting one is "sent": the tool read it mid-work and it was the model,
// not AgentBox, that decided what to do about it.
const deliveries: Record<string, { label: MessageKey; className: string }> = {
  waiting: { label: 'chat.delivery.waiting', className: 'text-subtle' },
  sent: { label: 'chat.delivery.sent', className: 'text-subtle' },
  deferred: { label: 'chat.delivery.deferred', className: 'text-amber-300/70' },
  // A command for the AI tool (/compact, a skill): it never joins a running
  // turn, and goes in as a prompt of its own once the turn ends.
  queued: { label: 'chat.delivery.queued', className: 'text-subtle' },
  lost: { label: 'chat.delivery.lost', className: 'text-rose-300/80' },
  held: { label: 'chat.delivery.held', className: 'text-amber-300/70' },
  waking: { label: 'chat.delivery.waking', className: 'text-amber-300/70' },
  // Sent before the AI tool could take it: its session, or the agent's
  // machine, is still starting. It goes in once that is done.
  starting: { label: 'chat.delivery.starting', className: 'text-subtle' },
};

// ContinuedMarker is where a chat left idle carried on from a summary
// (internal/chat/idlecompact.go): compacted in its own session by Claude
// Code's /compact shortly before its prompt cache expired (inPlace), or, once
// the cache had expired, carried into a fresh session from a handoff. Nothing
// went wrong and nothing needs doing, so it is a quiet divider rather than a
// notice; a handoff's opens on what the fresh session is told.
function ContinuedMarker({ item }: { item: T.ChatItem }) {
  const t = useT();
  const c = item.cacheExpired!;
  const args = { minutes: Math.round(c.ttlSeconds / 60), tokens: formatTokens(c.contextUsed) };
  const why = c.inPlace ? t('chat.timeline.compactedWhy', args) : t('chat.timeline.continuedWhy', args);
  const label = (
    <>
      <span className="h-px min-w-4 flex-1 bg-line" />
      <History className="size-3.5 shrink-0" />
      <span className="shrink-0" data-chat-text>
        {t('chat.timeline.continued')}
      </span>
      <span className="hidden min-w-0 truncate sm:inline">· {why}</span>
    </>
  );
  if (!item.handoff) {
    return (
      <div className="mb-4 flex items-center gap-2 px-1 text-[11.5px] text-faint" title={why} data-chat-item="notice" data-chat-continued data-chat-id={item.id}>
        {label}
        <span className="h-px min-w-4 flex-1 bg-line" />
      </div>
    );
  }
  return (
    <details className="group/continued mb-4" data-chat-item="notice" data-chat-continued data-chat-id={item.id}>
      <summary className="flex cursor-default list-none items-center gap-2 px-1 text-[11.5px] text-faint hover:text-tertiary" title={why}>
        {label}
        <ChevronRight className="size-3 shrink-0 transition-transform group-open/continued:rotate-90" />
        <span className="h-px min-w-4 flex-1 bg-line" />
      </summary>
      <div className="mt-1.5 rounded-xl border border-line bg-surface-faint px-3.5 py-2.5 text-[12px] text-subtle">
        <p className="break-words leading-relaxed">{t('chat.timeline.handoff')}</p>
        <pre className="mt-1.5 max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-surface-raised p-2.5 font-mono text-[11.5px] text-tertiary">{item.handoff}</pre>
      </div>
    </details>
  );
}

// CompactionCard is the chat saving its conversation to the project's memory
// and carrying on in a fresh session ([D73]). It is up while that runs, so a
// message that isn't answered yet has a reason on screen, and then says how it
// went. The card's text is the daemon's, once it has ended.
function CompactionCard({ item }: { item: T.ChatItem }) {
  const t = useT();
  const c = item.compaction!;
  const waiting = c.waiting ?? 0;
  if (c.state === 'running') {
    return (
      <div className="mb-4 flex items-start gap-2.5 rounded-xl border border-line bg-surface-faint px-3.5 py-2.5 text-ui" role="status" data-chat-item="compaction" data-chat-compaction="running">
        <LoaderCircle className="mt-0.5 size-4 shrink-0 animate-spin text-subtle" />
        <div className="min-w-0 leading-relaxed">
          <Shine className="block">{t('chat.compaction.running')}</Shine>
          {waiting > 0 && (
            <p className="break-words text-subtle">
              {t('chat.compaction.waiting', { count: waiting })}
            </p>
          )}
        </div>
      </div>
    );
  }
  const failed = c.state === 'failed';
  return (
    <div
      className={cn(
        'mb-4 flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-ui',
        failed ? 'border-amber-500/20 bg-amber-500/[0.06] text-amber-100' : 'border-line bg-surface-faint text-muted',
      )}
      data-chat-item="compaction"
      data-chat-compaction={c.state}
    >
      {failed ? <CircleAlert className="mt-0.5 size-4 shrink-0 text-amber-300" /> : <Archive className="mt-0.5 size-4 shrink-0 text-subtle" />}
      <div className="min-w-0 leading-relaxed">
        <p className="break-words">{item.text}</p>
        {failed && c.error && <p className="break-words text-ui text-amber-200/70">{c.error}</p>}
      </div>
    </div>
  );
}

function Delivered({ item }: { item: T.ChatItem }) {
  const t = useT();
  const delivery = item.delivery ? deliveries[item.delivery] : undefined;
  if (!delivery) return null;
  return (
    // On its way, it says so only if that takes long enough to notice.
    <span className={cn('pr-1 text-caption', delivery.className, isSending(item) && 'appear-late')} data-chat-delivery={item.delivery}>
      {t(delivery.label)}
    </span>
  );
}

// Away is a message written in a shared project while its owner couldn't be
// reached, which this AgentBox keeps and sends once the owner is back
// (lib/outbox.ts): it says so, and takes it back.
function Away({ item }: { item: T.ChatItem }) {
  const t = useT();
  const queryClient = useQueryClient();
  const q = queuedOf(item);
  const cancel = useMutation({ mutationFn: () => cancelQueued(queryClient, q!) });
  if (!q) return null;
  // Sent now that the owner is back: on its way into the chat.
  if (item.delivery !== T.ChatAsideAway) return <Delivered item={item} />;
  return (
    <div className="flex max-w-[85%] flex-wrap items-center justify-end gap-x-2 gap-y-1 pr-1 text-caption" data-chat-away>
      <Clock className="size-3.5 shrink-0 text-amber-300/80" />
      <span className="min-w-0 break-words text-amber-200/80">{t('chat.outbox.waiting', { owner: q.owner, count: q.attachments ?? 0 })}</span>
      <button className="rounded-md px-1.5 py-0.5 text-tertiary transition hover:bg-surface-raised disabled:opacity-50" disabled={cancel.isPending} onClick={() => cancel.mutate()} data-chat-away-cancel>
        {t('chat.outbox.cancel')}
      </button>
      {cancel.error && <span className="w-full text-right text-rose-300/90">{cancel.error.message}</span>}
    </div>
  );
}

// NotSent is a message that didn't reach the daemon (lib/sending.ts): why,
// with the ways to send it again as it was or after changing it. One kept
// for a shared project's owner that refused it once back (lib/outbox.ts)
// says why, to take back into the composer or dismiss.
function NotSent({ item }: { item: T.ChatItem }) {
  const t = useT();
  const queryClient = useQueryClient();
  const refused = queuedOf(item);
  if (isQueued(item)) {
    return (
      <div className="flex max-w-[85%] flex-wrap items-center justify-end gap-x-2 gap-y-1 pr-1 text-caption" data-chat-not-sent data-chat-refused>
        <CircleAlert className="size-3.5 shrink-0 text-rose-300" />
        <span className="min-w-0 break-words text-rose-300/90">{t('chat.composer.notSent', { error: refused?.error ?? '' })}</span>
        {refused && (
          <>
            <button className="rounded-md px-1.5 py-0.5 text-tertiary transition hover:bg-surface-raised" onClick={() => void editQueued(queryClient, refused)}>
              {t('chat.sending.edit')}
            </button>
            <button className="rounded-md px-1.5 py-0.5 text-tertiary transition hover:bg-surface-raised" onClick={() => void cancelQueued(queryClient, refused)}>
              {t('chat.outbox.dismiss')}
            </button>
          </>
        )}
      </div>
    );
  }
  const error = findSending(item.id)?.error ?? '';
  return (
    <div className="flex max-w-[85%] flex-wrap items-center justify-end gap-x-2 gap-y-1 pr-1 text-caption" data-chat-not-sent>
      <CircleAlert className="size-3.5 shrink-0 text-rose-300" />
      <span className="min-w-0 break-words text-rose-300/90">{t('chat.composer.notSent', { error })}</span>
      <button className="rounded-md px-1.5 py-0.5 font-medium text-rose-100 transition hover:bg-rose-400/15" onClick={() => retrySending(item.id)}>
        {t('chat.sending.retry')}
      </button>
      <button className="rounded-md px-1.5 py-0.5 text-tertiary transition hover:bg-surface-raised" onClick={() => editSending(item.id)}>
        {t('chat.sending.edit')}
      </button>
    </div>
  );
}

function Meta({ item, className }: { item: T.ChatItem; className?: string }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  return (
    <div className={cn('flex items-center gap-1 text-xs tabular-nums text-faint opacity-0 transition-opacity focus-within:opacity-100 group-hover:opacity-100', className)}>
      <Tip label={formatDateTime(item.createdAt, { dateStyle: 'short', timeStyle: 'medium' })}>
        <span>{formatTime(item.updatedAt, { hour: '2-digit', minute: '2-digit' })}</span>
      </Tip>
      <button
        aria-label={t('chat.timeline.copyMessage')}
        className="flex size-6 items-center justify-center rounded-md transition hover:bg-surface-raised hover:text-tertiary"
        onClick={() => {
          window.agentbox.copyText(ownWords(item));
          setCopied(true);
          setTimeout(() => setCopied(false), 1200);
        }}
      >
        {copied ? <Check className="size-3.5 text-emerald-400" /> : <Copy className="size-3.5" />}
      </button>
      {item.kind === 'assistant' && !item.streaming && !!item.text && <ReadAloudButton id={item.id} text={item.text} />}
          </div>
  );
}

// Elapsed counts the seconds since a time, rewriting its own text rather than re-rendering.
export function Elapsed({ since }: { since: string }) {
  const t = useT();
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const start = Date.parse(since);
    const tick = () => {
      if (ref.current) ref.current.textContent = formatDuration((Date.now() - start) / 1000);
    };
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [since, t]);
  return <span ref={ref} />;
}

// Mentions is a message you sent, with each file it @mentions a link that
// opens the file beside the chat.
function Mentions({ text }: { text: string }) {
  const files = use(FileLinks);
  if (!files || !text.includes('@')) return <>{text}</>;
  const parts: ReactNode[] = [];
  let last = 0;
  for (const match of text.matchAll(/(^|\s)@(\S+)/g)) {
    const file = fileLinkOf(match[2], files.root);
    if (!file) continue;
    const at = match.index + match[1].length;
    parts.push(text.slice(last, at));
    parts.push(
      <button key={at} className="font-mono text-[0.92em] text-brand-200 underline decoration-dotted underline-offset-[3px] hover:decoration-solid" onClick={() => files.open(file.path, file.line)} data-file-link={file.path}>
        @{match[2]}
      </button>,
    );
    last = at + match[2].length + 1;
  }
  parts.push(text.slice(last));
  return <>{parts}</>;
}

// UserMessage is what you sent: its pictures and files, the elements you
// picked in a browser (lib/picks.ts) as chips with their crops rather than
// the text and pictures the AI tool reads, and what you wrote.
// ToldMessage is a message you wrote in a project's chat to one of its agents
// (shared/messageTarget.ts): your bubble, tagged with the agent it went to.
// Clicking the tag starts another to it in the composer; one already started
// there only gets the focus, its text and cursor left as they are.
function ToldMessage({ item, chatRef }: { item: T.ChatItem; chatRef: string }) {
  const t = useT();
  const to = item.to!;
  return (
    <div className={cn('group flex flex-col gap-1 pb-4 pt-1', item.author ? 'items-start' : 'items-end')} data-chat-item="told" data-chat-to={to} data-chat-id={item.id} data-chat-author={item.author?.id}>
      {item.author && <AuthorName person={item.author} />}
      <Tip label={t('chat.target.toldTip', { name: to })}>
        <button className="flex items-center gap-1 rounded-full px-2 py-0.5 text-micro font-medium text-brand-300 transition hover:bg-brand-500/15" onClick={() => (atTarget(getDraft(chatRef), [to]) ? requestSessionFocus(chatRef) : composeIn(chatRef, `@${to} `))} data-chat-told-tag>
          <ArrowRight className="size-3" />
          {to}
        </button>
      </Tip>
      <UserMessage item={item} chatRef={chatRef} author={item.author} />
      {item.delivery === failed ? <NotSent item={item} /> : isQueued(item) ? <Away item={item} /> : isSending(item) && <Delivered item={item} />}
      {!isSending(item) && !isQueued(item) && <Meta item={item} className={item.author ? 'pl-1' : 'justify-end pr-1'} />}
    </div>
  );
}

// AuthorName heads someone else's message: their avatar and name, in their
// colour (lib/people.ts).
// Somebody steering the agent from its pull request is headed by the link to
// their comment too.
function AuthorName({ person, steer }: { person: T.Person; steer?: T.ChatSteer }) {
  const t = useT();
  return (
    <span className="flex items-center gap-1.5 pl-1 text-caption font-medium" data-person-color={personColor(person)} data-chat-author-name>
      <PersonAvatar person={person} size="xs" />
      <span className="person-name">{person.name}</span>
      {steer && (
        <button
          type="button"
          className="flex min-w-0 items-center gap-1 rounded text-subtle underline decoration-line-strong underline-offset-2 transition hover:text-primary"
          onClick={() => void window.agentbox.openExternal(steer.url)}
          data-chat-steer={steer.url}
        >
          <GitPullRequest className="size-3 shrink-0" />
          <span className="min-w-0 truncate">{t('chat.steer.from', { number: steer.number })}</span>
        </button>
      )}
    </span>
  );
}

function UserMessage({ item, chatRef, author }: { item: T.ChatItem; chatRef: string; author?: T.Person }) {
  const split = useMemo(() => splitPicked(ownWords(item)), [item]);
  const images = item.images ?? [];
  const picked = (image: T.ChatImage) => split.picks.some((p) => p.n === pickImageNumber(image.name));
  const pictures = images.filter((image) => !picked(image));
  return (
    <>
      {pictures.length > 0 && <SentImages chatRef={chatRef} images={pictures} />}
      {!!item.files?.length && <SentFiles chatRef={chatRef} files={item.files} />}
      {split.picks.length > 0 && <SentPicks chatRef={chatRef} picks={split.picks} images={images} />}
      {split.text && (
        <div
          className={cn('max-w-[85%] whitespace-pre-wrap break-words rounded-2xl px-3.5 py-2.5 text-sm leading-relaxed text-primary', author ? 'person-line rounded-l-md bg-surface' : 'rounded-br-md bg-composer inset-ring inset-ring-line-heavy')}
          data-person-color={author ? personColor(author) : undefined}
          data-chat-text
        >
          <Mentions text={split.text} />
        </div>
      )}
    </>
  );
}
