// When a request whose connection died before any answer is sent again. Two
// connections die so. One the pool kept, which the far end (the daemon, or the
// forward in front of it) closed while it sat idle. And a new one that the VM
// had no room for: its queue is short, and the forward, which has already
// accepted the app's end, can only close it. Only reads are repeated: a write
// may have reached the daemon before the socket died.

// How long each try waits, after the first: a queue is full for milliseconds.
const waits = [25, 100, 300];

// resendAfter is how long to wait before sending a request again, its tries
// so far having failed with err last, or undefined to give up on it. answered
// is whether the daemon answered something moments ago: a new connection that
// dies when it hasn't is a VM that's off or paused, not one with a full queue.
export function resendAfter(method: string, err: unknown, reusedSocket: boolean, tries: number, answered: boolean): number | undefined {
  if (method !== 'GET' && method !== 'HEAD') return undefined;
  const code = (err as NodeJS.ErrnoException | undefined)?.code;
  if (code !== 'ECONNRESET' && code !== 'EPIPE') return undefined;
  // A pooled socket says nothing of whether a new one would do.
  if (reusedSocket && tries === 1) return 0;
  if (!answered) return undefined;
  const wait = waits[tries - 1];
  // Those refused together don't come back together.
  return wait === undefined ? undefined : wait * (0.5 + Math.random());
}
