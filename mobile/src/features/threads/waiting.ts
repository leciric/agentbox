// What can still be changed: a message the AI tool doesn't have yet, one that
// hasn't left the phone, and an agent waiting its turn. After the desktop's
// WaitingMessage.tsx. AgentBox has the last word: once the tool has the
// message it answers 409.
import type * as T from '../../shared/api.ts';
import type { MessageKey } from '../../shared/i18n.ts';
import type { Outgoing } from './outboxRules.ts';

const changeable = new Set(['waiting', 'deferred', 'held', 'waking', 'starting', 'queued']);

export const canWithdraw = (it: T.ChatItem): boolean => it.kind === 'aside' && changeable.has(it.delivery ?? '');

// A queued command (/compact, a skill) can only be withdrawn: edited, it
// could be something that isn't a command.
export const canEdit = (it: T.ChatItem): boolean => canWithdraw(it) && it.delivery !== 'queued' && !it.steer; // nor are a commenter's words yours to change

// canEditHere says a message is still only on the phone. One that went out
// without an answer may have arrived, and AgentBox takes its ID once: sent
// again with another text, the edit would be dropped without a word.
export const canEditHere = (m: Outgoing): boolean => !m.tried && (m.state === 'waiting' || m.state === 'failed');

// Edit is where the editing of a message stands.
export interface Edit {
  // As it was when the editing began, and as it is written now.
  was: string;
  text: string;
  // The message still on the phone, or the one its chat has, as it is now.
  message?: Outgoing;
  item?: T.ChatItem;
  here: boolean;
  saving?: boolean;
  // How the last save failed: AgentBox's status, 0 when nothing answered.
  failed?: number;
}

// editState says whether it is still open; done, when the chat has the edit
// though its answer was lost; or late, when the AI tool took the message as
// it was: what was written is kept then, if it says something else (kept).
export function editState(e: Edit): { state: 'open' | 'done' | 'late'; kept: boolean } {
  const text = e.text.trim();
  const kept = !!text && text !== e.was.trim();
  if (e.failed === 409) return { state: 'late', kept };
  if (!e.here && kept && e.failed !== undefined && e.item?.text?.trim() === text) return { state: 'done', kept };
  const there = e.here ? !!e.message && canEditHere(e.message) : !!e.item && canEdit(e.item);
  return { state: there || e.saving ? 'open' : 'late', kept };
}

// hasEdit says Save has something to do: the text changed, or the message
// failed and saving sends it again, as it was if need be.
export const hasEdit = (was: string, text: string, message?: Outgoing): boolean => text.trim() !== was.trim() || message?.state === 'failed';

export interface Delivery {
  label: MessageKey;
  tone: 'muted' | 'warning' | 'error';
}

// deliveries say what became of a message sent while the chat was busy.
const deliveries: Record<string, Delivery> = {
  waiting: { label: 'chat.delivery.waiting', tone: 'muted' },
  sent: { label: 'chat.delivery.sent', tone: 'muted' },
  deferred: { label: 'chat.delivery.deferred', tone: 'warning' },
  queued: { label: 'chat.delivery.queued', tone: 'muted' },
  lost: { label: 'chat.delivery.lost', tone: 'error' },
  held: { label: 'chat.delivery.held', tone: 'warning' },
  waking: { label: 'chat.delivery.waking', tone: 'warning' },
  starting: { label: 'chat.delivery.starting', tone: 'muted' },
};

export const deliveryOf = (it: T.ChatItem): Delivery | undefined => (it.delivery && Object.hasOwn(deliveries, it.delivery) ? deliveries[it.delivery] : undefined);

// waitsForFiles says a queued agent waits because another is changing the
// files it is to change, which is all POST …/queue lets it past, by the words
// the queue itself tells its reasons apart by (internal/daemon/queue.go).
export const waitsForFiles = (a: Pick<T.Agent, 'state' | 'waiting'>): boolean => a.state === 'queued' && !!a.waiting?.startsWith('waits for ');
