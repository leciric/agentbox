// reconnector decides when the web app follows its event stream again from
// scratch (web/bridge.ts), where EventSource's own retries fall short:
//
//   - an answer that isn't the stream, like a tunnel's 502 while the daemon
//     is away, ends EventSource's retries for good (failed): try again a
//     little later each time, up to every 15 seconds;
//   - a phone that slept, or a tunnel that dropped without closing, leaves a
//     stream that looks open and carries nothing: a stream that pings and
//     went silent for longer than silentAfter is replaced (heard keeps it);
//   - a stream asked for over a dead socket, after a sleep, neither opens nor
//     errors: one that hasn't opened after openTimeout is dropped and
//     followed again, waiting longer each time for a link that is only slow;
//   - coming back to the page after a while, the network coming back or
//     changing (Wi-Fi to mobile data), or the browser restoring the page from
//     its cache: the stream may not have survived, however connected it
//     looks, so it is followed again at once rather than at the next try.
//
// It never follows on its own before the first follow: that is up to the
// page (a phone follows only once it is paired).

// NetworkInformation is navigator.connection, where the browser has it (Chrome
// on Android): type is the kind of network, and change also fires when only
// its speed does.
export interface NetworkInformation {
  type?: string;
  addEventListener: (type: 'change', fn: () => void) => void;
}

export interface ReconnectorOptions {
  follow: () => void;
  // unopened says the stream asked for didn't open in time, before it is
  // followed again.
  unopened: () => void;
  connected: () => boolean;
  silentAfter: () => number | undefined;
  // For tests: the clock, the timers, and the page.
  now?: () => number;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (timer: unknown) => void;
  every?: (fn: () => void, ms: number) => void;
  page?: Pick<Document, 'visibilityState' | 'addEventListener'>;
  window?: Pick<Window, 'addEventListener'>;
  network?: NetworkInformation;
}

export interface Reconnector {
  // started says the page asked for the stream: from now on, follow it again
  // when needed, if it doesn't open to begin with.
  started: () => void;
  // opened says the stream is up: the next failure starts the backoff over.
  opened: () => void;
  // heard says the stream carried something, an event or a ping.
  heard: () => void;
  // retrying says the stream failed and EventSource is trying again itself.
  retrying: () => void;
  // failed says EventSource gave up: follow again after the backoff.
  failed: () => void;
  // now follows again at once.
  now: () => void;
}

// A page hidden for longer than this may have lost its stream to the
// phone's sleep without hearing about it.
const awayFor = 15_000;
const maxBackoff = 15_000;
export const openTimeout = 5_000;
const maxOpenTimeout = 30_000;

export function reconnector(opts: ReconnectorOptions): Reconnector {
  const now = opts.now ?? Date.now;
  const setTimer = opts.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer ?? ((timer) => clearTimeout(timer as ReturnType<typeof setTimeout>));
  const every = opts.every ?? ((fn, ms) => void setInterval(fn, ms));
  const page = opts.page ?? (typeof document === 'undefined' ? undefined : document);
  const win = opts.window ?? (typeof window === 'undefined' ? undefined : window);

  let following = false;
  let failures = 0;
  let timer: unknown;
  // The attempt under way, until it opens or fails, and how many in a row did neither.
  let opening: unknown;
  let unopened = 0;
  let lastHeard = now();
  let hiddenAt: number | undefined;
  const network = opts.network ?? (typeof navigator === 'undefined' ? undefined : (navigator as { connection?: NetworkInformation }).connection);
  let kind = network?.type;

  const stopOpening = () => {
    if (opening !== undefined) clearTimer(opening);
    opening = undefined;
  };
  const watchOpening = () => {
    stopOpening();
    opening = setTimer(
      () => {
        opening = undefined;
        unopened++;
        opts.unopened();
        follow();
      },
      Math.min(openTimeout * (unopened + 1), maxOpenTimeout),
    );
  };

  const follow = () => {
    if (!following) return;
    if (timer !== undefined) clearTimer(timer);
    timer = undefined;
    lastHeard = now();
    opts.follow();
  };
  const silent = () => {
    const after = opts.silentAfter();
    return after !== undefined && now() - lastHeard > after;
  };

  every(() => {
    if (following && page?.visibilityState !== 'hidden' && opts.connected() && silent()) follow();
  }, 5_000);
  // moved follows again from the start of every wait: after a sleep, or on
  // another network, whose sockets the old stream's isn't one of even while it
  // still looks connected.
  const moved = () => {
    failures = 0;
    unopened = 0;
    follow();
  };
  page?.addEventListener('visibilitychange', () => {
    if (page.visibilityState === 'hidden') {
      hiddenAt = now();
      return;
    }
    const away = hiddenAt !== undefined && now() - hiddenAt > awayFor;
    hiddenAt = undefined;
    if (away || !opts.connected() || silent()) moved();
  });
  win?.addEventListener('online', moved);
  network?.addEventListener('change', () => {
    const was = kind;
    kind = network.type;
    // With no network there is nothing to follow it over: online says when.
    if (kind !== was && kind !== 'none') moved();
  });
  win?.addEventListener('pageshow', (event) => {
    if ((event as PageTransitionEvent).persisted) follow();
  });

  return {
    started: () => {
      following = true;
      watchOpening();
    },
    opened: () => {
      stopOpening();
      failures = 0;
      unopened = 0;
      lastHeard = now();
    },
    heard: () => {
      lastHeard = now();
    },
    retrying: () => {
      if (following) watchOpening();
    },
    failed: () => {
      if (!following) return;
      stopOpening();
      const delay = Math.min(1000 * 2 ** failures, maxBackoff);
      failures++;
      if (timer !== undefined) clearTimer(timer);
      timer = setTimer(() => {
        timer = undefined;
        follow();
      }, delay);
    },
    now: () => {
      failures = 0;
      unopened = 0;
      follow();
    },
  };
}
