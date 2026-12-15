// Whether the daemon the app asked is running, not running or merely slow,
// and what a start does about it: apart from daemon.ts so it can be tested
// without Electron.

// ApiResponse's shape, as daemon.ts's request answers.
interface Answer {
  status: number;
}

// notListening tells whether a request failed before it reached a daemon, so
// it's safe to start one and send the request again.
export function notListening(err: unknown): boolean {
  const code = (err as NodeJS.ErrnoException | undefined)?.code;
  return code === 'ENOENT' || code === 'ECONNREFUSED';
}

// Probe is what asking a daemon for its version found: it answered ('up'),
// nothing listens on its socket or it refused ('down'), or something there
// took the request and didn't answer it in time ('slow').
export type Probe = 'up' | 'down' | 'slow';

// probeOf tells a failed request apart: only a socket with nothing on it is
// a daemon that isn't running. A timeout, or a connection dropped halfway, is
// a daemon that's there but slow, as one behind a VM short of memory is.
export function probeOf(res: Answer | undefined, err?: unknown): Probe {
  if (res) return res.status === 200 ? 'up' : 'down';
  return notListening(err) ? 'down' : 'slow';
}

// startDecision is what a start does after a probe: nothing when the daemon
// answers; wait for it when it's slow and the app has had it, since `daemon
// start` would only find it running (and say "starting" while it did); start
// it otherwise. Before the app has reached any daemon a slow one is started
// as before: `daemon start` is what boots a VM or a WSL distro that's coming up.
export function startDecision(found: Probe, hadDaemon: boolean): 'done' | 'slow' | 'start' {
  if (found === 'up') return 'done';
  if (found === 'slow' && hadDaemon) return 'slow';
  return 'start';
}
