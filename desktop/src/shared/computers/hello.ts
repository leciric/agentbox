// Preflighting a route: asking who answers there before any credential goes
// to it. GET /lan/hello (internal/daemon/computer.go) answers the computer's
// ID and, for the phone ID the client gives, an HMAC keyed by the hash of
// that phone's token, which only the computer that paired it can make. The
// token itself is sent only to a route that proved itself.
import type { Credential, Route, SavedComputer } from './model.ts';

export type Preflight =
  // ready: the route answered as this computer, which knows this client.
  | { result: 'ready'; id: string; name: string }
  // refused: something answered that isn't this computer, or can't prove it
  // is: it never gets the credential.
  | { result: 'refused'; error: string }
  // unauthorized: the computer answered, and no longer knows this client:
  // unpaired, or signed out. Retrying won't help until something changes.
  | { result: 'unauthorized'; error: string }
  // silent: nothing answered, or not in time.
  | { result: 'silent'; error: string };

export interface HelloDeps {
  fetch: (url: string, init?: { method?: string; headers?: Record<string, string>; signal?: AbortSignal }) => Promise<{
    ok: boolean;
    status: number;
    json: () => Promise<unknown>;
  }>;
  sha256Hex: (text: string) => string | Promise<string>;
  hmacSha256Hex: (key: string, message: string) => string | Promise<string>;
  // nonce is a fresh random string, 16 to 128 characters.
  nonce: () => string;
  timeoutMs?: number;
}

export const helloTimeout = 2_500;

// helloProof is api.HelloProof: what the computer answers for a nonce.
export async function helloProof(deps: Pick<HelloDeps, 'sha256Hex' | 'hmacSha256Hex'>, token: string, id: string, nonce: string): Promise<string> {
  return deps.hmacSha256Hex(await deps.sha256Hex(token), `agentbox-hello\n${id}\n${nonce}`);
}

async function get(deps: HelloDeps, url: string, headers?: Record<string, string>) {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), deps.timeoutMs ?? helloTimeout);
  try {
    const res = await deps.fetch(url, { headers, signal: abort.signal });
    return { status: res.status, ok: res.ok, body: res.ok ? await res.json().catch(() => null) : null };
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

// preflight checks route for computer c.
export async function preflight(deps: HelloDeps, c: SavedComputer, route: Route): Promise<Preflight> {
  const cred: Credential | undefined = c.credentials[route.credential];
  if (!cred) return { result: 'unauthorized', error: 'no credential for this route' };
  const nonce = deps.nonce();
  const res = await get(deps, `${route.url}/lan/hello?phone=${encodeURIComponent(cred.phone)}&nonce=${encodeURIComponent(nonce)}`);
  if (!res) return { result: 'silent', error: 'no answer' };
  if (res.status === 404) return legacy(deps, c, route, cred);
  if (!res.ok) return { result: 'silent', error: `HTTP ${res.status}` };
  const h = res.body as { id?: unknown; name?: unknown; proof?: unknown } | null;
  const id = typeof h?.id === 'string' ? h.id : '';
  if (!id) return { result: 'refused', error: 'not an AgentBox' };
  if (c.id && id !== c.id) return { result: 'refused', error: 'another computer answers there' };
  if (typeof h?.proof !== 'string' || !h.proof) {
    // This computer, or a pairing's own route: it no longer knows us.
    return c.id || !route.learned ? { result: 'unauthorized', error: 'this computer no longer knows this device' } : { result: 'refused', error: 'no proof' };
  }
  if (h.proof !== (await helloProof(deps, cred.token, id, nonce))) return { result: 'refused', error: 'the computer there did not pair this device' };
  return { result: 'ready', id, name: typeof h.name === 'string' ? h.name : '' };
}

// legacy checks a computer too old to say hello: only on a route the user
// saved (the one paired over), with the session it already has there.
async function legacy(deps: HelloDeps, c: SavedComputer, route: Route, cred: Credential): Promise<Preflight> {
  if (route.learned) return { result: 'refused', error: 'the computer there cannot prove who it is' };
  const res = await get(deps, `${route.url}/lan/session`, { Authorization: `Bearer ${cred.token}` });
  if (!res) return { result: 'silent', error: 'no answer' };
  if (res.status === 401) return { result: 'unauthorized', error: 'this computer no longer knows this device' };
  if (!res.ok) return { result: 'silent', error: `HTTP ${res.status}` };
  return { result: 'ready', id: c.id, name: c.name };
}
