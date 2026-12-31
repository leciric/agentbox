// The runtime version is a fingerprint of everything that makes the native
// half of the app: its config, plugins, native modules and patches. An update
// only ever runs on an APK whose fingerprint is its own.
//
// The version numbers are left out: a new versionCode, on its own, changes no
// native code, and the APK that carries it still takes the same updates. So
// are package.json's scripts and .gitignore, which nothing native reads.
//
// Two files expo hashes are left out as well, for changing no native code:
// eas.json, which filling in an account's value changes (what it sets for a
// build, the channel, is in the app's config), and Firebase's
// google-services.json, which is on EAS and not in a checkout, so publishing
// couldn't compute the version of a build made with it. Its presence is only
// a few strings in the APK, and the JavaScript copes without them (push.ts).
//
// It must come out the same before and after a build, or an APK would carry a
// version that no clean checkout computes, and get no updates. A build writes
// in the native modules it hashes: .kotlin folders (expo's own list leaves out
// build, .gradle and .cxx), and React Native's Gradle plugin takes the package
// attribute out of their AndroidManifest.xml. build-apk.sh checks it.
const { existsSync } = require('node:fs');
const path = require('node:path');

const firebase = process.env.GOOGLE_SERVICES_JSON;

/** @type {import('@expo/fingerprint').Config} */
module.exports = {
  // The Firebase file by the very path expo hashes it by, relative and maybe outside the app.
  ignorePaths: ['**/.kotlin/**/*', 'eas.json', '.easignore', ...(firebase && existsSync(path.resolve(__dirname, firebase)) ? [path.relative(__dirname, path.resolve(__dirname, firebase))] : [])],
  sourceSkips: ['ExpoConfigVersions', 'PackageJsonScriptsAll', 'GitIgnore'],
  fileHookTransform: (source, chunk) =>
    chunk && source.type === 'file' && source.filePath.endsWith('AndroidManifest.xml') ? chunk.toString().replace(/(<manifest[^>]*?)\s+package="[^"]*"/, '$1').replace(/<manifest\s+/, '<manifest ') : chunk,
};
