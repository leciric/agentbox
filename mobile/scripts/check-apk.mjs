// What scripts/build-apk.sh asks of the APK it built: that it takes updates
// over the air from the channel it was built for, and with the runtime
// version that publishing from this checkout computes: the second argument,
// from before the build, and again now, since a build may write in what is hashed.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { checkApk, checkout } from './updates.mjs';
import { root, server } from './updates/channel.mjs';

const env = process.env;
const [file, before] = process.argv.slice(2);
const channel = env.AGENTBOX_MOBILE_CHANNEL || 'production';
try {
  const apk = checkout.apk(file, env);
  checkApk(apk, { channel, publicKeyCert: readFileSync(path.resolve(root, env.AGENTBOX_MOBILE_UPDATES_CERT || 'updates.crt'), 'utf8'), url: `${server(env).origin}/manifest` });
  const runtime = checkout.runtime(env, 'android');
  if (apk.runtime !== before || runtime !== before) {
    throw new Error(`The APK's runtime version is ${apk.runtime}; before the build this checkout's was ${before}, and now it is ${runtime}. They must be one, or updates won't reach this APK: the build changes something that fingerprint.config.js has to leave out.`);
  }
  console.log(`AgentBox ${apk.versionName} (${apk.versionCode}), ${channel} channel, runtime version ${runtime}`);
} catch (err) {
  console.error(err.stderr || err.message);
  process.exit(1);
}
