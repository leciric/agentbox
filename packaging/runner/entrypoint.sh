#!/usr/bin/env bash
# Pod start for the pool runner image.
# Runs under tini (PID 1), see the Dockerfile.
#
# Installs the agent tools the image may not carry (Claude Code, its ACP
# adapter, Cursor's SDK and Copilot CLI: internal/image/published.go
# `unpublished`) at the versions tools.txt pins, with mise, as the published
# image's tools.sh does.
#
# The install takes about 75 s, so it runs AFTER the runner has claimed its
# placement: this script execs `agentbox runner` at once and hands it
# `$0 --install-tools` as its --prepare command. Until the claim the pod is
# not Ready (--ready-file, the chart's readiness probe), so KEDA keeps
# counting it as pending and starts no second pod for the same placement.
# A failed install is a warning, not a failure: the runner serves the
# placement and the daemon sees the tool missing.
set -uo pipefail

TOOLS_TXT=${AGENTBOX_TOOLS_TXT:-/usr/local/share/agentbox/tools.txt}
# Keep equal to `unpublished` in internal/image/published.go and the
# Dockerfile's exclusion list. Versions come from tools.txt.
STARTUP_TOOLS=(
  claude
  npm:@agentclientprotocol/claude-agent-acp
  npm:@cursor/sdk
  npm:@github/copilot
)

log() { printf 'agentbox-runner: %s\n' "$*" >&2; }

install_tools() {
  local specs=() name spec
  for name in "${STARTUP_TOOLS[@]}"; do
    spec=$(awk -v n="$name" '!/^[[:space:]]*(#|$)/ && $1=="-" && index($2, n "@")==1 {print $2; exit}' "$TOOLS_TXT")
    if [[ -z $spec ]]; then
      log "warning: $name is not pinned in $TOOLS_TXT, skipping it"
      continue
    fi
    specs+=("$spec")
  done
  [[ ${#specs[@]} -gt 0 ]] || return 0
  log "installing ${specs[*]}"
  # Not in /workspace, where the repository is cloned, and with no core dump:
  # a crashed install once left a 600 MB root-owned core.N there, and every
  # WIP push then failed on it.
  cd "${TMPDIR:-/tmp}" || cd / || return 1
  ulimit -c 0 2>/dev/null || true
  timeout "${AGENTBOX_TOOLS_TIMEOUT:-600}" mise use -g "${specs[@]}" || return 1
  # Writable by the agent's user too, as the Dockerfile leaves it. Only what
  # isn't yet: chmod on a file of the image copies it whole into the
  # container's own layer, even when its mode doesn't change, and chmod -R did
  # that to all of /opt/mise, gigabytes on the node's disk for each agent.
  find "${MISE_DATA_DIR:-/opt/mise}" ! -type l \( ! -perm -a+rw -o -type d ! -perm -a+x \) \
    -exec chmod a+rwX {} + 2>/dev/null || true
  chmod -R a+rX /etc/mise 2>/dev/null || true
}

# Docker, when the chart turns it on (runner.docker.enabled: a privileged pod,
# /var/lib/docker on an emptyDir, AGENTBOX_RUNNER_DOCKER=1). dockerd starts
# before the runner claims, so the agent finds it ready as on a local machine;
# its log is /var/log/dockerd.log. A dockerd that won't start fails the pod
# before it claims: an agent that was promised Docker gets none otherwise.
#
# When it's off, `docker` is replaced, ahead of /usr/bin in every PATH, by a
# command that says so: the CLI alone would answer "Cannot connect to the
# Docker daemon", which reads like something to fix.
DOCKER_LOG=${AGENTBOX_DOCKER_LOG:-/var/log/dockerd.log}
DOCKER_ROOT=${AGENTBOX_DOCKER_ROOT:-/var/lib/docker}
NO_DOCKER=/usr/local/bin/docker
# dockerd's storage flags, which prepare_docker_storage may set.
DOCKERD_STORAGE_ARGS=()

# Docker's storage. On runc, /var/lib/docker is an emptyDir on the node's disk
# (ext4, xfs), and dockerd's default overlayfs works on it: nothing to do.
# On Kata (kata-vm-isolation), the emptyDir is the node's directory shared
# into the pod's VM over virtio-fs, and overlayfs can't use virtio-fs as its
# upper dir: every container fails with "failed to mount ... overlay ...
# invalid argument". There, a sparse ext4 image on that emptyDir is
# loop-mounted on /var/lib/docker, so overlayfs gets a real filesystem and the
# images still live on the node's disk. If the loop mount fails, dockerd uses
# fuse-overlayfs, or vfs (a full copy per layer: slow and big) without /dev/fuse.

# fs_type_of <path>: the type of the filesystem holding path, from the
# longest mount point in /proc/mounts that contains it (the last one mounted
# there wins). `stat -f` only when /proc/mounts says nothing: GNU stat names
# virtiofs "fuseblk" or "UNKNOWN", never virtiofs.
fs_type_of() {
  local path=$1 mounts=${AGENTBOX_PROC_MOUNTS:-/proc/mounts} best='' type='' mp t dir
  if [[ -r $mounts ]]; then
    while read -r _ mp t _; do
      mp=${mp//\\040/ }
      dir=${mp%/} # "" for /
      case $path/ in
        "$dir"/*) if ((${#mp} >= ${#best})); then best=$mp type=$t; fi ;;
      esac
    done <"$mounts"
  fi
  [[ -n $type ]] || type=$(stat -f -c %T "$path" 2>/dev/null)
  printf '%s\n' "$type"
}

# needs_docker_image <path>: whether overlayfs can't use path's filesystem as
# its upper dir: virtio-fs (Kata) and 9p (older Kata, other VM sandboxes).
needs_docker_image() {
  case $(fs_type_of "$1") in
    virtiofs | 9p) return 0 ;;
    *) return 1 ;;
  esac
}

# quantity_bytes <Kubernetes quantity>: 50Gi, 500M, 1073741824. Fails on
# anything else (1.5Gi, 1e9), which the caller then ignores.
quantity_bytes() {
  local q=$1 n unit
  [[ $q =~ ^([0-9]+)(Ki|Mi|Gi|Ti|Pi|k|M|G|T|P)?$ ]] || return 1
  n=${BASH_REMATCH[1]} unit=${BASH_REMATCH[2]}
  case $unit in
    '') ;;
    Ki) n=$((n << 10)) ;; Mi) n=$((n << 20)) ;; Gi) n=$((n << 30)) ;;
    Ti) n=$((n << 40)) ;; Pi) n=$((n << 50)) ;;
    k) n=$((n * 1000)) ;; M) n=$((n * 1000 ** 2)) ;; G) n=$((n * 1000 ** 3)) ;;
    T) n=$((n * 1000 ** 4)) ;; P) n=$((n * 1000 ** 5)) ;;
  esac
  printf '%s\n' "$n"
}

# docker_image_bytes <free bytes> [<sizeLimit bytes>]: 90% of the free space,
# or of the emptyDir's sizeLimit when that is smaller (df on virtio-fs shows
# the node's whole disk, and the kubelet evicts a pod past its sizeLimit),
# in whole MiB. The image is sparse: it takes only what Docker writes.
docker_image_bytes() {
  local free=$1 limit=${2:-0} n
  n=$free
  if ((limit > 0 && limit < n)); then n=$limit; fi
  n=$((n * 9 / 10))
  printf '%s\n' $((n >> 20 << 20))
}

free_bytes() { df -B1 --output=avail "$1" 2>/dev/null | tail -n 1 | tr -d ' '; }

# loop_mount <image> <dir>. A container's /dev may lack loop nodes the VM's
# kernel has (the privileged pod gets its devices from when it started):
# make /dev/loop-control and the next free /dev/loopN, then try again.
loop_mount() {
  mount -t ext4 -o loop "$1" "$2" 2>/dev/null && return 0
  local dev
  [[ -e /dev/loop-control ]] || mknod -m 0660 /dev/loop-control c 10 237 || return 1
  dev=$(losetup -f 2>/dev/null) || return 1
  [[ -e $dev ]] || mknod -m 0660 "$dev" b 7 "${dev#/dev/loop}" || return 1
  mount -t ext4 -o loop "$1" "$2"
}

# make_docker_image <image> <bytes>: a sparse file, formatted ext4 without
# writing its inode tables or journal up front (the kernel does that lazily)
# and without discarding, so it stays sparse.
make_docker_image() {
  rm -f "$1"
  truncate -s "$2" "$1" &&
    mkfs.ext4 -q -F -m 0 -E lazy_itable_init=1,lazy_journal_init=1,nodiscard "$1" >/dev/null
}

have_fuse_overlayfs() {
  command -v fuse-overlayfs >/dev/null && { [[ -e /dev/fuse ]] || mknod -m 0666 /dev/fuse c 10 229; }
}

# prepare_docker_storage: on a shared filesystem, the ext4 image or a
# fallback driver (DOCKERD_STORAGE_ARGS); elsewhere nothing, as before.
prepare_docker_storage() {
  local dir=$DOCKER_ROOT fs img free limit=0 bytes
  needs_docker_image "$dir" || return 0
  fs=$(fs_type_of "$dir")
  img=$dir/.agentbox-docker.ext4
  # The emptyDir outlives a container restart in the same pod: keep its images.
  if [[ -s $img ]]; then
    if loop_mount "$img" "$dir"; then
      log "docker storage: $dir is $fs, mounted its existing ext4 image ($img) on it"
      return 0
    fi
    # Corrupt (a pod killed mid-write) or not ext4: its images are lost.
    log "warning: docker storage: the existing ext4 image ($img) would not mount; discarding it and making a new one"
    rm -f "$img"
  fi
  free=$(free_bytes "$dir")
  if [[ -n ${AGENTBOX_DOCKER_SIZE_LIMIT:-} ]] && ! limit=$(quantity_bytes "$AGENTBOX_DOCKER_SIZE_LIMIT"); then
    log "warning: AGENTBOX_DOCKER_SIZE_LIMIT=$AGENTBOX_DOCKER_SIZE_LIMIT is not a size, ignoring it"
    limit=0
  fi
  if [[ $free =~ ^[0-9]+$ ]]; then
    bytes=$(docker_image_bytes "$free" "$limit")
    if ((bytes >= 1 << 30)) && make_docker_image "$img" "$bytes" && loop_mount "$img" "$dir"; then
      log "docker storage: $dir is $fs, mounted a $((bytes >> 20)) MiB sparse ext4 image ($img) on it (overlayfs)"
      return 0
    fi
  fi
  rm -f "$img"
  # Graph drivers: Docker 29's containerd image store would ignore them.
  if have_fuse_overlayfs; then
    DOCKERD_STORAGE_ARGS=(--feature containerd-snapshotter=false --storage-driver fuse-overlayfs)
    log "warning: docker storage: $dir is $fs and could not loop-mount an ext4 image on it (free: ${free:-?} bytes); using fuse-overlayfs"
  else
    DOCKERD_STORAGE_ARGS=(--feature containerd-snapshotter=false --storage-driver vfs)
    log "warning: docker storage: $dir is $fs and could not loop-mount an ext4 image on it (free: ${free:-?} bytes), and there is no fuse-overlayfs; using vfs, which copies every layer"
  fi
}

start_docker() {
  local timeout=${AGENTBOX_DOCKER_TIMEOUT:-60} i
  rm -f "$NO_DOCKER" /var/run/docker.pid /var/run/docker.sock
  prepare_docker_storage
  log "starting dockerd (log: $DOCKER_LOG)"
  dockerd --group docker "${DOCKERD_STORAGE_ARGS[@]}" >>"$DOCKER_LOG" 2>&1 &
  local pid=$!
  for ((i = 0; i < timeout; i++)); do
    if docker info >/dev/null 2>&1; then
      log "dockerd is ready ($(docker version --format '{{.Server.Version}}' 2>/dev/null), storage $(docker info --format '{{.Driver}}' 2>/dev/null))"
      return 0
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      log "error: dockerd exited; the end of $DOCKER_LOG:"
      tail -n 20 "$DOCKER_LOG" >&2
      return 1
    fi
    sleep 1
  done
  log "error: dockerd is not ready after ${timeout}s; the end of $DOCKER_LOG:"
  tail -n 20 "$DOCKER_LOG" >&2
  return 1
}

no_docker() {
  cat >"$NO_DOCKER" <<'STUB'
#!/bin/sh
echo "docker: this machine has no Docker. It is a pool runner pod, and this pool runs without Docker (the chart's runner.docker.enabled is off). Run services another way, or ask for a local agent or a pool with Docker." >&2
exit 1
STUB
  chmod 0755 "$NO_DOCKER"
}

# Sourced (entrypoint_test.sh), it only defines its functions.
[[ ${BASH_SOURCE[0]} == "$0" ]] || return 0

# What the hub makes a machine's own image with, once (agentbox-hub --runners):
# the tools in it, so no runner there installs them. That image stays on the
# machine: it may not be redistributed.
if [[ ${1:-} == --bake-tools ]]; then
  install_tools
  exit
fi

if [[ ${1:-} == --install-tools ]]; then
  if [[ -f $TOOLS_TXT ]]; then
    install_tools || log "warning: could not install the agent tools (${STARTUP_TOOLS[*]}); serving the placement without them"
  else
    log "warning: $TOOLS_TXT not found, not installing the agent tools"
  fi
  exit 0
fi

# AGENTBOX_RUNNER_DISK is a directory on the machine's disk (a mount) for all
# this container writes: agentbox runner-disk moves the container's root there,
# encrypted with a key of its own unless AGENTBOX_RUNNER_DISK_ENCRYPTION is off, and
# starts this script again on it. Where it can't, the runner ends before it
# claims a placement: it never goes on with plain files. Needs privilege.
if [[ -n ${AGENTBOX_RUNNER_DISK:-} ]]; then
  disk=$AGENTBOX_RUNNER_DISK
  unset AGENTBOX_RUNNER_DISK
  args=(--encryption "${AGENTBOX_RUNNER_DISK_ENCRYPTION:-required}")
  if [[ -n ${AGENTBOX_RUNNER_DISK_LIMIT:-} ]]; then
    if ! limit=$(quantity_bytes "$AGENTBOX_RUNNER_DISK_LIMIT"); then
      log "error: AGENTBOX_RUNNER_DISK_LIMIT=$AGENTBOX_RUNNER_DISK_LIMIT is not a size"
      exit 1
    fi
    args+=(--max-bytes "$limit")
  fi
  exec agentbox runner-disk enter "${args[@]}" "$disk" -- "$0" "$@"
fi

if [[ ${AGENTBOX_RUNNER_DOCKER:-0} == 1 ]]; then
  if ! start_docker; then
    log "error: AGENTBOX_RUNNER_DOCKER=1 but Docker could not start. The pod must be privileged (runner.docker.enabled in the chart sets it)."
    exit 1
  fi
else
  no_docker
fi

# tini (the image's ENTRYPOINT) is PID 1 and reaps orphans; exec keeps the
# runner the process tini forwards SIGTERM to.
export AGENTBOX_RUNNER_PREPARE=${AGENTBOX_RUNNER_PREPARE-"$0 --install-tools"}
exec agentbox runner "$@"
