#!/usr/bin/env bash
# Builds a release, for the version in desktop/package.json: the AppImage (and
# latest-linux.yml, its update feed), the .deb and the .pacman (the app, with
# the command-line tool inside each), the Windows installer and portable .exe
# (D94), the command-line tool alone (for Linux on x86-64 and arm64, and for
# macOS, where it is the front end of AgentBox's Linux VM), and their
# checksums, in desktop/dist/release/v<version>/.
# The Windows build runs on Linux, and needs wine for the installer's
# uninstaller. The Mac app is built by the release workflow's macos job, on a
# Mac, and never goes through this script; the macOS command-line tool is
# built there too (--mac-cli), since it needs cgo and the macOS SDK for the
# experimental vz driver, and signing with its entitlement (scripts/mac-sign.sh).
#
# It publishes nothing. .github/workflows/release.yml calls it for every part,
# so what a release is — and what it has to pass — has one definition wherever
# the release is made. release-please (D95) makes the release itself, as a
# draft, and its own commit bumps desktop/package.json and CHANGELOG.md before
# this ever runs: there is no local equivalent of this script that also tags
# and pushes, since release-please owns both.
#
#   scripts/release-build.sh --tag v0.7.1 [--check | --linux | --windows[-setup|-portable] | --mac-cli [--arch arm64|amd64]]
#   scripts/release-build.sh --nightly 20260929.12 --tag v0.8.0-nightly.20260929.12 [--release X.Y.Z] [--check | --stamp | --linux | ...]
#
# --tag is the tag the caller means to publish: the build refuses to produce
# anything else, so a workflow run can't be given the wrong version by hand.
#
# --nightly <YYYYMMDD>.<run> builds a nightly instead (.github/workflows/nightly.yml):
# desktop/package.json's version, which on the release PR is already the next
# release, becomes <version>-nightly.<YYYYMMDD>.<run>, a semver prerelease
# that sorts before the release it leads up to and after every nightly before
# it. The version is written into desktop/package.json and package-lock.json
# for the build, since everything built reads it from there, and put back
# afterwards; --stamp only writes it, for the Mac app, which the workflow
# builds without this script. A nightly's --check wants a clean checkout and
# no release with its tag yet, since the nightly workflow makes the release
# itself, after the builds, rather than release-please making a draft first.
#
# --release <X.Y.Z> (nightly only) names the release the nightly leads up to
# when the checkout's desktop/package.json isn't it: a nightly of main's tip,
# built while the release PR is behind main, takes the PR head's version.
#
# With no part given, it checks and builds everything but the Mac's (Linux
# then Windows) and writes SHA256SUMS over the lot. The release workflow
# instead runs the parts as separate jobs, in parallel: --check once, then
# --linux, --windows-setup and --windows-portable alongside each other and,
# for each architecture, the Mac app and its command-line tool (--mac-cli
# --arch), each part writing only what
# it built to desktop/dist/release/, without a checksum file — the workflow's
# publish job sums the merged result once every part has finished.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)

want=
nightly=
release_arg=
part=all
arch=
while [ $# -gt 0 ]; do
  case $1 in
    --tag) want=${2:-}; [ -n "$want" ] || { echo "--tag needs a tag" >&2; exit 2; }; shift 2 ;;
    --nightly) nightly=${2:-}; [[ $nightly =~ ^[0-9]{8}\.[1-9][0-9]*$ ]] || { echo "--nightly needs <YYYYMMDD>.<run>, not \"$nightly\"" >&2; exit 2; }; shift 2 ;;
    --release) release_arg=${2:-}; [ -z "$release_arg" ] || [[ $release_arg =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "--release needs X.Y.Z, not \"$release_arg\"" >&2; exit 2; }; shift 2 ;;
    --arch) arch=${2:-}; [[ $arch =~ ^(arm64|amd64)$ ]] || { echo "--arch is arm64 or amd64, not \"$arch\"" >&2; exit 2; }; shift 2 ;;
    --check|--stamp|--linux|--windows|--windows-setup|--windows-portable|--mac-cli) part=${1#--}; shift ;;
    *) echo "usage: scripts/release-build.sh [--nightly <YYYYMMDD>.<run> [--release X.Y.Z]] [--tag v<version>] [--check | --stamp | --linux | --windows[-setup|-portable] | --mac-cli [--arch arm64|amd64]]" >&2; exit 2 ;;
  esac
done
[ -z "$release_arg" ] || [ -n "$nightly" ] || { echo "--release is for a nightly: give --nightly too" >&2; exit 2; }
[ -z "$arch" ] || [ "$part" = mac-cli ] || { echo "--arch is for --mac-cli" >&2; exit 2; }
[ -n "$nightly" ] || [ "$part" != stamp ] || { echo "--stamp is for a nightly: give --nightly too" >&2; exit 2; }

version=$(node -p "require('$root/desktop/package.json').version")
if [ -n "$nightly" ]; then
  # From the release's version, or from a nightly's, when a job stamped it
  # already: the same nightly either way.
  release=${release_arg:-${version%%-*}}
  [[ $release =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "desktop/package.json is $version, which isn't a release a nightly can lead up to" >&2; exit 1; }
  version=$release-nightly.$nightly
fi
tag=v$version
out=$root/desktop/dist/release/$tag

[ -z "$want" ] || [ "$want" = "$tag" ] || { echo "asked to release $want, but desktop/package.json is $version, which releases as $tag" >&2; exit 1; }

# release-please's own commit lands the version bump and the changelog, so the
# checkout is already clean and $tag already exists, as a draft release, by
# the time this runs. The only thing left to check is that the tag this job
# was asked to build still points at what it built from.
check() {
  [ -z "$(git -C "$root" status --porcelain)" ] || { echo "the checkout has uncommitted changes: commit them, so the release matches a commit" >&2; exit 1; }
  if [ -n "$nightly" ]; then
    # gh answers "release not found" the same whether or not the tag exists
    # without a release, so ask for the tag as well.
    ! gh release view "$tag" >/dev/null 2>&1 || { echo "$tag is already released: a nightly is never rebuilt, the next one gets a new run number" >&2; exit 1; }
    ! git -C "$root" ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null 2>&1 || { echo "the tag $tag already exists" >&2; exit 1; }
    return
  fi
  is_draft=$(gh release view "$tag" --json isDraft --jq .isDraft 2>/dev/null) || { echo "$tag has no GitHub release yet" >&2; exit 1; }
  [ "$is_draft" = "true" ] || { echo "$tag is already published: a published release doesn't get rebuilt" >&2; exit 1; }
}

# stamp writes a nightly's version into desktop/package.json and
# package-lock.json (its two root version fields, the ones release-please
# bumps), where dist.mjs and electron-builder read it.
stamp() {
  node -e '
    const fs = require("fs");
    const [version, ...files] = process.argv.slice(1);
    for (const f of files) {
      const json = JSON.parse(fs.readFileSync(f, "utf8"));
      json.version = version;
      if (json.packages && json.packages[""]) json.packages[""].version = version;
      fs.writeFileSync(f, JSON.stringify(json, null, 2) + "\n");
    }' "$version" "$root/desktop/package.json" "$root/desktop/package-lock.json"
}

# stamp_for_build is a nightly's build stamping the version for its own sake:
# it puts the files back when it's done, so a build on a developer's checkout
# leaves nothing behind. --stamp is the one part that means to leave it.
stamp_for_build() {
  [ -n "$nightly" ] || return 0
  stamp
  trap 'git -C "$root" checkout -- desktop/package.json desktop/package-lock.json' EXIT
}

ldflags="-s -w -X agentbox/internal/cli.version=$version -X agentbox/internal/daemon.Version=$version"

build_linux() {
  echo "==> Building AgentBox $version (Linux)"
  npm --prefix "$root/desktop" run dist
  mkdir -p "$out"
  cp "$root/desktop/dist/AgentBox-$version-x86_64.AppImage" "$out/"
  cp "$root/desktop/dist/AgentBox-$version-amd64.deb" "$out/"
  cp "$root/desktop/dist/AgentBox-$version-x64.pacman" "$out/"
  # latest-linux.yml is the AppImage's update feed: the app updates itself in
  # place from the release the daemon picks for its channel, reading this file
  # from that release's assets (desktop/src/main/appupdate.ts) for the
  # AppImage's name, size and sha512. Each release, nightly or stable, has its
  # own, under the same name (detectUpdateChannel is off in package.json).
  grep -qx "version: $version" "$root/desktop/dist/latest-linux.yml" || { echo "desktop/dist/latest-linux.yml isn't for $version" >&2; exit 1; }
  cp "$root/desktop/dist/latest-linux.yml" "$out/"
  cp "$root/bin/agentbox" "$out/agentbox-$version-linux-amd64"
  # The command-line tool for a Mac is two files: the macOS agentbox, built
  # on a Mac (--mac-cli), and the Linux one it installs in the VM, which it
  # looks for beside itself as agentbox-linux (the README's "On a Mac"):
  # linux-arm64 for Apple silicon, linux-amd64 above for Intel.
  (cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$ldflags" -o "$out/agentbox-$version-linux-arm64" ./cmd/agentbox)
  chmod +x "$out"/AgentBox-* "$out"/agentbox-*
  "$out/agentbox-$version-linux-amd64" --version | grep -qx "agentbox version $version" || { echo "the binary isn't version $version" >&2; exit 1; }
}

# build_mac_cli builds the macOS agentbox for Apple silicon and Intel (or
# only --arch's), with cgo, and signs each with the Virtualization entitlement: with
# MAC_SIGN_IDENTITY's certificate when it's set, ad hoc when it isn't.
build_mac_cli() {
  echo "==> Building AgentBox $version's command-line tool (macOS)"
  [ "$(uname -s)" = Darwin ] || { echo "the macOS agentbox is built on a Mac: it needs cgo and the macOS SDK" >&2; exit 1; }
  mkdir -p "$out"
  for a in ${arch:-arm64 amd64}; do
    (cd "$root" && CGO_ENABLED=1 GOOS=darwin GOARCH=$a go build -trimpath -ldflags "$ldflags" -o "$out/agentbox-$version-darwin-$a" ./cmd/agentbox)
  done
  "$root/scripts/mac-sign.sh" ${MAC_SIGN_IDENTITY:+--identity "$MAC_SIGN_IDENTITY"} "$out"/agentbox-"$version"-darwin-*
  # A Mac on Apple silicon runs the Intel binary too, through Rosetta. An
  # Intel Mac, as the workflows' runners are, can't run the arm64 one: when
  # that's all it built, look for the version inside it.
  here=$(uname -m); [ "$here" = x86_64 ] && here=amd64
  if [ "$here" = amd64 ] && [ "$arch" = arm64 ]; then
    grep -qaF "$version" "$out/agentbox-$version-darwin-arm64" || { echo "the binary isn't version $version" >&2; exit 1; }
    return
  fi
  [ -e "$out/agentbox-$version-darwin-$here" ] || here=$arch
  "$out/agentbox-$version-darwin-$here" --version | grep -qx "agentbox version $version" || { echo "the binary isn't version $version" >&2; exit 1; }
}

# build_windows builds the installer (setup) and the portable .exe, or only
# the one it's given.
build_windows() {
  echo "==> Building AgentBox $version (Windows${1:+, $1})"
  local target=
  case ${1:-} in
    setup) target=nsis ;;
    portable) target=portable ;;
  esac
  # shellcheck disable=SC2086 # none, or one word
  npm --prefix "$root/desktop" run dist -- --win $target
  mkdir -p "$out"
  [ "${1:-}" = portable ] || cp "$root/desktop/dist/AgentBox-$version-x64-setup.exe" "$out/"
  [ "${1:-}" = setup ] || cp "$root/desktop/dist/AgentBox-$version-x64-portable.exe" "$out/"
}

case $part in
  check) check ;;
  stamp) stamp; echo "==> desktop/package.json is $version" ;;
  linux) stamp_for_build; rm -rf "$out"; mkdir -p "$out"; build_linux ;;
  windows) stamp_for_build; rm -rf "$out"; mkdir -p "$out"; build_windows ;;
  windows-setup) stamp_for_build; rm -rf "$out"; mkdir -p "$out"; build_windows setup ;;
  windows-portable) stamp_for_build; rm -rf "$out"; mkdir -p "$out"; build_windows portable ;;
  mac-cli) stamp_for_build; rm -rf "$out"; mkdir -p "$out"; build_mac_cli ;;
  all)
    check
    stamp_for_build
    rm -rf "$out"
    mkdir -p "$out"
    build_linux
    build_windows
    (cd "$out" && sha256sum AgentBox-* agentbox-* >SHA256SUMS && cat SHA256SUMS)
    ;;
esac
[ "$part" = stamp ] || echo "==> $tag ($part) is built in $out"
