// Writes in the Android app how it was distributed, which it must know for
// good: a build for Google Play may not offer the sideloaded APK.
//
//   AGENTBOX_MOBILE_DISTRIBUTION  sideload (the default: scripts/build-apk.sh)
//                                 or store (every profile of eas.json)
//
// It goes in the manifest, which modules/update-recovery reads, and not in
// the app's config: the config the JavaScript sees is the one of the update
// it runs, whoever that was published for. And as the native code is the
// same, the two have one runtime version, and take the same updates: so
// this reads the variable itself, rather than take it as an option, which
// the fingerprint would cover.
const { AndroidConfig, withAndroidManifest } = require('expo/config-plugins');

const key = 'dev.agentbox.distribution';

function distribution(env = process.env) {
  const value = env.AGENTBOX_MOBILE_DISTRIBUTION || 'sideload';
  if (value !== 'store' && value !== 'sideload') throw new Error(`AGENTBOX_MOBILE_DISTRIBUTION is ${value}: it must be store or sideload`);
  return value;
}

module.exports = (config) =>
  withAndroidManifest(config, (mod) => {
    AndroidConfig.Manifest.addMetaDataItemToMainApplication(AndroidConfig.Manifest.getMainApplicationOrThrow(mod.modResults), key, distribution());
    return mod;
  });
module.exports.distribution = distribution;
