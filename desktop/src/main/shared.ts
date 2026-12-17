// shared makes a call every window may poll answer them all at once: calls
// while one is on its way, or within ms of its answer, get that answer, so
// two windows polling the VM's status run `agentbox vm status` once, not
// twice (windows.ts). Calls with other arguments are their own.
export function shared<A extends unknown[], R>(fn: (...args: A) => Promise<R>, ms = 1_000): (...args: A) => Promise<R> {
  const calls = new Map<string, { at: number; answer: Promise<R> }>();
  return (...args: A) => {
    const key = JSON.stringify(args);
    const known = calls.get(key);
    if (known && Date.now() - known.at < ms) return known.answer;
    const entry = { at: Infinity, answer: fn(...args) };
    calls.set(key, entry);
    entry.answer.then(
      () => (entry.at = Date.now()),
      () => calls.get(key) === entry && calls.delete(key),
    );
    return entry.answer;
  };
}
