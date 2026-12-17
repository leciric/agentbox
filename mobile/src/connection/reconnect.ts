// reconnector watches the daemon's event stream (events.ts) and the phone
// for what a connection never says itself, and tells the computer's
// connection supervisor (desktop/src/shared/computers/supervisor.ts), the one
// owner of retries, routes and backoff. It never retries on its own:
//
//   - the stream failed, or an attempt never opens nor fails (React Native's
//     HTTP client has no read timeout, and after a sleep it can send the
//     request down a pooled socket the OS has already cut, where it waits
//     forever: after openTimeout it is dropped): the transport failed;
//   - a stream that looks open and carries nothing, as one the OS killed
//     while the app was away without a close leaves it: the daemon pings
//     every 15 seconds, so one silent for longer than silentAfter failed, and
//     after coming back from a short absence one that hasn't pinged within
//     wakeGrace did too; so did one that ended without an error (the daemon
//     restarted);
//   - back in the foreground, the network back or changed (Wi-Fi to mobile
//     data), "Retry now": a wakeup, which probes the route in use and looks
//     for a better one; the stream is followed again at once when it can't
//     be trusted, over the route the supervisor has;
//   - no network: the supervisor waits for it rather than retrying.
//
// It does nothing before started(), nor after stopped().
export type AppStateStatus = 'active' | 'background' | 'inactive' | 'unknown' | 'extension';

export interface Network {
  online: boolean;
  // Which network: a change means a new socket is needed.
  kind?: string;
}

// Link is the computer's connection supervisor, as far as the stream tells it.
export interface Link {
  wakeup: (reason: 'foreground' | 'network' | 'online' | 'retry') => void;
  offline: () => void;
  transportFailed: (error?: string) => void;
  // linked says the supervisor has a route the stream can follow.
  linked: () => boolean;
}

export interface ReconnectorOptions {
  link: Link;
  // follow drops the stream, if any, and opens it again.
  follow: () => void;
  // drop abandons a stream that can't be trusted.
  drop: () => void;
  connected: () => boolean;
  // ended says the stream finished without an error (the daemon restarted).
  ended?: () => boolean;
  // React Native's AppState, and expo-network's listener.
  appState: { currentState: string; addEventListener: (type: 'change', fn: (next: AppStateStatus) => void) => unknown };
  network?: (fn: (state: Network) => void) => void;
  // For tests: the clock and the timers.
  now?: () => number;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (timer: unknown) => void;
  every?: (fn: () => void, ms: number) => void;
}

export interface Reconnector {
  // started says the app follows the stream: from now on, watch it.
  started: () => void;
  // stopped says it no longer does (unpaired).
  stopped: () => void;
  // follow opens the stream, watched for opening in time.
  follow: () => void;
  // opened says the stream is up.
  opened: () => void;
  // heard says the stream carried something, an event or a ping.
  heard: () => void;
  // failed says the stream errored.
  failed: () => void;
  // now is the bar's "Retry now".
  now: () => void;
}

// The daemon pings every 15 s (?ping=1).
export const silentAfter = 45_000;
export const wakeGrace = 20_000;
// An app away for longer than this may have lost its stream to the phone's sleep.
export const awayFor = 15_000;
export const openTimeout = 10_000;

export function reconnector(opts: ReconnectorOptions): Reconnector {
  const now = opts.now ?? Date.now;
  const setTimer = opts.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer ?? ((timer) => clearTimeout(timer as ReturnType<typeof setTimeout>));
  const every = opts.every ?? ((fn, ms) => void setInterval(fn, ms));

  let following = false;
  let opening: unknown;
  let lastHeard = now();
  let hiddenAt: number | undefined;
  // When it came back from a short absence with the stream still looking up.
  let wokeAt: number | undefined;
  let network: Network | undefined;
  const active = () => opts.appState.currentState === 'active';

  const clear = () => {
    if (opening !== undefined) clearTimer(opening);
    opening = undefined;
  };
  const failed = () => {
    if (!following) return;
    clear();
    opts.link.transportFailed();
  };
  const follow = () => {
    if (!following) return;
    clear();
    lastHeard = now();
    wokeAt = undefined;
    opts.follow();
    opening = setTimer(() => {
      opening = undefined;
      opts.drop();
      failed();
    }, openTimeout);
  };
  // again follows at once when the supervisor has a route; otherwise its
  // reconnecting will.
  const again = () => {
    if (opts.link.linked()) follow();
  };
  const silent = () => now() - lastHeard > silentAfter || (wokeAt !== undefined && lastHeard < wokeAt && now() - wokeAt > wakeGrace);

  every(() => {
    if (following && active() && opts.connected() && (silent() || opts.ended?.() === true)) {
      opts.drop();
      failed();
    }
  }, 5_000);
  const appSub = opts.appState.addEventListener('change', (next) => {
    if (next !== 'active') {
      hiddenAt ??= now();
      return;
    }
    if (hiddenAt === undefined) return;
    const away = now() - hiddenAt > awayFor;
    hiddenAt = undefined;
    if (!following) return;
    opts.link.wakeup('foreground');
    if (away || !opts.connected() || silent()) again();
    else wokeAt = now();
  });
  opts.network?.((next) => {
    const was = network;
    network = next;
    if (!following) return;
    if (!next.online) {
      opts.link.offline();
      return;
    }
    if (!active()) return;
    // The first state heard is only where things stand.
    if (was && !was.online) opts.link.wakeup('online');
    else if (was && was.kind !== next.kind) opts.link.wakeup('network');
    if ((was && (!was.online || was.kind !== next.kind)) || !opts.connected()) again();
  });

  return {
    started: () => {
      following = true;
    },
    stopped: () => {
      following = false;
      clear();
      (appSub as { remove?: () => void } | undefined)?.remove?.();
    },
    follow,
    opened: () => {
      clear();
      lastHeard = now();
    },
    heard: () => {
      lastHeard = now();
    },
    failed,
    now: () => {
      if (!following) return;
      opts.link.wakeup('retry');
      again();
    },
  };
}
