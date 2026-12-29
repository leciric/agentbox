import { env } from 'cloudflare:test';
import { beforeEach, describe, expect, it } from 'vitest';
import { hubURL, privateIP } from '../src/hubs';
import { FakeDevice, FakeHub, World, type Person } from './helpers';

const ana: Person = { githubId: 1, googleSub: 'g-1', email: 'ana@example.com' };
const bo: Person = { githubId: 2, googleSub: 'g-2', email: 'bo@example.com' };

let w: World;
beforeEach(async () => {
  w = new World();
  for (const t of ['hubs', 'hub_links', 'nonces', 'devices', 'link_requests', 'machines', 'web_sessions', 'identities', 'accounts']) {
    await env.DB.prepare(`DELETE FROM ${t}`).run();
  }
});

const body = async (res: Response) => (await res.json()) as Record<string, any>;

describe("a hub's address", () => {
  it('is https, on the internet, and not the service itself', () => {
    expect(hubURL(' https://Hub.Example.com/ ', env)).toBe('https://hub.example.com');
    expect(hubURL('https://example.com:8443/hub/', env)).toBe('https://example.com:8443/hub');
    for (const bad of [
      'hub', 'http://hub.example.com', 'ftp://hub.example.com', 'https://10.0.0.1', 'https://0x7f.1', 'https://2130706433', 'https://[::1]', 'https://localhost', 'https://hub.local',
      'https://db.internal', 'https://nas.home.arpa', 'https://hub.example.com.', 'https://a:b@hub.example.com', 'https://hub.example.com/?x=1', 'https://hub.example.com/#x',
      'https://connect.test', 'https://example.dev', 'https://ab-1.example.dev',
    ]) {
      expect(() => hubURL(bad, env), bad).toThrow();
    }
  });

  it('knows private addresses', () => {
    for (const ip of ['0.0.0.0', '10.1.2.3', '100.100.1.1', '127.0.0.1', '169.254.169.254', '172.20.0.1', '192.168.1.1', '224.0.0.1', '::1', 'fd00::1', 'fe80::1', '::ffff:10.0.0.1', '64:ff9b::a00:1', '2002:a00:1::', '2001::1']) {
      expect(privateIP(ip), ip).toBe(true);
    }
    for (const ip of ['1.1.1.1', '100.128.0.1', '172.32.0.1', '2606:4700::1111', '2001:4860:4860::8888']) expect(privateIP(ip), ip).toBe(false);
  });
});

describe('adding a hub', () => {
  it("needs the computer's account and the hub's admin, and keeps only its name, address and key", async () => {
    const m = await w.link(await w.signIn('github', ana));
    const h = await FakeHub.make();
    w.hubs.set('hub.example.com', h);
    const start = await body(await w.as(m, 'POST', '/v1/machine/hubs', { url: 'https://hub.example.com', name: 'Team' }));
    const approve = new URL(start.approveUrl);
    expect(approve.origin + approve.pathname).toBe('https://hub.example.com/hub/account');
    expect(approve.searchParams.get('service')).toBe('https://connect.test');
    // Nothing is on the account until the hub's side says so.
    expect((await body(await w.as(m, 'GET', '/v1/machine/hubs'))).hubs).toEqual([]);
    const code = approve.searchParams.get('code')!;
    const info = await body(await w.call('/v1/hub/link', { method: 'POST', body: JSON.stringify({ code }) }));
    expect(info).toMatchObject({ url: 'https://hub.example.com', name: 'Team', computer: 'Desk', account: { email: 'ana@example.com' } });
    // The claim is signed by the key it registers.
    const other = await FakeHub.make();
    const forged = await w.call('/v1/hub/link/claim', {
      method: 'POST', headers: { Authorization: await other.auth('POST', '/v1/hub/link/claim') }, body: JSON.stringify({ code, publicKey: h.publicKey }),
    });
    expect(forged.status).toBe(401);
    const claimed = await w.claimHub(h, code);
    expect(await body(claimed)).toMatchObject({ hub: { name: 'Team', url: 'https://hub.example.com' }, account: { email: 'ana@example.com' }, service: 'https://connect.test' });
    // Once.
    expect((await w.claimHub(other, code)).status).toBe(404);
    const row = (await env.DB.prepare('SELECT * FROM hubs').first<Record<string, unknown>>())!;
    expect(Object.keys(row).sort()).toEqual(['account_id', 'created_at', 'id', 'name', 'public_key', 'url']);
    // No tunnel is made for it: only the computer has one.
    expect(w.cf.filter((c) => c.method === 'POST' && c.path.endsWith('/cfd_tunnel'))).toHaveLength(1);
  });

  it('keeps the entry of a hub added again, and replaces one with another key', async () => {
    const m = await w.link(await w.signIn('github', ana));
    const h = await w.addHub(m);
    const id = h.id;
    await w.addHub(m, 'hub.example.com', 'Renamed');
    expect((await body(await w.as(m, 'GET', '/v1/machine/hubs'))).hubs).toEqual([expect.objectContaining({ id, name: 'Renamed' })]);
    w.hubs.set('hub.example.com', await FakeHub.make());
    const anew = await w.addHub(m);
    expect(anew.id).not.toBe(id);
    expect((await body(await w.as(m, 'GET', '/v1/machine/hubs'))).hubs).toHaveLength(1);
  });

  it('refuses what it should not call, without calling it', async () => {
    const m = await w.link(await w.signIn('github', ana));
    w.dns.set('rebind.example.com', ['10.0.0.8']);
    w.dns.set('rebind6.example.com', ['1.1.1.1', 'fd00::8']);
    for (const url of ['http://hub.example.com', 'https://192.168.0.2', 'https://rebind.example.com', 'https://rebind6.example.com']) {
      const res = await w.as(m, 'POST', '/v1/machine/hubs', { url });
      expect(res.status, url).toBe(400);
      expect((await body(res)).error).toBe('bad_hub_url');
    }
    expect(w.asked.filter((u) => u.includes('/v1/hub'))).toEqual([]);
  });

  it('says a hub is off, too old, or none, and follows no redirect', async () => {
    const m = await w.link(await w.signIn('github', ana));
    const add = async () => body(await w.as(m, 'POST', '/v1/machine/hubs', { url: 'https://hub.example.com' }));
    const h = await FakeHub.make();
    w.hubs.set('hub.example.com', h);
    h.info = { version: '0.30.0', claimed: true };
    expect(await add()).toMatchObject({ error: 'hub_too_old', message: expect.stringMatching(/update it/) });
    h.answer = () => { throw new Error('refused'); };
    expect((await add()).error).toBe('hub_offline');
    h.answer = () => new Response(null, { status: 302, headers: { Location: 'https://169.254.169.254/' } });
    expect((await add()).error).toBe('not_a_hub');
    h.answer = () => new Response('x'.repeat(100_000));
    expect((await add()).error).toBe('hub_offline');
    expect(w.asked.some((u) => u.includes('169.254'))).toBe(false);
  });
});

describe('a computer and a hub of its account', () => {
  it('gets a credential for its key from the hub itself, at its own address', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const h = await w.addHub(m);
    // One signed in after the hub was added, with the first one off.
    const later = await w.link(cookie, 'Laptop');
    const key = await FakeDevice.make();
    const res = await w.as(later, 'POST', `/v1/machine/hubs/${h.id}/bootstrap`, undefined, key);
    expect(res.status).toBe(200);
    expect(await body(res)).toMatchObject({ credential: 'cred-123', redeemUrl: 'https://hub.example.com/connect/account/redeem', hub: { id: h.id } });
    expect(h.seen.at(-1)).toMatchObject({ op: 'mint', aud: h.id, sub: h.account, device: { id: `machine_${later.id}`, name: 'Laptop', jkt: key.jkt } });
  });

  it('is only of its account, and only with a proof of its key', async () => {
    const m = await w.link(await w.signIn('github', ana));
    const h = await w.addHub(m);
    const stranger = await w.link(await w.signIn('github', bo));
    const path = `/v1/machine/hubs/${h.id}`;
    expect((await w.as(stranger, 'POST', `${path}/bootstrap`, undefined, await FakeDevice.make())).status).toBe(404);
    expect((await w.as(stranger, 'DELETE', path)).status).toBe(404);
    expect((await body(await w.as(stranger, 'GET', '/v1/machine/hubs'))).hubs).toEqual([]);
    expect((await w.as(m, 'POST', `${path}/bootstrap`)).status).toBe(401);
    expect(h.seen).toEqual([]);
  });

  it("refuses an answer that isn't the hub's, and says when it is off or refuses", async () => {
    const m = await w.link(await w.signIn('github', ana));
    const h = await w.addHub(m);
    const mint = async () => body(await w.as(m, 'POST', `/v1/machine/hubs/${h.id}/bootstrap`, undefined, await FakeDevice.make()));
    h.forge = (await FakeHub.make()).key;
    expect((await mint()).error).toBe('bad_machine_reply');
    h.answer = () => Response.json({ error: 'not on this hub' }, { status: 403 });
    expect(await mint()).toMatchObject({ error: 'hub_refused', message: 'Team hub refused: not on this hub' });
    h.answer = () => new Response('', { status: 503 });
    expect((await mint()).error).toBe('hub_offline');
  });
});

describe('ending access', () => {
  it('tells the hub when a computer is unlinked, and answers one that was off', async () => {
    const cookie = await w.signIn('github', ana);
    const a = await w.link(cookie, 'A');
    const b = await w.link(cookie, 'B');
    const h = await w.addHub(a);
    const computers = async () => (await body(await w.call('/v1/hub/computers', { headers: { Authorization: await h.auth('GET', '/v1/hub/computers') } }))).computers;
    expect(await computers()).toEqual([{ id: `machine_${a.id}`, name: 'A' }, { id: `machine_${b.id}`, name: 'B' }]);
    await w.as(b, 'DELETE', '/v1/machine');
    expect(h.seen.at(-1)).toMatchObject({ op: 'revoke', device: { id: `machine_${b.id}` } });
    h.answer = () => { throw new Error('off'); };
    expect((await w.post(`/machines/${a.id}/unlink`, cookie, {})).status).toBe(303);
    expect(await computers()).toEqual([]);
  });

  it('removes a hub from the account page, from a computer and from the hub', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie);
    const h = await w.addHub(m, 'hub.example.com', '<Team>');
    const pageText = await (await w.call('/', { headers: { Cookie: cookie } })).text();
    expect(pageText).toContain('&lt;Team&gt;');
    expect((await w.post(`/hubs/${h.id}/remove`, await w.signIn('github', bo), {})).status).toBe(404);
    expect((await w.post(`/hubs/${h.id}/remove`, cookie, {})).status).toBe(303);
    expect(h.seen.at(-1)).toMatchObject({ op: 'unlink', aud: h.id });
    const gone = await w.call('/v1/hub/computers', { headers: { Authorization: await h.auth('GET', '/v1/hub/computers') } });
    expect([gone.status, (await body(gone)).error]).toEqual([404, 'unlinked']);
    await w.addHub(m);
    expect((await w.as(m, 'DELETE', `/v1/machine/hubs/${h.id}`)).status).toBe(204);
    await w.addHub(m);
    expect((await w.call('/v1/hub', { method: 'DELETE', headers: { Authorization: await h.auth('DELETE', '/v1/hub') } })).status).toBe(204);
    expect((await body(await w.as(m, 'GET', '/v1/machine/hubs'))).hubs).toEqual([]);
  });

  it("takes a hub's signature once, and never as a computer's", async () => {
    const m = await w.link(await w.signIn('github', ana));
    const h = await w.addHub(m);
    const Authorization = await h.auth('GET', '/v1/hub/computers');
    expect((await w.call('/v1/hub/computers', { headers: { Authorization } })).status).toBe(200);
    expect((await w.call('/v1/hub/computers', { headers: { Authorization } })).status).toBe(401);
    expect((await w.call('/v1/machine', { headers: { Authorization: (await h.auth('GET', '/v1/machine')).replace('AgentBox-Hub', 'AgentBox-Machine') } })).status).toBe(404);
  });
});
