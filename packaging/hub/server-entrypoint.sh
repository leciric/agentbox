#!/usr/bin/env bash
# Container start for the AgentBox server image (packaging/hub/Dockerfile,
# target `server`). Runs under tini (PID 1) as the unprivileged user, with
# HOME on the data volume.
#
# Sets HOME up on the volume, starts installing the AI tools the image may not
# carry (Claude Code and its ACP adapter: internal/image/published.go
# `unpublished`) in the background, and execs the hub with the container's
# arguments.
#
# The install goes into the user's own mise directory on the volume
# (~/.local/share/mise), at the versions /etc/mise/config.toml names (from
# tools.txt), so it happens once: a later start finds them installed and does
# nothing. It doesn't hold the hub up: the hub is also the pool's broker, and
# a lead that starts in the first minute of a first start finds Claude Code
# missing, as on a machine where it isn't installed yet. A failed install is a
# warning; its log is ~/.cache/agentbox/tools-install.log.
set -uo pipefail

# Keep equal to the Dockerfile's STARTUP_TOOLS.
STARTUP_TOOLS=(claude npm:@agentclientprotocol/claude-agent-acp)

log() { printf 'agentbox-server: %s\n' "$*" >&2; }

home=${HOME:-/var/lib/agentbox/home}
if ! mkdir -p "$home/.local/bin" "$home/.local/share/mise" "$home/.cache/agentbox" 2>/dev/null; then
  log "error: HOME ($home) is not writable by $(id -u):$(id -g); the data volume must be (the chart's fsGroup 65532 does that)"
  exit 1
fi
cd "$home" || exit 1

install_tools() {
  local missing=() name
  for name in "${STARTUP_TOOLS[@]}"; do
    # `mise ls --missing` would also do; this keeps the output to one line.
    mise where "$name" >/dev/null 2>&1 || missing+=("$name")
  done
  [[ ${#missing[@]} -gt 0 ]] || return 0
  log "installing ${missing[*]} on the data volume (log: $home/.cache/agentbox/tools-install.log)"
  cd "$home" || return 1
  ulimit -c 0 2>/dev/null || true
  if timeout "${AGENTBOX_TOOLS_TIMEOUT:-900}" mise install "${missing[@]}" >>"$home/.cache/agentbox/tools-install.log" 2>&1; then
    mise reshim >/dev/null 2>&1 || true
    log "installed ${missing[*]}"
  else
    log "warning: could not install ${missing[*]}; the leads will find them missing (see $home/.cache/agentbox/tools-install.log)"
  fi
}

if [[ ${AGENTBOX_SKIP_TOOLS:-} != 1 ]]; then
  install_tools &
fi

exec /usr/local/bin/agentbox-hub "$@"
