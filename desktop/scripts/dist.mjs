// Packages AgentBox as an AppImage, a .deb and a .pacman in dist/, with the
// agentbox command-line tool inside each (resources/bin/agentbox), built for
// this version.
//
// With --mac it packages the .dmg and .zip instead, for each architecture asked
// for (default: this machine's). A Mac's app carries two binaries: the macOS
// agentbox, which is the front end of AgentBox's Linux VM (internal/hostvm),
// and the Linux agentbox it installs in that VM, for the same architecture
// (the VM runs the Mac's own). electron-builder makes .dmg files only on a Mac.
// The macOS agentbox is built with cgo, and electron-builder signs it with
// build/entitlements.mac.plist, whose Virtualization entitlement the
// experimental vz driver needs.
//
// With --win, packages it for Windows instead: an NSIS installer and a
// portable .exe (or only the one named, so a release can build them on two
// machines at once), with two agentbox binaries inside, the Windows front end
// (resources/bin/agentbox.exe) and the Linux one it installs into AgentBox's
// WSL distro (resources/bin/agentbox-linux). Off Windows, the installer's
// uninstaller is read out of NSIS's stub without wine (nsis-no-wine.cjs).
//
//   npm run dist
//   npm run dist -- --mac [--arm64] [--x64]
//   npm run dist -- --win [nsis] [portable]
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { arch as hostArch, tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const repo = join(root, '..');
const { version } = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
const run = (cmd, args, cwd = root, env = {}) => execFileSync(cmd, args, { cwd, stdio: 'inherit', env: { ...process.env, ...env } });

// main.version is agentbox.exe's: the Windows build has no internal/cli (cmd/agentbox/main_windows.go).
const ldflags = `-s -w -X agentbox/internal/cli.version=${version} -X agentbox/internal/daemon.Version=${version} -X main.version=${version}`;
const goBuild = (out, env = {}) =>
  run('go', ['build', '-trimpath', '-ldflags', ldflags, '-o', join(repo, 'bin', out), './cmd/agentbox'], repo, env);

const args = process.argv.slice(2);
if (args.includes('--win')) {
  goBuild('agentbox.exe', { GOOS: 'windows', GOARCH: 'amd64' });
  goBuild('agentbox-linux', { GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '0' });
  run('node', [join(root, 'scripts', 'build.mjs')]);
  let targets = args.filter((a) => a === 'nsis' || a === 'portable');
  if (targets.length === 0) targets = ['nsis', 'portable'];
  const env = {};
  if (process.platform === 'linux') {
    const preload = `--require ${JSON.stringify(join(root, 'scripts', 'nsis-no-wine.cjs'))}`;
    env.NODE_OPTIONS = [process.env.NODE_OPTIONS, preload].filter(Boolean).join(' ');
  }
  run('npx', ['electron-builder', '--win', ...targets, '--x64', '--publish', 'never'], root, env);
} else if (!args.includes('--mac')) {
  goBuild('agentbox');
  run('node', [join(root, 'scripts', 'build.mjs')]);
  run('npx', ['electron-builder', '--linux', 'AppImage', 'deb', 'pacman', '--publish', 'never']);
} else {
  // electron-builder's names for the architectures, and Go's.
  const goArch = { arm64: 'arm64', x64: 'amd64' };
  let archs = args.filter((a) => a === '--arm64' || a === '--x64').map((a) => a.slice(2));
  if (archs.length === 0) archs = [hostArch() === 'arm64' ? 'arm64' : 'x64'];
  run('node', [join(root, 'scripts', 'build.mjs')]);
  // One architecture at a time: both binaries go to the fixed paths the
  // package copies from, so each .dmg gets its own pair.
  // Without a real certificate (CSC_LINK), sign ad hoc instead of leaving the
  // app unsigned: on Apple silicon, macOS's kernel refuses to run a Mach-O
  // binary that carries no signature at all, so a fully unsigned build never
  // launches there. "-" is electron-builder's identity for ad hoc signing;
  // hardenedRuntime plus build/entitlements.mac.plist works the same way
  // whether the identity behind it is ad hoc or Apple's.
  const identityArgs = process.env.CSC_LINK ? [] : ['-c.mac.identity=-'];
  for (const a of archs) {
    // With cgo: the vz driver (internal/hostvm/chv/vz_darwin.go) binds Apple's
    // Virtualization framework through it, which needs the macOS SDK, so the
    // macOS agentbox is built on a Mac, as this is.
    goBuild('agentbox', { GOOS: 'darwin', GOARCH: goArch[a], CGO_ENABLED: '1' });
    goBuild('agentbox-linux', { GOOS: 'linux', GOARCH: goArch[a], CGO_ENABLED: '0' });
    run('npx', ['electron-builder', '--mac', 'dmg', 'zip', `--${a}`, '--publish', 'never', ...identityArgs]);
    // Unpack the .zip and check its signature the way the app's in-place
    // update does (src/main/appupdate.ts), which refuses an app whose
    // signature doesn't verify: better the build fails than every update to it.
    const check = mkdtempSync(join(tmpdir(), 'agentbox-zip-'));
    run('ditto', ['-x', '-k', join(root, 'dist', `AgentBox-${version}-mac-${a}.zip`), check]);
    run('codesign', ['--verify', '--deep', '--strict', '--verbose=2', join(check, 'AgentBox.app')]);
    rmSync(check, { recursive: true, force: true });
  }
}
