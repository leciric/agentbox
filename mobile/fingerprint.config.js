// The runtime version is a fingerprint of everything that makes the native
// half of the app: its config, plugins, native modules and patches. An update
// only ever runs on an APK whose fingerprint is its own.
//
// The version numbers are left out: a new versionCode, on its own, changes no
// native code, and the APK that carries it still takes the same updates.
/** @type {import('@expo/fingerprint').Config} */
module.exports = {
  sourceSkips: ['GitIgnore', 'ExpoConfigVersions', 'PackageJsonAndroidAndIosScriptsIfNotContainRun'],
};
