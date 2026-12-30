import { env } from 'cloudflare:test';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { DELETE_FRESH, retryTeardowns } from '../src/deletion';
import { handle } from '../src/index';
import { FakeDevice, World, type FakeHub, type FakeMachine, type Person } from './helpers';

const ana: Person = { githubId: 71001, googleSub: 'g-ana-71001', email: 'ana@example.com' };
const bo: Person = { githubId: 72002, googleSub: 'g-bo-72002', email: 'bo@example.com' };

const tables = async () =>
  (await env.DB.prepare("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '\\_cf%' ESCAPE '\\' AND name != 'd1_migrations'").all<{ name: string }>()).results.map((r) => r.name);

// dump is every row of every table, whatever tables there are.
async function dump(): Promise<Record<string, string[]>> {
  const out: Record<string, string[]> = {};
  for (const t of await tables()) out[t] = (await env.DB.prepare(`SELECT * FROM ${t}`).all()).results.map((r) => JSON.stringify(r));
  return out;
}

let w: World;
beforeEach(async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  w = new World();
  const all = await tables();
  // Those others refer to last.
  for (const t of [...all.filter((x) => x !== 'accounts'), 'accounts']) await env.DB.prepare(`DELETE FROM ${t}`).run();
});

interface Someone {
  cookie: string;
  id: string;
  machines: FakeMachine[];
  hub: FakeHub;
  phone: FakeDevice;
  marks: string[]; // what would say a row is theirs
}

// settle gives a person something in every table that can hold it.
async function settle(p: Person, name: string): Promise<Someone> {
  await w.signIn('google', p);
  const cookie = await w.signIn('github', p);
  const desk = await w.link(cookie, `${name}-desk`);
  const laptop = await w.link(cookie, `${name}-laptop`);
  const hub = await w.addHub(desk, `${name}.hub.example.com`, `${name}-hub`);
  const phone = await w.signInDevice(cookie, `${name}-phone`);
  const client = await FakeDevice.make();
  expect((await w.as(laptop, 'POST', `/v1/machine/machines/${desk.id}/bootstrap`, undefined, client)).status).toBe(200);
  await w.api(phone, 'GET', '/v1/machines');
  await w.call('/v1/hub/computers', { headers: { Authorization: await hub.auth('GET', '/v1/hub/computers') } });
  const id = desk.account;
  const later = 9_999_999_999;
  await env.DB.batch([
    env.DB.prepare('INSERT INTO auth_codes VALUES (?, ?, ?, ?, ?, ?, ?)').bind(`${name}-code`, id, 'app', 'agentbox://connect', 'c', `${name}-pixel`, later),
    env.DB.prepare('INSERT INTO hub_links VALUES (?, ?, ?, ?, ?, ?)').bind(`${name}-link`, id, 'https://x.example.com', `${name}-new`, 'pc', later),
    env.DB.prepare("INSERT INTO link_requests (id, user_code, code_challenge, name, public_key, status, account_id, machine_id, tunnel_token, created_at, expires_at) VALUES (?, ?, 'c', ?, ?, 'approved', ?, ?, 'secret', 0, ?)")
      .bind(`${name}-lr`, `${name}-uc`, `${name}-desk`, desk.publicKey, id, desk.id, later),
  ]);
  return {
    cookie, id, machines: [desk, laptop], hub, phone,
    marks: [id, p.email, String(p.githubId), p.googleSub, `${name}-`, desk.id, laptop.id, hub.id, phone.id, phone.jkt, client.jkt, desk.publicKey, laptop.publicKey, hub.publicKey],
  };
}

const PATH = '/delete-account';
const confirmed = (s: { id: string }, extra: Record<string, string> = {}) => ({ account: s.id, confirm: 'yes', ...extra });
const holding = (rows: Record<string, string[]>, marks: string[]) =>
  Object.entries(rows).filter(([, r]) => r.some((x) => marks.some((m) => x.includes(m)))).map(([t]) => t).sort();

describe('deleting an account', () => {
  it('removes every trace of it, signs its computers and hubs out, and touches nobody else', async () => {
    const b = await settle(bo, 'bo');
    const before = await dump();
    const a = await settle(ana, 'ana');
    // A table left out here holds nothing of an account, or needs a line in settle and deleteAccountRows.
    expect(holding(await dump(), a.marks)).toEqual((await tables()).filter((t) => t !== 'tunnel_teardowns').sort());

    const res = await w.post(PATH, a.cookie, confirmed(a));
    expect(res.status).toBe(200);
    expect(await res.text()).toContain('Your account is deleted');
    expect(res.headers.get('Set-Cookie')).toMatch(/agentbox-connect=;.*Max-Age=0/);

    const after = await dump();
    expect(holding(after, a.marks)).toEqual([]);
    expect(after).toEqual(before);
    for (const m of a.machines) {
      expect(m.seen.at(-1)).toMatchObject({ op: 'unlink', reason: 'account_deleted', sub: a.id });
      const gone = await w.as(m, 'POST', '/v1/machine/heartbeat', {});
      expect([gone.status, ((await gone.json()) as { error: string }).error]).toEqual([404, 'unlinked']);
    }
    expect(a.hub.seen.at(-1)).toMatchObject({ op: 'unlink', aud: a.hub.id });
    expect((await w.call('/v1/hub/computers', { headers: { Authorization: await a.hub.auth('GET', '/v1/hub/computers') } })).status).toBe(404);
    expect((await w.api(a.phone, 'GET', '/v1/machines')).status).toBe(401);
    // Its tunnels: live connections cut, then the tunnel and its name.
    const removed = w.cf.filter((c) => c.method === 'DELETE').map((c) => c.path.split('/').slice(-2).join('/'));
    expect(removed.sort()).toEqual(['cfd_tunnel/tunnel-3', 'cfd_tunnel/tunnel-4', 'dns_records/dns-3', 'dns_records/dns-4', 'tunnel-3/connections', 'tunnel-4/connections']);

    expect((await w.as(b.machines[0], 'POST', '/v1/machine/heartbeat', {})).status).toBe(200);
    expect((await w.api(b.phone, 'GET', '/v1/machines')).status).toBe(200);
    expect(b.hub.seen.some((r) => r.op === 'unlink')).toBe(false);
  });

  it('leaves the account whole when the database fails, and deletes it on the next try', async () => {
    const a = await settle(ana, 'ana');
    const before = holding(await dump(), a.marks);
    const broken = { ...env, DB: new Proxy(env.DB, { get: (db, k) => (k === 'batch' ? () => Promise.reject(new Error('D1 is down')) : (Reflect.get(db, k) as (...x: unknown[]) => unknown).bind(db)) }) };
    const req = () =>
      new Request(`https://connect.test${PATH}`, { method: 'POST', headers: { Cookie: a.cookie, Origin: 'https://connect.test' }, body: new URLSearchParams(confirmed(a)) });
    expect((await handle(req(), broken, w.ctx, w.fetch)).status).toBe(500);
    expect(holding(await dump(), a.marks)).toEqual(before);
    expect(a.machines[0].seen.some((r) => r.op === 'unlink')).toBe(false);
    expect((await w.post(PATH, a.cookie, confirmed(a))).status).toBe(200);
    expect(holding(await dump(), a.marks)).toEqual([]);
  });

  it('is done with everything off and Cloudflare failing, and removes the tunnels later', async () => {
    const a = await settle(ana, 'ana');
    w.machines.clear();
    a.hub.answer = () => { throw new Error('off'); };
    w.cfDown = true;
    expect((await w.post(PATH, a.cookie, confirmed(a))).status).toBe(200);
    const left = await dump();
    expect(holding(left, a.marks)).toEqual([]);
    expect(left.tunnel_teardowns).toHaveLength(2);
    await retryTeardowns(env, w.fetch, 100);
    expect((await dump()).tunnel_teardowns).toHaveLength(2);
    w.cfDown = false;
    await retryTeardowns(env, w.fetch, 200);
    expect((await dump()).tunnel_teardowns).toEqual([]);
    // Asked again, having lost the answer: with the old cookie, and by opening the page again.
    const again = await w.post(PATH, a.cookie, confirmed(a, { redirect: 'agentbox://connect', state: 's' }));
    expect([again.status, again.headers.get('Location')]).toEqual([303, 'agentbox://connect?deleted=1&state=s']);
    const opened = await (await w.call(`${PATH}?account=${a.id}&redirect=agentbox://connect&state=s`)).text();
    expect(opened).toContain('Your account is deleted');
    expect(opened).toContain('href="agentbox://connect?deleted=1&amp;state=s"');
  });
});

describe('who may delete it', () => {
  it('refuses anyone but its owner, signed in just now, from this site, having confirmed', async () => {
    const a = await settle(ana, 'ana');
    const other = await w.signIn('github', bo);
    const before = holding(await dump(), a.marks);
    const status = async (cookie: string, form: Record<string, string>) => (await w.post(PATH, cookie, form)).status;
    expect(await status('', confirmed(a))).toBe(401);
    expect(await status(other, confirmed(a))).toBe(403);
    expect(await status(a.cookie, { account: a.id })).toBe(400);
    expect(await status(a.cookie, { confirm: 'yes' })).toBe(400);
    const evil = await w.call(PATH, { method: 'POST', headers: { Cookie: a.cookie, Origin: 'https://evil.test' }, body: new URLSearchParams(confirmed(a)) });
    expect(evil.status).toBe(403);
    // A signed-in phone's token isn't a recent sign-in.
    const token = await w.call(PATH, { method: 'POST', headers: { Authorization: `DPoP ${a.phone.token}`, Origin: 'https://connect.test' }, body: new URLSearchParams(confirmed(a)) });
    expect(token.status).toBe(401);
    await env.DB.prepare('UPDATE web_sessions SET created_at = created_at - ? WHERE account_id = ?').bind(DELETE_FRESH + 5, a.id).run();
    expect(await status(a.cookie, confirmed(a))).toBe(403);
    expect(await (await w.call(PATH, { headers: { Cookie: a.cookie } })).text()).toContain('sign in again');
    expect(holding(await dump(), a.marks)).toEqual(before);
    expect(a.machines[0].seen.some((r) => r.op === 'unlink')).toBe(false);
  });
});

describe('the page', () => {
  it('explains deletion to anyone, and asks to sign in', async () => {
    const res = await w.call(PATH);
    const text = await res.text();
    expect(res.status).toBe(200);
    expect(text).toContain('What is deleted');
    expect(text).toContain('What stays');
    expect(text).toContain('href="/auth/google?next=%2Fdelete-account"');
    const known = await w.call('/.well-known/agentbox-connect');
    expect(known.headers.get('Access-Control-Allow-Origin')).toBe('*');
    const d = (await known.json()) as Record<string, string>;
    expect(d.account_deletion_endpoint).toBe('https://connect.test/delete-account');
  });

  it('names what goes, and goes back only to an app', async () => {
    const cookie = await w.signIn('github', ana);
    const m = await w.link(cookie, '<ana>-desk');
    const open = async (q: string) => (await w.call(`${PATH}?${q}`, { headers: { Cookie: cookie } })).text();
    const text = await open(`account=${m.account}&redirect=agentbox://connect&state=st`);
    expect(text).toContain('&lt;ana&gt;-desk');
    expect(text).toContain('name="redirect" value="agentbox://connect"');
    expect(await open('redirect=https://evil.test/')).not.toContain('evil.test');
    expect(await open('redirect=http://localhost:8081/connect')).toContain('value="http://localhost:8081/connect"');
    await w.signIn('github', bo);
    const { id } = (await env.DB.prepare("SELECT id FROM accounts WHERE email = 'bo@example.com'").first<{ id: string }>())!;
    expect(await open(`account=${id}`)).toContain("which isn't the account the app is signed in to");
  });

  it('never makes an account by signing in to delete one', async () => {
    const signInFor = async (p: Person) => {
      const start = await w.call(`/auth/github?next=${encodeURIComponent(PATH)}`);
      const to = new URL(start.headers.get('Location')!);
      expect(to.searchParams.get('prompt')).toBe('select_account');
      w.people.set('code', p);
      return w.call(`/auth/github/callback?code=code&state=${to.searchParams.get('state')}`, { headers: { Cookie: start.headers.get('Set-Cookie')!.split(';')[0] } });
    };
    const res = await signInFor(ana);
    expect(await res.text()).toContain('nothing to delete');
    expect(res.headers.get('Set-Cookie')).toBeNull();
    expect((await dump()).accounts).toEqual([]);
    await w.signIn('google', ana);
    const known = await signInFor(ana);
    expect([known.status, known.headers.get('Location')]).toEqual([303, PATH]);
  });
});

it('tries again a tunnel left behind by an unlinked computer', async () => {
  const cookie = await w.signIn('github', ana);
  const m = await w.link(cookie);
  w.cfDown = true;
  await w.post(`/machines/${m.id}/unlink`, cookie, {});
  expect((await dump()).tunnel_teardowns).toHaveLength(1);
  w.cfDown = false;
  await retryTeardowns(env, w.fetch, 1);
  expect((await dump()).tunnel_teardowns).toEqual([]);
});
