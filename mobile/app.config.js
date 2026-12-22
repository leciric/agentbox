// What app.json can't say: the channel and the certificate a test build uses,
// and the public key of that certificate, which the app checks the update
// policy's signature with (src/features/updates/signature.ts).
//
//   AGENTBOX_MOBILE_CHANNEL       production (the default) or preview
//   AGENTBOX_MOBILE_UPDATES_CERT  the certificate the app trusts, ./updates.crt by default
//   AGENTBOX_MOBILE_UPDATES_URL   the update server
//
// All three are part of the runtime version (the fingerprint covers this
// config), so an update signed or published for one never fits a build made
// with another. Publishing reads the same variables (scripts/updates.mjs).
const { X509Certificate } = require('node:crypto');
const { readFileSync } = require('node:fs');
const path = require('node:path');

const channels = ['production', 'preview'];

module.exports = ({ config }) => {
  const channel = process.env.AGENTBOX_MOBILE_CHANNEL || 'production';
  if (!channels.includes(channel)) throw new Error(`AGENTBOX_MOBILE_CHANNEL is ${channel}: it must be ${channels.join(' or ')}`);
  const certificate = path.resolve(__dirname, process.env.AGENTBOX_MOBILE_UPDATES_CERT || config.updates.codeSigningCertificate);
  const jwk = new X509Certificate(readFileSync(certificate)).publicKey.export({ format: 'jwk' });
  if (jwk.kty !== 'RSA' || jwk.e !== 'AQAB') throw new Error(`${certificate} must hold an RSA key with exponent 65537`);
  const url = process.env.AGENTBOX_MOBILE_UPDATES_URL || config.updates.url;
  return {
    ...config,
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
