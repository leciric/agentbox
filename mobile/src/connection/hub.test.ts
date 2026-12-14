import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { authorizeURL, base64url, machineOrigin, normalizeHubURL, parseRedirect, sortMachines } from './hub.ts';

test('a hub address is read as the user types it', () => {
  assert.equal(normalizeHubURL('hub.example.com'), 'https://hub.example.com');
  assert.equal(normalizeHubURL(' https://hub.example.com/hub/ '), 'https://hub.example.com');
  assert.equal(normalizeHubURL('http://10.0.2.2:8080'), 'http://10.0.2.2:8080');
  for (const bad of ['', '   ', 'ftp://hub.example.com', 'https://']) assert.equal(normalizeHubURL(bad), null, bad);
});

test('base64url is what Node spells, without padding', () => {
  for (let n = 0; n < 40; n++) {
    const bytes = new Uint8Array(n).map((_, i) => (i * 37 + n) & 255);
    assert.equal(base64url(bytes), Buffer.from(bytes).toString('base64url'), String(n));
  }
  // A challenge as the hub checks it: base64url(sha256(verifier)).
  const verifier = 'x'.repeat(64);
  const digest = new Uint8Array(createHash('sha256').update(verifier).digest());
  assert.equal(base64url(digest), createHash('sha256').update(verifier).digest('base64url'));
});

test('the page the browser opens carries the request', () => {
  const url = new URL(authorizeURL('https://hub.example.com', { redirect: 'agentbox://hub-connect', state: 's1', challenge: 'c'.repeat(43), label: 'Pixel 9' }));
  assert.equal(url.origin + url.pathname, 'https://hub.example.com/hub/phone');
  assert.equal(url.searchParams.get('redirect_uri'), 'agentbox://hub-connect');
  assert.equal(url.searchParams.get('code_challenge_method'), 'S256');
  assert.equal(url.searchParams.get('label'), 'Pixel 9');
});

test('the redirect gives the code only for this sign-in', () => {
  assert.deepEqual(parseRedirect('agentbox://hub-connect?code=abc&state=s1', 's1'), { code: 'abc' });
  assert.deepEqual(parseRedirect('agentbox://hub-connect?error=access_denied&state=s1', 's1'), { error: 'access_denied' });
  assert.deepEqual(parseRedirect('agentbox://hub-connect?code=abc&state=other', 's1'), { error: 'state' });
  assert.deepEqual(parseRedirect('agentbox://hub-connect', 's1'), { error: 'state' });
  assert.deepEqual(parseRedirect('exp://192.168.1.2:8081/--/hub-connect?state=s1', 's1'), { error: 'no code' });
});

test('a machine is reached below the hub, as an address the phone paired with', () => {
  assert.equal(machineOrigin('https://hub.example.com', 'env_1/2'), 'https://hub.example.com/v1/environments/env_1%2F2/phone');
});

test('online machines come first', () => {
  const got = sortMachines([
    { id: '1', name: 'b', online: false },
    { id: '2', name: 'z', online: true },
    { id: '3', name: 'a', online: false },
    { id: '4', name: 'c', online: true },
  ]).map((m) => m.id);
  assert.deepEqual(got, ['4', '2', '3', '1']);
});
