// What an APK says about itself, read from the file: its version, who signed
// it, and what makes it take updates over the air.
import { execFileSync } from 'node:child_process';
import { readdirSync } from 'node:fs';
import { homedir } from 'node:os';
import path from 'node:path';
import { refuse } from './channel.mjs';

function tool(env, name) {
  const sdk = env.ANDROID_HOME || path.join(homedir(), 'android-sdk');
  let versions = [];
  try {
    versions = readdirSync(path.join(sdk, 'build-tools')).filter((v) => /^[\d.]+$/.test(v));
  } catch {
    // said below
  }
  const newest = versions.sort((a, b) => a.localeCompare(b, 'en', { numeric: true })).at(-1);
  if (!newest) refuse(`No Android build tools in ${sdk} (set ANDROID_HOME): they read the APK.`);
  return path.join(sdk, 'build-tools', newest, name);
}

const run = (file, args) => execFileSync(file, args, { encoding: 'utf8', maxBuffer: 1 << 26, stdio: ['ignore', 'pipe', 'pipe'] });

export function inspectApk(file, env = process.env) {
  const badging = run(tool(env, 'aapt2'), ['dump', 'badging', file]);
  const about = (name) => new RegExp(`^package:.* ${name}='([^']*)'`, 'm').exec(badging)?.[1] ?? '';
  const signers = run(tool(env, 'apksigner'), ['verify', '--print-certs', file]);
  let runtime = '';
  try {
    runtime = run('unzip', ['-p', file, 'assets/fingerprint']).trim();
  } catch {
    // none: it takes no updates
  }
  return {
    package: about('name'),
    versionCode: Number(about('versionCode')),
    versionName: about('versionName'),
    signer: /certificate SHA-256 digest: ([0-9a-f]{64})/.exec(signers)?.[1] ?? '',
    runtime,
    ...metadata(run(tool(env, 'aapt2'), ['dump', 'xmltree', '--file', 'AndroidManifest.xml', file])),
  };
}

// metadata picks expo-updates' settings, and how the build is distributed
// (plugins/distribution.js), out of aapt2's tree of the manifest,
// where each meta-data is a name line followed by a value line. The
// certificate is a value of many lines.
export function metadata(tree) {
  const value = (name, prefix = 'expo\\.modules\\.updates\\.') => new RegExp(`:name\\(0x[0-9a-f]+\\)="${prefix}${name}"[^\\n]*\\n\\s*A: \\S*:value\\(0x[0-9a-f]+\\)=(?:"([\\s\\S]*?)" \\(Raw|(\\S+))`).exec(tree)?.slice(1).find((v) => v !== undefined) ?? '';
  let headers = {};
  try {
    headers = JSON.parse(value('UPDATES_CONFIGURATION_REQUEST_HEADERS_KEY').replaceAll('\\"', '"'));
  } catch {
    // none
  }
  return {
    distribution: value('distribution', 'dev\\.agentbox\\.'),
    updates: value('ENABLED') === 'true',
    url: value('EXPO_UPDATE_URL'),
    runtimeSetting: value('EXPO_RUNTIME_VERSION'),
    channel: headers['expo-channel-name'] ?? '',
    certificate: value('CODE_SIGNING_CERTIFICATE').replaceAll('\\n', '\n'),
  };
}
