// The runtime version is a fingerprint of everything that makes the native
// half of the app: its config, plugins, native modules and patches. An update
// only ever runs on an APK whose fingerprint is its own.
//
// The version numbers are left out: a new versionCode, on its own, changes no
// native code, and the APK that carries it still takes the same updates. So
// are package.json's scripts and .gitignore, which nothing native reads.
//
// It must come out the same before and after a build, or an APK would carry a
// version that no clean checkout computes, and get no updates. A build writes
// in the native modules it hashes: .kotlin folders (expo's own list leaves out
// build, .gradle and .cxx), and React Native's Gradle plugin takes the package
// attribute out of their AndroidManifest.xml. build-apk.sh checks it.
/** @type {import('@expo/fingerprint').Config} */
module.exports = {
  ignorePaths: ['**/.kotlin/**/*'],
  sourceSkips: ['ExpoConfigVersions', 'PackageJsonScriptsAll', 'GitIgnore'],
  fileHookTransform: (source, chunk) =>
    chunk && source.type === 'file' && source.filePath.endsWith('AndroidManifest.xml') ? chunk.toString().replace(/(<manifest[^>]*?)\s+package="[^"]*"/, '$1').replace(/<manifest\s+/, '<manifest ') : chunk,
};
