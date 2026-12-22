#!/usr/bin/env bash
# Which of CI's jobs a change can break, from the files it changes: the
# `changes` job in .github/workflows/ci.yml runs it, and prints its answer as
# key=value lines for $GITHUB_OUTPUT. Anything it can't place runs.
#
#   scripts/ci-changes.sh <file listing the changed paths, one per line>
#
# PLATFORMS=true (push to main, a PR labelled ci:full) also works out whether
# the Windows job can be affected, which needs Go for `go list`; otherwise
# it's false, as CI only runs it there. macOS isn't CI's: nightly.yml and
# release.yml test it.
set -euo pipefail

files=$1
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

has() { grep -qE "$1" "$files"; }
out() { echo "$1=$2"; }

# A change to how CI decides, or to how it caches Go, runs everything.
if has '^(\.github/workflows/ci\.yml|scripts/ci-(changes|go-cache)\.sh)$'; then
  for k in go desktop mobile connect updates hub helm vuln windows; do out "$k" true; done
  exit 0
fi

# Go is everything the Go build, its tests, vet and lint can read: anything
# but the paths below, which nothing in Go embeds, opens or runs. Each Go
# package's own directory is Go whatever it holds (go:embed takes .md, .sh,
# .tmpl and .txt files, and tests read testdata/). desktop/src/shared/api.ts
# is Go's too: TestTypeScriptTypesAreUpToDate reads it, as
not_go='^(desktop/|mobile/|mobile-updates/|native/|connect/|docs/|promo/|packaging/|scripts/|\.github/|[^/]+\.md$|(.*/)?(AGENTS|CLAUDE)\.md$|LICENSE$|\.gitignore$|\.release-please-manifest\.json$|hub/(npm/|scripts/|[^/]+\.md$))'
go_too='^(desktop/src/shared/api\.ts)$'
go=false
if grep -qvE "$not_go" "$files" || has "$go_too"; then go=true; fi

# The desktop app, the vnc.js its build writes into the Go tree, and the
# feature catalogue its tests hold to the app's tabs (lib/features.test.ts).
desktop=false
if grep -vE '(^|/)(AGENTS|CLAUDE)\.md$' "$files" | grep -qE '^(desktop/|internal/machinesweb/static/vnc\.js$|internal/features/features\.json$|mise\.toml$)'; then desktop=true; fi

# The phone app, and what it imports of the desktop's: the API's types and
# the text's catalogs. The tests of its publish script run the update server.
mobile=false
if has '^(mobile/|mobile-updates/src/|desktop/src/shared/(api\.ts|i18n/)|mise\.toml$)'; then mobile=true; fi

# AgentBox Connect's Worker, and the messages the daemon made that its tests
# check (internal/connect/testdata).
connect=false
if has '^(connect/|internal/connect/testdata/|mise\.toml$)'; then connect=true; fi

# The phone app's update server.
updates=false
if has '^(mobile-updates/|mise\.toml$)'; then updates=true; fi

# The hub's npm packages (npx agentbox-hub): its Go, the protocol it imports,
# its launcher and build script, and the toolchain that builds them. Its Go
# tests run with everyone's, in the Go jobs.
hub=false
if has '^(hub/(cmd|internal|npm|scripts)/|hubapi/|go\.(mod|sum)$|mise\.toml$)'; then hub=true; fi

# The pool's Helm chart: helm lint and helm template (scripts/helm-check.sh).
# Nothing else reads it; the images it deploys are the Pool images workflow's.
# helm-check.sh also runs the runner image's entrypoint_test.sh.
helm=false
if has '^(packaging/helm/|packaging/runner/entrypoint|scripts/helm-check\.sh$)'; then helm=true; fi

vuln=false
if has '^go\.(mod|sum)$'; then vuln=true; fi

# Windows runs a few packages' tests, builds cmd/agentbox and runs it. The
# cross builds build and vet for it on Linux, so what only it can catch is in
# those packages, everything those packages import, the binary's own package,
# and the files only Windows builds: a change elsewhere can't reach them.
windows=false
if [ "${PLATFORMS:-false}" = true ] && $go; then
  always='^(go\.(mod|sum)|mise\.toml|\.gitattributes|cmd/.*)$'
  if has "$always"; then
    windows=true
  else
    # Every directory that holds a Go package, so that a file is placed in
    # the package it belongs to (its embedded files, its testdata/).
    pkgdirs=$(git ls-files '*.go' | sed -E 's#/[^/]+$##; /\.go$/s#.*#.#' | sort -u)
    deps() { go list -deps -test -f '{{if not .Standard}}{{.Dir}}{{end}}' "$@" | sed "s#^$root/##; s#^$root\$#.#" | sort -u; }
    if ! win_deps=$(GOOS=windows GOARCH=amd64 deps ./internal/hostos ./internal/hostwsl/...); then
      echo "go list failed: running Windows" >&2
      windows=true
    else
      while IFS= read -r f; do
        [ -n "$f" ] || continue
        case "$f" in
          # Windows' install script, which only Windows PowerShell 5.1 runs
          # the way `irm | iex` does.
          internal/installsh/install.ps1 | internal/installsh/installps1_test.go) windows=true; continue ;;
        esac
        case "$f" in
          desktop/src/shared/api.ts) f=internal/api/api.ts ;; # read by internal/api's test
        esac
        grep -qE "$not_go" <<<"$f" && continue
        # Files only Windows builds, wherever they are.
        if [[ "$f" == *.go ]]; then
          if [[ "$f" =~ _windows(_test)?\.go$ ]] || { [ -f "$f" ] && grep -qE '^//go:build .*windows' "$f"; }; then windows=true; fi
        fi
        # The package the file belongs to: its own directory or the nearest
        # above it with Go in it. None (a deleted package, testdata/ at the
        # root) counts.
        dir=$(dirname "$f")
        while [ "$dir" != . ] && ! grep -qxF "$dir" <<<"$pkgdirs"; do dir=$(dirname "$dir"); done
        if [ "$dir" = . ] && ! grep -qxF . <<<"$pkgdirs"; then
          [[ "$f" == */* ]] || continue # .golangci.yml and the like, at the root
          windows=true
          continue
        fi
        grep -qxF "$dir" <<<"$win_deps" && windows=true
      done <"$files"
    fi
  fi
fi

out go "$go"
out desktop "$desktop"
out mobile "$mobile"
out connect "$connect"
out updates "$updates"
out hub "$hub"
out helm "$helm"
out vuln "$vuln"
out windows "$windows"
