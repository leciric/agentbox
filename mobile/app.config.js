// What app.json can't say: the channel and the certificate a test build uses,
// and the public key of that certificate, which the app checks the update
// policy's signature with (src/features/updates/signature.ts).
//
//   AGENTBOX_MOBILE_CHANNEL       production (the default) or preview
//   AGENTBOX_MOBILE_UPDATES_CERT  the certificate the app trusts, ./updates.crt by default
//   AGENTBOX_MOBILE_UPDATES_URL   the update server
//
// These three are part of the runtime version (the fingerprint covers this
// config), so an update signed or published for one never fits a build made
// with another. Publishing reads the same variables (scripts/updates.mjs).
//
// Two more are not, so that one update reaches every build of the same native code:
//
//   GOOGLE_SERVICES_JSON          the path of Firebase's google-services.json, which
//                                 Android push needs; without it the app has no push
//   AGENTBOX_MOBILE_DISTRIBUTION  sideload (the default) or store (plugins/distribution.js)
//
// A store build on the production channel stops here while an account's value
// is missing (store.js).
const { X509Certificate } = require('node:crypto');
const { existsSync, readFileSync } = require('node:fs');
const path = require('node:path');
const { distribution } = require('./plugins/distribution.js');
const { buildProblems } = require('./store.js');

const channels = ['production', 'preview'];

module.exports = ({ config }) => {
  const channel = process.env.AGENTBOX_MOBILE_CHANNEL || 'production';
  if (!channels.includes(channel)) throw new Error(`AGENTBOX_MOBILE_CHANNEL is ${channel}: it must be ${channels.join(' or ')}`);
  const certificate = path.resolve(__dirname, process.env.AGENTBOX_MOBILE_UPDATES_CERT || config.updates.codeSigningCertificate);
  const jwk = new X509Certificate(readFileSync(certificate)).publicKey.export({ format: 'jwk' });
  if (jwk.kty !== 'RSA' || jwk.e !== 'AQAB') throw new Error(`${certificate} must hold an RSA key with exponent 65537`);
  const url = process.env.AGENTBOX_MOBILE_UPDATES_URL || config.updates.url;
  const env = process.env;
  if (env.EAS_BUILD === 'true' && !env.AGENTBOX_MOBILE_CHANNEL) throw new Error('This EAS build profile sets no AGENTBOX_MOBILE_CHANNEL in eas.json, so the app would take the production channel: say which.');
  if (distribution(env) === 'store' && channel === 'production') {
    const problems = buildProblems(config, env);
    if (problems.length) throw new Error(`This store build is missing:\n${problems.map((p) => `  - ${p}`).join('\n')}\n\`npm run check:store\` lists everything; RELEASING.md says where each comes from.`);
  }
  // eas-cli may set it, on the publisher's computer, to something other than a
  // file's path: only the builder has the file.
  const firebase = env.GOOGLE_SERVICES_JSON && existsSync(env.GOOGLE_SERVICES_JSON) ? env.GOOGLE_SERVICES_JSON : undefined;
  return {
    ...config,
    android: { ...config.android, ...(firebase ? { googleServicesFile: firebase } : {}) },
    updates: {
      ...config.updates,
      url,
      // expo-updates resolves it from the project's folder, absolute or not.
      codeSigningCertificate: `./${path.relative(__dirname, certificate)}`,
      requestHeaders: { ...config.updates.requestHeaders, 'expo-channel-name': channel },
    },
    extra: { ...config.extra, updates: { origin: new URL(url).origin, channel, publicKey: jwk.n } },
  };
};
