#!/usr/bin/env bash
# Pod start for the pool runner image.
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

export AGENTBOX_RUNNER_PREPARE=${AGENTBOX_RUNNER_PREPARE-"$0 --install-tools"}
exec agentbox runner "$@"
