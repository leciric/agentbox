#!/usr/bin/env bash
# Deletes the local pool's kind cluster and its credentials. kind clusters
# don't survive a restart of the machine running Docker (the nodes come back
# with each other's IPs and CoreDNS is unreachable): down.sh, then up.sh.
set -euo pipefail
kind delete cluster --name "${CLUSTER:-agentbox-pool}"
rm -rf "${STATE:-$HOME/.cache/pool-local}"
