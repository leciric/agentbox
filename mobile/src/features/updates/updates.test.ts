import assert from 'node:assert/strict';
import { generateKeyPairSync, sign as rsa, X509Certificate } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { parsePolicy, readPolicy, type Policy } from './policy.ts';
import { binaryRequired, checkEvery, distributionOf, due, judge, letGo, mayForce, updateRequired, type Running } from './rules.ts';
import { verified } from './signature.ts';

const key = generateKeyPairSync('rsa', { modulusLength: 2048 });
const other = generateKeyPairSync('rsa', { modulusLength: 2048 });
const modulus = (k: typeof key) => k.publicKey.export({ format: 'jwk' }).n!;
const signature = (body: string, by = key, alg = 'RSA-SHA256') => `sig="${rsa(alg, Buffer.from(body), by.privateKey).toString('base64')}", keyid="main", alg="rsa-v1_5-sha256"`;
const signed = (policy: object | string, by = key) => {
  const body = typeof policy === 'string' ? policy : JSON.stringify(policy);
  return { body, signature: signature(body, by) };
};

const runtime = 'f'.repeat(40);
const at = (day: number) => `2026-12-${String(day).padStart(2, '0')}T10:00:00.000Z`;
const policy: Policy = { version: 1, channel: 'production', issuedAt: at(10) };
const want = { publicKey: modulus(key), channel: 'production' };
const packageName = 'dev.useagentbox.mobile';
const running: Running = { platform: 'android', distribution: 'sideload', packageName, channel: 'production', runtime, build: 5, updateId: 'aaa', createdAt: at(10), embedded: false };
const apk = { url: 'https://updates.test/apk/x.apk', versionCode: 6, versionName: '1.1.0', size: 88_000_000 };

test('a signature is the key holder’s, over exactly this text', () => {
  // Not ASCII: what is signed is the UTF-8 of it.
  for (const body of ['{}', 'atualização 🚀', 'x'.repeat(10_000)]) assert.equal(verified({ body, signature: signature(body) }, modulus(key)), true);
  const body = '{"a":1}';
  const good = signature(body);
  assert.equal(verified({ body: '{"a":2}', signature: good }, modulus(key)), false);
  assert.equal(verified({ body, signature: good }, modulus(other)), false);
  assert.equal(verified({ body, signature: signature(body, other) }, modulus(key)), false);
  assert.equal(verified({ body, signature: signature(body, key, 'RSA-SHA1') }, modulus(key)), false);
  assert.equal(verified({ body, signature: good.replace('main', 'root') }, modulus(key)), false);
  assert.equal(verified({ body, signature: good.replace('rsa-v1_5-sha256', 'none') }, modulus(key)), false);
  for (const bad of ['', 'sig=""', 'sig="AAAA", keyid="main", alg="rsa-v1_5-sha256"', `sig="${'A'.repeat(342)}==", keyid="main", alg="rsa-v1_5-sha256"`, `sig="${'/'.repeat(342)}==", keyid="main", alg="rsa-v1_5-sha256"`]) {
    assert.equal(verified({ body, signature: bad }, modulus(key)), false, bad);
  }
  // A key too short to trust, though its signature is right.
  const short = generateKeyPairSync('rsa', { modulusLength: 1024 });
  assert.equal(verified({ body, signature: signature(body, short) }, modulus(short)), false);
});

test('the certificate the app trusts is an RSA key it can check with, and is not a key', () => {
  const pem = readFileSync(new URL('../../../updates.crt', import.meta.url), 'utf8');
  assert.doesNotMatch(pem, /PRIVATE/);
  const jwk = new X509Certificate(pem).publicKey.export({ format: 'jwk' });
  assert.equal(jwk.e, 'AQAB');
  assert.equal(Buffer.from(jwk.n!, 'base64url').length, 256);
});

test('a policy is taken only signed, for this channel, and not older than one seen', () => {
  assert.deepEqual(readPolicy(signed(policy), want), policy);
  assert.throws(() => readPolicy(signed(policy, other), want), /signature is wrong/);
  assert.throws(() => readPolicy({ body: JSON.stringify(policy) } as never, want), /not signed/);
  assert.throws(() => readPolicy(null as never, want), /not signed/);
  assert.throws(() => readPolicy(signed({ ...policy, channel: 'preview' }), want), /preview channel/);
  assert.throws(() => readPolicy(signed(policy), { ...want, seen: at(11) }), /older than one seen/);
  assert.equal(readPolicy(signed(policy), { ...want, seen: at(10) }).issuedAt, at(10));
});

test('a policy with anything wrong in it is refused whole', () => {
  const bad: unknown[] = [
    'null',
    'nope',
    { ...policy, version: 2 },
    { ...policy, issuedAt: 'soon' },
    { ...policy, sideload: { packageName, minVersionCode: '6', apk } },
    { ...policy, sideload: { packageName, minVersionCode: 6 } },
    { ...policy, sideload: { packageName, minVersionCode: 6, apk: { ...apk, url: 'http://updates.test/x.apk' } } },
    { ...policy, sideload: { packageName, minVersionCode: 6, apk: { ...apk, url: 'javascript:alert(1)' } } },
    // It would ask for an APK that asks for itself again.
    { ...policy, sideload: { packageName, minVersionCode: 7, apk } },
    { ...policy, sideload: { minVersionCode: 6, apk } },
    { ...policy, play: {} },
    { ...policy, ios: { minBuildNumber: 3 } },
    { ...policy, minimumUpdates: { android: { [runtime]: { id: 'x' } } } },
    { ...policy, rollbacks: { web: {} } },
    { ...policy, message: { 'en-US': 4 } },
  ];
  for (const p of bad) assert.throws(() => parsePolicy(typeof p === 'string' ? p : JSON.stringify(p)), Error, JSON.stringify(p));
});

test('a new APK is required below the minimum version code, and only there', () => {
  const p = { ...policy, sideload: { packageName, minVersionCode: 6, apk } };
  assert.deepEqual(binaryRequired(p, running), { url: apk.url, version: '1.1.0', size: apk.size });
  assert.equal(binaryRequired(p, { ...running, build: 6 }), undefined);
  assert.equal(binaryRequired(p, { ...running, build: 0 }), undefined);
  assert.equal(binaryRequired(p, { ...running, platform: 'ios' }), undefined);
  assert.equal(binaryRequired(policy, running), undefined);
  assert.equal(binaryRequired(undefined, running), undefined);
  assert.deepEqual(binaryRequired({ ...policy, ios: { minBuildNumber: 6, storeUrl: 'https://apps.apple.com/app/x' } }, { ...running, platform: 'ios', distribution: 'store' }), { url: 'https://apps.apple.com/app/x' });
});

test('a build from Google Play is sent to Play, and never to an APK', () => {
  const play = { ...running, distribution: 'store' as const };
  const p = { ...policy, sideload: { packageName, minVersionCode: 6, apk }, ios: { minBuildNumber: 9, storeUrl: 'https://apps.apple.com/app/x' } };
  assert.equal(binaryRequired(p, play), undefined);
  const both = { ...p, play: { minVersionCode: 41 } };
  assert.deepEqual(binaryRequired(both, { ...play, build: 40 }), { url: 'https://play.google.com/store/apps/details?id=dev.useagentbox.mobile' });
  assert.equal(binaryRequired(both, { ...play, build: 41 }), undefined);
  assert.equal(binaryRequired(both, { ...play, build: 0 }), undefined);
  // Nor is the sideloaded one sent to Play, which couldn't install over it.
  assert.equal(binaryRequired(both, running)?.url, apk.url);
  // Only a build that says it was sideloaded is.
  assert.equal(distributionOf('sideload'), 'sideload');
  for (const said of ['store', '', null, undefined]) assert.equal(distributionOf(said), 'store');
});

test('an APK of another app is not required: it would not install over this one', () => {
  const p = { ...policy, sideload: { packageName: 'dev.other', minVersionCode: 6, apk } };
  assert.equal(binaryRequired(p, running), undefined);
  // The app of the old ID reads "android" alone.
  assert.equal(binaryRequired({ ...policy, android: { minVersionCode: 6, apk } } as Policy, running), undefined);
});

test('an update is required of its own platform and runtime version, until one as new runs', () => {
  const min = { id: 'bbb', createdAt: at(12) };
  const p = { ...policy, minimumUpdates: { android: { [runtime]: min } } };
  assert.deepEqual(updateRequired(p, running), min);
  assert.equal(updateRequired(p, { ...running, createdAt: at(12) }), undefined);
  assert.equal(updateRequired(p, { ...running, createdAt: at(13) }), undefined);
  assert.equal(updateRequired(p, { ...running, runtime: 'other' }), undefined);
  assert.equal(updateRequired(p, { ...running, runtime: 'constructor' }), undefined);
  assert.equal(updateRequired(p, { ...running, platform: 'ios' }), undefined);
});

test('an offer signed for somebody else or older than one seen is not taken', () => {
  const offer = { kind: 'update' as const, id: 'bbb', createdAt: at(12), runtime, channel: 'production' };
  assert.equal(judge(offer, running, policy), 'take');
  assert.equal(judge({ kind: 'none' }, running, policy), 'none');
  assert.equal(judge({ ...offer, id: running.updateId }, running, policy), 'none');
  assert.equal(judge({ ...offer, channel: 'preview' }, running, policy), 'refused');
  assert.equal(judge({ ...offer, channel: undefined }, running, policy), 'refused');
  assert.equal(judge({ ...offer, runtime: 'other' }, running, policy), 'refused');
  // After going back to the APK, expo-updates alone would take an old one.
  assert.equal(judge(offer, running, policy, at(13)), 'refused');
  assert.equal(judge(offer, running, policy, at(12)), 'take');
});

test('a rollback is taken only when the signed policy names it for this runtime version', () => {
  // As expo-updates gives it: without the milliseconds it was signed with.
  const back = { kind: 'rollback' as const, commitTime: '2026-12-14T10:00:00Z' };
  const named = { ...policy, rollbacks: { android: { [runtime]: '2026-12-14T10:00:00.733Z' } } };
  assert.equal(judge(back, running, named), 'take');
  assert.equal(judge(back, running, policy), 'refused');
  assert.equal(judge(back, running, undefined), 'refused');
  assert.equal(judge(back, { ...running, runtime: 'other' }, named), 'refused');
  assert.equal(judge({ ...back, commitTime: at(13) }, running, named), 'refused');
  assert.equal(judge({ kind: 'rollback' }, running, named), 'refused');
});

test('a required update restarts the app once, not in a loop', () => {
  const min = { id: 'bbb', createdAt: at(12) };
  const offered = { id: 'bbb', createdAt: at(12) };
  assert.equal(mayForce(min, offered, undefined), true);
  assert.equal(mayForce(min, offered, 'bbb'), false);
  // One that came after it, a fix, is worth a restart of its own.
  assert.equal(mayForce(min, { id: 'ccc', createdAt: at(13) }, 'bbb'), true);
  assert.equal(mayForce(min, { id: 'old', createdAt: at(11) }, undefined), false);
  assert.equal(mayForce(min, undefined, undefined), false);
  assert.equal(mayForce(undefined, offered, undefined), false);
});

test('coming back to the app asks again after a while, and at once while held back', () => {
  assert.equal(due(1000, undefined, false), true);
  assert.equal(due(checkEvery - 1, 0, false), false);
  assert.equal(due(checkEvery, 0, false), true);
  assert.equal(due(1, 0, true), true);
  // The clock went back.
  assert.equal(due(0, checkEvery, false), true);
});

test('an update that couldn’t be had lets the user in, but not past a new APK', () => {
  const required = { kind: 'binary' as const, url: apk.url };
  assert.equal(letGo(required), required);
  assert.equal(letGo({ kind: 'update' as const }), undefined);
  assert.equal(letGo(undefined), undefined);
});
