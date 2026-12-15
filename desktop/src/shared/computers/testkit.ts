// What the tests of this folder share: a clock whose timers run when told,
// and a computer to reach.
import { createHash, createHmac } from 'node:crypto';
import type { HelloDeps } from './hello.ts';
import type { Route, SavedComputer } from './model.ts';

export function fakeClock() {
  let now = 0;
  let next = 0;
  const timers = new Map<number, { at: number; fn: () => void }>();
  const flush = async () => {
    for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r));
  };
  return {
    now: () => now,
    setTimer: (fn: () => void, ms: number) => {
      const id = ++next;
      timers.set(id, { at: now + ms, fn });
      return id;
    },
    clearTimer: (t: unknown) => {
      timers.delete(t as number);
    },
    pending: () => [...timers.values()].map((t) => t.at - now).sort((a, b) => a - b),
    flush,
    // advance moves the clock on by ms, running every timer due on the way.
    async advance(ms: number) {
      const end = now + ms;
      await flush();
      for (;;) {
        const due = [...timers.entries()].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        now = due[1].at;
        due[1].fn();
        await flush();
      }
      now = end;
      await flush();
    },
  };
}

export const route = (url: string, kind: Route['kind'], learned = false): Route => ({ url, kind, learned, credential: 'phone:p1' });

export const computer = (routes: Route[], id = 'comp-1'): SavedComputer => ({
  key: 'k1',
  id,
  name: 'studio',
  routes,
  credentials: { 'phone:p1': { token: 'tok', phone: 'p1' } },
  added: 1,
});

export const nodeCrypto: Pick<HelloDeps, 'sha256Hex' | 'hmacSha256Hex'> = {
  sha256Hex: (s) => createHash('sha256').update(s).digest('hex'),
  hmacSha256Hex: (k, m) => createHmac('sha256', k).update(m).digest('hex'),
};
