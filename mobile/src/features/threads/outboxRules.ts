// Messages on their way, apart from the storage and the sending (outbox.ts).
// One stays in its chat, marked, from the tap until the chat has it, so a
// drop never loses it nor hides it. Each has an ID the phone made, which
// becomes the chat item's (api.ChatMessageRequest.ID): a phone that doesn't
// know whether its message arrived sends it again with the same ID, and
// AgentBox takes it once.
import type * as T from '../../shared/api.ts';

export interface Outgoing {
  id: string;
  // The chat it was written in.
  ref: string;
  text: string;
  images?: T.ChatImageUpload[];
  files?: T.ChatFileUpload[];
  to?: string;
  intent?: string;
  // The chat never ran: it is started first.
  start?: boolean;
  // When it was written (ms).
  at: number;
  // sent has AgentBox's answer and waits to be seen in the chat, which isn't
  // held: the message stays on screen meanwhile.
  state: 'waiting' | 'sending' | 'sent' | 'failed';
  // The ID AgentBox gave it, one too old to take the phone's.
  as?: string;
  // It went out without an answer: it may have arrived.
  tried?: boolean;
  error?: string;
  // AgentBox answered that it won't take it: sent again, it is a new message.
  refused?: boolean;
}

// nextToSend is what goes out now: the oldest of each chat, one at a time in
// each so they arrive in the order written. One that failed holds nothing
// back: it waits for the user, who may be a while. held are being edited:
// they wait, and so do those after them.
export function nextToSend(all: readonly Outgoing[], held?: ReadonlySet<string>): Outgoing[] {
  const busy = new Set<string>();
  const out: Outgoing[] = [];
  for (const m of all) {
    if (m.state === 'failed' || m.state === 'sent' || busy.has(m.ref)) continue;
    busy.add(m.ref);
    if (m.state === 'waiting' && !held?.has(m.id)) out.push(m);
  }
  return out;
}

// sendingNow says a message is going out this moment, which a restart would
// cut off. One that waits, failed or needs confirming is kept on the phone.
export const sendingNow = (all: readonly Outgoing[]): boolean => all.some((m) => m.state === 'sending');

// Outcome is how a try to send ended: the status AgentBox answered with, 0
// when nothing answered, and whether the request left the phone at all.
export interface Outcome {
  status: number;
  left: boolean;
  error: string;
}

// unanswered are the statuses that are a tunnel's or a proxy's rather than
// AgentBox's: whether it heard the message isn't known.
export const unanswered = (status: number) => status === 0 || status === 502 || status === 503 || status === 504 || (status >= 520 && status <= 530);

// afterFailure is the message after a try that failed. Nothing answered: it
// waits for the connection, unless it may have arrived and this AgentBox is
// too old to tell it from a second one (sendOnce); then the user decides.
// AgentBox refused it: it says why, and waits for the user. One that may have
// arrived before that keeps its ID, or sent again it could be there twice.
export function afterFailure(m: Outgoing, o: Outcome, sendOnce: boolean, unsure: string): Outgoing {
  if (!unanswered(o.status)) return { ...m, state: 'failed', error: o.error, refused: !m.tried };
  if (!o.left) return { ...m, state: 'waiting' };
  return sendOnce ? { ...m, state: 'waiting', tried: true } : { ...m, state: 'failed', tried: true, error: unsure };
}

// mayGo says a message waiting can be sent now without asking: not one that
// may have arrived, to an AgentBox that would take it twice, as after the app
// ended while it was going.
export const mayGo = (m: Outgoing, sendOnce: boolean): boolean => !m.tried || sendOnce;

// arrived are the messages the chat has now, which are no longer on their way.
export function arrived(all: readonly Outgoing[], ref: string, thread: T.ChatThread | undefined): string[] {
  const mine = all.filter((m) => m.ref === ref);
  if (mine.length === 0 || !thread) return [];
  const held = new Set(thread.items.map((it) => it.id));
  return mine.filter((m) => held.has(m.id) || (!!m.as && held.has(m.as))).map((m) => m.id);
}

// savedLimit is how big the file of messages may be: pictures count, and what
// is past it is only kept while the app runs, which its row says (unsaved).
export const savedLimit = 12_000_000;

function split(all: readonly Outgoing[]): { kept: Outgoing[]; past: Outgoing[] } {
  let bytes = 0;
  const kept: Outgoing[] = [];
  const past: Outgoing[] = [];
  for (const m of all) {
    if (m.state === 'sent') continue;
    const size = m.text.length + [...(m.images ?? []), ...(m.files ?? [])].reduce((n, f) => n + f.data.length, 0);
    if (bytes + size > savedLimit) past.push(m);
    else {
      bytes += size;
      kept.push(m);
    }
  }
  return { kept, past };
}

export const unsaved = (all: readonly Outgoing[]): Set<string> => new Set(split(all).past.map((m) => m.id));

export const encodeOutbox = (all: readonly Outgoing[], drafts: Readonly<Record<string, string>>): { all: Outgoing[]; drafts: Record<string, string> } => ({
  all: split(all).kept,
  drafts: Object.fromEntries(Object.entries(drafts).filter(([, text]) => text)),
});

// attached are the attachments that make sense, of those kept.
const attached = <F extends { data: string }>(v: F[] | undefined): F[] | undefined => (Array.isArray(v) ? v.filter((f) => typeof f?.data === 'string') : undefined);

// decodeOutbox reads them back at start. One that was being sent when the app
// ended may have arrived: it waits, or fails when that can't be told apart.
export function decodeOutbox(v: unknown): { all: Outgoing[]; drafts: Record<string, string> } {
  const o = (typeof v === 'object' && v !== null ? v : {}) as { all?: unknown; drafts?: unknown };
  const all = (Array.isArray(o.all) ? (o.all as Partial<Outgoing>[]) : []).flatMap((m): Outgoing[] => {
    if (!m || typeof m.id !== 'string' || typeof m.ref !== 'string' || typeof m.text !== 'string' || typeof m.at !== 'number') return [];
    const base = { ...(m as Outgoing), images: attached(m.images), files: attached(m.files) };
    if (m.state === 'sent') return [];
    if (m.state === 'sending') return [{ ...base, state: 'waiting', tried: true }];
    return [{ ...base, state: m.state === 'failed' ? 'failed' : 'waiting' }];
  });
  const drafts = Object.fromEntries(Object.entries(typeof o.drafts === 'object' && o.drafts !== null ? o.drafts : {}).filter((e): e is [string, string] => typeof e[1] === 'string'));
  return { all, drafts };
}
