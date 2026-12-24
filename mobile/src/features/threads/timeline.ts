// A thread as the phone's timeline shows it: messages as bubbles, the work
// between them (tool calls, thoughts, subagents, answered permissions) folded
// into one row per run that names what it did last, and the cards that wait
// on you. A smaller cut of the desktop's timelineRows (renderer/lib/chat.ts).
import type * as T from '../../shared/api.ts';
import { gapKind, isActive, type Held } from './thread.ts';

export type Row =
  | { kind: 'user' | 'assistant' | 'error' | 'note' | 'status' | 'gap'; id: string; item: T.ChatItem }
  | { kind: 'work'; id: string; items: T.ChatItem[]; live: boolean }
  // A quiet lead's turn's work (T.ChatItem.quiet), folded away until opened.
  | { kind: 'fold'; id: string; turn: string; open: boolean }
  | { kind: 'permission' | 'agentPermission'; id: string; item: T.ChatItem };

const isWork = (it: T.ChatItem) => it.kind === 'tool' || it.kind === 'thought' || it.kind === 'subagent' || it.kind === 'plan' || (it.kind === 'permission' && !!it.permission?.outcome);

const noTurns: ReadonlySet<string> = new Set();

// openTurns are the quiet turns whose work is shown.
export function timelineRows(thread: T.ChatThread, openTurns = noTurns): Row[] {
  const rows: Row[] = [];
  const quiet = new Set(thread.items.filter((it) => it.quiet).map((it) => it.id));
  const folded = new Set<string>();
  for (const it of thread.items) {
    if (it.parent || it.hidden) continue;
    // What a quiet lead did beside its messages to you, behind one row where
    // it began. What waits on you, and what isn't its work, is never in it.
    if (it.work || (quiet.has(it.turn) && it.kind === 'permission' && it.permission?.outcome)) {
      const open = openTurns.has(it.turn);
      if (!folded.has(it.turn)) {
        folded.add(it.turn);
        rows.push({ kind: 'fold', id: `fold:${it.turn}`, turn: it.turn, open });
      }
      if (!open) continue;
    }
    // One of the project's agents asking permission, in its lead's chat.
    if (it.agentPermission) {
      rows.push({ kind: 'agentPermission', id: it.id, item: it });
      continue;
    }
    if (isWork(it)) {
      const last = rows.at(-1);
      if (last?.kind === 'work') {
        last.items.push(it);
        last.live ||= isActive(it);
      } else rows.push({ kind: 'work', id: it.id, items: [it], live: isActive(it) });
      continue;
    }
    switch (it.kind) {
      case 'user':
      case 'aside':
        // One taken back has nothing left but that it was.
        if (it.text?.trim() || it.images?.length || it.delivery === 'withdrawn') rows.push({ kind: 'user', id: it.id, item: it });
        break;
      case 'assistant':
        if (it.text?.trim()) rows.push({ kind: 'assistant', id: it.id, item: it });
        break;
      // A status question AgentBox answered instead of the agent.
      case 'status':
        if (it.status) rows.push({ kind: 'status', id: it.id, item: it });
        break;
      case 'permission':
        rows.push({ kind: 'permission', id: it.id, item: it });
        break;
      case 'error':
        rows.push({ kind: 'error', id: it.id, item: it });
        break;
      case 'notice':
        // What you wrote from a project's chat to one of its agents: your
        // message, tagged with the agent.
        if (it.to) {
          rows.push({ kind: 'user', id: it.id, item: it });
          break;
        }
        if (it.text?.trim()) rows.push({ kind: 'note', id: it.id, item: it });
        break;
      case gapKind:
        rows.push({ kind: 'gap', id: it.id, item: it });
        break;
      default:
        // A handoff, a message from another project's chat, a compaction:
        // a line of its text, when it has one.
        if (it.text?.trim()) rows.push({ kind: 'note', id: it.id, item: it });
    }
  }
  return rows;
}

// stableRows keeps each row of before that is the same now as it was, the
// same object, so the list draws again only the rows that changed: a turn's
// answer as it streams, not every message above it.
export function stableRows(before: Row[] | undefined, rows: Row[]): Row[] {
  if (!before?.length) return rows;
  const held = new Map(before.map((r) => [r.id, r]));
  return rows.map((r) => {
    const was = held.get(r.id);
    return was && sameRow(was, r) ? was : r;
  });
}

function sameRow(a: Row, b: Row): boolean {
  if (a.kind === 'fold' || b.kind === 'fold') return a.kind === 'fold' && b.kind === 'fold' && a.open === b.open;
  if (a.kind === 'work' || b.kind === 'work') return a.kind === 'work' && b.kind === 'work' && a.live === b.live && a.items.length === b.items.length && a.items.every((it, i) => it === b.items[i]);
  return a.kind === b.kind && a.item === b.item;
}

// leadingOwn is how many of a chat's rows, newest first, are messages on
// their way or just answered (thread.ts's sent): what is read after a drop
// goes in behind them.
export function leadingOwn(rows: readonly { kind: string; id: string }[], thread: Held | undefined): number {
  const i = rows.findIndex((r) => r.kind !== 'sending' && !thread?.sent?.includes(r.id));
  return i < 0 ? rows.length : i;
}
