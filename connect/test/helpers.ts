// A fake world for the service: Cloudflare's API, GitHub, Google, and
// machines behind their tunnels, all answered by one fetch.

import { env } from 'cloudflare:test';
import { TYP_HUB_AUTH, TYP_MACHINE_AUTH, TYP_REPLY, b64url, jwkThumbprint, parseJWS, pkceS256, randomToken, sha256, signEd25519, verifyEd25519 } from '../src/crypto';
import { handle } from '../src/index';

const enc = new TextEncoder();

export interface Person {
  githubId: number;
  googleSub: string;
  email: string;
  verified?: boolean;
}

export class World {
  cf: { method: string; path: string; body: unknown }[] = [];
  people = new Map<string, Person>(); // provider code -> person
  machines = new Map<string, FakeMachine>(); // hostname -> machine
  hubs = new Map<string, FakeHub>(); // host -> hub
  dns = new Map<string, string[]>(); // host -> addresses, 203.0.114.7 unless set
  asked: string[] = []; // every address fetched but Cloudflare's API
  waits: Promise<unknown>[] = [];
  serviceKey = '';
  cfDown = false; // Cloudflare's API fails
  private tunnels = 0;

  fetch: typeof fetch = async (input, init) => {
    const req = new Request(input, init);
    const url = new URL(req.url);
    if (url.host === 'api.cloudflare.com') return this.cloudflare(req, url);
    this.asked.push(url.toString());
    if (url.host === 'cloudflare-dns.com') {
      const ips = this.dns.get(url.searchParams.get('name')!) ?? ['203.0.114.7'];
      const v6 = url.searchParams.get('type') === 'AAAA';
      return Response.json({ Answer: ips.filter((ip) => ip.includes(':') === v6).map((data) => ({ type: v6 ? 28 : 1, data })) });
    }
    const hub = this.hubs.get(url.host);
    if (hub) return hub.serve(req, url, this.serviceKey);
    if (url.host === 'github.com' && url.pathname === '/login/oauth/access_token') {
      const f = new URLSearchParams(new TextDecoder().decode(await req.arrayBuffer()));
      return Response.json({ access_token: `gh:${f.get('code')}` });
    }
    if (url.host === 'api.github.com') {
      const who = this.people.get((req.headers.get('Authorization') ?? '').replace('Bearer gh:', ''))!;
      if (url.pathname === '/user') return Response.json({ id: who.githubId, login: `gh${who.githubId}`, name: 'Some One', avatar_url: '' });
      return Response.json([{ email: who.email, primary: true, verified: who.verified !== false }]);
    }
    if (url.host === 'oauth2.googleapis.com') {
      const f = new URLSearchParams(new TextDecoder().decode(await req.arrayBuffer()));
      return Response.json({ access_token: `g:${f.get('code')}` });
    }
    if (url.host === 'openidconnect.googleapis.com') {
      const who = this.people.get((req.headers.get('Authorization') ?? '').replace('Bearer g:', ''))!;
      return Response.json({ sub: who.googleSub, email: who.email.toUpperCase(), email_verified: who.verified !== false, name: 'Some One' });
    }
    const m = this.machines.get(url.host);
    if (m && url.pathname === '/connect/relay') return m.relay(req, this.serviceKey);
    return new Response('nobody here', { status: 530 });
  };

  private async cloudflare(req: Request, url: URL): Promise<Response> {
    const body = req.body ? await req.json().catch(() => null) : null;
    this.cf.push({ method: req.method, path: url.pathname, body });
    if (this.cfDown) return Response.json({ success: false, errors: [{ code: 10000, message: 'down' }], result: null }, { status: 500 });
    const ok = (result: unknown) => Response.json({ success: true, errors: [], result });
    if (req.method === 'POST' && url.pathname.endsWith('/cfd_tunnel')) {
      // Like Cloudflare: tunnel_secret must be standard base64 of at least 32 bytes.
      const secret = (body as { tunnel_secret?: unknown } | null)?.tunnel_secret;
      if (typeof secret !== 'string' || !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(secret) || atob(secret).length < 32) {
        return Response.json({ success: false, errors: [{ code: 1030, message: 'Could not parse input. Json deserialize error: Invalid symbol 45' }], result: null }, { status: 400 });
      }
      return ok({ id: `tunnel-${++this.tunnels}` });
    }
    if (req.method === 'POST' && url.pathname.endsWith('/dns_records')) return ok({ id: `dns-${this.tunnels}` });
    if (req.method === 'GET' && url.pathname.endsWith('/token')) return ok(`token-for-${url.pathname.split('/')[6]}`);
    return ok({});
  }

  ctx = { waitUntil: (p: Promise<unknown>) => void this.waits.push(p) };

  async call(path: string, init: RequestInit = {}): Promise<Response> {
    const res = await handle(new Request(`https://connect.test${path}`, init), env, this.ctx, this.fetch);
    await Promise.allSettled(this.waits.splice(0));
    return res;
  }

  // signIn signs a browser in with provider as person, and returns its cookie.
  async signIn(provider: 'github' | 'google', person: Person): Promise<string> {
    const start = await this.call(`/auth/${provider}?next=/`);
    const oauthCookie = start.headers.get('Set-Cookie')!.split(';')[0];
    const state = new URL(start.headers.get('Location')!).searchParams.get('state')!;
    const code = randomToken(8);
    this.people.set(code, person);
    const done = await this.call(`/auth/${provider}/callback?code=${code}&state=${state}`, { headers: { Cookie: oauthCookie } });
    const session = done.headers.getSetCookie().find((c) => c.trim().startsWith('__Host-agentbox-connect=') && !c.includes('Max-Age=0'));
    if (!session) throw new Error(`sign-in failed: ${done.status} ${await done.text()}`);
    return session.trim().split(';')[0];
  }

  post(path: string, cookie: string, form: Record<string, string>): Promise<Response> {
    return this.call(path, {
      method: 'POST',
      headers: { Cookie: cookie, Origin: 'https://connect.test', 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams(form).toString(),
    });
  }

  // link links a new fake machine to the account cookie is signed in to.
  async link(cookie: string, name = 'Desk'): Promise<FakeMachine> {
    const m = await FakeMachine.make();
    const verifier = randomToken(32);
    const start = await this.call('/v1/link', {
      method: 'POST',
      body: JSON.stringify({ name, publicKey: m.publicKey, codeChallenge: await pkceS256(verifier), version: '1.2.3' }),
    });
    const s = (await start.json()) as { linkId: string; userCode: string };
    const approve = await this.post('/link', cookie, { code: s.userCode, action: 'approve' });
    if (approve.status !== 200) throw new Error(`approve: ${approve.status} ${await approve.text()}`);
    const tok = await this.call('/v1/link/token', { method: 'POST', body: JSON.stringify({ linkId: s.linkId, codeVerifier: verifier }) });
    const t = (await tok.json()) as { machine: { id: string; hostname: string }; account: { id: string }; tunnelToken: string; serviceKey: string };
    m.id = t.machine.id;
    m.hostname = t.machine.hostname;
    m.account = t.account.id;
    m.tunnelToken = t.tunnelToken;
    this.serviceKey = t.serviceKey;
    this.machines.set(m.hostname, m);
    return m;
  }

  // as makes a signed call to the service as a machine, with a DPoP proof of
  // key when there is one.
  async as(m: FakeMachine, method: string, path: string, body?: unknown, key?: FakeDevice): Promise<Response> {
    return this.call(path, {
      method,
      headers: { Authorization: await m.auth(method, path), ...(key ? { DPoP: await key.proof(method, `https://connect.test${path}`) } : {}) },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  }

  // addHub registers a new fake hub at host from computer m, as its admin
  // allows it.
  async addHub(m: FakeMachine, host = 'hub.example.com', name = 'Team hub'): Promise<FakeHub> {
    const h = this.hubs.get(host) ?? (await FakeHub.make());
    this.hubs.set(host, h);
    const start = (await (await this.as(m, 'POST', '/v1/machine/hubs', { url: `https://${host}/`, name })).json()) as { approveUrl: string };
    const code = new URL(start.approveUrl).searchParams.get('code')!;
    const res = await this.claimHub(h, code);
    if (res.status !== 200) throw new Error(`claim: ${res.status} ${await res.text()}`);
    const c = (await res.json()) as { hub: { id: string }; account: { id: string } };
    h.id = c.hub.id;
    h.account = c.account.id;
    return h;
  }

  async claimHub(h: FakeHub, code: string): Promise<Response> {
    return this.call('/v1/hub/link/claim', { method: 'POST', headers: { Authorization: await h.auth('POST', '/v1/hub/link/claim') }, body: JSON.stringify({ code, publicKey: h.publicKey }) });
  }

  // signInDevice runs the PKCE sign-in for a new device.
  async signInDevice(cookie: string, name = 'Pixel'): Promise<FakeDevice> {
    const d = await FakeDevice.make();
    const verifier = randomToken(32);
    const params = {
      response_type: 'code',
      client_id: 'agentbox-mobile',
      redirect_uri: 'agentbox://connect/callback',
      code_challenge: await pkceS256(verifier),
      code_challenge_method: 'S256',
      state: 'st',
      device_name: name,
    };
    const res = await this.post('/oauth/authorize', cookie, { ...params, decision: 'allow' });
    const back = new URL(res.headers.get('Location')!);
    if (back.searchParams.get('state') !== 'st') throw new Error('state lost');
    const tok = await this.call('/oauth/token', {
      method: 'POST',
      headers: { DPoP: await d.proof('POST', 'https://connect.test/oauth/token') },
      body: JSON.stringify({
        grant_type: 'authorization_code',
        code: back.searchParams.get('code')!,
        code_verifier: verifier,
        redirect_uri: params.redirect_uri,
        client_id: params.client_id,
      }),
    });
    const t = (await tok.json()) as { access_token: string; device: { id: string } };
    if (!t.access_token) throw new Error(`token: ${JSON.stringify(t)}`);
    d.token = t.access_token;
    d.id = t.device.id;
    return d;
  }

  async api(d: FakeDevice, method: string, path: string, proof?: string): Promise<Response> {
    return this.call(path, {
      method,
      headers: { Authorization: `DPoP ${d.token}`, DPoP: proof ?? (await d.proof(method, `https://connect.test${path}`, d.token)) },
    });
  }
}

export class FakeMachine {
  id = '';
  hostname = '';
  account = '';
  tunnelToken = '';
  seen: Record<string, unknown>[] = [];
  // Set to make the machine answer with someone else's key.
  forge?: CryptoKey;

  constructor(
    readonly key: CryptoKey,
    readonly publicKey: string,
  ) {}

  static async make(): Promise<FakeMachine> {
    const kp = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
    const raw = (await crypto.subtle.exportKey('raw', kp.publicKey)) as ArrayBuffer;
    return new FakeMachine(kp.privateKey, b64url(raw));
  }

  async relay(req: Request, serviceKey: string): Promise<Response> {
    const p = await verifyEd25519(new TextDecoder().decode(await req.arrayBuffer()), 'agentbox-relay+jwt', serviceKey);
    if (p.aud !== this.id || p.sub !== this.account) return Response.json({ error: 'not mine' }, { status: 403 });
    this.seen.push(p);
    const device = p.device as { jkt: string } | undefined;
    const reply = await signEd25519(this.forge ?? this.key, TYP_REPLY, {
      iss: this.id,
      aud: 'https://connect.test',
      in_reply_to: p.jti,
      iat: Math.floor(Date.now() / 1000),
      op: p.op,
      ...(p.op === 'mint' ? { credential: 'cred-123', expires_at: Math.floor(Date.now() / 1000) + 120, jkt: device?.jkt } : {}),
    });
    return new Response(reply, { headers: { 'Content-Type': 'application/jwt' } });
  }

  // auth is the Authorization header for the machine's own requests.
  async auth(method: string, path: string, jti = randomToken(12)): Promise<string> {
    const jws = await signEd25519(this.key, TYP_MACHINE_AUTH, {
      iss: this.id,
      aud: 'https://connect.test',
      htm: method,
      htu: `https://connect.test${path}`,
      iat: Math.floor(Date.now() / 1000),
      jti,
    });
    return `AgentBox-Machine ${jws}`;
  }
}

// A hub, as it answers the service at its own address.
export class FakeHub extends FakeMachine {
  info: unknown = { version: '1.0.0', claimed: true, accounts: true };
  answer?: () => Response;

  static override async make(): Promise<FakeHub> {
    const m = await FakeMachine.make();
    return new FakeHub(m.key, m.publicKey);
  }

  async serve(req: Request, url: URL, serviceKey: string): Promise<Response> {
    if (this.answer) return this.answer();
    if (url.pathname === '/v1/hub') return Response.json(this.info);
    if (url.pathname === '/connect/account/relay') return this.relay(req, serviceKey);
    return new Response('nothing here', { status: 404 });
  }

  override async auth(method: string, path: string, jti = randomToken(12)): Promise<string> {
    const claims = { iss: this.id, aud: 'https://connect.test', htm: method, htu: `https://connect.test${path}`, iat: Math.floor(Date.now() / 1000), jti };
    return `AgentBox-Hub ${await signEd25519(this.key, TYP_HUB_AUTH, claims)}`;
  }
}

export class FakeDevice {
  token = '';
  id = '';
  constructor(
    readonly kp: CryptoKeyPair,
    readonly jwk: JsonWebKey,
    readonly jkt: string,
  ) {}

  static async make(): Promise<FakeDevice> {
    const kp = (await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign', 'verify'])) as CryptoKeyPair;
    const jwk = (await crypto.subtle.exportKey('jwk', kp.publicKey)) as JsonWebKey;
    return new FakeDevice(kp, { kty: 'EC', crv: 'P-256', x: jwk.x, y: jwk.y }, await jwkThumbprint(jwk));
  }

  async proof(htm: string, htu: string, accessToken?: string, iat = Math.floor(Date.now() / 1000)): Promise<string> {
    const h = b64url(enc.encode(JSON.stringify({ typ: 'dpop+jwt', alg: 'ES256', jwk: this.jwk })));
    const payload: Record<string, unknown> = { htm, htu, iat, jti: randomToken(12) };
    if (accessToken) payload.ath = await sha256(accessToken);
    const p = b64url(enc.encode(JSON.stringify(payload)));
    const sig = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, this.kp.privateKey, enc.encode(`${h}.${p}`));
    return `${h}.${p}.${b64url(sig)}`;
  }
}

export { parseJWS };
