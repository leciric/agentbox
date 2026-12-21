#!/usr/bin/env bash
# Tests entrypoint.sh's choice of Docker storage: which filesystems need the
# loop-mounted ext4 image (Kata's virtio-fs), its size, and the fallbacks.
# Nothing is mounted: the commands that would are stubbed. scripts/helm-check.sh
# runs it, so CI's Helm job does.
#
#   packaging/runner/entrypoint_test.sh
# shellcheck disable=SC2034,SC2317 # entrypoint.sh's globals, set here; stubs it calls
set -uo pipefail

tdir=$(cd "$(dirname "$0")" && pwd)
# entrypoint.sh only defines its functions when sourced.
# shellcheck source=entrypoint.sh
. "$tdir/entrypoint.sh"
set +e

failed=0
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

eq() { # NAME GOT WANT
  if [[ $2 == "$3" ]]; then
    echo "ok   $1"
  else
    printf 'FAIL %s\n     got:  %s\n     want: %s\n' "$1" "$2" "$3"
    failed=1
  fi
}

mounts() { printf '%s\n' "$@" >"$tmp/mounts"; }
export AGENTBOX_PROC_MOUNTS=$tmp/mounts

# A runc pod: the emptyDir is the node's ext4 under the container's overlay.
runc=(
  'overlay / overlay rw,relatime,lowerdir=/a,upperdir=/b,workdir=/c 0 0'
  'proc /proc proc rw 0 0'
  '/dev/sda1 /var/lib/docker ext4 rw,relatime 0 0'
  '/dev/sda1 /workspace ext4 rw,relatime 0 0'
)
# A Kata pod (kata-vm-isolation on AKS): emptyDirs come over virtio-fs.
kata=(
  'none / virtiofs rw,relatime 0 0'
  'kataShared /var/lib/docker virtiofs rw,relatime 0 0'
  'kataShared /workspace virtiofs rw,relatime 0 0'
  'tmpfs /dev/shm tmpfs rw 0 0'
)

mounts "${runc[@]}"
eq "runc: /var/lib/docker is ext4" "$(fs_type_of /var/lib/docker)" ext4
eq "runc: below it too" "$(fs_type_of /var/lib/docker/overlay2/x)" ext4
eq "runc: a sibling is not it" "$(fs_type_of /var/lib/dockerx)" overlay
eq "runc: / is overlay" "$(fs_type_of /)" overlay
needs_docker_image /var/lib/docker
eq "runc: no image" $? 1

mounts "${kata[@]}"
eq "kata: /var/lib/docker is virtiofs" "$(fs_type_of /var/lib/docker)" virtiofs
needs_docker_image /var/lib/docker
eq "kata: needs the image" $? 0
eq "kata: /dev/shm is tmpfs" "$(fs_type_of /dev/shm)" tmpfs

mounts 'none / virtiofs rw 0 0' 'x /var/lib/docker 9p rw 0 0'
needs_docker_image /var/lib/docker
eq "9p: needs the image" $? 0

# The last mount on a mount point wins, as in the kernel.
mounts 'none / overlay rw 0 0' 'kataShared /var/lib/docker virtiofs rw 0 0' '/dev/loop0 /var/lib/docker ext4 rw 0 0'
eq "loop mounted over it: ext4" "$(fs_type_of /var/lib/docker)" ext4

mounts 'none / overlay rw 0 0' 'x /var/lib/my\040docker virtiofs rw 0 0'
eq "an escaped space" "$(fs_type_of '/var/lib/my docker/x')" virtiofs

# Without /proc/mounts it asks stat.
AGENTBOX_PROC_MOUNTS=$tmp/none
eq "stat fallback" "$(fs_type_of "$tmp")" "$(stat -f -c %T "$tmp")"
AGENTBOX_PROC_MOUNTS=$tmp/mounts

eq "50Gi" "$(quantity_bytes 50Gi)" $((50 << 30))
eq "500M" "$(quantity_bytes 500M)" 500000000
eq "1073741824" "$(quantity_bytes 1073741824)" 1073741824
quantity_bytes 1.5Gi >/dev/null
eq "1.5Gi refused" $? 1

eq "90% of free space" "$(docker_image_bytes $((100 << 30)))" $((90 << 30))
eq "90% of a smaller sizeLimit" "$(docker_image_bytes $((100 << 30)) $((20 << 30)))" $((18 << 30))
eq "a larger sizeLimit is ignored" "$(docker_image_bytes $((10 << 30)) $((20 << 30)))" $((9 << 30))
eq "whole MiB" "$(docker_image_bytes 1234567890)" $((1111111101 >> 20 << 20))

# prepare_docker_storage, with mounting stubbed.
log() { printf '%s\n' "$*" >>"$tmp/log"; }
free_space=$((100 << 30)) loop_ok=1 fuse_ok=1
free_bytes() { echo "$free_space"; } # not $free: that is a local of the caller
make_docker_image() { echo "$2" >"$1"; }
loop_mount() { echo "$1 $2" >>"$tmp/loops"; ((loop_ok)); }
have_fuse_overlayfs() { ((fuse_ok)); }
prepare() { # prepare: runs it in this shell, as entrypoint.sh does
  rm -f "$tmp/log" "$tmp/loops" "$tmp/docker/.agentbox-docker.ext4"
  DOCKERD_STORAGE_ARGS=()
  prepare_docker_storage
  args=${DOCKERD_STORAGE_ARGS[*]}
  loops=$(cat "$tmp/loops" 2>/dev/null)
  logged=$(cat "$tmp/log" 2>/dev/null)
}
mkdir -p "$tmp/docker"
DOCKER_ROOT=$tmp/docker
img=$tmp/docker/.agentbox-docker.ext4

mounts "${runc[@]/\/var\/lib\/docker/$tmp/docker}"
prepare
eq "runc: dockerd's flags unchanged" "$args" ""
eq "runc: nothing mounted" "$loops" ""
eq "runc: nothing logged" "$logged" ""

mounts "${kata[@]/\/var\/lib\/docker/$tmp/docker}"
prepare
eq "kata: default driver on the image" "$args" ""
eq "kata: image mounted" "$loops" "$img $tmp/docker"
eq "kata: logged" "${logged%% (*}" "docker storage: $tmp/docker is virtiofs, mounted a 92160 MiB sparse ext4 image"

AGENTBOX_DOCKER_SIZE_LIMIT=20Gi prepare
eq "kata: sized from sizeLimit" "${logged%% (*}" "docker storage: $tmp/docker is virtiofs, mounted a 18432 MiB sparse ext4 image"

AGENTBOX_DOCKER_SIZE_LIMIT=lots prepare
eq "kata: a bad sizeLimit is ignored" "$(head -n 1 <<<"$logged")" "warning: AGENTBOX_DOCKER_SIZE_LIMIT=lots is not a size, ignoring it"

# A container restart in the same pod finds its image on the emptyDir.
rm -f "$tmp/log"
echo old >"$img"
prepare_docker_storage
eq "restart: existing image reused" "$(cat "$img")" old
eq "restart: logged" "$(cat "$tmp/log")" "docker storage: $tmp/docker is virtiofs, mounted its existing ext4 image ($img) on it"

# One that won't mount is discarded, said so, and made again.
rm -f "$tmp/log" "$tmp/loops"
echo corrupt >"$img"
loop_fails=1
loop_mount() { echo "$1 $2" >>"$tmp/loops"; ((loop_fails-- <= 0)); }
prepare_docker_storage
eq "corrupt: logged" "$(head -n 1 "$tmp/log")" "warning: docker storage: the existing ext4 image ($img) would not mount; discarding it and making a new one"
eq "corrupt: rebuilt" "$(cat "$img")" $((90 << 30))
eq "corrupt: mounted twice" "$(wc -l <"$tmp/loops")" 2
loop_mount() { echo "$1 $2" >>"$tmp/loops"; ((loop_ok)); }

loop_ok=0
prepare
eq "no loop: fuse-overlayfs" "$args" "--feature containerd-snapshotter=false --storage-driver fuse-overlayfs"
eq "no loop: image removed" "$([[ -e $img ]] && echo kept)" ""
fuse_ok=0
prepare
eq "no loop, no fuse: vfs" "$args" "--feature containerd-snapshotter=false --storage-driver vfs"

loop_ok=1 free_space=$((512 << 20))
prepare
eq "too little space: no image" "$loops" ""
eq "too little space: vfs" "$args" "--feature containerd-snapshotter=false --storage-driver vfs"

if ((failed)); then
  echo "entrypoint_test: FAILED"
  exit 1
fi
echo "entrypoint_test: passed"
