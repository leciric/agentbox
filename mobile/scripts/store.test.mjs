// What a build is made with: the config app.config.js gives each of eas.json's
// profiles, the runtime version, and what stops a store build.
import assert from 'node:assert/strict';
import { execFile, execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { promisify } from 'node:util';
import { report, signingProblem } from './check-store.mjs';

const root = path.resolve(import.meta.dirname, '..');
const require = createRequire(import.meta.url);
const { buildProblems, firebaseProblem, projectIdProblem, ascAppIdProblem } = require('../store.js');
const appConfig = require('../app.config.js');
const app = JSON.parse(readFileSync(path.join(root, 'app.json'), 'utf8')).expo;
const eas = JSON.parse(readFileSync(path.join(root, 'eas.json'), 'utf8'));
const dir = mkdtempSync(path.join(tmpdir(), 'store-test-'));

const firebase = path.join(dir, 'google-services.json');
const services = (name) => JSON.stringify({ client: [{ client_info: { android_client_info: { package_name: name } } }] });
writeFileSync(firebase, services('dev.useagentbox.mobile'));
const other = path.join(dir, 'other.json');
writeFileSync(other, services('dev.agentbox.mobile'));

// What of the shell's own environment a build would read.
const clean = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(AGENTBOX_MOBILE_|EAS_|GOOGLE_SERVICES_JSON)/.test(k)));
const profile = (name) => ({ ...eas.build.base.env, ...eas.build[name].env });
function config(env) {
  const was = process.env;
  process.env = { ...clean, ...env };
  try {
    return appConfig({ config: structuredClone(app) });
  } finally {
    process.env = was;
  }
}
const done = { submit: { production: { ios: { ascAppId: '6740000000' } } } };
const id = '2fd35530-4f46-441d-9cd2-7ec5bae82abc';

test('the app takes its updates from our server, on the channel its EAS profile names', () => {
  for (const [name, channel] of [['development', 'preview'], ['preview', 'preview'], ['production', 'production']]) {
    assert.equal(eas.build[name].extends, 'base');
    const { updates, extra } = config(profile(name));
    assert.equal(updates.url, 'https://mobile-updates.useagentbox.dev/manifest');
    assert.equal(updates.codeSigningCertificate, './updates.crt');
    assert.equal(updates.requestHeaders['expo-channel-name'], channel);
    assert.equal(extra.updates.channel, channel);
    // What EAS itself says of the build, though it changes nothing in the app.
    assert.equal(eas.build[name].channel, channel);
    assert.equal(profile(name).AGENTBOX_MOBILE_DISTRIBUTION, 'store');
  }
  // A profile that names none would take production's.
  assert.throws(() => config({ EAS_BUILD: 'true' }), /AGENTBOX_MOBILE_CHANNEL/);
  assert.throws(() => config({ AGENTBOX_MOBILE_DISTRIBUTION: 'play' }), /store or sideload/);
});

test('the Firebase file is used when there is one, and a build without it goes on', () => {
  assert.equal(config({}).android.googleServicesFile, undefined);
  assert.equal(config({ GOOGLE_SERVICES_JSON: '' }).android.googleServicesFile, undefined);
  // What eas-cli may set it to where the file isn't.
  assert.equal(config({ GOOGLE_SERVICES_JSON: '{"client":[]}' }).android.googleServicesFile, undefined);
  assert.equal(config({ GOOGLE_SERVICES_JSON: firebase }).android.googleServicesFile, firebase);
  assert.doesNotThrow(() => config({ ...profile('preview'), EAS_BUILD: 'true', EAS_BUILD_PLATFORM: 'android' }));
});

test('a store build stops while a value of its own store is missing', () => {
  const expo = { ...app, extra: { eas: { projectId: id } } };
  const on = (platform, more) => ({ EAS_BUILD: 'true', EAS_BUILD_PLATFORM: platform, ...more });
  assert.deepEqual(buildProblems(expo, on('android', { GOOGLE_SERVICES_JSON: firebase }), {}), []);
  assert.deepEqual(buildProblems(expo, on('ios'), done), []);
  assert.match(buildProblems(expo, on('android'), done).join(), /GOOGLE_SERVICES_JSON is not set/);
  assert.match(buildProblems(expo, on('ios'), {}).join(), /ascAppId/);
  // On the publisher's computer the secret file can't be seen.
  assert.deepEqual(buildProblems(expo, {}, {}), []);
  assert.match(buildProblems({ ...app, extra: {} }, {}, done).join(), /projectId/);
  assert.doesNotThrow(() => config({ ...profile('production'), ...on('ios') }));
  assert.throws(() => config({ ...profile('production'), ...on('android') }), /This store build is missing:[\s\S]*GOOGLE_SERVICES_JSON[\s\S]*check:store/);
  // Publishing an update, or the sideloaded APK, needs none of them.
  assert.doesNotThrow(() => config({}));
});

test('each value is recognised, and each wrong one said', () => {
  assert.equal(projectIdProblem(app.extra.eas.projectId), undefined);
  assert.match(projectIdProblem('REPLACE_WITH_EAS_PROJECT_ID'), /eas init/);
  assert.match(ascAppIdProblem({ submit: { production: { ios: { ascAppId: 'REPLACE_WITH' } } } }), /Apple ID/);
  assert.equal(ascAppIdProblem(done), undefined);
  assert.equal(firebaseProblem(firebase, app.android.package), undefined);
  assert.match(firebaseProblem(other, app.android.package), /is for dev\.agentbox\.mobile, not dev\.useagentbox\.mobile/);
  assert.match(firebaseProblem(path.join(dir, 'none'), app.android.package), /doesn't exist/);
  assert.match(firebaseProblem(path.join(root, 'eas.json'), app.android.package), /not a google-services/);
});

test('check:store lists what is missing, for the stores asked about', () => {
  const all = { platforms: ['android', 'ios'], app, eas: {}, pkg: { version: app.version }, env: {}, privacy: '[GAP 1: a date]', sdk: undefined, signing: undefined, home: dir };
  const first = report(all);
  assert.equal(first.build.length, 1);
  assert.match(first.ask[0], /no copy at/);
  assert.match(report({ ...all, env: { GOOGLE_SERVICES_JSON: other } }).build.join(), /not dev\.useagentbox\.mobile/);
  assert.match(first.submit[0], /1 marks/);
  assert.deepEqual(report({ ...all, privacy: 'In force.' }).submit, []);
  // What is committed is enough for the App Store.
  assert.deepEqual(report({ ...all, platforms: ['ios'], eas }).build, []);
  assert.deepEqual(report({ ...all, eas: done, env: { GOOGLE_SERVICES_JSON: firebase } }).build, []);
  assert.deepEqual(report({ ...all, platforms: ['android'], env: { GOOGLE_SERVICES_JSON: firebase } }).build, []);
  assert.deepEqual(report({ ...all, platforms: ['ios'], eas: done }).build, []);
  assert.match(report({ ...all, pkg: { version: '9' } }).build.join(), /must match/);
});

test('a store build without the key of its certificate is one that could never be updated', () => {
  for (const name of ['a', 'b']) execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', `${dir}/${name}.key`, '-out', `${dir}/${name}.crt`, '-days', '1', '-subj', '/CN=test'], { stdio: 'ignore' });
  const crt = readFileSync(`${dir}/a.crt`);
  assert.equal(signingProblem({ AGENTBOX_MOBILE_UPDATES_KEY: `${dir}/a.key` }, crt), undefined);
  assert.match(signingProblem({ AGENTBOX_MOBILE_UPDATES_KEY: `${dir}/b.key` }, crt), /not the one of updates\.crt/);
  assert.match(signingProblem({}, crt, dir), /can't be read/);
});

test('EAS computes the runtime version publishing does, and preview has its own', async () => {
  const run = promisify(execFile);
  const runtime = async (env, platform = 'android') =>
    JSON.parse((await run('npx', ['expo-updates', 'runtimeversion:resolve', '--platform', platform], { cwd: root, env: { ...clean, ...env }, maxBuffer: 1 << 28 })).stdout).runtimeVersion;
  // As scripts/updates.mjs publishes, on a computer without the file.
  const [publish, easHere, easThere, preview] = await Promise.all([
    runtime({ AGENTBOX_MOBILE_CHANNEL: 'production', AGENTBOX_MOBILE_DISTRIBUTION: 'sideload', NODE_ENV: 'production' }),
    runtime({ ...profile('production'), GOOGLE_SERVICES_JSON: '{"client":[]}' }),
    runtime({ ...profile('production'), EAS_BUILD: 'true', EAS_BUILD_PLATFORM: 'android', GOOGLE_SERVICES_JSON: firebase }),
    runtime(profile('preview')),
  ]);
  assert.match(publish, /^[0-9a-f]{40}$/);
  assert.equal(easHere, publish);
  assert.equal(easThere, publish);
  assert.notEqual(preview, publish);
});
