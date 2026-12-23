// The sending of a computer's messages on their way (outboxRules.ts), apart
// from the phone's modules so that it can be tested whole: one at a time in
// each chat, only to the computer they were written to, again when nothing
// answered, and never twice.
import type * as T from '../../shared/api.ts';
import { afterFailure, mayGo, nextToSend, unanswered, type Outgoing } from './outboxRules.ts';
import { canEditHere } from './waiting.ts';

// Failure is why a request got no answer: its status, 0 when nothing
// answered, and whether it left the phone.
export interface Failure {
  status: number;
  left: boolean;
  error: string;
}

export interface SenderDeps {
  // isOpen says the computer the messages are for is the one requests go to.
  isOpen: () => boolean;
  // routed says there is a route to it now.
  routed: () => boolean;
  // sendOnce says it takes a message sent twice once.
  sendOnce: () => boolean;
  start: (ref: string) => Promise<unknown>;
  send: (m: Outgoing) => Promise<T.ChatItem>;
  failure: (err: unknown) => Failure;
  // took puts the answer in its chat, and says whether the chat is held, so
  // that the message shows there.
  took: (m: Outgoing, item: T.ChatItem) => boolean;
  // changed hears the messages each time one changes.
  changed: (all: readonly Outgoing[]) => void;
  // newID names a message.
  newID: () => string;
  // unsure is what a message that may have arrived says.
  unsure: () => string;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (t: unknown) => void;
}

// How long a message nothing answered waits while the connection says it is
// fine (a tunnel's 502): longer each time, up to a minute.
const retryAfter = (tries: number) => Math.min(1_000 * 2 ** tries, 60_000);

export class Sender {
  private all: readonly Outgoing[];
  private readonly deps: SenderDeps;
  private tries = 0;
  private timer: unknown;
  private closed = false;
  // Those being edited, which don't go meanwhile.
  private readonly held = new Set<string>();

  constructor(all: readonly Outgoing[], deps: SenderDeps) {
    this.all = all;
    this.deps = deps;
  }

  list = (): readonly Outgoing[] => this.all;

  // close stops sending: another computer is opened. What was going stays as
  // it is, for when this one is again.
  close(): void {
    this.closed = true;
    this.stopTimer();
  }

  add(m: Outgoing): void {
    this.set([...this.all, m]);
    this.sendWaiting(true);
  }

  // retry sends one that failed again, by the user's word. That it may have
  // arrived is remembered while AgentBox can tell it from a second one.
  retry(id: string): void {
    this.change(id, (m) => ({ ...m, ...(m.refused ? { id: this.deps.newID() } : {}), state: 'waiting', tried: this.deps.sendOnce() ? m.tried : undefined, error: undefined, refused: undefined }));
    this.sendWaiting(true);
  }

  // cancel takes one back while it waits. One being sent can't be.
  cancel(id: string): void {
    this.drop(this.all.filter((m) => m.id === id && (m.state === 'waiting' || m.state === 'failed')).map((m) => m.id));
  }

  // hold keeps one from going while it is edited, and says whether it still
  // can be: not once it is on its way.
  hold(id: string): boolean {
    const m = this.all.find((x) => x.id === id);
    if (!m || !canEditHere(m)) return false;
    this.held.add(id);
    return true;
  }

  // release lets one held go, as it is.
  release(id: string): void {
    if (this.held.delete(id)) this.sendWaiting();
  }

  // edit changes the text of one still here, and lets it go; one AgentBox
  // refused is sent again with it. It says whether there was one to change.
  edit(id: string, text: string): boolean {
    const m = this.all.find((x) => x.id === id);
    if (!m || !canEditHere(m)) return false;
    this.held.delete(id);
    this.change(id, (x) => ({ ...x, text }));
    if (m.state === 'failed') this.retry(id);
    else this.sendWaiting(true);
    return true;
  }

  // drop forgets those their chats have, and the next of each goes: the answer
  // to one already in its chat may be long in coming.
  drop(ids: readonly string[]): void {
    if (!this.all.some((m) => ids.includes(m.id))) return;
    this.set(this.all.filter((m) => !ids.includes(m.id)));
    this.sendWaiting();
  }

  // sendWaiting sends what waits, when there is a route; now also looks for one.
  sendWaiting(now = false): void {
    if (this.closed || !this.deps.isOpen() || (!now && !this.deps.routed())) return;
    const next = nextToSend(this.all, this.held);
    for (const m of next) {
      if (mayGo(m, this.deps.sendOnce())) void this.sendOne(m);
      else this.change(m.id, (x) => ({ ...x, state: 'failed', error: this.deps.unsure() }));
    }
    // One that waits for the user's word holds the ones after it no longer.
    if (next.some((m) => !mayGo(m, this.deps.sendOnce()))) this.sendWaiting(now);
  }

  private set(all: readonly Outgoing[]) {
    this.all = all;
    this.deps.changed(all);
  }

  private change(id: string, to: (m: Outgoing) => Outgoing) {
    this.set(this.all.map((m) => (m.id === id ? to(m) : m)));
  }

  private stopTimer() {
    if (this.timer !== undefined) (this.deps.clearTimer ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>)))(this.timer);
    this.timer = undefined;
  }

  private async sendOne(m: Outgoing): Promise<void> {
    this.change(m.id, (x) => ({ ...x, state: 'sending' }));
    // Set as the message itself goes: starting its chat isn't sending it.
    let going = false;
    try {
      // A lead that never ran starts with its first message.
      if (m.start) await this.deps.start(m.ref);
      if (this.closed || !this.deps.isOpen()) return this.away(m.id);
      going = true;
      const item = await this.deps.send(m);
      if (this.closed) return;
      this.tries = 0;
      if (this.deps.took(m, item)) this.drop([m.id]);
      // The chat couldn't be read yet: the message stays until it is.
      else this.change(m.id, (x) => ({ ...x, state: 'sent', as: item.id }));
    } catch (err) {
      if (this.closed) return;
      const f = this.deps.failure(err);
      this.change(m.id, (x) => afterFailure(x, { ...f, left: going && f.left }, this.deps.sendOnce(), this.deps.unsure()));
      if (unanswered(f.status)) {
        // A new route sends it; while the route stays, a timer does.
        this.stopTimer();
        if (this.deps.routed()) this.timer = (this.deps.setTimer ?? setTimeout)(() => this.sendWaiting(), retryAfter(this.tries++));
        return;
      }
    }
    // Sent, or refused for good: the next of its chat goes.
    this.sendWaiting();
  }

  // away puts one back that never went: another computer is open.
  private away(id: string) {
    if (!this.closed) this.change(id, (x) => ({ ...x, state: 'waiting' }));
  }
}
