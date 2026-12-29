#!/usr/bin/env bash
# The check an agent must pass before it may finish: AgentBox runs it after
# each turn that ends an agent's task (project Settings → Check before
# finishing, which defaults to this file) and sends the agent back with its
# output while it fails. Run it yourself the same way:
#
#   scripts/check.sh                   # what changed since the merge base with origin/main
#   CHECK_BASE=<ref> scripts/check.sh  # since another ref
#
# Only what is cheap and what the change touches, so it can never become the
# full suite: gofmt, go build, go vet and go test on the Go packages the
# change touches (not those that import them: CI runs those), and the desktop
# app's typecheck and lint when desktop/ changed. A clean tree passes at once.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 2

# An agent's machine keeps temporary files in /t, its $TMPDIR. A machine that
# has /t but no TMPDIR (a pool's runner pod) would make Go's test directories
# under /tmp, where the daemon's sockets outgrow a unix socket's 107 bytes.
if [ -z "${TMPDIR:-}" ] && [ -d /t ] && [ -w /t ]; then export TMPDIR=/t; fi

base_ref=${CHECK_BASE:-}
if [ -z "$base_ref" ]; then
  for r in origin/main main; do
    if git rev-parse -q --verify "$r^{commit}" >/dev/null; then base_ref=$r; break; fi
  done
fi
if [ -z "$base_ref" ] || ! base=$(git merge-base HEAD "$base_ref" 2>/dev/null); then
  echo "check.sh: no merge base with ${base_ref:-origin/main}: set CHECK_BASE to the branch this work started from" >&2
  exit 2
fi

# Committed, staged, unstaged and untracked: everything the work changed.
changed=$({ git diff --name-only "$base"; git diff --name-only --cached; git ls-files --others --exclude-standard; } | sort -u)
if [ -z "$changed" ]; then
  echo "check.sh: nothing changed since $base_ref"
  exit 0
fi

# The Go packages the change touches: each changed file's nearest directory
# with Go files in it (a template it embeds, its testdata). The generated
# TypeScript and Rust types are internal/api's (its tests compare them).
pkgs=()
gofiles=()
desktop=false
add() {
  local p
  for p in "${pkgs[@]}"; do [ "$p" = "$1" ] && return; done
  pkgs+=("$1")
}
while IFS= read -r f; do
  case $f in
    desktop/src/shared/api.ts | native/crates/agentbox-api/src/types.rs) add ./internal/api ;;
  esac
  case $f in
    desktop/*) desktop=true; continue ;;
    mobile/* | native/* | connect/* | docs/* | promo/* | packaging/* | scripts/* | .github/*) continue ;;
  esac
  case $f in *.go) [ -f "$f" ] && gofiles+=("$f") ;; esac
  d=$(dirname "$f")
  d=${d%%/testdata*}
  while [ "$d" != . ] && ! compgen -G "$d/*.go" >/dev/null; do d=$(dirname "$d"); done
  [ "$d" != . ] && add "./$d"
done <<<"$changed"

failed=()
summary=""
# step runs one check, printing its output, and keeps the lines worth
# repeating at the end, which is all of it AgentBox shows the agent.
step() {
  local name=$1 filter=$2 out
  shift 2
  echo "== $name"
  out=$("$@" 2>&1)
  local code=$?
  [ -n "$out" ] && printf '%s\n' "$out"
  if [ $code -ne 0 ]; then
    failed+=("$name")
    local key
    key=$(printf '%s\n' "$out" | grep -E "$filter" | head -n 15)
    [ -z "$key" ] && key=$(printf '%s\n' "$out" | tail -n 15)
    summary+="-- $name"$'\n'"$key"$'\n'
  fi
}

if [ ${#gofiles[@]} -gt 0 ]; then
  step "gofmt" '.' sh -c 'out=$(gofmt -l "$@") && [ -z "$out" ] || { echo "not gofmt-ed: $out"; exit 1; }' gofmt "${gofiles[@]}"
fi
if [ ${#pkgs[@]} -gt 0 ]; then
  # The whole module builds (cheap from the cache): a package it no longer
  # finds, or a signature it changed, breaks its importers.
  step "go build ./..." '\.go:[0-9]+' go build ./...
  step "go vet ${pkgs[*]}" '\.go:[0-9]+' go vet "${pkgs[@]}"
  # More than go test's own 10 minutes: beside other agents' work,
  # internal/daemon alone has taken 20.
  step "go test ${pkgs[*]}" '^(--- FAIL|FAIL|panic:|\s+\S+\.go:[0-9]+:)' go test -timeout 40m "${pkgs[@]}"
fi
if $desktop; then
  if [ ! -d desktop/node_modules ]; then
    step "npm ci (desktop)" 'ERR' npm --prefix desktop ci --no-audit --no-fund --loglevel=error
  fi
  step "desktop typecheck" 'error TS' npm --prefix desktop run --silent typecheck
  step "desktop lint" '(×|error|warning)' npm --prefix desktop run --silent lint
fi

if [ ${#failed[@]} -gt 0 ]; then
  echo
  printf '%s' "$summary"
  echo "check.sh: FAILED: ${failed[*]}"
  exit 1
fi
echo "check.sh: passed (${#pkgs[@]} Go package(s)$($desktop && echo ', desktop'))"
