#!/usr/bin/env -S node --disable-warning=MODULE_TYPELESS_PACKAGE_JSON --disable-warning=ExperimentalWarning
// Publishes the phone app's updates over the air, and what they require, to
// the update server (mobile-updates/). RELEASING.md says when to use which.
//
// Everything is signed here, with the key in $AGENTBOX_MOBILE_UPDATES_KEY
// (~/.config/agentbox-mobile/updates-signing.key), and written to R2 with
// $CLOUDFLARE_API_TOKEN. Files go up first and are checked to be served; the
// last step is one write, which is when phones see it.
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { parseArgs } from 'node:util';
import { minimumUpdateFor } from '../src/features/updates/policy.ts';
import { playPage } from '../src/features/updates/rules.ts';
import { inspectApk } from './updates/apk.mjs';
import { app, asPhone, headTime, loadKey, open, refuse, Refused, root, server, sha256, sizeOf } from './updates/channel.mjs';

const usage = `Usage: node scripts/updates.mjs <command> --channel production|preview [options]

  status                     what the channel gives phones now
  publish -m <what changed>  publish this checkout's JavaScript as an update
      --force                phones must take it before they go on
      --allow-dirty          publish to production with uncommitted changes
  rollback                   phones on this runtime version go back to what came in their APK
  apk <file>                 publish an APK, at /agentbox.apk
  policy set                 what phones must have:
      --min-version-code <n>   an APK at least this new (Android, sideloaded)
      --min-play-version-code <n>   a build at least this new (Android, from Google Play)
      --min-build <n> --store-url <url>   a build at least this new (iOS)
      --min-update             the update published now, or a newer one
  policy clear               require nothing

  --platform android|ios     android unless said
  --runtime <version>        another runtime version than this checkout's
  --notice-en, --notice-pt   what the full screen of a required update says
  --dry-run                  say what it would do, and do nothing
`;

const types = {
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', svg: 'image/svg+xml',
  ttf: 'font/ttf', otf: 'font/otf', json: 'application/json', mp4: 'video/mp4', xml: 'application/xml',
};

const expo = (env, ...args) => execFileSync('npx', args, { cwd: root, env: { ...process.env, ...env, NODE_ENV: 'production' }, encoding: 'utf8', maxBuffer: 1 << 28, stdio: ['ignore', 'pipe', 'pipe'] });

// What this checkout is made with. Tests put their own in its place.
export const checkout = {
  git: () => ({
    commit: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim(),
    dirty: execFileSync('git', ['status', '--porcelain', '--', '.', '../desktop/src/shared'], { cwd: root, encoding: 'utf8' }).trim() !== '',
  }),
  // The runtime version covers the native modules as installed, so they must
  // be the lock file's, as they are when build-apk.sh makes an APK.
  install: () => execFileSync('npm', ['ci', '--no-audit', '--no-fund'], { cwd: root, stdio: ['ignore', 'ignore', 'inherit'] }),
  runtime: (env, platform) => JSON.parse(expo(env, 'expo-updates', 'runtimeversion:resolve', '--platform', platform)).runtimeVersion,
  config: (env) => JSON.parse(expo(env, 'expo', 'config', '--type', 'public', '--json')),
  // The bundle and its assets, as [{ key, ext, bytes }], the bundle first.
  bundle(env, platform) {
    const dir = mkdtempSync(path.join(tmpdir(), 'agentbox-update-'));
    try {
      expo(env, 'expo', 'export', '--platform', platform, '--output-dir', dir, '--clear');
      const { bundle, assets } = JSON.parse(readFileSync(path.join(dir, 'metadata.json'), 'utf8')).fileMetadata[platform];
      return [
        { ext: 'hbc', bytes: readFileSync(path.join(dir, bundle)) },
        ...assets.map((a) => ({ key: path.basename(a.path), ext: a.ext, bytes: readFileSync(path.join(dir, a.path)) })),
      ];
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  },
  apk: inspectApk,
};

const kb = (n) => (n > 1e6 ? `${(n / 1e6).toFixed(1)} MB` : `${Math.ceil(n / 1e3)} kB`);

export async function main(argv, { env = process.env, say = console.log, from = checkout } = {}) {
  const { values: o, positionals } = parseArgs({
    args: argv,
    allowPositionals: true,
    options: {
      channel: { type: 'string' }, platform: { type: 'string', default: 'android' }, runtime: { type: 'string' },
      message: { type: 'string', short: 'm' }, force: { type: 'boolean' }, 'allow-dirty': { type: 'boolean' },
      'min-version-code': { type: 'string' }, 'min-play-version-code': { type: 'string' }, 'min-build': { type: 'string' }, 'store-url': { type: 'string' }, 'min-update': { type: 'boolean' },
      'notice-en': { type: 'string' }, 'notice-pt': { type: 'string' }, 'dry-run': { type: 'boolean' }, help: { type: 'boolean', short: 'h' },
    },
  });
  const [command, argument] = positionals;
  if (o.help || !command) return say(usage);
  if (o.channel !== 'production' && o.channel !== 'preview') refuse('Say which phones: --channel production or --channel preview.');
  if (o.platform !== 'android' && o.platform !== 'ios') refuse('--platform is android or ios.');
  const { platform, channel: name } = o;
  // What app.config.js reads: this channel's app, not whatever the shell had.
  // The distribution isn't part of an update: it is for both.
  const appEnv = { ...env, AGENTBOX_MOBILE_CHANNEL: name, AGENTBOX_MOBILE_DISTRIBUTION: 'sideload' };
  const at = server(env);
  const key = loadKey(env);
  const channel = await open(name, key, at);
  const thisRuntime = () => o.runtime ?? from.runtime(appEnv, platform);

  const notice = { ...channel.policy?.message };
  if (o['notice-en'] !== undefined) notice['en-US'] = o['notice-en'];
  if (o['notice-pt'] !== undefined) notice['pt-BR'] = o['notice-pt'];
  const message = Object.keys(notice).length ? notice : undefined;

  const finish = async (plan, act) => {
    say(`${name} channel at ${at.origin}, signed with ${key.file}:`);
    for (const line of plan) say(`  - ${line}`);
    if (o['dry-run']) return say('Dry run: nothing was written.');
    await act();
  };

  switch (command) {
    case 'status':
      return status(channel, at, say);

    case 'publish': {
      const git = from.git();
      if (!o.message) refuse('Say what changed: -m "…".');
      if (!o.force && (o['notice-en'] !== undefined || o['notice-pt'] !== undefined)) refuse("--notice-en and --notice-pt are what a required update's screen says: add --force.");
      if (o.runtime) refuse("publish makes an update for this checkout's runtime version: --runtime doesn't apply.");
      if (git.dirty && name === 'production' && !o['allow-dirty']) refuse('There are uncommitted changes: commit them, or add --allow-dirty.');
      if (!o['dry-run']) from.install();
      const runtime = from.runtime(appEnv, platform);
      const fits = platform !== 'android' || !channel.apk || channel.apk.runtime === runtime;
      const misfit = `The published APK (${channel.apk?.versionCode}) has runtime version ${channel.apk?.runtime}, not this checkout's: native code changed since. Phones on it won't get this update; they need a new APK.`;
      if (o.force && !fits) refuse(`${misfit} Forcing it would reach nobody.`);
      const files = from.bundle(appEnv, platform).map((f) => {
        const hash = sha256(f.bytes);
        return { ...f, hash, key: `assets/${hash}.${f.ext}`, name: f.key ?? hash, type: types[f.ext] ?? (f.ext === 'hbc' ? 'application/javascript' : 'application/octet-stream') };
      });
      const asset = (f) => ({ key: f.name, hash: Buffer.from(f.hash, 'hex').toString('base64url'), contentType: f.type, fileExtension: `.${f.ext}`, url: `${at.origin}/${f.key}` });
      const [launch, ...assets] = files;
      const createdAt = channel.time();
      const manifest = {
        id: randomUUID(),
        createdAt,
        runtimeVersion: runtime,
        launchAsset: asset(launch),
        assets: assets.map(asset),
        // Always empty: expo-updates compares it with a header that isn't
        // signed, and lets that overrule which update is newer.
        metadata: {},
        extra: { expoClient: from.config(appEnv), agentbox: { channel: name, message: o.message, commit: git.commit } },
      };
      // What the last requirement said isn't this one's, unless an APK or a
      // build is still required with it.
      const said = o['notice-en'] !== undefined || o['notice-pt'] !== undefined || channel.policy?.sideload || channel.policy?.play || channel.policy?.ios ? message : undefined;
      const plan = [
        `publish ${platform} update ${manifest.id}: ${o.message}`,
        `from commit ${git.commit.slice(0, 9)}${git.dirty ? ' with uncommitted changes' : ''}, runtime version ${runtime}`,
        `upload what the server lacks of ${files.length} files (${kb(files.reduce((n, f) => n + f.bytes.length, 0))})`,
      ];
      if (o.force) plan.push('REQUIRE it: phones on this runtime version show "Updating…" and restart into it');
      if (o.force) for (const [lang, text] of Object.entries(said ?? {})) plan.push(`say, in ${lang}: ${text}`);
      if (!fits) plan.push(`NOTE: ${misfit}`);
      if (platform === 'android' && !channel.apk) plan.push("NOTE: no APK is published on this channel, so nothing says which phones this fits");
      return finish(plan, async () => {
        let sent = 0;
        const left = [...files];
        const worker = async () => {
          for (let f = left.shift(); f; f = left.shift()) if (await channel.put(f)) sent += 1;
        };
        await Promise.all(Array.from({ length: 6 }, worker));
        say(`Uploaded ${sent} files; all ${files.length} are served.`);
        channel.setHead(platform, runtime, { kind: 'update', id: manifest.id, ...key.sign(manifest) });
        if (o.force) {
          const minimums = channel.policy?.minimumUpdates;
          channel.setPolicy({ minimumUpdates: { ...minimums, [platform]: { ...minimums?.[platform], [runtime]: { id: manifest.id, createdAt } } }, message: said }, createdAt);
        }
        await channel.commit();
        const got = await asPhone(at, name, platform, runtime, key.publicKey);
        if (got.id !== manifest.id) refuse(`Published, but the server still answers ${got.id ?? got.type}.`);
        say(`Published. Phones take it at their next check.`);
      });
    }

    case 'rollback': {
      const runtime = thisRuntime();
      const head = channel.head(platform, runtime);
      if (!head) refuse(`Nothing is published for ${platform} runtime version ${runtime}: there is nothing to go back from.`);
      if (head.kind === 'rollback') refuse(`${platform} runtime version ${runtime} is already rolled back, since ${headTime(head)}.`);
      const commitTime = channel.time();
      const min = minimumUpdateFor(channel.policy, platform, runtime);
      const plan = [`roll ${platform} runtime version ${runtime} back from update ${head.id} to what came in the APK`];
      if (min) plan.push('stop requiring an update there: nothing published would meet it');
      return finish(plan, async () => {
        channel.setHead(platform, runtime, { kind: 'rollback', ...key.sign({ type: 'rollBackToEmbedded', parameters: { commitTime }, extra: {} }) });
        const { rollbacks, minimumUpdates } = channel.policy ?? {};
        const { [runtime]: _, ...left } = minimumUpdates?.[platform] ?? {};
        channel.setPolicy({ rollbacks: { ...rollbacks, [platform]: { ...rollbacks?.[platform], [runtime]: commitTime } }, minimumUpdates: { ...minimumUpdates, [platform]: left } }, commitTime);
        await channel.commit();
        const got = await asPhone(at, name, platform, runtime, key.publicKey);
        if (got.type !== 'rollBackToEmbedded') refuse('Written, but the server still answers an update.');
        say('Rolled back. Phones go back at their next start after a check.');
      });
    }

    case 'apk': {
      if (!argument) refuse('Which APK? mobile/android/app/build/outputs/apk/release/app-release.apk is what build-apk.sh makes.');
      const apk = from.apk(argument, env);
      checkApk(apk, { channel: name, publicKeyCert: readFileSync(path.resolve(root, env.AGENTBOX_MOBILE_UPDATES_CERT || 'updates.crt'), 'utf8'), url: new URL('/manifest', at.origin).href });
      const last = channel.apk;
      if (last && apk.versionCode <= last.versionCode) refuse(`The channel already has version code ${last.versionCode}: Android wouldn't install ${apk.versionCode} over it. Raise android.versionCode in app.json.`);
      if (last && apk.signer !== last.signer) refuse(`This APK is signed with another keystore than ${last.versionCode}: it wouldn't install over it.`);
      const bytes = readFileSync(argument);
      const hash = sha256(bytes);
      const record = { channel: name, package: apk.package, versionCode: apk.versionCode, versionName: apk.versionName, runtime: apk.runtime, signer: apk.signer, sha256: hash, size: bytes.length, publishedAt: channel.time() };
      const url = `${at.origin}/apk/${hash}.apk`;
      const plan = [`upload ${apk.versionName} (${apk.versionCode}), ${kb(bytes.length)}, runtime version ${apk.runtime}, and serve it at ${at.origin}/agentbox.apk`];
      if (last && last.runtime !== apk.runtime) plan.push(`its native code is new: phones keep getting ${last.versionCode}'s updates only from checkouts with runtime version ${last.runtime}`);
      if (channel.policy?.sideload) plan.push(`phones below ${channel.policy.sideload.minVersionCode}, which must install a new APK, are sent to this one`);
      return finish(plan, async () => {
        await channel.put({ key: `apk/${hash}.apk`, bytes, type: 'application/vnd.android.package-archive' });
        channel.setApk(record);
        if (channel.policy?.sideload) channel.setPolicy({ sideload: { ...channel.policy.sideload, apk: apkOf(record, url) } }, record.publishedAt);
        await channel.commit();
        say(`Published ${url}`);
      });
    }

    case 'policy':
      return policy(argument, { o, channel, at, message, finish, thisRuntime, say });

    default:
      refuse(`There is no ${command}.\n\n${usage}`);
  }
}

const apkOf = (record, url) => ({ url, versionCode: record.versionCode, versionName: record.versionName, size: record.size });

async function policy(what, { o, channel, at, message, finish, thisRuntime, say }) {
  const { platform } = o;
  if (what === 'clear') {
    const p = channel.policy;
    if (!p?.sideload && !p?.play && !p?.ios && !p?.message && !Object.values(p?.minimumUpdates ?? {}).some((m) => Object.keys(m).length)) return say('Nothing is required already.');
    return finish(['require nothing: phones held back get in at their next check'], async () => {
      channel.setPolicy({ sideload: undefined, play: undefined, ios: undefined, minimumUpdates: undefined, message: undefined }, channel.time());
      await channel.commit();
      say('Cleared.');
    });
  }
  if (what !== 'set') refuse('policy set, or policy clear.');
  const change = { message };
  const plan = [];
  const whole = (flag) => (/^[1-9]\d*$/.test(o[flag]) ? Number(o[flag]) : refuse(`--${flag} is a whole number.`));
  if (o['min-version-code'] !== undefined) {
    const min = whole('min-version-code');
    const record = channel.apk;
    if (!record || record.versionCode < min) refuse(`The newest APK published on ${channel.name} is ${record ? record.versionCode : 'none'}: phones would be asked for ${min}, which they can't get. Publish it first.`);
    const url = `${at.origin}/apk/${record.sha256}.apk`;
    if ((await sizeOf(url)) !== record.size) refuse(`${url} isn't being served whole: phones couldn't download it.`);
    change.sideload = { packageName: record.package, minVersionCode: min, apk: apkOf(record, url) };
    plan.push(`REQUIRE an APK: Android phones below version code ${min} show "Update required" and a link to ${record.versionName} (${record.versionCode})`);
  }
  if (o['min-play-version-code'] !== undefined) {
    const min = whole('min-play-version-code');
    const page = playPage(app.android.package);
    const res = await fetch(page).catch((err) => refuse(`${page} doesn't answer: ${err.message}`));
    if (!res.ok) refuse(`${page} answers HTTP ${res.status}: the app isn't public in Google Play, so phones would be sent nowhere.`);
    change.play = { minVersionCode: min };
    plan.push(`REQUIRE a Google Play build: phones below version code ${min} show "Update required" and a link to ${page}. Play doesn't say which one it serves: be sure ${min} is released to everybody`);
  }
  if (o['min-build'] !== undefined) {
    const storeUrl = o['store-url'] ?? channel.policy?.ios?.storeUrl ?? refuse("--min-build needs --store-url, the app's page in the App Store.");
    const res = await fetch(storeUrl).catch((err) => refuse(`${storeUrl} doesn't answer: ${err.message}`));
    if (!res.ok) refuse(`${storeUrl} answers HTTP ${res.status}: iPhones would be sent nowhere.`);
    change.ios = { minBuildNumber: whole('min-build'), storeUrl };
    plan.push(`REQUIRE a build: iPhones below build ${change.ios.minBuildNumber} show "Update required" and a link to ${storeUrl}`);
  }
  if (o['min-update']) {
    const runtime = thisRuntime();
    const head = channel.head(platform, runtime);
    if (head?.kind !== 'update') refuse(`No update is published for ${platform} runtime version ${runtime}: there is nothing to require.`);
    const all = channel.policy?.minimumUpdates;
    change.minimumUpdates = { ...all, [platform]: { ...all?.[platform], [runtime]: { id: head.id, createdAt: headTime(head) } } };
    plan.push(`REQUIRE update ${head.id}: ${platform} phones on runtime version ${runtime} show "Updating…" and restart into it`);
  }
  for (const [lang, text] of Object.entries(message ?? {})) plan.push(`say, in ${lang}: ${text}`);
  if (!plan.length) refuse('Set what? --min-version-code, --min-play-version-code, --min-build, --min-update, --notice-en, --notice-pt.');
  return finish(plan, async () => {
    channel.setPolicy(change, channel.time());
    await channel.commit();
    say('Set. Phones see it at their next check.');
  });
}

// checkApk refuses an APK that couldn't be updated over the air, or that
// would take its updates from elsewhere. build-apk.sh asks it too.
export function checkApk(apk, { channel, publicKeyCert, url }) {
  const wrong = (what) => refuse(`This APK ${what}: build it with scripts/build-apk.sh for the ${channel} channel.`);
  const plain = (pem) => pem.replace(/\s/g, '');
  if (apk.package !== app.android.package) wrong(`is ${apk.package || 'not one that can be read'}`);
  if (!apk.updates || !apk.runtime) wrong('takes no updates over the air');
  if (apk.distribution !== 'sideload') wrong('is a store build, which must not be given out here,');
  if (apk.channel !== channel) wrong(`takes its updates from the ${apk.channel || 'no'} channel`);
  if (apk.url !== url) wrong(`takes its updates from ${apk.url || 'nowhere'}`);
  if (plain(apk.certificate) !== plain(publicKeyCert)) wrong('trusts another signing key');
}

function status(channel, at, say) {
  const { doc, policy: p, apk } = channel;
  say(`${channel.name} channel at ${at.origin}`);
  say(apk ? `  APK: ${apk.versionName} (${apk.versionCode}), runtime version ${apk.runtime}, ${apk.publishedAt}` : '  APK: none');
  const heads = Object.entries(doc.heads ?? {}).flatMap(([platform, all]) => Object.entries(all).map(([runtime, head]) => [platform, runtime, head]));
  if (!heads.length) say('  Updates: none');
  for (const [platform, runtime, head] of heads) {
    const m = JSON.parse(head.body);
    const what = head.kind === 'rollback' ? 'rolled back to the APK' : `${m.id}: ${m.extra.agentbox.message} (${m.extra.agentbox.commit.slice(0, 9)})`;
    say(`  ${platform} ${runtime}: ${what}, ${headTime(head)}${minimumUpdateFor(p, platform, runtime) ? ', REQUIRED' : ''}`);
  }
  if (p?.sideload) say(`  REQUIRED: APK ${p.sideload.minVersionCode} or newer, from ${p.sideload.apk.url}`);
  if (p?.play) say(`  REQUIRED: Google Play build ${p.play.minVersionCode} or newer`);
  if (p?.ios) say(`  REQUIRED: iOS build ${p.ios.minBuildNumber} or newer, from ${p.ios.storeUrl}`);
  for (const [lang, text] of Object.entries(p?.message ?? {})) say(`  Says, in ${lang}: ${text}`);
}

if (import.meta.filename === process.argv[1]) {
  try {
    await main(process.argv.slice(2));
  } catch (err) {
    // A refusal is said plainly; anything else is a bug, or a tool's failure.
    console.error(err instanceof Refused || err.code?.startsWith?.('ERR_PARSE_ARGS') ? err.message : err.stderr || err);
    process.exit(1);
  }
}
