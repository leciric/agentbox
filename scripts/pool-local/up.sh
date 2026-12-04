#!/usr/bin/env bash
# Brings up the local stand-in for the aks-organic-dev pool: a kind cluster,
# the hub and runner images built from this tree, KEDA, the agentbox-pool
# chart with in-cluster Postgres, a runner secret and a pool token, and a git
# server for runners to clone. Writes env.sh with what driver.go and
# TestPoolAgentMachine need. Rerun it to rebuild the images and upgrade.
#
#   scripts/pool-local/up.sh            # build, create, install
#   SKIP_BUILD=1 scripts/pool-local/up.sh
#   SRC=/path/to/other/checkout scripts/pool-local/up.sh   # images from a branch
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
SRC=${SRC:-$(cd "$here/../.." && pwd)}
CLUSTER=${CLUSTER:-agentbox-pool}
NS=${NS:-agentbox}
REL=${REL:-pool}
TAG=${TAG:-main}
STATE=${STATE:-$HOME/.cache/pool-local}
KEDA_VERSION=${KEDA_VERSION:-2.17.2}
mkdir -p "$STATE"
log() { printf '\n== %s\n' "$*"; }

for t in docker kind kubectl helm; do
  command -v $t >/dev/null || { echo "missing: $t (see README.md)"; exit 1; }
done

if [[ -z ${SKIP_BUILD:-} ]]; then
  log "building images from $SRC (tag $TAG)"
  docker build -q -f "$SRC/packaging/hub/Dockerfile" -t local/agentbox-hub:$TAG "$SRC"
  docker build -q -f "$SRC/packaging/runner/Dockerfile" -t local/agentbox-runner:$TAG "$SRC"
fi

if ! kind get clusters | grep -qx "$CLUSTER"; then
  log "creating kind cluster $CLUSTER"
  kind create cluster --name "$CLUSTER" --config "$here/kind.yaml" --image kindest/node:v1.33.1
fi
kubectl config use-context "kind-$CLUSTER" >/dev/null
kubectl wait --for=condition=Ready nodes --all --timeout=180s >/dev/null

log "taints, as on AKS"
# The control plane stands in for AKS's system pool (KEDA, CoreDNS).
kubectl taint nodes -l node-role.kubernetes.io/control-plane node-role.kubernetes.io/control-plane:NoSchedule- >/dev/null 2>&1 || true
kubectl taint nodes --overwrite -l agentbox.io/pool=hub agentbox.io/pool=hub:NoSchedule >/dev/null
kubectl taint nodes --overwrite -l agentbox.io/pool=spaces agentbox.io/pool=spaces:NoSchedule \
  kubernetes.azure.com/scalesetpriority=spot:NoSchedule >/dev/null

log "loading images into kind"
TMPDIR=$STATE kind load docker-image --name "$CLUSTER" local/agentbox-hub:$TAG local/agentbox-runner:$TAG >/dev/null

log "KEDA $KEDA_VERSION"
helm repo add kedacore https://kedacore.github.io/charts >/dev/null 2>&1 || true
helm repo update kedacore >/dev/null
helm upgrade --install keda kedacore/keda -n keda --create-namespace --version "$KEDA_VERSION" --wait >/dev/null

kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n "$NS" apply -f "$here/git-server.yaml" >/dev/null

chart=$SRC/packaging/helm/agentbox-pool
hub=deploy/$REL-agentbox-pool-hub
set_tag=(--set hub.image.tag=$TAG --set runner.image.tag=$TAG)
if ! kubectl -n "$NS" get secret agentbox-runner >/dev/null 2>&1; then
  # The README's order: the hub first, then a runner secret it mints.
  log "installing the chart without a runner secret (hub and Postgres only)"
  # keda.enabled=false: the hub alone (a chart that requires the runner
  # secret refuses KEDA without it: fix-chart-require-runner-secret).
  helm upgrade --install "$REL" "$chart" -n "$NS" -f "$here/values-local.yaml" "${set_tag[@]}" \
    --set keda.enabled=false --wait --timeout 5m >/dev/null
  kubectl -n "$NS" rollout status "$hub" --timeout=180s >/dev/null
  secret=$(kubectl -n "$NS" exec "$hub" -- /agentbox-hub pool runner-secret local | grep -oE 'abx_[kq]_[A-Za-z0-9_-]+' | tail -1)
  kubectl -n "$NS" create secret generic agentbox-runner --from-literal=secret="$secret" >/dev/null
  token=$(kubectl -n "$NS" exec "$hub" -- /agentbox-hub pool token local | grep -oE 'abx_[kq]_[A-Za-z0-9_-]+' | tail -1)
  printf '%s\n%s\n' "$secret" "$token" >"$STATE/creds"
  chmod 600 "$STATE/creds"
fi
log "installing the chart with the runner secret"
helm upgrade --install "$REL" "$chart" -n "$NS" -f "$here/values-local.yaml" "${set_tag[@]}" \
  --set keda.enabled=true --set runnerSecret.existingSecret=agentbox-runner --wait --timeout 5m >/dev/null
[[ -n ${SKIP_BUILD:-} ]] || kubectl -n "$NS" rollout restart "$hub" >/dev/null   # a new image under the same tag
kubectl -n "$NS" rollout status "$hub" --timeout=180s >/dev/null
kubectl -n "$NS" rollout status deploy/pool-local-git --timeout=180s >/dev/null

ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$CLUSTER-control-plane")
port=$(kubectl -n "$NS" get svc "$REL-agentbox-pool-hub" -o jsonpath='{.spec.ports[0].nodePort}')
{ read -r secret; read -r token; } <"$STATE/creds"
cat >"$STATE/env.sh" <<ENV
export AGENTBOX_TEST_POOL_HUB=http://$ip:$port
export AGENTBOX_TEST_POOL_TOKEN=$token
export AGENTBOX_TEST_POOL_RUNNER_SECRET=$secret
export POOL_LOCAL_GIT_PUSH=git://$ip:30418/repo.git
export POOL_LOCAL_GIT_REPO=git://pool-local-git.$NS.svc.cluster.local/repo.git
export POOL_LOCAL_NS=$NS
ENV
chmod 600 "$STATE/env.sh"
log "ready: . $STATE/env.sh   (hub at http://$ip:$port)"
