#!/usr/bin/env bash
# How much slower an agent's files are encrypted than not, on this machine and
# this disk: the runner's own disk (agentbox runner-disk) both ways, by turns.
#
#   scripts/bench/runner-disk/run.sh <runner image> <directory on the disk>
#
# About a minute. As a user who can use Docker; it makes a directory in the
# one given, and removes it. The runs drop the machine's page cache.
set -euo pipefail
image=${1:?usage: run.sh <runner image> <directory>} dir=${2:?usage: run.sh <runner image> <directory>}
rounds=${ROUNDS:-3} mb=${MB:-512} files=${FILES:-4000}
name=.bench-$$
helper() { docker run --rm --privileged --mount "type=bind,src=$dir,dst=/r" --entrypoint "$1" "$image" "${@:2}"; }
trap 'helper agentbox runner-disk remove /r "$name" >/dev/null 2>&1 || true' EXIT

# shellcheck disable=SC2016 # expanded in the container
work='
now() { date +%s%N; }
took() { echo "$1 $((($(now) - $2) / 1000000))"; }
cold() { sync; echo 3 >/proc/sys/vm/drop_caches; }
cd /workspace
echo "method $AGENTBOX_RUNNER_DISK_METHOD"
cold; t=$(now); dd if=/dev/zero of=big bs=1M count=$MB conv=fsync status=none; took write-big $t
cold; t=$(now); dd if=big of=/dev/null bs=1M status=none; took read-big $t
mkdir small; head -c $((6000 * FILES / 40)) /dev/urandom >/tmp/seed
cold; t=$(now); for d in $(seq 40); do mkdir small/$d; split -n $((FILES / 40)) -a 4 -d /tmp/seed small/$d/f; done; sync; took write-small $t
cold; t=$(now); tar cf - small | cat >/dev/null; took read-small $t
t=$(now); rm -rf small; sync; took delete-small $t
'
results=$(for _ in $(seq "$rounds"); do
  for enc in off required; do
    docker run --rm --privileged -e MB="$mb" -e FILES="$files" --mount "type=bind,src=$dir,dst=/r" -v "$dir/$name:/agentbox/disk" \
      --entrypoint agentbox "$image" runner-disk enter --encryption "$enc" /agentbox/disk -- bash -c "$work" 2>/dev/null | sed "s/^/$enc /"
    helper agentbox runner-disk remove /r "$name" >/dev/null
  done
done)
echo "$results" | awk -v n="$rounds" -v mb="$mb" -v files="$files" '
$2 == "method" { if ($1 == "required") method = $3; next }
{ v[$1, $2, ++c[$1, $2]] = $3; if (!($2 in seen)) { seen[$2] = 1; order[++k] = $2 } }
function med(e, w,  i, j, t, a) {
  for (i = 1; i <= n; i++) a[i] = v[e, w, i]
  for (i = 1; i < n; i++) for (j = i + 1; j <= n; j++) if (a[j] < a[i]) { t = a[i]; a[i] = a[j]; a[j] = t }
  return a[int((n + 1) / 2)]
}
END {
  printf "%d MB in one file, %d files of 6 kB; the middle of %d runs, in ms\n%-14s%10s%12s%10s\n", mb, files, n, "", "plain", method, "times"
  for (i = 1; i <= k; i++) printf "%-14s%10d%12d%10.2f\n", order[i], med("off", order[i]), med("required", order[i]), med("required", order[i]) / med("off", order[i])
}'
