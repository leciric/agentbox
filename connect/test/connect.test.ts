import { env } from 'cloudflare:test';
import { beforeEach, describe, expect, it } from 'vitest';
import { pkceS256, randomToken, verifyDPoP } from '../src/crypto';
import { cleanup, emailAllowed } from '../src/index';
import { FakeDevice, World, type Person } from './helpers';

const ana: Person = { githubId: 1, googleSub: 'g-1', email: 'ana@example.com' };
const bo: Person = { githubId: 2, googleSub: 'g-2', email: 'bo@example.com' };

let w: World;
beforeEach(async () => {
  w = new World();
  for (const t of ['hubs', 'hub_links', 'nonces', 'auth_codes', 'devices', 'link_requests', 'machines', 'web_sessions', 'identities', 'accounts']) {
    await env.DB.prepare(`DELETE FROM ${t}`).run();
  }
});

describe('signing in', () => {
  it('lands GitHub and Google under one verified address in the same account', async () => {
    await w.signIn('github', ana);
    await w.signIn('google', ana);
    await w.signIn('google', bo);
    const accounts = await env.DB.prepare('SELECT email FROM accounts ORDER BY email').all<{ email: string }>();
    expect(accounts.results.map((a) => a.email)).toEqual(['ana@example.com', 'bo@example.com']);
    const ids = await env.DB.prepare('SELECT provider, account_id FROM identities WHERE subject IN (?, ?)').bind('1', 'g-1').all<{ account_id: string }>();
    expect(new Set(ids.results.map((r) => r.account_id)).size).toBe(1);
  });

  it('refuses an address the provider has not verified', async () => {
    await expect(w.signIn('github', { ...ana, verified: false })).rejects.toThrow(/no verified email/);
    await expect(w.signIn('google', { ...ana, verified: false })).rejects.toThrow(/verified email/);
  });

  it('refuses a callback whose state is not the one it started', async () => {
    const res = await w.call('/auth/github/callback?code=x&state=wrong', { headers: { Cookie: '__Host-agentbox-connect-oauth=a.b.Lw' } });
    expect(await res.text()).toMatch(/try again/);
  });

  it('keeps sign-in to the allowed addresses when there is a list', () => {
    expect(emailAllowed({ ...env, ALLOWED_EMAILS: '' }, 'x@y.z')).toBe(true);
    expect(emailAllowed({ ...env, ALLOWED_EMAILS: 'a@b.c, @corp.dev' }, 'me@corp.dev')).toBe(true);
    expect(emailAllowed({ ...env, ALLOWED_EMAILS: 'a@b.c, @corp.dev' }, 'me@other.dev')).toBe(false);
  });

  it('refuses a form posted from another site', async () => {
    const cookie = await w.signIn('github', ana);
    const res = await w.call('/logout', { method: 'POST', headers: { Cookie: cookie, Origin: 'https://evil.test' } });
    expect(res.status).toBe(403);
  });
});

describe('linking a machine', () => {
  it('makes its tunnel and DNS record, and hands the token over once, to the daemon that asked', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie, 'Big box');
    expect(m.hostname).toMatch(/^ab-[a-z0-9]{10}\.example\.dev$/);
    expect(m.tunnelToken).toBe('token-for-tunnel-1');
    const config = w.cf.find((c) => c.path.endsWith('/configurations'))!.body as { config: { ingress: { hostname?: string; service: string }[] } };
    expect(config.config.ingress).toEqual([
      { hostname: m.hostname, service: 'http://127.0.0.1:7783', originRequest: { httpHostHeader: m.hostname } },
      { service: 'http_status:404' },
    ]);
    const dns = w.cf.find((c) => c.path.endsWith('/dns_records'))!.body as Record<string, unknown>;
    expect(dns).toMatchObject({ type: 'CNAME', name: m.hostname, content: 'tunnel-1.cfargotunnel.com', proxied: true });
    // The tunnel token isn't kept once collected.
    expect((await env.DB.prepare('SELECT COUNT(*) AS n FROM link_requests').first<{ n: number }>())!.n).toBe(0);
  });

  it('keeps the answer from a daemon without the PKCE verifier, and says pending until approved', async () => {
    const verifier = randomToken(32);
    const start = await w.call('/v1/link', {
      method: 'POST',
      body: JSON.stringify({ name: 'X', publicKey: (await (await import('./helpers')).FakeMachine.make()).publicKey, codeChallenge: await pkceS256(verifier) }),
    });
    const { linkId } = (await start.json()) as { linkId: string };
    const wrong = await w.call('/v1/link/token', { method: 'POST', body: JSON.stringify({ linkId, codeVerifier: randomToken(32) }) });
    expect(((await wrong.json()) as { error: string }).error).toBe('invalid_grant');
    const pending = await w.call('/v1/link/token', { method: 'POST', body: JSON.stringify({ linkId, codeVerifier: verifier }) });
    expect(((await pending.json()) as { error: string }).error).toBe('authorization_pending');
  });

  it('will not move a machine linked to one account into another', async () => {
    const a = await w.signIn('github', ana);
    const b = await w.signIn('github', bo);
    const m = await w.link(a);
    const verifier = randomToken(32);
    const start = await w.call('/v1/link', { method: 'POST', body: JSON.stringify({ name: 'X', publicKey: m.publicKey, codeChallenge: await pkceS256(verifier) }) });
    const { userCode } = (await start.json()) as { userCode: string };
    const res = await w.post('/link', b, { code: userCode, action: 'approve' });
    expect(res.status).toBe(409);
    expect(await res.text()).toMatch(/linked to another account/);
  });

  it('reuses the tunnel when the same machine links again to the same account', async () => {
    const a = await w.signIn('github', ana);
    const m = await w.link(a);
    const verifier = randomToken(32);
    const start = await w.call('/v1/link', { method: 'POST', body: JSON.stringify({ name: 'Renamed', publicKey: m.publicKey, codeChallenge: await pkceS256(verifier) }) });
    const s = (await start.json()) as { linkId: string; userCode: string };
    await w.post('/link', a, { code: s.userCode, action: 'approve' });
    const tok = (await (await w.call('/v1/link/token', { method: 'POST', body: JSON.stringify({ linkId: s.linkId, codeVerifier: verifier }) })).json()) as {
      machine: { id: string; name: string };
    };
    expect(tok.machine).toMatchObject({ id: m.id, name: 'Renamed' });
    expect(w.cf.filter((c) => c.method === 'POST' && c.path.endsWith('/cfd_tunnel'))).toHaveLength(1);
  });

  it('sends Cloudflare a tunnel secret in standard base64 that decodes to 32 bytes', async () => {
    await w.link(await w.signIn('github', ana));
    const call = w.cf.find((c) => c.method === 'POST' && c.path.endsWith('/cfd_tunnel'))!;
    const secret = (call.body as { tunnel_secret: string }).tunnel_secret;
    expect(secret).toMatch(/^[A-Za-z0-9+/]+={0,2}$/);
    expect(atob(secret)).toHaveLength(32);
  });

  it('authenticates the machine by its key, once per signature', async () => {
    const m = await w.link(await w.signIn('github', ana));
    const auth = await m.auth('POST', '/v1/machine/heartbeat');
    const ok = await w.call('/v1/machine/heartbeat', { method: 'POST', headers: { Authorization: auth }, body: '{"version":"2.0.0"}' });
    expect(ok.status).toBe(200);
    expect(((await ok.json()) as { machine: { version: string } }).machine.version).toBe('2.0.0');
    const again = await w.call('/v1/machine/heartbeat', { method: 'POST', headers: { Authorization: auth }, body: '{}' });
    expect(again.status).toBe(401);
    const other = await w.call('/v1/machine', { method: 'GET', headers: { Authorization: await m.auth('POST', '/v1/machine/heartbeat') } });
    expect(other.status).toBe(401);
  });

  it('unlinks itself, removing its tunnel and DNS record', async () => {
    const m = await w.link(await w.signIn('github', ana));
    const res = await w.call('/v1/machine', { method: 'DELETE', headers: { Authorization: await m.auth('DELETE', '/v1/machine') } });
    expect(res.status).toBe(204);
    const deletes = w.cf.filter((c) => c.method === 'DELETE').map((c) => c.path.replace(/^\/client\/v4/, ''));
    expect(deletes).toEqual([
      '/zones/757d62a8cac25f4afee2e1292ebf49bf/dns_records/dns-1',
      '/accounts/921780c2498e69b5713d09caf10566a3/cfd_tunnel/tunnel-1/connections',
      '/accounts/921780c2498e69b5713d09caf10566a3/cfd_tunnel/tunnel-1',
    ]);
    const after = await w.call('/v1/machine', { headers: { Authorization: await m.auth('GET', '/v1/machine') } });
    expect(after.status).toBe(404);
  });
});

describe('devices', () => {
  it('signs a device in with PKCE and binds its token to its DPoP key', async () => {
    const cookie = await w.signIn('google', ana);
    const d = await w.signInDevice(cookie);
    const me = await w.api(d, 'GET', '/v1/me');
    expect(me.status).toBe(200);
    expect(await me.json()).toMatchObject({ account: { email: 'ana@example.com' }, device: { name: 'Pixel', current: true } });
    // Another key can't use the token.
    const thief = await FakeDevice.make();
    const stolen = await w.call('/v1/me', { headers: { Authorization: `DPoP ${d.token}`, DPoP: await thief.proof('GET', 'https://connect.test/v1/me', d.token) } });
    expect(stolen.status).toBe(401);
    // Nor can a proof be replayed.
    const proof = await d.proof('GET', 'https://connect.test/v1/machines', d.token);
    expect((await w.api(d, 'GET', '/v1/machines', proof)).status).toBe(200);
    expect((await w.api(d, 'GET', '/v1/machines', proof)).status).toBe(401);
    // Nor one for another address.
    expect((await w.api(d, 'GET', '/v1/machines', await d.proof('GET', 'https://connect.test/v1/me', d.token))).status).toBe(401);
  });

  it('sends a signed-out browser to sign in first, and refuses redirect addresses it does not know', async () => {
    const q = `client_id=app&redirect_uri=${encodeURIComponent('agentbox://connect/callback')}&code_challenge=${await pkceS256('v'.repeat(43))}&state=s`;
    const res = await w.call(`/oauth/authorize?${q}`);
    expect(res.status).toBe(303);
    expect(res.headers.get('Location')).toMatch(/^\/login\?next=%2Foauth%2Fauthorize/);
    const bad = await w.call(`/oauth/authorize?${q.replace('agentbox', 'https%3A%2F%2Fevil.test')}`);
    expect(bad.status).toBe(400);
  });

  it('lists the account machines and gets a credential bound to the device key from the machine', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const d = await w.signInDevice(cookie);
    const list = (await (await w.api(d, 'GET', '/v1/machines')).json()) as { machines: { id: string; url: string }[] };
    expect(list.machines).toEqual([expect.objectContaining({ id: m.id, url: `https://${m.hostname}` })]);
    const res = await w.api(d, 'POST', `/v1/machines/${m.id}/bootstrap`);
    expect(res.status).toBe(200);
    expect(await res.json()).toMatchObject({ credential: 'cred-123', redeemUrl: `https://${m.hostname}/connect/redeem` });
    expect(m.seen[0]).toMatchObject({ op: 'mint', aud: m.id, sub: m.account, device: { id: d.id, jkt: d.jkt, name: 'Pixel' } });
  });

  it("refuses an answer not signed by the machine's key", async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const d = await w.signInDevice(cookie);
    m.forge = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify']) as CryptoKeyPair).privateKey;
    const res = await w.api(d, 'POST', `/v1/machines/${m.id}/bootstrap`);
    expect(res.status).toBe(502);
  });

  it("can't reach another account's machine", async () => {
    const m = await w.link(await w.signIn('github', ana));
    const d = await w.signInDevice(await w.signIn('github', bo));
    expect((await w.api(d, 'POST', `/v1/machines/${m.id}/bootstrap`)).status).toBe(404);
  });

  it('says a machine that is off is offline', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    w.machines.delete(m.hostname);
    const d = await w.signInDevice(cookie);
    const res = await w.api(d, 'POST', `/v1/machines/${m.id}/bootstrap`);
    expect(res.status).toBe(503);
    expect(((await res.json()) as { error: string }).error).toBe('machine_offline');
  });

  it('revokes a device, and tells the machines to end its sessions', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const d = await w.signInDevice(cookie);
    const other = await w.signInDevice(cookie, 'Laptop');
    expect((await w.api(other, 'DELETE', `/v1/devices/${d.id}`)).status).toBe(204);
    expect((await w.api(d, 'GET', '/v1/me')).status).toBe(401);
    expect(m.seen.at(-1)).toMatchObject({ op: 'revoke', device: { id: d.id, jkt: d.jkt } });
  });

  it('unlinks a machine from a device, telling the machine first', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const d = await w.signInDevice(cookie);
    expect((await w.api(d, 'DELETE', `/v1/machines/${m.id}`)).status).toBe(204);
    expect(m.seen.at(-1)).toMatchObject({ op: 'unlink' });
    const list = (await (await w.api(d, 'GET', '/v1/machines')).json()) as { machines: unknown[] };
    expect(list.machines).toEqual([]);
  });
});

describe('a computer reaching the others', () => {
  it("lists the account's other computers and gets a credential for one, bound to its own P-256 key", async () => {
    const cookie = await w.signIn('github', ana);
    const a = await w.link(cookie);
    const b = await w.link(cookie);
    const list = await w.call('/v1/machine/machines', { headers: { Authorization: await a.auth('GET', '/v1/machine/machines') } });
    expect(((await list.json()) as { machines: { id: string }[] }).machines.map((x) => x.id)).toEqual([b.id]);
    const key = await FakeDevice.make();
    const path = `/v1/machine/machines/${b.id}/bootstrap`;
    const res = await w.call(path, { method: 'POST', headers: { Authorization: await a.auth('POST', path), DPoP: await key.proof('POST', `https://connect.test${path}`) } });
    expect(res.status).toBe(200);
    expect(await res.json()).toMatchObject({ credential: 'cred-123', redeemUrl: `https://${b.hostname}/connect/redeem` });
    expect(b.seen.at(-1)).toMatchObject({ op: 'mint', device: { id: `machine_${a.id}`, jkt: key.jkt } });
  });

  it('needs both the signature and a proof, and reaches only its own account', async () => {
    const cookie = await w.signIn('github', ana);
    const a = await w.link(cookie);
    const b = await w.link(cookie);
    const stranger = await w.link(await w.signIn('github', bo));
    const key = await FakeDevice.make();
    const path = (id: string) => `/v1/machine/machines/${id}/bootstrap`;
    const noProof = await w.call(path(b.id), { method: 'POST', headers: { Authorization: await a.auth('POST', path(b.id)) } });
    expect(noProof.status).toBe(401);
    const noSig = await w.call(path(b.id), { method: 'POST', headers: { DPoP: await key.proof('POST', `https://connect.test${path(b.id)}`) } });
    expect(noSig.status).toBe(401);
    const other = await w.call(path(stranger.id), {
      method: 'POST',
      headers: { Authorization: await a.auth('POST', path(stranger.id)), DPoP: await key.proof('POST', `https://connect.test${path(stranger.id)}`) },
    });
    expect(other.status).toBe(404);
    expect(stranger.seen).toEqual([]);
  });

  it('tells the others to end its sessions when it is unlinked', async () => {
    const cookie = await w.signIn('github', ana);
    const a = await w.link(cookie);
    const b = await w.link(cookie);
    const key = await FakeDevice.make();
    const path = `/v1/machine/machines/${b.id}/bootstrap`;
    await w.call(path, { method: 'POST', headers: { Authorization: await a.auth('POST', path), DPoP: await key.proof('POST', `https://connect.test${path}`) } });
    expect((await w.call('/v1/machine', { method: 'DELETE', headers: { Authorization: await a.auth('DELETE', '/v1/machine') } })).status).toBe(204);
    await Promise.all(w.waits);
    expect(b.seen.at(-1)).toMatchObject({ op: 'revoke', device: { id: `machine_${a.id}`, jkt: key.jkt } });
  });
});

describe('housekeeping', () => {
  it('clears what has expired', async () => {
    await env.DB.prepare('INSERT INTO nonces (jti, expires_at) VALUES (?, ?), (?, ?)').bind('old', 1, 'new', 4_000_000_000).run();
    await cleanup(env.DB, 1000);
    const left = await env.DB.prepare('SELECT jti FROM nonces').all<{ jti: string }>();
    expect(left.results.map((r) => r.jti)).toEqual(['new']);
  });

  it('checks a DPoP proof is fresh', async () => {
    const d = await FakeDevice.make();
    const old = await d.proof('GET', 'https://x.test/a', undefined, Math.floor(Date.now() / 1000) - 600);
    await expect(verifyDPoP(old, 'GET', 'https://x.test/a', Math.floor(Date.now() / 1000))).rejects.toThrow(/too old/);
  });
});
