// Lists what is still missing before a store build: `npm run check:store`,
// with `-- --platform android|ios` for one store alone. It exits 1 while
// something it can see is missing. It needs no account and asks nobody: what
// only the accounts know, it says to check there. RELEASING.md has the steps.
import { execFileSync } from 'node:child_process';
import { createPrivateKey, createPublicKey, X509Certificate } from 'node:crypto';
import { existsSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { homedir } from 'node:os';
import path from 'node:path';
import { parseArgs } from 'node:util';

const { ascAppIdProblem, firebaseProblem, projectIdProblem, read } = createRequire(import.meta.url)('../store.js');
const root = path.resolve(import.meta.dirname, '..');

// report is what is missing: build stops a store build, submit an app's
// review, and ask is what this computer can't tell.
export function report({ platforms, app, eas, pkg, env, privacy, sdk, signing, home = homedir() }) {
  const android = platforms.includes('android');
  const ios = platforms.includes('ios');
  const kept = path.join(home, '.config/agentbox-mobile/google-services.json');
  const firebase = env.GOOGLE_SERVICES_JSON || (existsSync(kept) ? kept : undefined);
  const build = [
    projectIdProblem(app.extra?.eas?.projectId),
    app.owner ? undefined : 'owner in app.json is missing: the Expo organization the project is in.',
    ios ? ascAppIdProblem(eas) : undefined,
    android && firebase ? firebaseProblem(firebase, app.android.package) : undefined,
    android ? sdk : undefined,
    app.version === pkg.version ? undefined : `version is ${app.version} in app.json and ${pkg.version} in package.json: they must match.`,
    signing,
  ].filter(Boolean);
  const gaps = privacy.match(/GAP \d+|DRAFT|RASCUNHO/g)?.length;
  const submit = [
    gaps ? `The privacy policy is a draft, with ${gaps} marks left to fill in: grep -nE 'GAP|DRAFT|RASCUNHO' docs/privacy-policy*.md` : undefined,
    'An AgentBox Connect account can\'t be deleted, from the app or the web, and both stores ask for it (RELEASING.md, Store forms). Take this line out of scripts/check-store.mjs when it can.',
  ].filter(Boolean);
  const ask = [
    android ? `EAS has the Firebase file as GOOGLE_SERVICES_JSON (a build stops without it): eas env:list --environment production.${firebase ? '' : ` This computer has no copy at ${kept}, which the sideloaded APK needs for push.`}` : undefined,
    android ? 'EAS has the FCM V1 key, which push is sent with, and Google Play\'s service account key: eas credentials -p android' : undefined,
    ios ? 'EAS has the APNs key, the distribution certificate and the App Store Connect API key: eas credentials -p ios' : undefined,
  ].filter(Boolean);
  return { build, submit, ask };
}

// signingProblem is why this computer can't sign updates for the app being
// built. A store build made with a certificate whose key is lost could never
// be updated over the air.
export function signingProblem(env, certificate, home = homedir()) {
  const file = env.AGENTBOX_MOBILE_UPDATES_KEY || path.join(home, '.config/agentbox-mobile/updates-signing.key');
  const fix = 'Find it, or replace it with updates.crt before the first store build (RELEASING.md, Replacing the signing key).';
  let key;
  try {
    key = createPrivateKey(readFileSync(file));
  } catch {
    return `The key that signs updates over the air can't be read at ${file}. ${fix}`;
  }
  const n = (k) => k.export({ format: 'jwk' }).n;
  return n(createPublicKey(key)) === n(new X509Certificate(certificate).publicKey) ? undefined : `The key at ${file} is not the one of updates.crt, which the app trusts. ${fix}`;
}

function sdkProblem() {
  try {
    execFileSync(process.execPath, [path.join(root, 'scripts/check-target-sdk.mjs')], { encoding: 'utf8', stdio: 'pipe' });
  } catch (err) {
    return err.stderr.trim();
  }
}

if (import.meta.filename === process.argv[1]) {
  const { platform = 'all' } = parseArgs({ options: { platform: { type: 'string' } } }).values;
  if (!['all', 'android', 'ios'].includes(platform)) {
    console.error('--platform is android, ios or all.');
    process.exit(2);
  }
  const { env } = process;
  const doc = (name) => readFileSync(path.join(root, '../docs', name), 'utf8');
  const { build, submit, ask } = report({
    platforms: platform === 'all' ? ['android', 'ios'] : [platform],
    app: read('app.json').expo,
    eas: read('eas.json'),
    pkg: read('package.json'),
    env,
    privacy: doc('privacy-policy.md') + doc('privacy-policy.pt-BR.md'),
    sdk: sdkProblem(),
    signing: signingProblem(env, readFileSync(path.join(root, 'updates.crt'))),
  });
  const say = (title, lines, mark) => lines.length && console.log(`${title}\n${lines.map((l) => `  ${mark} ${l}`).join('\n')}\n`);
  say('Missing before a store build:', build, '✗');
  say('Missing before submitting for review:', submit, '✗');
  say("Can't be seen from here, check it's done:", ask, '?');
  console.log(build.length ? 'Not ready for a store build.' : 'Ready for a store build.');
  process.exitCode = build.length ? 1 : 0;
}
