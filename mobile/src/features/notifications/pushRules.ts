// Registering this phone for push, and which computer a notification is
// from: the part of push.ts with no native modules, so Node's test runner can
// read it.
import type * as T from '../../shared/api.ts';
import { usableRoutes, type Route, type SavedComputer } from '../../shared/computers.ts';
import { notificationTarget, sameScreen } from './target.ts';

export type PushStatus = 'unavailable' | 'unconfigured' | 'denied' | 'pending' | 'registered' | 'failed';
export type PushState = { status: PushStatus; error?: string };

// What the phone and the open computer do, which tests put their own in.
export interface PushDeps {
  // channel makes Android's notification channel, which must be there before
  // Android 13 asks for permission; nothing on an iPhone.
  channel(): Promise<unknown>;
  // granted says whether notifications may be shown, asking when ask says so
  // and the phone still lets the app ask.
  granted(ask: boolean): Promise<boolean>;
  projectId(): string | undefined;
  // deviceToken is Apple's or Google's token of this install, and expoToken
  // the Expo push token that stands for it.
  deviceToken(): Promise<string>;
  expoToken(projectId: string, device: string): Promise<string>;
  // register gives the Expo token to the computers this phone is paired with.
  register(token: string): Promise<void>;
}

// noFirebase says getting a token failed because the APK was built without
// google-services.json: this build can't get push at all.
export const noFirebase = (err: unknown): boolean => /FirebaseApp is not initialized/i.test(err instanceof Error ? err.message : String(err));

// Registration registers this phone, one time at once: on an iPhone a second
// request for the token fails the first. What is asked meanwhile is done
// once, after.
export class Registration {
  private going: Promise<void> | undefined;
  private again: { ask: boolean } | undefined;
  // The device token that was last registered, or is being.
  private device: string | undefined;
  private readonly deps: PushDeps;
  private readonly say: (s: PushState) => void;

  constructor(deps: PushDeps, say: (s: PushState) => void) {
    this.deps = deps;
    this.say = say;
  }

  run(ask: boolean): Promise<void> {
    if (this.going) {
      this.again = { ask: ask || !!this.again?.ask };
      return this.going;
    }
    this.going = this.loop(ask).finally(() => {
      this.going = undefined;
    });
    return this.going;
  }

  // rolled is the phone telling its token. An iPhone tells it every time it is
  // asked for, so registering for each would never end: only another token is
  // news.
  async rolled(device: string): Promise<void> {
    await this.going;
    if (device !== this.device) await this.run(false);
  }

  private async loop(ask: boolean): Promise<void> {
    for (let next: { ask: boolean } | undefined = { ask }; next; next = this.again) {
      this.again = undefined;
      this.say(await this.once(next.ask));
    }
  }

  private async once(ask: boolean): Promise<PushState> {
    try {
      await this.deps.channel();
      if (!(await this.deps.granted(ask))) return { status: 'denied' };
      const projectId = this.deps.projectId();
      if (!projectId) return { status: 'unconfigured' };
      const device = await this.deps.deviceToken();
      this.device = device;
      await this.deps.register(await this.deps.expoToken(projectId, device));
      return { status: 'registered' };
    } catch (err) {
      if (noFirebase(err)) return { status: 'unconfigured' };
      return { status: 'failed', error: err instanceof Error ? err.message : String(err) };
    }
  }
}

// computerOf is the computer that paired this phone as phone: the one a push
// that names it is from.
export const computerOf = (computers: readonly SavedComputer[], phone: unknown): SavedComputer | undefined =>
  typeof phone === 'string' && phone ? computers.find((c) => Object.values(c.credentials).some((cred) => cred.phone === phone)) : undefined;

// opens is what tapping a notification opens: a screen, and the computer it
// is on, or undefined for nothing. One from a computer this phone is no longer
// paired with opens nothing: another may have a project of the same name. One
// that names no phone (an older AgentBox) is taken for the open computer's.
export function opens(data: Record<string, unknown> | undefined, computers: readonly SavedComputer[], active: string | null | undefined): { computer: string; target: string } | undefined {
  const target = notificationTarget(data);
  const computer = data?.phone ? computerOf(computers, data.phone)?.key : active;
  return target && computer ? { computer, target } : undefined;
}

// shownOver says whether a notification shows while the app is open: not one
// about the very screen the user is on.
export const shownOver = (data: Record<string, unknown> | undefined, computers: readonly SavedComputer[], active: string | null | undefined, pathname: string): boolean => {
  const o = opens(data, computers, active);
  return data?.outcome === '1' || o?.computer !== active || !sameScreen(o?.target, pathname);
};

type Fetch = (url: string, init: { method: string; headers: Record<string, string>; body?: string; signal: AbortSignal }) => Promise<{ ok: boolean; status: number; json(): Promise<unknown> }>;

// request asks one computer something on each route in turn, over one that
// proved it is the computer: its token goes nowhere else. Undefined when none
// did.
async function request<R>(c: SavedComputer, proven: (c: SavedComputer, r: Route) => Promise<boolean>, ask: (origin: string, token: string) => Promise<R>): Promise<R | undefined> {
  for (const r of usableRoutes(c)) {
    if (await proven(c, r).catch(() => false)) return ask(r.url, c.credentials[r.credential].token);
  }
  return undefined;
}

// tellOthers gives a new token to the computers that aren't open but were
// given an old one, which no longer reaches this phone; what each was told to
// notify about stays. It answers those that took it: the rest are told next
// time, or when they are opened.
export async function tellOthers(
  others: readonly SavedComputer[],
  token: string,
  fetch: Fetch,
  proven: (c: SavedComputer, r: Route) => Promise<boolean>,
): Promise<string[]> {
  const stale = others.filter((c) => typeof c.extra?.pushToken === 'string' && c.extra.pushToken !== token);
  const told = await Promise.all(
    stale.map(async (c) => {
      const ok = await request(c, proven, async (origin, bearer) => {
        const call = async (method: string, body?: T.PhonePush) => {
          const abort = new AbortController();
          const timer = setTimeout(() => abort.abort(), 15_000);
          try {
            const res = await fetch(`${origin}/lan/push`, { method, headers: { Authorization: `Bearer ${bearer}`, 'Content-Type': 'application/json' }, body: body && JSON.stringify(body), signal: abort.signal });
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            return (await res.json()) as T.PhonePush;
          } finally {
            clearTimeout(timer);
          }
        };
        await call('PUT', { ...(await call('GET')), token });
        return true;
      }).catch(() => false);
      return ok ? c.key : undefined;
    }),
  );
  return told.filter((k) => k !== undefined);
}
