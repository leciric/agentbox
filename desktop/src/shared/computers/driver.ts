// One attempt to reach a computer: every usable route is preflighted at once,
// and the attempt takes the first in order that is ready. An earlier route
// still silent may hold the attempt for a short head start only, so a phone
// that left the house doesn't wait the whole check for the LAN before it uses
// the tunnel (T3 Code's connection/driver.ts, connectOverRoutes).
import type { Preflight } from './hello.ts';
import type { Route } from './model.ts';

export interface RouteResult {
  route: Route;
  preflight: Preflight;
}

export interface Attempt {
  // route is the route connected over, and ready its preflight; both absent
  // when no route was ready.
  route?: Route;
  ready?: Extract<Preflight, { result: 'ready' }>;
  // results are the preflights that finished, in the routes' order.
  results: RouteResult[];
}

export const headStart = 500;

export function connectOverRoutes(
  routes: readonly Route[],
  check: (route: Route) => Promise<Preflight>,
  opts: { headStart?: number; setTimer?: (fn: () => void, ms: number) => unknown; clearTimer?: (t: unknown) => void } = {},
): Promise<Attempt> {
  const setTimer = opts.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>));
  const settled: (Preflight | undefined)[] = routes.map(() => undefined);
  if (routes.length === 0) return Promise.resolve({ results: [] });
  return new Promise((resolve) => {
    let waited = false;
    let done = false;
    const timer = setTimer(() => {
      waited = true;
      decide();
    }, opts.headStart ?? headStart);
    const results = () => routes.flatMap((route, i) => (settled[i] ? [{ route, preflight: settled[i] }] : []));
    const finish = (a: Attempt) => {
      done = true;
      clearTimer(timer);
      resolve(a);
    };
    function decide() {
      if (done) return;
      const anyReady = settled.some((p) => p?.result === 'ready');
      for (let i = 0; i < routes.length; i++) {
        const p = settled[i];
        if (p?.result === 'ready') return finish({ route: routes[i], ready: p, results: results() });
        // Still checking: it holds the attempt until the head start is over
        // and a later route is ready.
        if (!p && !(waited && anyReady)) return;
      }
      if (settled.every((p) => p)) finish({ results: results() });
    }
    routes.forEach((route, i) => {
      check(route)
        .catch((err: unknown): Preflight => ({ result: 'silent', error: err instanceof Error ? err.message : String(err) }))
        .then((p) => {
          settled[i] = p;
          decide();
        });
    });
  });
}
