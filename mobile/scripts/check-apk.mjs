// What scripts/build-apk.sh asks of the APK it built: that it takes updates
// over the air from the channel it was built for, and with the runtime
// version that publishing from this checkout computes.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { checkApk, checkout } from './updates.mjs';
import { root, server } from './updates/channel.mjs';

const env = process.env;
const channel = env.AGENTBOX_MOBILE_CHANNEL || 'production';
try {
  const apk = checkout.apk(process.argv[2], env);
  checkApk(apk, { channel, publicKeyCert: readFileSync(path.resolve(root, env.AGENTBOX_MOBILE_UPDATES_CERT || 'updates.crt'), 'utf8'), url: `${server(env).origin}/manifest` });
  const runtime = checkout.runtime(env, 'android');
  if (apk.runtime !== runtime) throw new Error(`The APK's runtime version is ${apk.runtime}, but publishing would make updates for ${runtime}.`);
  console.log(`AgentBox ${apk.versionName} (${apk.versionCode}), ${channel} channel, runtime version ${runtime}`);
} catch (err) {
  console.error(err.stderr || err.message);
  process.exit(1);
}
