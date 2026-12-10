// Preloaded (node --require) into electron-builder by dist.mjs for --win on
// Linux: lets NSIS write the installer's uninstaller without wine.
//
// To build an NSIS installer, electron-builder first builds an uninstaller
// stub and runs it, under wine off Windows, to extract the uninstaller.
// On macOS it doesn't: wine broke there with Catalina, so it reads the
// uninstaller out of the stub with UninstallerReader (nsisUtil.js), in
// JavaScript, and falls back to wine only if that fails. That choice is the
// only use of isMacOsCatalina, so saying yes to it here takes the same path on
// Linux, and the release's Windows build no longer installs wine through apt
// (it hung CI's apt-get more than once, and took a minute when it didn't).
// electron-builder's own wine bundle (toolsets.wine 1.0.1) ships no Windows
// DLLs for Linux and can't start.
const { join } = require('node:path');
const macosVersion = require(require.resolve('app-builder-lib/out/util/macosVersion', { paths: [join(__dirname, '..')] }));
macosVersion.isMacOsCatalina = () => true;
