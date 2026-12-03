#!/usr/bin/env bash
# What CI's Helm job checks of the pool's chart (packaging/helm/agentbox-pool),
# which anyone with helm can run:
#
#   scripts/helm-check.sh [chart directory]
#
# `helm lint --strict` and `helm template` with the chart's defaults and with
# every values file in its ci/ directory (each is one way of installing it),
# what the chart must refuse, and the few properties of a runner pod that are
# promises rather than defaults. With kubeconform on the PATH, the rendered
# objects are also checked against Kubernetes' and KEDA's schemas.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
chart=${1:-packaging/helm/agentbox-pool}

fail() { echo "helm-check: $*" >&2; exit 1; }

kubeconform_args=(-strict -summary -ignore-missing-schemas -kubernetes-version 1.30.0
  -schema-location default
  -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json')

render() { helm template ci "$chart" --namespace pool "$@"; }

check() { # check <name> [helm flags]
  local name=$1
  shift
  echo "== $name"
  helm lint --strict "$chart" "$@"
  render "$@" >/dev/null
  if command -v kubeconform >/dev/null; then render "$@" | kubeconform "${kubeconform_args[@]}"; fi
}

check defaults
for f in "$chart"/ci/*.yaml; do check "$(basename "$f")" -f "$f"; done

# What the chart must refuse.
expect_refusal() { # expect_refusal <text the error must have> [helm flags]
  local want=$1 out
  shift
  if out=$(render "$@" 2>&1); then fail "rendered, but should have been refused: $*"; fi
  grep -qF -- "$want" <<<"$out" || fail "refused $*, but not with \"$want\": $out"
}
expect_refusal 'database.external.dsn' --set database.mode=external
expect_refusal '/database/mode' --set database.mode=mysql
expect_refusal '/keda/scalingStrategy' --set keda.scalingStrategy=default
expect_refusal 'hub.httpRoute.parentRefs' --set hub.httpRoute.enabled=true

# The Gateway API route and its Envoy policy, as applied by hand on AKS.
route=$(render -f "$chart/ci/aks-gateway.yaml" -s templates/httproute.yaml)
for want in '^kind: HTTPRoute' '^kind: BackendTrafficPolicy' '^ +sectionName: http$' \
  '^ +requestTimeout: "0s"' '^ +streamIdleTimeout: "3600s"' '^ +value: /$' '^ +port: 8080$'; do
  grep -qE -- "$want" <<<"$route" || fail "the HTTPRoute lacks: $want"
done

# A runner pod's promises: no limits, no Kubernetes credentials, one runner per
# pending placement (counted pending until it claims) and 40 at most, a deadline, and a NetworkPolicy.
runner=$(render --set runnerSecret.value=abx_q_ci -s templates/runner.yaml)
has() { grep -qE -- "$1" <<<"$runner" || fail "the runner pods lack: $2"; }
has '^kind: ScaledJob' 'a KEDA ScaledJob'
has '^ +- type: metrics-api' 'the metrics-api scaler'
has '^ +valueLocation: pending' 'valueLocation pending'
has '^ +strategy: accurate' 'the accurate scaling strategy'
has '^ +pendingPodConditions:' 'pendingPodConditions'
has '^ +- Ready$' 'the Ready pending condition'
has '^ +readinessProbe:' 'a readiness probe on the claim'
has '^ +value: /run/agentbox/ready$' 'the ready file the probe reads'
has '^ +maxReplicaCount: 40$' 'maxReplicaCount 40'
has '^ +activeDeadlineSeconds: [0-9]+' 'activeDeadlineSeconds'
has '^ +kubernetes.io/arch: arm64' 'the arm64 nodeSelector'
has '^kind: NetworkPolicy' 'a NetworkPolicy'
# No CPU or memory limit (an agent bursts); the disk alone has one, so a runner
# over its budget is evicted alone and the scheduler counts it.
if grep -qE '^ +(cpu|memory): .*' <<<"$(sed -n '/^ *limits:/,/^ *requests:/p' <<<"$runner")"; then
  fail "the runner pods have CPU or memory limits"
fi
has '^ +ephemeral-storage: 10Gi$' 'an ephemeral-storage request'
has '^ +ephemeral-storage: 30Gi$' 'an ephemeral-storage limit'
[ "$(grep -cE '^ *automountServiceAccountToken: false' <<<"$runner")" -ge 2 ] \
  || fail "the runner pods (and their ServiceAccount) must not mount a token"
if grep -qE 'privileged|AGENTBOX_RUNNER_DOCKER|/var/lib/docker' <<<"$runner"; then
  fail "the runner pods are privileged or run Docker by default"
fi

# runner.docker.enabled: privileged, Docker's storage on an emptyDir, the env var.
runner=$(render -f "$chart/ci/runner-docker.yaml" -s templates/runner.yaml)
has '^ +privileged: true$' 'privileged with runner.docker.enabled'
has '^ +- name: AGENTBOX_RUNNER_DOCKER$' 'AGENTBOX_RUNNER_DOCKER with runner.docker.enabled'
has '^ +mountPath: /var/lib/docker$' 'the /var/lib/docker mount'
has '^ +sizeLimit: 30Gi$' "Docker's sizeLimit"
has '^ +ephemeral-storage: 25Gi$' 'the docker ephemeral-storage request'
has '^ +ephemeral-storage: 60Gi$' 'the docker ephemeral-storage limit'
echo "helm-check: ok"
