#!/usr/bin/env bash
# bench-vm-cache.sh measures where the Linux VM's disk cache lives (Cloud
# Hypervisor, internal/hostvm/chv): a cold then a warm `go build` and `npm ci`
# in an agent, and around each one the VM process's RSS on the host, the
# host's Cached, Cloud Hypervisor's disk reads (read_bytes in /proc/<pid>/io:
# what the host's page cache didn't have) and the time it took.
#
#   scripts/bench-vm-cache.sh <project/agent> [repo-in-agent]
#
# Run it on the host, as the user the VM runs as, with sudo for dropping the
# host's caches. Cold is the host's and the guest's page caches dropped and
# the build's own cache emptied; warm is the build's cache emptied again with
# the page caches left as the cold run filled them, so what it measures is
# reading the same files a second time. Run it on the release before and on
# this branch, after the VM has restarted on it, and compare.
set -euo pipefail

agent=${1:?usage: bench-vm-cache.sh <project/agent> [repo-in-agent]}
repo=${2:-/workspace}
pid=$(pgrep -o -x cloud-hypervisor) || { echo "no cloud-hypervisor running" >&2; exit 1; }

rss() { awk '/^(RssAnon|RssShmem):/ {s+=$2} END {printf "%.2f", s/1048576}' "/proc/$pid/status"; }
cached() { awk '/^Cached:/ {printf "%.2f", $2/1048576}' /proc/meminfo; }
reads() { awk '/^read_bytes:/ {print $2}' "/proc/$pid/io"; }
inagent() { agentbox exec "$agent" -- bash -lc "$1"; }

run() { # name, prepare, command, cold
	local name=$1 prepare=$2 cmd=$3 cold=$4
	inagent "$prepare" >/dev/null 2>&1 || true
	if [ "$cold" = cold ]; then
		agentbox vm shell -- sudo sh -c 'sync; echo 3 > /proc/sys/vm/drop_caches' >/dev/null
		sudo sh -c 'sync; echo 3 > /proc/sys/vm/drop_caches'
	fi
	local r0 t0 t1
	r0=$(reads)
	t0=$(date +%s.%N)
	inagent "cd $repo && $cmd" >/dev/null 2>&1
	t1=$(date +%s.%N)
	printf '%-14s %-5s %8.1fs  disk read %7.0f MiB  VM RSS %6s GiB  host Cached %6s GiB\n' \
		"$name" "$cold" "$(echo "$t1 - $t0" | bc)" "$(echo "($(reads) - $r0) / 1048576" | bc)" "$(rss)" "$(cached)"
}

echo "cloud-hypervisor $pid; before: VM RSS $(rss) GiB, host Cached $(cached) GiB"
for mode in cold warm; do
	run "go build" 'rm -rf "$(go env GOCACHE)"' 'go build -o /dev/null ./...' "$mode"
done
for mode in cold warm; do
	run "npm ci" 'true' 'npm --prefix desktop ci --ignore-scripts --no-audit --no-fund' "$mode"
done
