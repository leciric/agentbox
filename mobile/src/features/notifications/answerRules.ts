// Answering from a notification, the part with no native modules (answer.ts
// has the rest), so Node's test runner can read it.
//
// The daemon puts the buttons' category and what the answer needs in a push
// about a question or a permission request, only for a phone whose scopes
// allow it (internal/daemon/phonepushanswer.go). The answer goes over the API
// the app answers on already, with the token of the pairing the push names
// (data.phone), on that computer's routes in their usual order.
import type * as T from '../../shared/api.ts';
import { usableRoutes, type Route, type SavedComputer } from '../../shared/computers.ts';

// The categories the daemon names, and their buttons.
export const questionCategory = 'agentbox-question';
export const permissionCategory = 'agentbox-permission';
export const replyAction = 'reply';
export const allowAction = 'allow';
export const denyAction = 'deny';

// Answer is what one button sends: the request, and what it was, for the
// notification that replaces the one answered.
export interface Answer {
  phone: string;
  path: string;
  body: T.AnswerQuestionRequest | T.ChatAnswerRequest;
  choice: 'reply' | 'allow' | 'deny';
  text?: string;
}

const seg = encodeURIComponent;

// answerOf is the answer a button of a notification sends, or undefined for
// one that answers nothing (a tap, a reply left empty, a push without what an
// answer needs).
export function answerOf(data: Record<string, unknown> | undefined, action: string, userText?: string): Answer | undefined {
  const str = (k: string) => (typeof data?.[k] === 'string' ? (data[k] as string) : '');
  const phone = str('phone');
  const [project, agent] = str('ref').split('/');
  if (!phone || !project) return undefined;
  if (str('answer') === 'question' && action === replyAction) {
    const text = (userText ?? '').trim();
    if (!text || !str('question')) return undefined;
    return { phone, path: `/v1/projects/${seg(project)}/questions/${seg(str('question'))}/answer`, body: { answer: text }, choice: 'reply', text };
  }
  if (str('answer') === 'permission' && agent && str('item') && (action === allowAction || action === denyAction)) {
    const optionId = str(action);
    if (!optionId) return undefined;
    return { phone, path: `/v1/agents/${seg(project)}/${seg(agent)}/chat/permissions/${seg(str('item'))}`, body: { optionId }, choice: action };
  }
  return undefined;
}

// Target is one way to the computer: a route's origin and the token it sends,
// with the computer and route, which are checked before the token goes there
// (shared/computers/hello.ts: a learned address may be another machine now).
export interface Target {
  origin: string;
  token: string;
  computer: SavedComputer;
  route: Route;
}

// targetsFor is every route to the computer this phone was paired with as
// phone, in the order they are tried, each with its credential's token.
export function targetsFor(computers: readonly SavedComputer[], phone: string): Target[] {
  for (const c of computers) {
    const keys = new Set(Object.entries(c.credentials).filter(([, cred]) => cred.phone === phone).map(([k]) => k));
    if (keys.size === 0) continue;
    return usableRoutes(c)
      .filter((r) => keys.has(r.credential))
      .map((r) => ({ origin: r.url, token: c.credentials[r.credential].token, computer: c, route: r }));
  }
  return [];
}

// Outcome is how an answer went: sent; answered already, here or on the
// computer (a 409 the daemon marks settled, or a request it no longer has),
// which needs nothing more; or not sent, which the app is opened for.
export type Outcome = 'answered' | 'already' | 'failed';

// outcomeOf reads the daemon's reply.
export function outcomeOf(status: number, body: string): Outcome {
  if (status >= 200 && status < 300) return 'answered';
  if (status === 404) return 'already';
  if (status === 409) {
    try {
      if ((JSON.parse(body) as T.Error).code === 'settled') return 'already';
    } catch {
      // not the daemon's
    }
  }
  return 'failed';
}

export type Fetch = (url: string, init: { method: string; headers: Record<string, string>; body: string; signal: AbortSignal }) => Promise<{ status: number; text(): Promise<string> }>;

// sendAnswer sends a on each route in turn until one answers: a route that
// can't be reached, or that doesn't prove it is the computer (proven), is the
// next one's turn; any reply ends it.
export async function sendAnswer(
  a: Answer,
  targets: readonly Target[],
  fetch: Fetch,
  proven: (t: Target) => Promise<boolean>,
  timeoutMs = 15_000,
): Promise<{ outcome: Outcome; error?: string }> {
  let error = 'no route to the computer this phone was paired with';
  for (const t of targets) {
    if (!(await proven(t).catch(() => false))) {
      error = `${t.origin} did not answer as the computer`;
      continue;
    }
    const abort = new AbortController();
    const timer = setTimeout(() => abort.abort(), timeoutMs);
    try {
      const res = await fetch(`${t.origin}/api${a.path}`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${t.token}`, 'Content-Type': 'application/json' },
        body: JSON.stringify(a.body),
        signal: abort.signal,
      });
      const text = await res.text().catch(() => '');
      const outcome = outcomeOf(res.status, text);
      if (outcome !== 'failed') return { outcome };
      let msg = `HTTP ${res.status}`;
      try {
        msg = (JSON.parse(text) as T.Error).error || msg;
      } catch {
        // keep the status
      }
      return { outcome, error: msg };
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      clearTimeout(timer);
    }
  }
  return { outcome: 'failed', error };
}

// Once is the answers already sent, by notification and button: Android may
// hand one tap both to the background task and to the listener.
export class Once {
  private seen = new Map<string, number>();
  private now: () => number;
  constructor(now: () => number = Date.now) {
    this.now = now;
  }
  first(key: string): boolean {
    const now = this.now();
    for (const [k, at] of this.seen) if (now - at > 10 * 60_000) this.seen.delete(k);
    if (this.seen.has(key)) return false;
    this.seen.set(key, now);
    return true;
  }
}

// dataOf is a notification's data: its content's, or, as some background
// deliveries carry it, the JSON in its dataString.
export function dataOf(data: unknown): Record<string, unknown> | undefined {
  if (!data || typeof data !== 'object') return undefined;
  const d = data as Record<string, unknown>;
  if (typeof d.dataString === 'string') {
    try {
      const parsed: unknown = JSON.parse(d.dataString);
      if (parsed && typeof parsed === 'object') return { ...d, ...(parsed as Record<string, unknown>) };
    } catch {
      // the rest is the data
    }
  }
  return d;
}

// afterAnswer is the data the notification that replaces an answered one
// keeps: what a tap opens and the computer it is from, without what answered it.
export function afterAnswer(data: Record<string, unknown> | undefined): Record<string, string> {
  // outcome marks it, so it shows even over its own chat (push.ts).
  const out: Record<string, string> = { outcome: '1' };
  for (const k of ['kind', 'ref', 'pr', 'phone']) if (typeof data?.[k] === 'string') out[k] = data[k] as string;
  return out;
}
