// Route sets: what order they are tried in, and keeping the learned ones in
// step with what the computer reports.
import { routeKinds, type Route, type RouteKind, type SavedComputer } from './model.ts';

// origin is raw's scheme, host and port, or null when it isn't an http(s)
// address.
export function origin(raw: string): string | null {
  try {
    const u = new URL(raw.trim());
    if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.host || u.username || u.password) return null;
    return u.origin;
  } catch {
    return null;
  }
}

const isKind = (k: string): k is RouteKind => (routeKinds as readonly string[]).includes(k);

// kindOf guesses the kind of a route the user gave, such as the address in a
// pairing QR code: Connect's relay names computers ab-<id>.useagentbox.dev,
// a tunnel is https, and the daemon serves its own port on the network over
// plain http.
export function kindOf(url: string): RouteKind {
  const u = new URL(url);
  if (/^ab-[^.]+\.useagentbox\.dev$/i.test(u.hostname)) return 'connect';
  return u.protocol === 'https:' ? 'tunnel' : 'lan';
}

// orderRoutes is the order routes are tried in: by kind (LAN, tunnel, Connect,
// hub), and within a kind the ones the user saved first, then as listed.
export function orderRoutes(routes: readonly Route[]): Route[] {
  const rank = (r: Route) => routeKinds.indexOf(r.kind) * 2 + (r.learned ? 1 : 0);
  return routes
    .map((r, i) => ({ r, i }))
    .sort((a, b) => rank(a.r) - rank(b.r) || a.i - b.i)
    .map(({ r }) => r);
}

// encrypted says traffic to url can't be read on the way: https, or an
// address in a tailnet (WireGuard), a MagicDNS name under ts.net or a
// Tailscale address in 100.64.0.0/10.
export function encrypted(url: string): boolean {
  const u = new URL(url);
  if (u.protocol === 'https:') return true;
  const host = u.hostname.toLowerCase();
  if (host.endsWith('.ts.net')) return true;
  const ip = /^100\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(host);
  return !!ip && Number(ip[1]) >= 64 && Number(ip[1]) <= 127;
}

// sentInTheClear says a credential may go over plain http: only when the
// user paired over plain http with it themselves (a QR code on the local
// network). A credential that only ever went over https (AgentBox Connect,
// a tunnel, a hub) isn't sent to a plain-http address the computer reported
// (its LAN addresses): anyone on that Wi-Fi could read it there and use it
// through the tunnel, so such a route isn't as safe as the one it came from,
// and the client stays on that one.
export function sentInTheClear(c: SavedComputer, credential: string): boolean {
  return c.routes.some((r) => r.credential === credential && !r.learned && !encrypted(r.url));
}

// usableRoutes are the routes a client may connect over, in order: those
// whose credential it has, and may send there.
export const usableRoutes = (c: SavedComputer): Route[] =>
  orderRoutes(c.routes.filter((r) => c.credentials[r.credential] && (encrypted(r.url) || sentInTheClear(c, r.credential))));

// Reported is a route as the computer reports it (api.ComputerRoute).
export interface Reported {
  kind: string;
  url: string;
}

// applyReported keeps c's learned routes in step with the routes the
// computer reported over the route at `over`: each new one is learned with
// the credential `over` uses, and a learned one no longer reported is
// dropped. Routes the user saved are left as they are, and a reported route
// the user saved already isn't learned again. Answers c itself when nothing
// changed.
export function applyReported(c: SavedComputer, reported: readonly Reported[], over: string): SavedComputer {
  const via = c.routes.find((r) => r.url === over);
  if (!via) return c;
  const now = new Map<string, RouteKind>();
  for (const r of reported) {
    const url = origin(r.url);
    if (url && isKind(r.kind) && !now.has(url)) now.set(url, r.kind);
  }
  // Learned with another credential (another pairing of the same computer)
  // is still learned: the report says only that the address is the
  // computer's, not which credential reached it.
  const kept = c.routes.filter((r) => !r.learned || now.has(r.url));
  const have = new Set(kept.map((r) => r.url));
  const added: Route[] = [];
  for (const [url, kind] of now) {
    if (!have.has(url)) added.push({ url, kind, learned: true, credential: via.credential });
  }
  // A learned route whose kind the computer now reports differently (a
  // tunnel's address given to the LAN, unlikely) takes the new kind.
  let changed = kept.length !== c.routes.length || added.length > 0;
  const routes = kept.map((r) => {
    const kind = now.get(r.url);
    if (r.learned && kind && kind !== r.kind) {
      changed = true;
      return { ...r, kind };
    }
    return r;
  });
  return changed ? { ...c, routes: [...routes, ...added] } : c;
}

// routeHost is the host and port a detail line names a route by, after its
// kind ("Local network · 192.168.1.20:7780"), which the client translates.
export const routeHost = (r: Route) => new URL(r.url).host;
