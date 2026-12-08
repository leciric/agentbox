#!/usr/bin/env bash
# Gets a checkout ready for one part of scripts/release-build.sh, in the
# release and nightly workflows: installs the desktop app's npm packages and,
# at the same time, compiles the Go packages that part's binaries are made of
# into Go's build cache. The part's own go builds then only link, since
# they compile the same packages for the same targets with the same flags
# (-ldflags only matters to the linker).
#
# Started cold, Go's compile is most of a part's time (the macOS one, with
# cgo, is the longest), and it needs the CPU while npm ci mostly waits on the
# network, so the two overlap; a release's Go caches are only saved on main
# and rarely survive until the next one (CI's own fill the repository's).
#
#   scripts/release-prepare.sh linux | windows | mac-arm64 | mac-amd64
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)

# warm compiles ./cmd/agentbox with the environment it's given, as
# desktop/scripts/dist.mjs and release-build.sh build it.
warm() {
  (cd "$root" && env "$@" go build -trimpath -o /dev/null ./cmd/agentbox)
}

case ${1:-} in
  # dist.mjs: the host's; release-build.sh: Linux arm64's.
  linux) builds=('' 'CGO_ENABLED=0 GOOS=linux GOARCH=arm64') ;;
  # dist.mjs --win: agentbox.exe, and the Linux one it installs into WSL.
  windows) builds=('GOOS=windows GOARCH=amd64' 'GOOS=linux GOARCH=amd64 CGO_ENABLED=0') ;;
  # dist.mjs --mac and --mac-cli: the macOS one, with cgo, and the Linux one
  # the app installs in its VM.
  mac-arm64 | mac-amd64)
    a=${1#mac-}
    builds=("GOOS=darwin GOARCH=$a CGO_ENABLED=1" "GOOS=linux GOARCH=$a CGO_ENABLED=0")
    ;;
  *) echo "usage: scripts/release-prepare.sh linux | windows | mac-arm64 | mac-amd64" >&2; exit 2 ;;
esac

logs=$(mktemp -d)
pids=()
for i in "${!builds[@]}"; do
  # shellcheck disable=SC2086 # one VAR=value a word
  warm ${builds[$i]} >"$logs/$i.log" 2>&1 &
  pids+=($!)
done

npm --prefix "$root/desktop" ci --prefer-offline --no-audit --no-fund

# A compile that fails here fails again in the build, which reports it: this
# only says so.
for i in "${!pids[@]}"; do
  if ! wait "${pids[$i]}"; then
    echo "::warning::compiling ahead (${builds[$i]:-the host}) failed; the build will compile it again"
    cat "$logs/$i.log"
  fi
done
rm -rf "$logs"
