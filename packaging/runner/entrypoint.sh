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
  # Writable by the agent's user too, as the Dockerfile leaves it.
  chmod -R a+rwX "${MISE_DATA_DIR:-/opt/mise}" 2>/dev/null || true
  chmod -R a+rX /etc/mise 2>/dev/null || true
}

if [[ ${1:-} == --install-tools ]]; then
  if [[ -f $TOOLS_TXT ]]; then
    install_tools || log "warning: could not install the agent tools (${STARTUP_TOOLS[*]}); serving the placement without them"
  else
    log "warning: $TOOLS_TXT not found, not installing the agent tools"
  fi
  exit 0
fi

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
NO_DOCKER=/usr/local/bin/docker

start_docker() {
  local timeout=${AGENTBOX_DOCKER_TIMEOUT:-60} i
  rm -f "$NO_DOCKER" /var/run/docker.pid /var/run/docker.sock
  log "starting dockerd (log: $DOCKER_LOG)"
  dockerd --group docker >>"$DOCKER_LOG" 2>&1 &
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
