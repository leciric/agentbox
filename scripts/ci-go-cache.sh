#!/usr/bin/env bash
# The Go caches CI restores and saves (.github/workflows/ci.yml).
#
#   scripts/ci-go-cache.sh age     after restoring the build cache
#   scripts/ci-go-cache.sh trim    before saving it: only what this run used
#   scripts/ci-go-cache.sh mtimes  files' times from their contents
#
# A saved cache is restored by the next run, which adds what it built and saves
# it again, so without trimming it only grows: Go itself drops an entry only
# after five days unused, and main's go-check cache reached 5.5 GB, two of its
# four minutes spent restoring it. `age` dates every restored entry to 2000;
# Go re-dates each entry it uses (cmd/go/internal/cache marks it used when it
# is older than an hour), so `trim` deletes what this run never touched. It
# also tells Go it trimmed just now (trim.txt), so Go's own once-a-day trim
# can't delete the aged entries before the run gets to them.
#
# `mtimes` sets each tracked file's and directory's mtime from its git object
# id, so it changes when, and only when, the content does: Go caches a test
# that opens a file by that file's mtime and size, and a fresh checkout gives
# every file a new mtime, so without it no such test result is ever reused.
set -euo pipefail

case "${1:-}" in
  age)
    dir=$(go env GOCACHE)
    if command -v cygpath >/dev/null; then dir=$(cygpath -u "$dir"); fi # Git Bash on Windows
    [ -d "$dir" ] || exit 0
    find "$dir" -mindepth 2 -type f -exec touch -t 200001010000 {} +
    date +%s >"$dir/trim.txt"
    echo "aged $(find "$dir" -mindepth 2 -type f | wc -l | tr -d ' ') entries in $dir ($(du -sh "$dir" | cut -f1))"
    ;;
  trim)
    dir=$(go env GOCACHE)
    if command -v cygpath >/dev/null; then dir=$(cygpath -u "$dir"); fi
    [ -d "$dir" ] || exit 0
    before=$(du -sh "$dir" | cut -f1)
    find "$dir" -mindepth 2 -type f -mtime +1 -delete
    echo "trimmed $dir: $before -> $(du -sh "$dir" | cut -f1)"
    ;;
  mtimes)
    python3 - <<'EOF'
import os, subprocess
def mtime(oid):  # 1990 to 2007, to the nanosecond
    h = int(oid[:16], 16)
    return (631152000 + (h >> 34) % (1 << 29)) * 10**9 + (h & (1 << 30) - 1) % 10**9
git = lambda *a: subprocess.run(["git", *a], capture_output=True, check=True).stdout
dirs = [(b".", mtime(git("rev-parse", "HEAD^{tree}").strip()))]
for entry in git("ls-tree", "-r", "-t", "-z", "HEAD").split(b"\0")[:-1]:
    meta, path = entry.split(b"\t", 1)
    _, kind, oid = meta.split()
    if kind == b"tree":
        dirs.append((path, mtime(oid)))
    elif kind == b"blob" and os.path.lexists(path):
        os.utime(path, ns=(mtime(oid),) * 2, follow_symlinks=False)
for path, ns in reversed(dirs):
    if os.path.isdir(path):
        os.utime(path, ns=(ns, ns))
EOF
    ;;
  *)
    echo "usage: $0 age|trim|mtimes" >&2
    exit 2
    ;;
esac
