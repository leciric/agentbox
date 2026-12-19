// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { applyReported, encrypted, kindOf, orderRoutes, origin, usableRoutes } from './routes.ts';
import { computer, route } from './testkit.ts';

test('routes are tried LAN, tunnel, Connect, hub, saved before learned', () => {
  const hub = route('https://hub.example.com', 'hub');
  const connect = route('https://ab-1.useagentbox.dev', 'connect');
  const tunnel = route('https://x.trycloudflare.com', 'tunnel');
  const lanLearned = route('http://10.0.0.2:7780', 'lan', true);
  const lan = route('http://192.168.1.20:7780', 'lan');
  assert.deepEqual(
    orderRoutes([hub, connect, lanLearned, tunnel, lan]).map((r) => r.url),
    [lan.url, lanLearned.url, tunnel.url, connect.url, hub.url],
  );
});

test('a route with no credential is not usable', () => {
  const c = computer([route('http://192.168.1.20:7780', 'lan'), { ...route('https://x.trycloudflare.com', 'tunnel'), credential: 'gone' }]);
  assert.deepEqual(usableRoutes(c).map((r) => r.url), ['http://192.168.1.20:7780']);
});

test('kindOf and origin read what the user gave', () => {
  assert.equal(kindOf('https://ab-3f9.useagentbox.dev'), 'connect');
  assert.equal(kindOf('https://abc.trycloudflare.com'), 'tunnel');
  assert.equal(kindOf('http://192.168.1.20:7780'), 'lan');
  assert.equal(origin('http://192.168.1.20:7780/#pair=x'), 'http://192.168.1.20:7780');
  assert.equal(origin('ftp://x'), null);
  assert.equal(origin('https://user:pw@x.example'), null);
});

test('reported routes are learned with the credential they came over, and dropped when no longer reported', () => {
  const saved = route('https://x.trycloudflare.com', 'tunnel');
  let c = computer([saved]);
  c = applyReported(
    c,
    [
      { kind: 'lan', url: 'http://192.168.1.20:7780/' },
      { kind: 'tunnel', url: 'https://x.trycloudflare.com/' },
      { kind: 'nonsense', url: 'http://10.1.1.1:7780' },
      { kind: 'lan', url: 'not a url' },
    ],
    saved.url,
  );
  assert.deepEqual(c.routes, [saved, { url: 'http://192.168.1.20:7780', kind: 'lan', learned: true, credential: 'phone:p1' }]);
  const same = applyReported(c, [{ kind: 'lan', url: 'http://192.168.1.20:7780' }], saved.url);
  assert.equal(same, c, 'nothing changed: the same computer');
  // The LAN address is gone; the saved tunnel stays though it isn't reported.
  c = applyReported(c, [{ kind: 'connect', url: 'https://ab-1.useagentbox.dev' }], saved.url);
  assert.deepEqual(
    c.routes.map((r) => [r.url, r.learned]),
    [
      [saved.url, false],
      ['https://ab-1.useagentbox.dev', true],
    ],
  );
  assert.equal(applyReported(c, [], 'https://elsewhere.example'), c, 'a report over a route it does not have changes nothing');
});

test('a credential that only went over https is never sent to a plain-http address the computer reported', () => {
  const connect = route('https://ab-1.useagentbox.dev', 'connect');
  const lan = route('http://192.168.1.20:7780', 'lan', true);
  const tailnet = route('http://100.101.102.103:7780', 'lan', true);
  assert.deepEqual(usableRoutes(computer([connect, lan, tailnet])).map((r) => r.url), [tailnet.url, connect.url]);
  // Paired over plain http by the user (a QR code on the network): its
  // learned LAN addresses are as safe as the one it was paired over.
  const paired = route('http://192.168.1.21:7780', 'lan');
  assert.deepEqual(usableRoutes(computer([connect, lan, paired])).map((r) => r.url), [paired.url, lan.url, connect.url]);
  assert.equal(encrypted('https://x.trycloudflare.com'), true);
  assert.equal(encrypted('http://pc.tail1234.ts.net:7780'), true);
  assert.equal(encrypted('http://100.20.0.1:7780'), false);
});
