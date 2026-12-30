// Signing in to AgentBox Connect (connect/, connect.useagentbox.dev) and
// reaching the account's computers: the pure part, which the tests run without
// React Native. connectSession.ts drives it with the in-app browser and keeps
// what it gets in secure storage.
//
// The phone makes a P-256 key once (its device key), signs in with OAuth's
// authorization code and PKCE, and trades the code for a token bound to that
// key (DPoP, RFC 9449): every call to the service carries the token and a
// fresh proof signed with the key. For each computer on the account it asks
// the service for a one-time credential (bootstrap), which the computer mints
// for this key only, and redeems it with the computer itself for the same
// phone session a QR code pairing gives (connect/README.md, "The client API").
import { p256 } from '@noble/curves/nist.js';
import { sha256 } from '@noble/hashes/sha2.js';

export const defaultService = 'https://connect.useagentbox.dev';
// The app's client_id at the service, which the account page names it by.
export const clientID = 'agentbox-mobile';

const enc = new TextEncoder();

// base64url without padding, as PKCE and JOSE spell it.
export function base64url(bytes: Uint8Array): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
  let out = '';
  let i = 0;
  for (; i + 2 < bytes.length; i += 3) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8) | bytes[i + 2];
    out += alphabet[(n >> 18) & 63] + alphabet[(n >> 12) & 63] + alphabet[(n >> 6) & 63] + alphabet[n & 63];
  }
  if (i < bytes.length) {
    const n = (bytes[i] << 16) | ((bytes[i + 1] ?? 0) << 8);
    out += alphabet[(n >> 18) & 63] + alphabet[(n >> 12) & 63];
    if (i + 1 < bytes.length) out += alphabet[(n >> 6) & 63];
  }
  return out;
}

export function fromBase64url(s: string): Uint8Array {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
  const out: number[] = [];
  let bits = 0;
  let acc = 0;
  for (const c of s) {
    const v = alphabet.indexOf(c);
    if (v < 0) throw new Error('not base64url');
    acc = (acc << 6) | v;
    bits += 6;
    if (bits >= 8) {
      bits -= 8;
      out.push((acc >> bits) & 255);
    }
  }
  return new Uint8Array(out);
}

// pkceChallenge is S256's code_challenge of a verifier.
export const pkceChallenge = (verifier: string) => base64url(sha256(enc.encode(verifier)));

// DeviceKey is the phone's P-256 key, as kept in secure storage: d is the
// private scalar, x and y the public point, all base64url.
export interface DeviceKey {
  d: string;
  x: string;
  y: string;
}

// newDeviceKey makes a key from 32+ random bytes the caller gets from the
// platform's random source (expo-crypto), so this file needs none.
export function newDeviceKey(random: Uint8Array): DeviceKey {
  const d = p256.utils.randomSecretKey(random);
  const pub = p256.getPublicKey(d, false);
  return { d: base64url(d), x: base64url(pub.slice(1, 33)), y: base64url(pub.slice(33, 65)) };
}

export const publicJWK = (k: DeviceKey) => ({ kty: 'EC', crv: 'P-256', x: k.x, y: k.y });

// thumbprint is RFC 7638's thumbprint of the key, which the service and the
// computers know this device by (jkt).
export const thumbprint = (k: DeviceKey) => base64url(sha256(enc.encode(`{"crv":"P-256","kty":"EC","x":"${k.x}","y":"${k.y}"}`)));

export interface ProofOptions {
  method: string;
  url: string;
  // The access token the proof goes with; none when redeeming or signing in.
  token?: string;
  jti: string;
  now?: number;
}

// dpopProof is a DPoP proof for one request: ES256 over the header carrying
// the public key and the claims htm, htu (the address without its query), iat,
// jti and, with a token, ath.
export function dpopProof(k: DeviceKey, o: ProofOptions): string {
  const u = new URL(o.url);
  const header = { typ: 'dpop+jwt', alg: 'ES256', jwk: publicJWK(k) };
  const claims: Record<string, unknown> = {
    htm: o.method.toUpperCase(),
    htu: `${u.protocol}//${u.host}${u.pathname}`,
    iat: Math.floor((o.now ?? Date.now()) / 1000),
    jti: o.jti,
  };
  if (o.token !== undefined) claims.ath = base64url(sha256(enc.encode(o.token)));
  const input = `${base64url(enc.encode(JSON.stringify(header)))}.${base64url(enc.encode(JSON.stringify(claims)))}`;
  const sig = p256.sign(enc.encode(input), fromBase64url(k.d));
  return `${input}.${base64url(sig)}`;
}

// normalizeService reads a service's address: https:// when no scheme is
// given, without a trailing slash or a query. Its path stays: a hub serves
// Connect under its own address's /connect. null when it isn't one.
export function normalizeService(raw: string): string | null {
  let text = raw.trim();
  if (!text) return null;
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(text)) text = `https://${text}`;
  try {
    const url = new URL(text);
    if ((url.protocol !== 'https:' && url.protocol !== 'http:') || !url.hostname) return null;
    return url.origin + url.pathname.replace(/\/+$/, '');
  } catch {
    return null;
  }
}

export interface Authorize {
  redirect: string;
  state: string;
  challenge: string;
  deviceName: string;
}

// authorizeURL is the service's sign-in page the in-app browser opens.
export function authorizeURL(service: string, a: Authorize): string {
  const q = new URLSearchParams({
    response_type: 'code',
    client_id: clientID,
    redirect_uri: a.redirect,
    code_challenge: a.challenge,
    code_challenge_method: 'S256',
    state: a.state,
    device_name: a.deviceName,
  });
  return `${service}/oauth/authorize?${q.toString()}`;
}

// deletionPage is the service's page where its accounts are deleted, as the
// service itself says; undefined from one that has none (an older one, a hub).
export async function deletionPage(service: string, fetchFn: typeof fetch = fetch): Promise<string | undefined> {
  const res = await fetchFn(`${service}/.well-known/agentbox-connect`);
  if (!res.ok) throw await errorOf(res);
  const page = ((await res.json()) as { account_deletion_endpoint?: unknown }).account_deletion_endpoint;
  return typeof page === 'string' && page.startsWith(`${service}/`) ? page : undefined;
}

// deletionURL is that page for the account this phone is on, coming back here.
export const deletionURL = (page: string, o: { account: string; redirect: string; state: string }) => `${page}?${new URLSearchParams(o).toString()}`;

// saysDeleted reads where the page sent the browser back to.
export function saysDeleted(raw: string, state: string): boolean {
  const q = new URLSearchParams(raw.split('?')[1]?.split('#')[0] ?? '');
  return q.get('deleted') === '1' && q.get('state') === state;
}

export type Redirect = { code: string } | { error: string };

// parseRedirect reads where the service sent the browser back to: the code,
// or why not. A redirect for another sign-in (its state differs) is refused.
export function parseRedirect(raw: string, state: string): Redirect {
  const q = raw.indexOf('?');
  const params = new URLSearchParams(q < 0 ? '' : raw.slice(q + 1).split('#')[0]);
  if (params.get('state') !== state) return { error: 'state' };
  const error = params.get('error');
  if (error) return { error };
  const code = params.get('code');
  return code ? { code } : { error: 'no code' };
}

export interface Account {
  id: string;
  email: string;
  name?: string;
  avatarUrl?: string;
}

export interface Machine {
  id: string;
  name: string;
  hostname: string;
  url: string;
  version?: string;
  createdAt?: number;
  lastSeenAt?: number | null;
}

export interface Bootstrap {
  machine: Machine;
  credential: string;
  expiresAt: number;
  redeemUrl: string;
  approvalRequired?: boolean;
  approvalCode?: string;
}

// sortMachines orders the account's computers: the most recently seen first,
// then by name.
export function sortMachines(list: Machine[]): Machine[] {
  return [...list].sort((a, b) => (b.lastSeenAt ?? 0) - (a.lastSeenAt ?? 0) || a.name.localeCompare(b.name));
}

// ConnectError is the service's or a computer's refusal, with what it said:
// {error, message} from the service, {error} from a computer, and in
// retryAfter the seconds its Retry-After asks to wait (0 without one).
export class ConnectError extends Error {
  readonly status: number;
  readonly code: string;
  readonly body: Record<string, unknown>;
  readonly retryAfter: number;
  constructor(status: number, code: string, message: string, body: Record<string, unknown> = {}, retryAfter = 0) {
    super(message);
    this.status = status;
    this.code = code;
    this.body = body;
    this.retryAfter = retryAfter;
  }
}

// waiting says the refresh should leave a computer alone for now: its code
// is waiting for approval, or it asked this phone to wait (a 429 for too
// many wrong credentials, with Retry-After) and retryAt (ms) hasn't come:
// asking again every refresh would only mint credentials it refuses.
export function waiting(s: { state: string; retryAt?: number } | undefined, now = Date.now()): boolean {
  return s?.state === 'approval' || (s?.state === 'error' && (s.retryAt ?? 0) > now);
}

export async function errorOf(res: Response): Promise<ConnectError> {
  const text = await res.text().catch(() => '');
  let body: Record<string, unknown> = {};
  try {
    body = JSON.parse(text) as Record<string, unknown>;
  } catch {
    // not JSON
  }
  const code = typeof body.error === 'string' ? body.error : `HTTP ${res.status}`;
  const message = typeof body.message === 'string' ? body.message : typeof body.error === 'string' ? body.error : text.trim() || `HTTP ${res.status}`;
  const wait = Number(res.headers.get('Retry-After'));
  return new ConnectError(res.status, code, message, body, Number.isFinite(wait) && wait > 0 ? wait : 0);
}

// Client talks to the service as one signed-in device. random gives the
// proofs their jti; fetch is the platform's.
export class Client {
  readonly service: string;
  readonly key: DeviceKey;
  readonly token: string;
  private readonly random: () => string;
  private readonly fetchFn: typeof fetch;
  constructor(service: string, key: DeviceKey, token: string, random: () => string, fetchFn: typeof fetch = (i, init) => fetch(i, init)) {
    this.service = service;
    this.key = key;
    this.token = token;
    this.random = random;
    this.fetchFn = fetchFn;
  }

  private async call<T>(method: string, path: string): Promise<T> {
    const url = `${this.service}${path}`;
    const res = await this.fetchFn(url, {
      method,
      headers: { Authorization: `DPoP ${this.token}`, DPoP: dpopProof(this.key, { method, url, token: this.token, jti: this.random() }) },
    });
    if (!res.ok) throw await errorOf(res);
    return (res.status === 204 ? undefined : await res.json()) as T;
  }

  me = () => this.call<{ account: Account; device: { id: string; name: string } }>('GET', '/v1/me');
  machines = async () => sortMachines((await this.call<{ machines: Machine[] }>('GET', '/v1/machines')).machines);
  bootstrap = (id: string) => this.call<Bootstrap>('POST', `/v1/machines/${encodeURIComponent(id)}/bootstrap`);
  // signOutDevice signs a device out (this one by default): its sessions on
  // every computer end.
  signOutDevice = (id: string) => this.call<void>('DELETE', `/v1/devices/${encodeURIComponent(id)}`);
}

export interface Token {
  access_token: string;
  device: { id: string; name: string };
  account: Account;
}

// exchangeCode trades the sign-in's code for the device's token.
export async function exchangeCode(
  service: string,
  key: DeviceKey,
  o: { code: string; verifier: string; redirect: string; jti: string },
  fetchFn: typeof fetch = fetch,
): Promise<Token> {
  const url = `${service}/oauth/token`;
  const res = await fetchFn(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', DPoP: dpopProof(key, { method: 'POST', url, jti: o.jti }) },
    body: JSON.stringify({ grant_type: 'authorization_code', code: o.code, code_verifier: o.verifier, redirect_uri: o.redirect, client_id: clientID }),
  });
  if (!res.ok) throw await errorOf(res);
  return (await res.json()) as Token;
}

export interface Redeemed {
  phone: { id: string; name: string; scopes?: string[] } & Record<string, unknown>;
  token: string;
}

// redeem spends a credential with the computer itself. A 403 with
// approvalRequired comes back as a ConnectError whose body says so.
export async function redeem(key: DeviceKey, redeemUrl: string, credential: string, jti: string, fetchFn: typeof fetch = fetch): Promise<Redeemed> {
  const res = await fetchFn(redeemUrl, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', DPoP: dpopProof(key, { method: 'POST', url: redeemUrl, jti }) },
    body: JSON.stringify({ credential, bearer: true }),
  });
  if (!res.ok) throw await errorOf(res);
  const out = (await res.json()) as Redeemed;
  if (!out.token) throw new ConnectError(res.status, 'no_token', 'that computer gave no token: update AgentBox on it');
  return out;
}

// originOf is the address the phone reaches a computer at: what it would
// otherwise have paired with. On Connect it is the computer's own hostname;
// on a hub, a path under the hub's address, which the redeem URL is under too.
export function originOf(redeemUrl: string): string {
  const u = new URL(redeemUrl);
  return u.origin + u.pathname.replace(/\/connect\/redeem$/, '').replace(/\/+$/, '');
}

// discoverService finds the Connect service at what someone typed: a hub
// answers its service (the hub's address followed by /connect) at
// /.well-known/agentbox-connect, at its root as at the service's. An address
// that doesn't answer so is taken as the service itself. Only a service under
// what was typed is taken, so an answer can't send the sign-in elsewhere.
export async function discoverService(typed: string, fetchFn: typeof fetch = fetch): Promise<string> {
  try {
    const res = await fetchFn(`${typed}/.well-known/agentbox-connect`);
    if (!res.ok) return typed;
    const wk = (await res.json()) as { service?: string; issuer?: string };
    const found = normalizeService(wk.service ?? wk.issuer ?? '');
    return found && found.startsWith(typed) ? found : typed;
  } catch {
    return typed;
  }
}
