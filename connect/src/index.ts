// AgentBox Connect: sign in to an AgentBox account, and reach your computers
// running AgentBox from your phone and your other computers, with no hub of
// your own. Modelled on T3 Connect, without Clerk.
//
// The service is a trusted broker, never in the data path:
//
//  - A machine links with `agentbox connect` (a device-code flow guarded by
//    PKCE). The service makes it a Cloudflare Tunnel and a DNS record,
//    ab-<id>.<MACHINE_DOMAIN>, and hands the daemon the tunnel's token. From
//    then on phones and computers talk to the machine over that hostname.
//  - A device (the phone app, another desktop) signs in by OAuth with PKCE
//    and gets a DPoP-bound token: useless without the device's own key.
//  - To reach a machine, the device asks here for a bootstrap credential.
//    The service asks the machine, over its tunnel, with a signed and
//    replay-guarded relay request naming the account and the device's key;
//    the machine answers with a signed one-time credential bound to that
//    key. The device redeems it with the machine directly, proving the key,
//    for an ordinary paired session. The service never sees that session.
//  - A hub its owner registered on an account is an entry of its own (hubs),
//    called at its own URL (hubs.ts). A computer of the account gets a
//    credential for it the same way, and redeems it with the hub for a pool
//    token of its own, which the service never sees either.
//
// The client API is described in connect/README.md.

import {
  CLOCK_SKEW,
  RELAY_TTL,
  TYP_HUB_AUTH,
  TYP_MACHINE_AUTH,
  TYP_RELAY,
  TYP_REPLY,
  fromB64url,
  parseJWS,
  pkceS256,
  randomId,
  randomToken,
  sha256,
  signEd25519,
  signingKey,
  timingSafeEqual,
  userCode,
  verifyDPoP,
  verifyEd25519,
} from './crypto';
import { createTunnel, tunnelToken } from './cloudflare';
import { DELETE_FRESH, deleteAccountRows, queueTeardown, retryTeardowns, teardown } from './deletion';
import type { Env } from './env';
import { HUB_APPROVE, HUB_INFO, HUB_REDEEM, HUB_RELAY, HubOffline, HubURLError, hubFetch, hubURL, type HubAnswer } from './hubs';
import { deletePage, deletedPage, errorPage, esc, form, noAccountPage, page, signInPage, when, type DeletePage } from './pages';
import { PROVIDERS, authorizeURL, exchange, providerEnabled, type Provider, type ProviderUser } from './providers';

type Fetch = typeof fetch;
interface Ctx {
  waitUntil(p: Promise<unknown>): void;
}

const SESSION_COOKIE = '__Host-agentbox-connect';
const OAUTH_COOKIE = '__Host-agentbox-connect-oauth';
const SESSION_TTL = 30 * 24 * 3600;
const LINK_TTL = 15 * 60;
const CODE_TTL = 5 * 60;
const MAX_BODY = 16 * 1024;
const MAX_HUBS = 20;
// The page that deletes an account. Its address is the one given to the app
// stores, and the apps open it: it can't change.
const DELETE_PATH = '/delete-account';

export default {
  fetch(req: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    return handle(req, env, ctx, fetch);
  },
  async scheduled(_c: ScheduledController, env: Env): Promise<void> {
    await cleanup(env.DB, now());
    await retryTeardowns(env, fetch, now());
  },
} satisfies ExportedHandler<Env>;

export function now(): number {
  return Math.floor(Date.now() / 1000);
}

export async function cleanup(db: D1Database, t: number): Promise<void> {
  await db.batch([
    db.prepare('DELETE FROM nonces WHERE expires_at < ?').bind(t),
    db.prepare('DELETE FROM auth_codes WHERE expires_at < ?').bind(t),
    db.prepare('DELETE FROM link_requests WHERE expires_at < ?').bind(t - 3600),
    db.prepare('DELETE FROM web_sessions WHERE expires_at < ?').bind(t),
    db.prepare('DELETE FROM hub_links WHERE expires_at < ?').bind(t),
  ]);
}

class HTTPError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

function json(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', ...headers },
  });
}

export async function handle(req: Request, env: Env, ctx: Ctx, fetcher: Fetch): Promise<Response> {
  const url = new URL(req.url);
  const api = url.pathname.startsWith('/v1/') || url.pathname === '/oauth/token' || url.pathname === '/.well-known/agentbox-connect';
  try {
    if (api && req.method === 'OPTIONS') return cors(new Response(null, { status: 204 }));
    const res = await route(req, url, env, ctx, fetcher);
    return api ? cors(res) : res;
  } catch (err) {
    if (err instanceof HTTPError) {
      if (api) return cors(json({ error: err.code, message: err.message }, err.status));
      return errorPage(err.message, err.status);
    }
    console.error('connect:', err instanceof Error ? err.stack : err);
    const msg = 'Something went wrong on AgentBox Connect: try again in a moment.';
    return api ? cors(json({ error: 'server_error', message: msg }, 500)) : errorPage(msg, 500);
  }
}

// The client API is called by apps, not pages on other sites with the
// user's cookies: it takes no cookie, so any origin may call it (a web build
// of the app included). Every call carries a DPoP-bound token.
function cors(res: Response): Response {
  const h = new Headers(res.headers);
  h.set('Access-Control-Allow-Origin', '*');
  h.set('Access-Control-Allow-Headers', 'Authorization, DPoP, Content-Type');
  h.set('Access-Control-Allow-Methods', 'GET, POST, DELETE, OPTIONS');
  h.set('Access-Control-Max-Age', '600');
  return new Response(res.body, { status: res.status, headers: h });
}

async function route(req: Request, url: URL, env: Env, ctx: Ctx, fetcher: Fetch): Promise<Response> {
  const m = req.method;
  const p = url.pathname;
  let match: RegExpMatchArray | null;

  // Pages.
  if (p === '/' && m === 'GET') return accountPage(req, env);
  if (p === '/login' && m === 'GET') return signInPage(safeNext(url.searchParams.get('next')), enabledProviders(env));
  if ((match = p.match(/^\/auth\/(github|google)$/)) && m === 'GET') return startSignIn(env, match[1] as Provider, url);
  if ((match = p.match(/^\/auth\/(github|google)\/callback$/)) && m === 'GET') return finishSignIn(req, env, fetcher, match[1] as Provider, url);
  if (p === '/logout' && m === 'POST') return logout(req, env);
  if (p === '/link' && m === 'GET') return linkPage(req, env, url);
  if (p === '/link' && m === 'POST') return linkDecide(req, env, fetcher);
  if (p === '/oauth/authorize' && m === 'GET') return authorizePage(req, env, url);
  if (p === '/oauth/authorize' && m === 'POST') return authorizeDecide(req, env);
  if (p === DELETE_PATH && m === 'GET') return deleteAccountPage(req, env, url);
  if (p === DELETE_PATH && m === 'POST') return deleteAccount(req, env, ctx, fetcher);
  if (p === '/oauth/done' && m === 'GET') return codePage(url);
  if ((match = p.match(/^\/machines\/([a-z0-9]+)\/unlink$/)) && m === 'POST') return webUnlink(req, env, ctx, fetcher, match[1]);
  if ((match = p.match(/^\/devices\/([A-Za-z0-9_]+)\/revoke$/)) && m === 'POST') return webRevoke(req, env, ctx, fetcher, match[1]);
  if ((match = p.match(/^\/hubs\/(hub_[a-z0-9]+)\/remove$/)) && m === 'POST') return webRemoveHub(req, env, ctx, fetcher, match[1]);

  // Machines.
  if (p === '/v1/link' && m === 'POST') return linkStart(req, env);
  if (p === '/v1/link/token' && m === 'POST') return linkToken(req, env);
  if (p === '/v1/machine' && m === 'GET') return machineSelf(req, env, false);
  if (p === '/v1/machine/heartbeat' && m === 'POST') return machineSelf(req, env, true);
  if (p === '/v1/machine/tunnel-token' && m === 'GET') return machineTunnelToken(req, env, fetcher);
  if (p === '/v1/machine' && m === 'DELETE') return machineUnlinkSelf(req, env, ctx, fetcher);
  if (p === '/v1/machine/machines' && m === 'GET') return machinePeers(req, env);
  if ((match = p.match(/^\/v1\/machine\/machines\/([a-z0-9]+)\/bootstrap$/)) && m === 'POST') return machineBootstrap(req, env, fetcher, match[1]);
  if (p === '/v1/machine/hubs' && m === 'GET') return machineHubs(req, env);
  if (p === '/v1/machine/hubs' && m === 'POST') return hubLinkStart(req, env, fetcher);
  if ((match = p.match(/^\/v1\/machine\/hubs\/(hub_[a-z0-9]+)$/)) && m === 'DELETE') return machineRemoveHub(req, env, ctx, fetcher, match[1]);
  if ((match = p.match(/^\/v1\/machine\/hubs\/(hub_[a-z0-9]+)\/bootstrap$/)) && m === 'POST') return hubBootstrap(req, env, fetcher, match[1]);

  // Hubs.
  if (p === '/v1/hub/link' && m === 'POST') return hubLinkInfo(req, env);
  if (p === '/v1/hub/link/claim' && m === 'POST') return hubLinkClaim(req, env);
  if (p === '/v1/hub/computers' && m === 'GET') return hubComputers(req, env);
  if (p === '/v1/hub' && m === 'DELETE') return hubRemoveSelf(req, env);

  // Devices (the client API).
  if (p === '/oauth/token' && m === 'POST') return token(req, env);
  if (p === '/.well-known/agentbox-connect' && m === 'GET') return discovery(env);
  if (p === '/v1/me' && m === 'GET') return me(req, env);
  if (p === '/v1/machines' && m === 'GET') return listMachines(req, env);
  if ((match = p.match(/^\/v1\/machines\/([a-z0-9]+)\/bootstrap$/)) && m === 'POST') return bootstrap(req, env, fetcher, match[1]);
  if ((match = p.match(/^\/v1\/machines\/([a-z0-9]+)$/)) && m === 'DELETE') return deviceUnlink(req, env, ctx, fetcher, match[1]);
  if (p === '/v1/devices' && m === 'GET') return listDevices(req, env);
  if ((match = p.match(/^\/v1\/devices\/([A-Za-z0-9_]+)$/)) && m === 'DELETE') return deviceRevoke(req, env, ctx, fetcher, match[1]);

  throw new HTTPError(404, 'not_found', 'There is nothing here.');
}

// ---------------------------------------------------------------- accounts

interface Account {
  id: string;
  email: string;
  name: string;
  avatar_url: string;
}

function enabledProviders(env: Env): { id: string; label: string }[] {
  return PROVIDERS.filter((p) => providerEnabled(env, p)).map((p) => ({ id: p, label: p === 'github' ? 'GitHub' : 'Google' }));
}

export function emailAllowed(env: Env, email: string): boolean {
  const list = (env.ALLOWED_EMAILS ?? '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
  if (list.length === 0) return true;
  return list.some((a) => (a.startsWith('@') ? email.endsWith(a) : email === a));
}

// accountFor is the account a sign-in belongs to: the one this provider
// identity already leads to, else the one with its verified email address
// (so GitHub and Google under one address share an account), else a new one.
export async function accountFor(db: D1Database, u: ProviderUser): Promise<Account> {
  const t = now();
  const known = await accountByIdentity(db, u);
  if (known) {
    await db.prepare('UPDATE identities SET login = ? WHERE provider = ? AND subject = ?').bind(u.login, u.provider, u.subject).run();
    return known;
  }
  let acct = await accountByEmail(db, u.email);
  if (!acct) {
    acct = { id: `acct_${randomId(16)}`, email: u.email, name: u.name, avatar_url: u.avatarUrl };
    await db
      .prepare('INSERT INTO accounts (id, email, name, avatar_url, created_at) VALUES (?, ?, ?, ?, ?)')
      .bind(acct.id, acct.email, acct.name, acct.avatar_url, t)
      .run();
  }
  await db
    .prepare('INSERT INTO identities (provider, subject, account_id, login, created_at) VALUES (?, ?, ?, ?, ?)')
    .bind(u.provider, u.subject, acct.id, u.login, t)
    .run();
  return acct;
}

const accountByIdentity = (db: D1Database, u: ProviderUser) =>
  db
    .prepare('SELECT a.id, a.email, a.name, a.avatar_url FROM identities i JOIN accounts a ON a.id = i.account_id WHERE i.provider = ? AND i.subject = ?')
    .bind(u.provider, u.subject)
    .first<Account>();

const accountByEmail = (db: D1Database, email: string) => db.prepare('SELECT id, email, name, avatar_url FROM accounts WHERE email = ?').bind(email).first<Account>();

// ---------------------------------------------------------------- web sign-in

function cookie(req: Request, name: string): string {
  for (const part of (req.headers.get('Cookie') ?? '').split(';')) {
    const [k, ...v] = part.trim().split('=');
    if (k === name) return v.join('=');
  }
  return '';
}

function setCookie(name: string, value: string, maxAge: number): string {
  return `${name}=${value}; Path=/; Max-Age=${maxAge}; HttpOnly; Secure; SameSite=Lax`;
}

// safeNext keeps a redirect after sign-in on this site.
function safeNext(next: string | null): string {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return '/';
  return next;
}

// webAccount is who the browser is signed in as, and since when.
async function webAccount(req: Request, env: Env): Promise<(Account & { signed_in_at: number }) | null> {
  const tok = cookie(req, SESSION_COOKIE);
  if (!tok) return null;
  return env.DB.prepare(
    'SELECT a.id, a.email, a.name, a.avatar_url, s.created_at AS signed_in_at FROM web_sessions s JOIN accounts a ON a.id = s.account_id WHERE s.token_hash = ? AND s.expires_at > ?',
  )
    .bind(await sha256(tok), now())
    .first<Account & { signed_in_at: number }>();
}

// sameSite refuses a form posted from anywhere but this site's own pages:
// SameSite=Lax already keeps the cookie off such a POST, this also keeps a
// page from submitting with no cookie at all.
function sameSite(req: Request, env: Env): void {
  const origin = req.headers.get('Origin');
  const site = req.headers.get('Sec-Fetch-Site');
  if (origin ? origin === new URL(env.PUBLIC_URL).origin : site === 'same-origin') return;
  throw new HTTPError(403, 'forbidden', 'This request came from another site.');
}

function toLogin(next: string): Response {
  return new Response(null, { status: 303, headers: { Location: `/login?next=${encodeURIComponent(next)}` } });
}

// isDeletion says a sign-in is for deleting the account.
const isDeletion = (next: string) => next.split('?')[0] === DELETE_PATH;

async function startSignIn(env: Env, provider: Provider, url: URL): Promise<Response> {
  if (!providerEnabled(env, provider)) throw new HTTPError(404, 'not_found', `Signing in with ${provider} isn't set up here.`);
  const state = randomToken(24);
  const verifier = randomToken(32);
  const next = safeNext(url.searchParams.get('next'));
  const value = [state, verifier, btoa(next).replace(/=+$/, '')].join('.');
  return new Response(null, {
    status: 303,
    headers: { Location: authorizeURL(env, provider, state, await pkceS256(verifier), isDeletion(next)), 'Set-Cookie': setCookie(OAUTH_COOKIE, value, 600) },
  });
}

async function finishSignIn(req: Request, env: Env, fetcher: Fetch, provider: Provider, url: URL): Promise<Response> {
  const [state, verifier, nextB64] = cookie(req, OAUTH_COOKIE).split('.');
  const code = url.searchParams.get('code');
  if (!state || !verifier || !code || !timingSafeEqual(state, url.searchParams.get('state') ?? '')) {
    return signInPage('/', enabledProviders(env), 'The sign-in took too long or was started elsewhere: try again.');
  }
  let next = '/';
  try {
    next = safeNext(atob(nextB64 ?? ''));
  } catch {}
  let user: ProviderUser;
  try {
    user = await exchange(env, fetcher, provider, code, verifier);
  } catch (err) {
    return signInPage(next, enabledProviders(env), err instanceof Error ? err.message : String(err));
  }
  if (!emailAllowed(env, user.email)) {
    return signInPage(next, enabledProviders(env), `${user.email} can't use this AgentBox Connect.`);
  }
  // Signing in to delete an account never makes one.
  const acct = isDeletion(next) ? ((await accountByIdentity(env.DB, user)) ?? (await accountByEmail(env.DB, user.email))) : await accountFor(env.DB, user);
  if (!acct) return noAccountPage(user.email);
  const tok = randomToken(32);
  const t = now();
  await env.DB.prepare('INSERT INTO web_sessions (token_hash, account_id, created_at, expires_at) VALUES (?, ?, ?, ?)')
    .bind(await sha256(tok), acct.id, t, t + SESSION_TTL)
    .run();
  const h = new Headers({ Location: next });
  h.append('Set-Cookie', setCookie(SESSION_COOKIE, tok, SESSION_TTL));
  h.append('Set-Cookie', setCookie(OAUTH_COOKIE, '', 0));
  return new Response(null, { status: 303, headers: h });
}

async function logout(req: Request, env: Env): Promise<Response> {
  sameSite(req, env);
  const tok = cookie(req, SESSION_COOKIE);
  if (tok) await env.DB.prepare('DELETE FROM web_sessions WHERE token_hash = ?').bind(await sha256(tok)).run();
  return new Response(null, { status: 303, headers: { Location: '/', 'Set-Cookie': setCookie(SESSION_COOKIE, '', 0) } });
}

// ---------------------------------------------------------------- pages

interface MachineRow {
  id: string;
  account_id: string;
  name: string;
  public_key: string;
  hostname: string;
  tunnel_id: string;
  dns_record_id: string;
  version: string;
  created_at: number;
  last_seen_at: number;
  client_jkt: string;
}

interface DeviceRow {
  id: string;
  account_id: string;
  name: string;
  jkt: string;
  created_at: number;
  last_used_at: number;
}

async function accountPage(req: Request, env: Env): Promise<Response> {
  const acct = await webAccount(req, env);
  if (!acct) return signInPage('/', enabledProviders(env));
  const machines = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ? ORDER BY created_at').bind(acct.id).all<MachineRow>()).results;
  const devices = (await env.DB.prepare('SELECT * FROM devices WHERE account_id = ? ORDER BY created_at').bind(acct.id).all<DeviceRow>()).results;
  const hubs = await hubsOf(env, acct.id);
  const hlist = hubs.length
    ? hubs
        .map(
          (h) => `<li><div class="grow"><strong>${esc(h.name)}</strong><br><span class="muted">${esc(h.url)} · added ${when(h.created_at)}</span></div>
${form(`/hubs/${h.id}/remove`, {}, 'Remove', 'danger')}</li>`,
        )
        .join('')
    : '<li class="muted">None yet. On a computer signed in to this account, run <code>agentbox connect hub add https://hub.example.com</code> or add it in Settings → Places.</li>';
  const mlist = machines.length
    ? machines
        .map(
          (x) => `<li><div class="grow"><strong>${esc(x.name)}</strong><br><span class="muted">${esc(x.hostname)} · last seen ${when(x.last_seen_at)}</span></div>
${form(`/machines/${x.id}/unlink`, {}, 'Unlink', 'danger')}</li>`,
        )
        .join('')
    : '<li class="muted">None yet. On a computer running AgentBox, run <code>agentbox connect</code> or sign in from Settings → Connect.</li>';
  const dlist = devices.length
    ? devices
        .map(
          (d) => `<li><div class="grow"><strong>${esc(d.name)}</strong><br><span class="muted">signed in ${when(d.created_at)} · last used ${when(d.last_used_at)}</span></div>
${form(`/devices/${d.id}/revoke`, {}, 'Sign out', 'danger')}</li>`,
        )
        .join('')
    : '<li class="muted">None yet. Sign in to AgentBox Connect in the AgentBox app on your phone.</li>';
  return page(
    'Your account',
    `<div class="row"><div class="grow"><h1>${esc(acct.name || acct.email)}</h1><p class="muted">${esc(acct.email)}</p></div>${form('/logout', {}, 'Sign out')}</div>
<h2>Computers</h2><div class="card"><ul class="list">${mlist}</ul></div>
<h2>Hubs</h2><div class="card"><ul class="list">${hlist}</ul></div>
<h2>Phones and other devices</h2><div class="card"><ul class="list">${dlist}</ul></div>
<h2>Delete account</h2><div class="card"><p>Delete this account and everything AgentBox Connect keeps of it.</p><div class="row"><a class="btn danger" href="${DELETE_PATH}">Delete account…</a></div></div>`,
  );
}

async function linkPage(req: Request, env: Env, url: URL): Promise<Response> {
  const acct = await webAccount(req, env);
  const code = (url.searchParams.get('code') ?? '').trim().toUpperCase();
  if (!acct) return toLogin(`/link${code ? `?code=${encodeURIComponent(code)}` : ''}`);
  if (!code) {
    return page(
      'Link a computer',
      `<h1>Link a computer</h1><p class="muted">Type the code <code>agentbox connect</code> shows on the computer.</p>
<form method="get" action="/link" class="card row"><input name="code" placeholder="ABCD-EFGH" maxlength="9" autocomplete="off" required><button class="primary">Continue</button></form>`,
    );
  }
  const lr = await pendingLink(env, code);
  return page(
    'Link a computer',
    `<h1>Link ${esc(lr.name)} to your account?</h1>
<p class="muted">Signed in as ${esc(acct.email)}.</p>
<div class="card"><p>Check that this is the code on that computer's screen:</p><div class="code">${esc(lr.user_code)}</div>
<p class="warn">Only approve a code you see on your own computer. Whoever runs that computer will be able to reach what you sign in to with this account, and place agents on the hubs added to it.</p>
<div class="row">${form('/link', { code: lr.user_code, action: 'approve' }, 'Link this computer', 'primary')}${form('/link', { code: lr.user_code, action: 'deny' }, 'Deny')}</div></div>`,
  );
}

interface LinkRow {
  id: string;
  user_code: string;
  code_challenge: string;
  name: string;
  public_key: string;
  version: string;
  status: string;
  account_id: string | null;
  machine_id: string | null;
  tunnel_token: string;
  expires_at: number;
}

async function pendingLink(env: Env, code: string): Promise<LinkRow> {
  const lr = await env.DB.prepare('SELECT * FROM link_requests WHERE user_code = ?').bind(code).first<LinkRow>();
  if (!lr || lr.expires_at < now()) throw new HTTPError(404, 'not_found', 'That code has expired or was never shown: run agentbox connect again for a new one.');
  if (lr.status !== 'pending') throw new HTTPError(409, 'used', 'That code was used already.');
  return lr;
}

async function linkDecide(req: Request, env: Env, fetcher: Fetch): Promise<Response> {
  sameSite(req, env);
  const acct = await webAccount(req, env);
  const f = await req.formData();
  const code = String(f.get('code') ?? '').toUpperCase();
  if (!acct) return toLogin(`/link?code=${encodeURIComponent(code)}`);
  const lr = await pendingLink(env, code);
  if (f.get('action') !== 'approve') {
    await env.DB.prepare("UPDATE link_requests SET status = 'denied' WHERE id = ?").bind(lr.id).run();
    return page('Not linked', `<h1>Not linked</h1><p>${esc(lr.name)} was not linked to your account.</p>`);
  }
  const { machine, tunnelToken: tok } = await linkMachine(env, fetcher, acct, lr);
  const done = await env.DB.prepare(
    "UPDATE link_requests SET status = 'approved', account_id = ?, machine_id = ?, tunnel_token = ? WHERE id = ? AND status = 'pending' AND EXISTS (SELECT 1 FROM machines WHERE id = ?)",
  )
    .bind(acct.id, machine.id, tok, lr.id, machine.id)
    .run();
  if (!done.meta.changes) throw new HTTPError(409, 'used', 'That code was used already.');
  return page(
    'Linked',
    `<h1>${esc(machine.name)} is linked</h1><p>It will be at <strong>${esc(machine.hostname)}</strong> once AgentBox there has started its tunnel. You can close this page.</p>`,
  );
}

// linkMachine makes (or, for a computer linked before to the same account,
// reuses) the machine and its tunnel. A key already linked to another
// account is refused until it is unlinked there: a link can't be taken over.
async function linkMachine(env: Env, fetcher: Fetch, acct: Account, lr: LinkRow): Promise<{ machine: MachineRow; tunnelToken: string }> {
  const existing = await env.DB.prepare('SELECT * FROM machines WHERE public_key = ?').bind(lr.public_key).first<MachineRow>();
  if (existing) {
    if (existing.account_id !== acct.id) {
      throw new HTTPError(409, 'linked_elsewhere', 'That computer is linked to another account. Sign it out there first: agentbox connect logout.');
    }
    await env.DB.prepare('UPDATE machines SET name = ?, version = ? WHERE id = ?').bind(lr.name, lr.version, existing.id).run();
    existing.name = lr.name;
    if (existing.tunnel_id) return { machine: existing, tunnelToken: await tunnelToken(env, fetcher, existing.tunnel_id) };
    const t = await createTunnel(env, fetcher, existing.id, existing.hostname);
    await env.DB.prepare('UPDATE machines SET tunnel_id = ?, dns_record_id = ? WHERE id = ?').bind(t.tunnelId, t.dnsRecordId, existing.id).run();
    return { machine: { ...existing, tunnel_id: t.tunnelId, dns_record_id: t.dnsRecordId }, tunnelToken: t.token };
  }
  const count = await env.DB.prepare('SELECT COUNT(*) AS n FROM machines WHERE account_id = ?').bind(acct.id).first<{ n: number }>();
  const max = Number(env.MAX_MACHINES) || 10;
  if ((count?.n ?? 0) >= max) {
    throw new HTTPError(409, 'too_many_machines', `An account can link ${max} computers: unlink one on your account page first.`);
  }
  const id = randomId(10);
  const hostname = `ab-${id}.${env.MACHINE_DOMAIN}`;
  const t = await createTunnel(env, fetcher, id, hostname);
  const machine: MachineRow = {
    id,
    account_id: acct.id,
    name: lr.name,
    public_key: lr.public_key,
    hostname,
    tunnel_id: t.tunnelId,
    dns_record_id: t.dnsRecordId,
    version: lr.version,
    created_at: now(),
    last_seen_at: 0,
    client_jkt: '',
  };
  try {
    await env.DB.prepare(
      'INSERT INTO machines (id, account_id, name, public_key, hostname, tunnel_id, dns_record_id, version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)',
    )
      .bind(id, acct.id, lr.name, lr.public_key, hostname, t.tunnelId, t.dnsRecordId, lr.version, machine.created_at)
      .run();
  } catch (err) {
    const made = { tunnel_id: t.tunnelId, dns_record_id: t.dnsRecordId };
    await queueTeardown(env.DB, made).run();
    await teardown(env, fetcher, made);
    throw err;
  }
  return { machine, tunnelToken: t.token };
}

// ---------------------------------------------------------------- deleting the account

// The apps open the page naming the account they are on, and where to come
// back to; people and the stores open it bare.
interface DeleteParams {
  account: string;
  redirect: string;
  state: string;
}

function deleteParams(env: Env, get: (k: string) => unknown): DeleteParams {
  const str = (k: string) => {
    const v = get(k);
    return typeof v === 'string' ? v : '';
  };
  const redirect = str('redirect');
  return {
    account: /^acct_[A-Za-z0-9]{1,64}$/.test(str('account')) ? str('account') : '',
    // An app, as a sign-in goes back to: never another site.
    redirect: redirect !== `${env.PUBLIC_URL}/oauth/done` && redirectAllowed(env, redirect) ? redirect : '',
    state: str('state').slice(0, 512),
  };
}

const accountExists = async (env: Env, id: string) => !!(await env.DB.prepare('SELECT 1 FROM accounts WHERE id = ?').bind(id).first());

function deletedURL(p: DeleteParams): string {
  return p.redirect && `${p.redirect}?${new URLSearchParams({ deleted: '1', state: p.state })}`;
}

async function deleteAccountPage(req: Request, env: Env, url: URL): Promise<Response> {
  const p = deleteParams(env, (k) => url.searchParams.get(k));
  // Deleted already, by a try whose answer was lost.
  if (p.account && !(await accountExists(env, p.account))) return deletedPage(deletedURL(p));
  return deletionStep(env, p, await webAccount(req, env));
}

// deletionStep is the page at what is left to do before deleting: signing in,
// with the right account, again if it was a while ago, then confirming.
async function deletionStep(env: Env, p: DeleteParams, acct: Awaited<ReturnType<typeof webAccount>>, status = 200): Promise<Response> {
  const q = new URLSearchParams(Object.entries(p).filter(([, v]) => v));
  const view: DeletePage = { step: 'signin', next: DELETE_PATH + (q.size ? `?${q}` : ''), providers: enabledProviders(env) };
  if (!acct) return deletePage(view, status);
  view.email = acct.email;
  if (p.account && p.account !== acct.id) return deletePage({ ...view, step: 'other' }, status);
  if (now() - acct.signed_in_at > DELETE_FRESH) return deletePage({ ...view, step: 'again' }, status);
  const names = async (table: 'machines' | 'hubs') =>
    (await env.DB.prepare(`SELECT name FROM ${table} WHERE account_id = ? ORDER BY created_at`).bind(acct.id).all<{ name: string }>()).results.map((x) => x.name);
  return deletePage({ ...view, step: 'confirm', fields: { ...p, account: acct.id }, computers: await names('machines'), hubs: await names('hubs') }, status);
}

// deleteAccount deletes the account the browser is signed in to, at once. It
// takes a sign-in of the last few minutes, so neither a session left open nor
// a device's token is enough. Asked again after it worked, it says so.
async function deleteAccount(req: Request, env: Env, ctx: Ctx, fetcher: Fetch): Promise<Response> {
  sameSite(req, env);
  const f = await req.formData();
  const p = deleteParams(env, (k) => f.get(k));
  if (!p.account) throw new HTTPError(400, 'invalid_request', 'That request names no account.');
  const done = () => {
    const headers = { 'Set-Cookie': setCookie(SESSION_COOKIE, '', 0) };
    const back = deletedURL(p);
    return back ? new Response(null, { status: 303, headers: { ...headers, Location: back } }) : deletedPage('', headers);
  };
  const acct = await webAccount(req, env);
  if (!acct) return (await accountExists(env, p.account)) ? deletionStep(env, p, null, 401) : done();
  if (p.account !== acct.id || now() - acct.signed_in_at > DELETE_FRESH) return deletionStep(env, p, acct, 403);
  if (f.get('confirm') !== 'yes') throw new HTTPError(400, 'invalid_request', 'Confirm that you want to delete the account.');

  const machines = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ?').bind(acct.id).all<MachineRow>()).results;
  const hubs = await hubsOf(env, acct.id);
  await deleteAccountRows(env.DB, acct.id);
  // Each computer signs itself out, over its tunnel, before the tunnel goes,
  // and each hub ends its pool tokens. One that is off, or that this doesn't
  // get to, is answered "unlinked" when it next asks.
  const why = { reason: 'account_deleted' };
  ctx.waitUntil(
    Promise.allSettled([
      ...machines.map((x) => relay(env, fetcher, x, 'unlink', why).catch(() => {}).then(() => teardown(env, fetcher, x))),
      ...hubs.map((h) => relayHub(env, fetcher, h, 'unlink', why)),
    ]),
  );
  return done();
}

// ---------------------------------------------------------------- device sign-in (OAuth 2.0 + PKCE)

function redirectAllowed(env: Env, uri: string): boolean {
  if (uri === `${env.PUBLIC_URL}/oauth/done`) return true;
  if (/^agentbox:\/\/[A-Za-z0-9._~\/-]*$/.test(uri)) return true;
  return /^http:\/\/(127\.0\.0\.1|localhost|\[::1\]):\d{1,5}\/[A-Za-z0-9._~\/-]*$/.test(uri);
}

interface AuthorizeParams {
  client_id: string;
  redirect_uri: string;
  code_challenge: string;
  state: string;
  device_name: string;
}

function authorizeParams(env: Env, get: (k: string) => string | null): AuthorizeParams {
  const p = {
    client_id: get('client_id') ?? '',
    redirect_uri: get('redirect_uri') ?? '',
    code_challenge: get('code_challenge') ?? '',
    state: get('state') ?? '',
    device_name: (get('device_name') ?? '').trim().slice(0, 64) || 'A device',
  };
  if ((get('response_type') ?? 'code') !== 'code') throw new HTTPError(400, 'unsupported_response_type', 'Only response_type=code is supported.');
  if ((get('code_challenge_method') ?? 'S256') !== 'S256') throw new HTTPError(400, 'invalid_request', 'Only code_challenge_method=S256 is supported.');
  if (!/^[A-Za-z0-9._-]{1,64}$/.test(p.client_id)) throw new HTTPError(400, 'invalid_request', 'client_id is missing.');
  if (!redirectAllowed(env, p.redirect_uri)) throw new HTTPError(400, 'invalid_request', "That app's redirect address isn't allowed.");
  if (!/^[A-Za-z0-9_-]{43}$/.test(p.code_challenge)) throw new HTTPError(400, 'invalid_request', 'code_challenge must be an S256 PKCE challenge.');
  if (p.state.length > 512) throw new HTTPError(400, 'invalid_request', 'state is too long.');
  return p;
}

async function authorizePage(req: Request, env: Env, url: URL): Promise<Response> {
  const p = authorizeParams(env, (k) => url.searchParams.get(k));
  const acct = await webAccount(req, env);
  if (!acct) return toLogin(url.pathname + url.search);
  return page(
    'Sign in a device',
    `<h1>Sign in ${esc(p.device_name)}?</h1><p class="muted">As ${esc(acct.email)}.</p>
<div class="card"><p>${esc(p.device_name)} will be able to reach every computer linked to this account. You can sign it out on your account page at any time.</p>
<p class="muted">Only continue if you started this sign-in yourself. The sign-in goes back to ${esc(redirectLabel(p.redirect_uri))}.</p>
<div class="row">${form('/oauth/authorize', { ...p, decision: 'allow' }, 'Sign in', 'primary')}${form('/oauth/authorize', { ...p, decision: 'deny' }, 'Cancel')}</div></div>`,
  );
}

function redirectLabel(uri: string): string {
  if (uri.startsWith('agentbox:')) return 'the AgentBox app on this device';
  const u = new URL(uri);
  return u.hostname === '127.0.0.1' || u.hostname === 'localhost' || u.hostname === '[::1]' ? `an app on this computer (port ${u.port})` : u.host;
}

async function authorizeDecide(req: Request, env: Env): Promise<Response> {
  sameSite(req, env);
  const f = await req.formData();
  const p = authorizeParams(env, (k) => (f.has(k) ? String(f.get(k)) : null));
  const acct = await webAccount(req, env);
  if (!acct) throw new HTTPError(401, 'login_required', 'Sign in first.');
  const back = new URL(p.redirect_uri);
  if (p.state) back.searchParams.set('state', p.state);
  if (f.get('decision') !== 'allow') {
    back.searchParams.set('error', 'access_denied');
    return new Response(null, { status: 303, headers: { Location: back.toString() } });
  }
  const code = randomToken(32);
  await env.DB.prepare(
    'INSERT INTO auth_codes (code_hash, account_id, client_id, redirect_uri, code_challenge, device_name, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)',
  )
    .bind(await sha256(code), acct.id, p.client_id, p.redirect_uri, p.code_challenge, p.device_name, now() + CODE_TTL)
    .run();
  back.searchParams.set('code', code);
  return new Response(null, { status: 303, headers: { Location: back.toString() } });
}

function codePage(url: URL): Response {
  const code = url.searchParams.get('code') ?? '';
  if (!code) return errorPage(url.searchParams.get('error') === 'access_denied' ? 'Signing in was cancelled.' : 'No sign-in code here.');
  return page('Signed in', `<h1>Almost there</h1><p>Copy this code back into the app that asked:</p><div class="code" style="font-size:1rem;letter-spacing:0;overflow-wrap:anywhere">${esc(code)}</div>`);
}

async function readBody(req: Request): Promise<Record<string, string>> {
  const len = Number(req.headers.get('Content-Length') ?? 0);
  if (len > MAX_BODY) throw new HTTPError(413, 'too_large', 'That request is too large.');
  const text = new TextDecoder().decode(await req.arrayBuffer());
  if (text.length > MAX_BODY) throw new HTTPError(413, 'too_large', 'That request is too large.');
  if ((req.headers.get('Content-Type') ?? '').includes('application/x-www-form-urlencoded')) {
    return Object.fromEntries(new URLSearchParams(text));
  }
  try {
    const v = JSON.parse(text || '{}');
    if (typeof v !== 'object' || v === null || Array.isArray(v)) throw new Error();
    const out: Record<string, string> = {};
    for (const [k, x] of Object.entries(v)) if (typeof x === 'string') out[k] = x;
    return out;
  } catch {
    throw new HTTPError(400, 'invalid_request', 'The body must be a JSON object.');
  }
}

// rememberNonce records a proof's id until it expires, and refuses one seen
// before: a proof captured on the way can't be used again.
async function rememberNonce(env: Env, key: string, expires: number): Promise<void> {
  try {
    await env.DB.prepare('INSERT INTO nonces (jti, expires_at) VALUES (?, ?)').bind(key, expires).run();
  } catch {
    throw new HTTPError(401, 'replayed', 'That proof was used already.');
  }
}

async function dpop(req: Request, env: Env, accessToken?: string) {
  const url = env.PUBLIC_URL + new URL(req.url).pathname;
  let proof;
  try {
    proof = await verifyDPoP(req.headers.get('DPoP'), req.method, url, now(), accessToken);
  } catch (err) {
    throw new HTTPError(401, 'invalid_dpop_proof', err instanceof Error ? err.message : String(err));
  }
  await rememberNonce(env, `dpop:${proof.jkt}:${proof.jti}`, proof.iat + CLOCK_SKEW * 2);
  return proof;
}

async function token(req: Request, env: Env): Promise<Response> {
  const b = await readBody(req);
  if (b.grant_type !== 'authorization_code') throw new HTTPError(400, 'unsupported_grant_type', 'Only grant_type=authorization_code is supported.');
  const proof = await dpop(req, env);
  const row = await env.DB.prepare('DELETE FROM auth_codes WHERE code_hash = ? RETURNING *')
    .bind(await sha256(b.code ?? ''))
    .first<{ account_id: string; client_id: string; redirect_uri: string; code_challenge: string; device_name: string; expires_at: number }>();
  const bad = new HTTPError(400, 'invalid_grant', 'That sign-in code has expired or was used: sign in again.');
  if (!row || row.expires_at < now()) throw bad;
  if (row.redirect_uri !== b.redirect_uri || row.client_id !== b.client_id) throw bad;
  if (!b.code_verifier || !timingSafeEqual(await pkceS256(b.code_verifier), row.code_challenge)) throw bad;
  const acct = await env.DB.prepare('SELECT id, email, name, avatar_url FROM accounts WHERE id = ?').bind(row.account_id).first<Account>();
  if (!acct) throw bad;
  const access = `abc_${randomToken(32)}`;
  const id = `dev_${randomId(12)}`;
  const t = now();
  await env.DB.prepare('INSERT INTO devices (id, account_id, name, jkt, token_hash, created_at, last_used_at) VALUES (?, ?, ?, ?, ?, ?, ?)')
    .bind(id, acct.id, row.device_name, proof.jkt, await sha256(access), t, t)
    .run();
  return json({
    access_token: access,
    token_type: 'DPoP',
    device: { id, name: row.device_name },
    account: accountJSON(acct),
  });
}

function accountJSON(a: Account) {
  return { id: a.id, email: a.email, name: a.name, avatarUrl: a.avatar_url };
}

function discovery(env: Env): Response {
  return json({
    issuer: env.PUBLIC_URL,
    authorization_endpoint: `${env.PUBLIC_URL}/oauth/authorize`,
    token_endpoint: `${env.PUBLIC_URL}/oauth/token`,
    dpop_signing_alg_values_supported: ['ES256'],
    code_challenge_methods_supported: ['S256'],
    machines_endpoint: `${env.PUBLIC_URL}/v1/machines`,
    // How the apps know accounts can be deleted here.
    account_deletion_endpoint: env.PUBLIC_URL + DELETE_PATH,
  });
}

// device is the signed-in device a client API call comes from: its DPoP
// token and a fresh proof of its key.
async function device(req: Request, env: Env): Promise<{ device: DeviceRow; account: Account }> {
  const [scheme, tok] = (req.headers.get('Authorization') ?? '').split(' ');
  if (scheme !== 'DPoP' || !tok) throw new HTTPError(401, 'invalid_token', 'Sign in to AgentBox Connect first.');
  const row = await env.DB.prepare(
    'SELECT d.*, a.email, a.name AS account_name, a.avatar_url FROM devices d JOIN accounts a ON a.id = d.account_id WHERE d.token_hash = ?',
  )
    .bind(await sha256(tok))
    .first<DeviceRow & { email: string; account_name: string; avatar_url: string }>();
  if (!row) throw new HTTPError(401, 'invalid_token', 'This device was signed out of AgentBox Connect: sign in again.');
  const proof = await dpop(req, env, tok);
  if (proof.jkt !== row.jkt) throw new HTTPError(401, 'invalid_dpop_proof', "The proof isn't from this device's key.");
  const t = now();
  if (t - row.last_used_at > 60) await env.DB.prepare('UPDATE devices SET last_used_at = ? WHERE id = ?').bind(t, row.id).run();
  return {
    device: { id: row.id, account_id: row.account_id, name: row.name, jkt: row.jkt, created_at: row.created_at, last_used_at: t },
    account: { id: row.account_id, email: row.email, name: row.account_name, avatar_url: row.avatar_url },
  };
}

function machineJSON(x: MachineRow) {
  return {
    id: x.id,
    name: x.name,
    hostname: x.hostname,
    url: `https://${x.hostname}`,
    version: x.version,
    createdAt: x.created_at,
    lastSeenAt: x.last_seen_at,
  };
}

function deviceJSON(d: DeviceRow, current?: string) {
  return { id: d.id, name: d.name, createdAt: d.created_at, lastUsedAt: d.last_used_at, current: d.id === current };
}

async function me(req: Request, env: Env): Promise<Response> {
  const { device: d, account } = await device(req, env);
  return json({ account: accountJSON(account), device: deviceJSON(d, d.id) });
}

async function listMachines(req: Request, env: Env): Promise<Response> {
  const { account } = await device(req, env);
  const rows = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ? ORDER BY created_at').bind(account.id).all<MachineRow>()).results;
  return json({ machines: rows.map(machineJSON) });
}

async function listDevices(req: Request, env: Env): Promise<Response> {
  const { device: d, account } = await device(req, env);
  const rows = (await env.DB.prepare('SELECT * FROM devices WHERE account_id = ? ORDER BY created_at').bind(account.id).all<DeviceRow>()).results;
  return json({ devices: rows.map((x) => deviceJSON(x, d.id)) });
}

async function machineOf(env: Env, accountId: string, id: string): Promise<MachineRow> {
  const x = await env.DB.prepare('SELECT * FROM machines WHERE id = ? AND account_id = ?').bind(id, accountId).first<MachineRow>();
  if (!x) throw new HTTPError(404, 'not_found', "That computer isn't linked to this account.");
  return x;
}

// bootstrap asks a machine for a one-time credential for this device.
async function bootstrap(req: Request, env: Env, fetcher: Fetch, id: string): Promise<Response> {
  const { device: d, account } = await device(req, env);
  return mint(env, fetcher, await machineOf(env, account.id, id), d);
}

// mint asks machine x for a one-time credential for the client d's key.
async function mint(env: Env, fetcher: Fetch, x: MachineRow, d: { id: string; name: string; jkt: string }): Promise<Response> {
  const reply = await relay(env, fetcher, x, 'mint', { device: { id: d.id, name: d.name, jkt: d.jkt } });
  if (reply.jkt !== d.jkt || typeof reply.credential !== 'string' || typeof reply.expires_at !== 'number') {
    throw new HTTPError(502, 'bad_machine_reply', `${x.name} answered something that isn't a credential for this device.`);
  }
  const approval = reply.approval as { code?: string } | undefined;
  return json({
    machine: machineJSON(x),
    credential: reply.credential,
    expiresAt: reply.expires_at,
    redeemUrl: `https://${x.hostname}/connect/redeem`,
    ...(approval?.code ? { approvalRequired: true, approvalCode: approval.code } : {}),
  });
}

async function signRelay(env: Env, x: { id: string; account_id: string }, op: string, extra: Record<string, unknown>): Promise<{ jti: string; body: string }> {
  const { key } = await signingKey(env.SIGNING_KEY);
  const jti = randomToken(18);
  const iat = now();
  return { jti, body: await signEd25519(key, TYP_RELAY, { iss: env.PUBLIC_URL, aud: x.id, sub: x.account_id, op, jti, iat, exp: iat + RELAY_TTL, ...extra }) };
}

// relay sends the machine a signed, short-lived, single-use request naming
// itself, the linked account and the operation, over its tunnel, and checks
// the machine's signed answer is to this very request.
export async function relay(env: Env, fetcher: Fetch, x: MachineRow, op: string, extra: Record<string, unknown>): Promise<Record<string, unknown>> {
  const { jti, body } = await signRelay(env, x, op, extra);
  let res: Response;
  try {
    res = await fetcher(`https://${x.hostname}/connect/relay`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/jwt' },
      body,
      redirect: 'manual',
      signal: AbortSignal.timeout(15_000),
    });
  } catch {
    throw new HTTPError(503, 'machine_offline', `${x.name} can't be reached: is it on, with AgentBox running?`);
  }
  const text = new TextDecoder().decode(await res.arrayBuffer());
  if (res.status === 530 || res.status === 502) {
    throw new HTTPError(503, 'machine_offline', `${x.name} can't be reached: is it on, with AgentBox running?`);
  }
  if (!res.ok) {
    let msg = `${x.name} refused (${res.status}).`;
    try {
      msg = (JSON.parse(text) as { error?: string }).error || msg;
    } catch {}
    throw new HTTPError(res.status === 403 ? 403 : 502, 'machine_refused', msg);
  }
  const reply = await checkReply(env, text, jti, x);
  await env.DB.prepare('UPDATE machines SET last_seen_at = ? WHERE id = ?').bind(now(), x.id).run();
  return reply;
}

// checkReply is the answer in text, once it is signed by x, and to the request
// jti.
async function checkReply(env: Env, text: string, jti: string, x: { id: string; name: string; public_key: string }): Promise<Record<string, unknown>> {
  let reply: Record<string, unknown>;
  try {
    reply = await verifyEd25519(text, TYP_REPLY, x.public_key);
  } catch {
    throw new HTTPError(502, 'bad_machine_reply', `The answer isn't signed by ${x.name}.`);
  }
  if (reply.in_reply_to !== jti || reply.iss !== x.id || reply.aud !== env.PUBLIC_URL || typeof reply.iat !== 'number' || Math.abs(now() - reply.iat) > CLOCK_SKEW) {
    throw new HTTPError(502, 'bad_machine_reply', `The answer from ${x.name} isn't to this request.`);
  }
  return reply;
}

// unlinkMachine forgets a machine, then removes its tunnel and DNS record.
// The row goes first, so nothing can mint through it while the teardown
// runs; telling the machine is best effort (it may be off).
async function unlinkMachine(env: Env, ctx: Ctx, fetcher: Fetch, x: MachineRow, tellMachine: boolean): Promise<void> {
  if (tellMachine) {
    await relay(env, fetcher, x, 'unlink', {}).catch(() => {});
  }
  await env.DB.batch([queueTeardown(env.DB, x), env.DB.prepare('DELETE FROM machines WHERE id = ?').bind(x.id)]);
  // The account's other computers end the sessions they gave this one.
  if (x.client_jkt) {
    const others = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ?').bind(x.account_id).all<MachineRow>()).results;
    ctx.waitUntil(Promise.allSettled(others.map((o) => relay(env, fetcher, o, 'revoke', { device: { id: machineClientId(x.id), jkt: x.client_jkt } }))));
  }
  // And the hubs, its pool tokens. One that is off finds out when it is back
  // (hubComputers).
  const hubs = await hubsOf(env, x.account_id);
  ctx.waitUntil(Promise.allSettled(hubs.map((h) => relayHub(env, fetcher, h, 'revoke', { device: { id: machineClientId(x.id), jkt: x.client_jkt } }))));
  ctx.waitUntil(teardown(env, fetcher, x));
}

async function revokeDevice(env: Env, ctx: Ctx, fetcher: Fetch, accountId: string, id: string): Promise<void> {
  const d = await env.DB.prepare('DELETE FROM devices WHERE id = ? AND account_id = ? RETURNING *').bind(id, accountId).first<DeviceRow>();
  if (!d) throw new HTTPError(404, 'not_found', "That device isn't signed in to this account.");
  // Each machine ends the sessions it gave this device's key.
  const machines = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ?').bind(accountId).all<MachineRow>()).results;
  ctx.waitUntil(Promise.allSettled(machines.map((x) => relay(env, fetcher, x, 'revoke', { device: { id: d.id, jkt: d.jkt } }))));
}

async function deviceUnlink(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  const { account } = await device(req, env);
  await unlinkMachine(env, ctx, fetcher, await machineOf(env, account.id, id), true);
  return new Response(null, { status: 204 });
}

async function deviceRevoke(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  const { account } = await device(req, env);
  await revokeDevice(env, ctx, fetcher, account.id, id);
  return new Response(null, { status: 204 });
}

async function webUnlink(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  sameSite(req, env);
  const acct = await webAccount(req, env);
  if (!acct) return toLogin('/');
  await unlinkMachine(env, ctx, fetcher, await machineOf(env, acct.id, id), true);
  return new Response(null, { status: 303, headers: { Location: '/' } });
}

async function webRevoke(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  sameSite(req, env);
  const acct = await webAccount(req, env);
  if (!acct) return toLogin('/');
  await revokeDevice(env, ctx, fetcher, acct.id, id);
  return new Response(null, { status: 303, headers: { Location: '/' } });
}

// ---------------------------------------------------------------- machines

async function linkStart(req: Request, env: Env): Promise<Response> {
  const b = await readBody(req);
  const name = (b.name ?? '').trim().slice(0, 64) || 'Computer';
  try {
    if (fromB64url(b.publicKey ?? '').length !== 32) throw new Error();
  } catch {
    throw new HTTPError(400, 'invalid_request', "publicKey must be the machine's Ed25519 public key, base64url.");
  }
  if (!/^[A-Za-z0-9_-]{43}$/.test(b.codeChallenge ?? '')) throw new HTTPError(400, 'invalid_request', 'codeChallenge must be an S256 PKCE challenge.');
  const pending = await env.DB.prepare("SELECT COUNT(*) AS n FROM link_requests WHERE status = 'pending' AND expires_at > ?").bind(now()).first<{ n: number }>();
  if ((pending?.n ?? 0) > 2000) throw new HTTPError(429, 'busy', 'Too many computers are linking right now: try again in a few minutes.');
  const id = randomToken(24);
  const code = userCode();
  const t = now();
  await env.DB.prepare(
    'INSERT INTO link_requests (id, user_code, code_challenge, name, public_key, version, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
  )
    .bind(id, code, b.codeChallenge, name, b.publicKey, (b.version ?? '').slice(0, 64), t, t + LINK_TTL)
    .run();
  return json({
    linkId: id,
    userCode: code,
    verificationUri: `${env.PUBLIC_URL}/link?code=${code}`,
    interval: 3,
    expiresIn: LINK_TTL,
  });
}

// linkToken is the daemon collecting the answer: pending until someone
// approves the code, then, once, the machine's address and tunnel token.
async function linkToken(req: Request, env: Env): Promise<Response> {
  const b = await readBody(req);
  const lr = await env.DB.prepare('SELECT * FROM link_requests WHERE id = ?').bind(b.linkId ?? '').first<LinkRow>();
  if (!lr) throw new HTTPError(400, 'expired_token', 'That link request is gone: run agentbox connect again.');
  if (!b.codeVerifier || !timingSafeEqual(await pkceS256(b.codeVerifier), lr.code_challenge)) {
    throw new HTTPError(400, 'invalid_grant', "That isn't the computer that asked.");
  }
  if (lr.status === 'denied') throw new HTTPError(400, 'access_denied', 'Linking this computer was denied.');
  if (lr.status === 'pending') {
    if (lr.expires_at < now()) throw new HTTPError(400, 'expired_token', 'Nobody approved the code in time: run agentbox connect again.');
    throw new HTTPError(400, 'authorization_pending', 'Waiting for the code to be approved.');
  }
  // Collected once: the tunnel token leaves the database with it.
  const gone = await env.DB.prepare('DELETE FROM link_requests WHERE id = ? RETURNING id').bind(lr.id).first();
  if (!gone) throw new HTTPError(400, 'expired_token', 'That link request was collected already.');
  const x = await env.DB.prepare('SELECT * FROM machines WHERE id = ?').bind(lr.machine_id).first<MachineRow>();
  const acct = await env.DB.prepare('SELECT id, email, name, avatar_url FROM accounts WHERE id = ?').bind(lr.account_id).first<Account>();
  if (!x || !acct) throw new HTTPError(400, 'expired_token', 'That computer was unlinked again before it finished linking.');
  const { publicKey } = await signingKey(env.SIGNING_KEY);
  return json({
    machine: machineJSON(x),
    account: accountJSON(acct),
    tunnelToken: lr.tunnel_token,
    serviceKey: publicKey,
    service: env.PUBLIC_URL,
  });
}

// machineAuth is the linked machine a request comes from: a fresh,
// single-use signature by its key over this request.
async function machineAuth(req: Request, env: Env): Promise<MachineRow> {
  const [scheme, compact] = (req.headers.get('Authorization') ?? '').split(' ');
  const unauth = (msg: string) => new HTTPError(401, 'invalid_token', msg);
  if (scheme !== 'AgentBox-Machine' || !compact) throw unauth('This needs a linked computer.');
  let claimed: string;
  try {
    claimed = String(parseJWS(compact).payload.iss ?? '');
  } catch {
    throw unauth('That signature is malformed.');
  }
  const x = await env.DB.prepare('SELECT * FROM machines WHERE id = ?').bind(claimed).first<MachineRow>();
  if (!x) throw new HTTPError(404, 'unlinked', 'This computer is no longer linked to an AgentBox Connect account.');
  await checkOwnRequest(req, env, compact, TYP_MACHINE_AUTH, x.public_key, `machine:${x.id}`, 'computer');
  return x;
}

// checkOwnRequest checks compact is a fresh, single-use signature of kind typ,
// by publicKey, over this very request, and returns its claims. scope keeps
// one signer's jtis apart from another's.
async function checkOwnRequest(req: Request, env: Env, compact: string, typ: string, publicKey: string, scope: string, who: 'computer' | 'hub'): Promise<Record<string, unknown>> {
  const unauth = (msg: string) => new HTTPError(401, 'invalid_token', msg);
  let p: Record<string, unknown>;
  try {
    p = await verifyEd25519(compact, typ, publicKey);
  } catch {
    throw unauth(`That isn't this ${who}'s signature.`);
  }
  const url = env.PUBLIC_URL + new URL(req.url).pathname;
  if (p.aud !== env.PUBLIC_URL || p.htm !== req.method || p.htu !== url) throw unauth('That signature is for another request.');
  if (typeof p.iat !== 'number' || Math.abs(now() - p.iat) > CLOCK_SKEW) throw unauth(`That signature is too old, or this ${who}'s clock is wrong.`);
  if (typeof p.jti !== 'string' || p.jti.length < 8 || p.jti.length > 128) throw unauth('That signature needs a jti.');
  await rememberNonce(env, `${scope}:${p.jti}`, p.iat + CLOCK_SKEW * 2);
  return p;
}

async function machineSelf(req: Request, env: Env, heartbeat: boolean): Promise<Response> {
  const x = await machineAuth(req, env);
  const acct = await env.DB.prepare('SELECT id, email, name, avatar_url FROM accounts WHERE id = ?').bind(x.account_id).first<Account>();
  if (heartbeat) {
    const b = await readBody(req);
    x.last_seen_at = now();
    if (b.version) x.version = b.version.slice(0, 64);
    if (b.name) x.name = b.name.trim().slice(0, 64) || x.name;
    await env.DB.prepare('UPDATE machines SET last_seen_at = ?, version = ?, name = ? WHERE id = ?').bind(x.last_seen_at, x.version, x.name, x.id).run();
  }
  return json({ machine: machineJSON(x), account: acct ? accountJSON(acct) : null });
}

async function machineTunnelToken(req: Request, env: Env, fetcher: Fetch): Promise<Response> {
  const x = await machineAuth(req, env);
  if (!x.tunnel_id) throw new HTTPError(409, 'no_tunnel', 'This computer has no tunnel: link it again.');
  return json({ tunnelToken: await tunnelToken(env, fetcher, x.tunnel_id), hostname: x.hostname });
}

// A linked computer reaches the account's other computers as their client,
// like a signed-in device but with no second sign-in: its signature says
// which account it is on, and a DPoP proof of a P-256 key of its own (an
// Ed25519 machine key can't make one) is what the credential is bound to.
const machineClientId = (id: string) => `machine_${id}`;

async function machinePeers(req: Request, env: Env): Promise<Response> {
  const x = await machineAuth(req, env);
  const rows = (await env.DB.prepare('SELECT * FROM machines WHERE account_id = ? AND id != ? ORDER BY created_at').bind(x.account_id, x.id).all<MachineRow>()).results;
  return json({ machines: rows.map(machineJSON) });
}

async function machineBootstrap(req: Request, env: Env, fetcher: Fetch, id: string): Promise<Response> {
  const x = await machineAuth(req, env);
  const proof = await dpop(req, env);
  if (id === x.id) throw new HTTPError(400, 'invalid_request', 'A computer has no need to reach itself.');
  const peer = await machineOf(env, x.account_id, id);
  if (x.client_jkt !== proof.jkt) await env.DB.prepare('UPDATE machines SET client_jkt = ? WHERE id = ?').bind(proof.jkt, x.id).run();
  return mint(env, fetcher, peer, { id: machineClientId(x.id), name: x.name, jkt: proof.jkt });
}

async function machineUnlinkSelf(req: Request, env: Env, ctx: Ctx, fetcher: Fetch): Promise<Response> {
  const x = await machineAuth(req, env);
  await unlinkMachine(env, ctx, fetcher, x, false);
  return new Response(null, { status: 204 });
}

// ---------------------------------------------------------------- hubs

// A hub on an account. Adding one takes both sides: a computer signed in to
// the account asks (hubLinkStart), and the hub's admin, on a page of the hub
// that names the account, allows it (hubLinkInfo, hubLinkClaim).
interface HubRow {
  id: string;
  account_id: string;
  name: string;
  url: string;
  public_key: string;
  created_at: number;
}

interface HubLinkRow {
  account_id: string;
  url: string;
  name: string;
  computer: string;
  expires_at: number;
}

async function hubsOf(env: Env, accountId: string): Promise<HubRow[]> {
  return (await env.DB.prepare('SELECT * FROM hubs WHERE account_id = ? ORDER BY created_at, id').bind(accountId).all<HubRow>()).results;
}

async function hubOf(env: Env, accountId: string, id: string): Promise<HubRow> {
  const h = await env.DB.prepare('SELECT * FROM hubs WHERE id = ? AND account_id = ?').bind(id, accountId).first<HubRow>();
  if (!h) throw new HTTPError(404, 'not_found', "That hub isn't on this account.");
  return h;
}

function hubJSON(h: HubRow) {
  return { id: h.id, name: h.name, url: h.url, createdAt: h.created_at };
}

// callHub is hubFetch with its failures as this API's errors.
async function callHub(env: Env, fetcher: Fetch, name: string, url: string, path: string, init?: RequestInit): Promise<HubAnswer> {
  try {
    return await hubFetch(env, fetcher, url, path, init);
  } catch (err) {
    if (err instanceof HubURLError) throw new HTTPError(400, 'bad_hub_url', err.message);
    if (err instanceof HubOffline) throw new HTTPError(503, 'hub_offline', `${name} can't be reached from the internet: is it on, at ${url}?`);
    throw err;
  }
}

// relayHub is relay for a hub, at its own URL.
async function relayHub(env: Env, fetcher: Fetch, h: HubRow, op: string, extra: Record<string, unknown>): Promise<Record<string, unknown>> {
  const { jti, body } = await signRelay(env, h, op, extra);
  const res = await callHub(env, fetcher, h.name, h.url, HUB_RELAY, { method: 'POST', headers: { 'Content-Type': 'application/jwt' }, body });
  if (res.status >= 500 && res.status !== 501) throw new HTTPError(503, 'hub_offline', `${h.name} can't answer right now (${res.status}).`);
  if (res.status !== 200) {
    let msg = `${h.name} refused (${res.status}).`;
    try {
      const why = (JSON.parse(res.text) as { error?: unknown }).error;
      if (typeof why === 'string' && why) msg = `${h.name} refused: ${why.slice(0, 300)}`;
    } catch {}
    throw new HTTPError(res.status === 403 ? 403 : 502, 'hub_refused', msg);
  }
  return checkReply(env, res.text, jti, h);
}

async function machineHubs(req: Request, env: Env): Promise<Response> {
  const x = await machineAuth(req, env);
  return json({ hubs: (await hubsOf(env, x.account_id)).map(hubJSON) });
}

// hubLinkStart is a computer asking to put the hub at an address on its
// account. The hub is asked first whether it is one, and new enough: nothing
// of what it answers is repeated.
async function hubLinkStart(req: Request, env: Env, fetcher: Fetch): Promise<Response> {
  const x = await machineAuth(req, env);
  const b = await readBody(req);
  let url: string;
  try {
    url = hubURL(b.url ?? '', env);
  } catch (err) {
    throw new HTTPError(400, 'bad_hub_url', err instanceof Error ? err.message : String(err));
  }
  const host = new URL(url).host;
  const name = (b.name ?? '').trim().slice(0, 64) || host;
  const t = now();
  const pending = await env.DB.prepare('SELECT COUNT(*) AS n FROM hub_links WHERE account_id = ? AND expires_at > ?').bind(x.account_id, t).first<{ n: number }>();
  if ((pending?.n ?? 0) >= 10) throw new HTTPError(429, 'busy', 'Too many hubs are waiting to be allowed on this account: try again in a few minutes.');
  await checkHubRoom(env, x.account_id, url);
  // Counted before the hub is called, so that the calls are limited too.
  const code = randomToken(24);
  await env.DB.prepare('INSERT INTO hub_links (code_hash, account_id, url, name, computer, expires_at) VALUES (?, ?, ?, ?, ?, ?)')
    .bind(await sha256(code), x.account_id, url, name, x.name, t + LINK_TTL)
    .run();
  const res = await callHub(env, fetcher, host, url, HUB_INFO);
  let info: { version?: unknown; claimed?: unknown; accounts?: unknown } | null = null;
  try {
    info = JSON.parse(res.text);
  } catch {}
  if (res.status !== 200 || !info || typeof info !== 'object' || typeof info.version !== 'string') throw new HTTPError(400, 'not_a_hub', `There is no AgentBox hub at ${url}.`);
  if (info.accounts !== true) throw new HTTPError(409, 'hub_too_old', `The hub at ${url} is too old to be on an account: update it (agentbox-hub), then add it again.`);
  return json({ approveUrl: `${url}${HUB_APPROVE}?${new URLSearchParams({ service: env.PUBLIC_URL, code })}`, url, name, expiresIn: LINK_TTL });
}

async function checkHubRoom(env: Env, accountId: string, url: string): Promise<void> {
  const hubs = await hubsOf(env, accountId);
  if (hubs.length >= MAX_HUBS && !hubs.some((h) => h.url === url)) {
    throw new HTTPError(409, 'too_many_hubs', `An account can have ${MAX_HUBS} hubs: remove one first.`);
  }
}

const badHubCode = () => new HTTPError(404, 'expired_token', 'That request to add the hub has expired or was used already: add the hub again on your computer.');

// hubLinkInfo tells the hub, for its admin, which account a code would let in.
async function hubLinkInfo(req: Request, env: Env): Promise<Response> {
  const b = await readBody(req);
  const l = await env.DB.prepare('SELECT l.*, a.email, a.name AS account_name FROM hub_links l JOIN accounts a ON a.id = l.account_id WHERE l.code_hash = ? AND l.expires_at > ?')
    .bind(await sha256(b.code ?? ''), now())
    .first<HubLinkRow & { email: string; account_name: string }>();
  if (!l) throw badHubCode();
  return json({ url: l.url, name: l.name, computer: l.computer, account: { email: l.email, name: l.account_name } });
}

// hubLinkClaim is the hub, its admin having allowed the account, becoming an
// entry of it with its key, which signs this request. Adding the same address
// again replaces the entry: a hub set up anew has another key.
async function hubLinkClaim(req: Request, env: Env): Promise<Response> {
  const [scheme, compact] = (req.headers.get('Authorization') ?? '').split(' ');
  const b = await readBody(req);
  const publicKey = b.publicKey ?? '';
  if (scheme !== 'AgentBox-Hub' || !compact) throw new HTTPError(401, 'invalid_token', "This needs the hub's signature.");
  await checkOwnRequest(req, env, compact, TYP_HUB_AUTH, publicKey, `hub:${publicKey}`, 'hub');
  const l = await env.DB.prepare('DELETE FROM hub_links WHERE code_hash = ? AND expires_at > ? RETURNING *')
    .bind(await sha256(b.code ?? ''), now())
    .first<HubLinkRow>();
  if (!l) throw badHubCode();
  const acct = await env.DB.prepare('SELECT id, email, name, avatar_url FROM accounts WHERE id = ?').bind(l.account_id).first<Account>();
  if (!acct) throw badHubCode();
  await checkHubRoom(env, acct.id, l.url);
  const had = (await hubsOf(env, acct.id)).find((x) => x.url === l.url);
  const kept = had?.public_key === publicKey ? had : undefined;
  const h: HubRow = kept ? { ...kept, name: l.name, created_at: now() } : { id: `hub_${randomId(16)}`, account_id: acct.id, name: l.name, url: l.url, public_key: publicKey, created_at: now() };
  await env.DB.batch([
    env.DB.prepare('DELETE FROM hubs WHERE account_id = ? AND url = ?').bind(acct.id, l.url),
    env.DB.prepare('INSERT INTO hubs (id, account_id, name, url, public_key, created_at) VALUES (?, ?, ?, ?, ?, ?)').bind(h.id, h.account_id, h.name, h.url, h.public_key, h.created_at),
  ]);
  const key = await signingKey(env.SIGNING_KEY);
  return json({ hub: hubJSON(h), account: accountJSON(acct), serviceKey: key.publicKey, service: env.PUBLIC_URL });
}

// hubAuth is the registered hub a request comes from, as machineAuth is a
// machine.
async function hubAuth(req: Request, env: Env): Promise<HubRow> {
  const [scheme, compact] = (req.headers.get('Authorization') ?? '').split(' ');
  if (scheme !== 'AgentBox-Hub' || !compact) throw new HTTPError(401, 'invalid_token', 'This needs a hub on an account.');
  let claimed: string;
  try {
    claimed = String(parseJWS(compact).payload.iss ?? '');
  } catch {
    throw new HTTPError(401, 'invalid_token', 'That signature is malformed.');
  }
  const h = await env.DB.prepare('SELECT * FROM hubs WHERE id = ?').bind(claimed).first<HubRow>();
  if (!h) throw new HTTPError(404, 'unlinked', 'This hub is no longer on that AgentBox Connect account.');
  await checkOwnRequest(req, env, compact, TYP_HUB_AUTH, h.public_key, `hub:${h.id}`, 'hub');
  return h;
}

// hubComputers is which computers may have a pool token of the hub: it ends
// those of any other, which is how one that was off when a computer was
// unlinked finds out.
async function hubComputers(req: Request, env: Env): Promise<Response> {
  const h = await hubAuth(req, env);
  const rows = (await env.DB.prepare('SELECT id, name FROM machines WHERE account_id = ? ORDER BY created_at').bind(h.account_id).all<{ id: string; name: string }>()).results;
  return json({ computers: rows.map((x) => ({ id: machineClientId(x.id), name: x.name })) });
}

async function hubRemoveSelf(req: Request, env: Env): Promise<Response> {
  const h = await hubAuth(req, env);
  await env.DB.prepare('DELETE FROM hubs WHERE id = ?').bind(h.id).run();
  return new Response(null, { status: 204 });
}

// removeHub takes a hub off its account. The entry goes first, so that nothing
// is minted through it; a hub that can't be told finds out by asking.
async function removeHub(env: Env, ctx: Ctx, fetcher: Fetch, h: HubRow): Promise<void> {
  await env.DB.prepare('DELETE FROM hubs WHERE id = ?').bind(h.id).run();
  ctx.waitUntil(relayHub(env, fetcher, h, 'unlink', {}).catch(() => {}));
}

async function machineRemoveHub(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  const x = await machineAuth(req, env);
  await removeHub(env, ctx, fetcher, await hubOf(env, x.account_id, id));
  return new Response(null, { status: 204 });
}

async function webRemoveHub(req: Request, env: Env, ctx: Ctx, fetcher: Fetch, id: string): Promise<Response> {
  sameSite(req, env);
  const acct = await webAccount(req, env);
  if (!acct) return toLogin('/');
  await removeHub(env, ctx, fetcher, await hubOf(env, acct.id, id));
  return new Response(null, { status: 303, headers: { Location: '/' } });
}

// hubBootstrap asks a hub for a one-time credential for this computer's key,
// which it spends with the hub itself for a pool token.
async function hubBootstrap(req: Request, env: Env, fetcher: Fetch, id: string): Promise<Response> {
  const x = await machineAuth(req, env);
  const proof = await dpop(req, env);
  const h = await hubOf(env, x.account_id, id);
  if (x.client_jkt !== proof.jkt) await env.DB.prepare('UPDATE machines SET client_jkt = ? WHERE id = ?').bind(proof.jkt, x.id).run();
  const reply = await relayHub(env, fetcher, h, 'mint', { device: { id: machineClientId(x.id), name: x.name, jkt: proof.jkt } });
  if (reply.jkt !== proof.jkt || typeof reply.credential !== 'string' || typeof reply.expires_at !== 'number') {
    throw new HTTPError(502, 'bad_machine_reply', `${h.name} answered something that isn't a credential for this computer.`);
  }
  return json({ hub: hubJSON(h), credential: reply.credential, expiresAt: reply.expires_at, redeemUrl: h.url + HUB_REDEEM });
}
