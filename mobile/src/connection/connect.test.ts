import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { p256 } from '@noble/curves/nist.js';
// The service's own check of a proof, so the two can't drift apart. Loaded
// by a path tsc doesn't follow: connect/ is typed for Workers, not this app.
const servicePath = '../../../connect/src/crypto.ts';
const { jwkThumbprint, verifyDPoP } = (await import(servicePath)) as {
  jwkThumbprint: (jwk: Record<string, string>) => Promise<string>;
  verifyDPoP: (proof: string | null, method: string, url: string, now: number, token?: string) => Promise<{ jkt: string; jti: string }>;
};
import { authorizeURL, base64url, Client, deletionPage, deletionURL, discoverService, dpopProof, fromBase64url, newDeviceKey, normalizeService, originOf, parseRedirect, pkceChallenge, redeem, saysDeleted, sortMachines, thumbprint, waiting, type Machine } from './connect.ts';

const key = newDeviceKey(new Uint8Array(randomBytes(48)));

test('base64url round-trips and is what Node spells', () => {
  for (let n = 0; n < 40; n++) {
    const bytes = new Uint8Array(n).map((_, i) => (i * 37 + n) & 255);
    assert.equal(base64url(bytes), Buffer.from(bytes).toString('base64url'), String(n));
    assert.deepEqual(fromBase64url(base64url(bytes)), bytes);
  }
  const verifier = 'x'.repeat(64);
  assert.equal(pkceChallenge(verifier), createHash('sha256').update(verifier).digest('base64url'));
});

test('the service accepts the phone\'s proofs, and knows the key by the same thumbprint', async () => {
  const url = 'https://connect.example/v1/machines';
  const now = Date.now();
  const proof = dpopProof(key, { method: 'get', url: `${url}?x=1`, token: 'tok', jti: 'jti-12345678', now });
  const got = await verifyDPoP(proof, 'GET', url, Math.floor(now / 1000), 'tok');
  assert.equal(got.jkt, thumbprint(key));
  assert.equal(got.jkt, await jwkThumbprint({ kty: 'EC', crv: 'P-256', x: key.x, y: key.y }));
  assert.equal(got.jti, 'jti-12345678');
  // For another token, method or address, or without the token it was made for: refused.
  await assert.rejects(verifyDPoP(proof, 'GET', url, Math.floor(now / 1000), 'other'));
  await assert.rejects(verifyDPoP(proof, 'POST', url, Math.floor(now / 1000), 'tok'));
  await assert.rejects(verifyDPoP(proof, 'GET', 'https://connect.example/v1/devices', Math.floor(now / 1000), 'tok'));
  // Without a token (signing in, redeeming), there's no ath.
  const bare = dpopProof(key, { method: 'POST', url: 'https://ab-x.example/connect/redeem', jti: 'jti-abcdefgh', now });
  assert.equal(JSON.parse(Buffer.from(bare.split('.')[1], 'base64url').toString()).ath, undefined);
  await verifyDPoP(bare, 'POST', 'https://ab-x.example/connect/redeem', Math.floor(now / 1000));
});

test('the sign-in page and where it comes back to', () => {
  const u = new URL(authorizeURL('https://connect.example', { redirect: 'agentbox://connect', state: 's1', challenge: 'c1', deviceName: 'Pixel 9' }));
  assert.equal(u.pathname, '/oauth/authorize');
  assert.equal(u.searchParams.get('response_type'), 'code');
  assert.equal(u.searchParams.get('client_id'), 'agentbox-mobile');
  assert.equal(u.searchParams.get('redirect_uri'), 'agentbox://connect');
  assert.equal(u.searchParams.get('code_challenge_method'), 'S256');
  assert.equal(u.searchParams.get('device_name'), 'Pixel 9');
  assert.deepEqual(parseRedirect('agentbox://connect?code=abc&state=s1', 's1'), { code: 'abc' });
  assert.deepEqual(parseRedirect('agentbox://connect?code=abc&state=s2', 's1'), { error: 'state' });
  assert.deepEqual(parseRedirect('agentbox://connect?error=access_denied&state=s1', 's1'), { error: 'access_denied' });
  assert.equal(normalizeService('connect.example/'), 'https://connect.example');
  assert.equal(normalizeService('http://localhost:8787'), 'http://localhost:8787');
  assert.equal(normalizeService('ftp://x'), null);
  // A hub serves Connect under its own address.
  assert.equal(normalizeService('hub.example.com/connect/'), 'https://hub.example.com/connect');
});

test('the phone makes the proof the computers check (internal/connect/testdata/vectors.json)', async () => {
  const { fromPhone: v } = JSON.parse(readFileSync(new URL('../../../internal/connect/testdata/vectors.json', import.meta.url), 'utf8')) as {
    fromPhone: { iat: number; d: string; jti: string; jkt: string; dpop: string };
  };
  const pub = p256.getPublicKey(fromBase64url(v.d), false);
  const k = { d: v.d, x: base64url(pub.slice(1, 33)), y: base64url(pub.slice(33, 65)) };
  assert.equal(thumbprint(k), v.jkt);
  assert.equal(dpopProof(k, { method: 'POST', url: 'https://ab-m1.example.dev/connect/redeem', jti: v.jti, now: v.iat * 1000 }), v.dpop);
});

test('computers seen lately come first', () => {
  const m = (name: string, lastSeenAt: number | null): Machine => ({ id: name, name, hostname: `${name}.example`, url: `https://${name}.example`, lastSeenAt });
  assert.deepEqual(sortMachines([m('b', 1), m('a', 1), m('c', 9), m('d', null)]).map((x) => x.name), ['c', 'a', 'b', 'd']);
});

test('the client signs each call with a fresh proof, and reads refusals', async () => {
  const seen: { url: string; auth: string | null; proof: string | null }[] = [];
  const fake = (async (input: string | URL | Request, init?: RequestInit) => {
    const h = new Headers(init?.headers);
    seen.push({ url: String(input), auth: h.get('Authorization'), proof: h.get('DPoP') });
    if (String(input).endsWith('/bootstrap')) return new Response(JSON.stringify({ error: 'machine_offline', message: 'mac is off' }), { status: 503 });
    if (String(input).includes('/redeem')) return new Response(JSON.stringify({ error: 'approve 1234', approvalRequired: true, approvalCode: '1234' }), { status: 403 });
    return Response.json({ machines: [{ id: 'm1', name: 'mac', hostname: 'ab-m1.example', url: 'https://ab-m1.example' }] });
  }) as typeof fetch;
  let n = 0;
  const c = new Client('https://connect.example', key, 'tok', () => `jti-${String(++n).padStart(8, '0')}`, fake);
  assert.equal((await c.machines())[0].id, 'm1');
  assert.equal(seen[0].auth, 'DPoP tok');
  await verifyDPoP(seen[0].proof, 'GET', 'https://connect.example/v1/machines', Math.floor(Date.now() / 1000), 'tok');
  await assert.rejects(c.bootstrap('m1'), (e: Error & { status?: number; code?: string }) => e.status === 503 && e.code === 'machine_offline' && e.message === 'mac is off');
  await assert.rejects(redeem(key, 'https://ab-m1.example/connect/redeem', 'cred', 'jti-redeem01', fake), (e: Error & { body?: Record<string, unknown> }) => e.body?.approvalRequired === true && e.body?.approvalCode === '1234');
});

test('a computer holding this phone back says how long, and the refresh waits that long', async () => {
  const fake = (async () =>
    new Response(JSON.stringify({ error: 'too many wrong AgentBox Connect credentials from this address: try again in a few minutes' }), {
      status: 429,
      headers: { 'Retry-After': '300' },
    })) as typeof fetch;
  await assert.rejects(redeem(key, 'https://ab-m1.example/connect/redeem', 'cred', 'jti-redeem02', fake), (e: Error & { status?: number; retryAfter?: number }) => e.status === 429 && e.retryAfter === 300);
  const now = 1_000_000;
  assert.equal(waiting({ state: 'error', retryAt: now + 1 }, now), true);
  assert.equal(waiting({ state: 'error', retryAt: now }, now), false);
  assert.equal(waiting({ state: 'error' }, now), false);
  assert.equal(waiting({ state: 'approval' }, now), true);
  assert.equal(waiting(undefined, now), false);
});

test('where the account is deleted, and how the phone knows it was', async () => {
  const says = (body: unknown, status = 200) => async () => new Response(JSON.stringify(body), { status });
  const svc = 'https://connect.example';
  assert.equal(await deletionPage(svc, says({ account_deletion_endpoint: `${svc}/delete-account` })), `${svc}/delete-account`);
  // An older service has none, and a page of another site isn't opened.
  assert.equal(await deletionPage(svc, says({ issuer: svc })), undefined);
  assert.equal(await deletionPage(svc, says({ account_deletion_endpoint: 'https://connect.example.evil/x' })), undefined);
  await assert.rejects(deletionPage(svc, says({}, 500)));
  const u = new URL(deletionURL(`${svc}/delete-account`, { account: 'acct_1', redirect: 'agentbox://connect', state: 's1' }));
  assert.deepEqual(Object.fromEntries(u.searchParams), { account: 'acct_1', redirect: 'agentbox://connect', state: 's1' });
  assert.equal(saysDeleted('agentbox://connect?deleted=1&state=s1', 's1'), true);
  assert.equal(saysDeleted('agentbox://connect?deleted=1&state=other', 's1'), false);
  assert.equal(saysDeleted('agentbox://connect', 's1'), false);
});

test('a hub: its service is found from its address, and its computers are under it', async () => {
  const answer = (body: unknown, status = 200) => async () => new Response(JSON.stringify(body), { status });
  assert.equal(await discoverService('https://hub.example.com', answer({ service: 'https://hub.example.com/connect' })), 'https://hub.example.com/connect');
  // An answer pointing elsewhere isn't taken; nor is one that isn't there.
  assert.equal(await discoverService('https://hub.example.com', answer({ service: 'https://evil.example/connect' })), 'https://hub.example.com');
  assert.equal(await discoverService('https://connect.example', answer({}, 404)), 'https://connect.example');
  assert.equal(originOf('https://ab-1.useagentbox.dev/connect/redeem'), 'https://ab-1.useagentbox.dev');
  assert.equal(originOf('https://hub.example.com/connect/m/env_1/connect/redeem'), 'https://hub.example.com/connect/m/env_1');
});
