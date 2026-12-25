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

# KEDA is on by default, and then the chart needs a runner secret: every check
# gives one (hub-only.yaml turns KEDA off instead).
check defaults --set runnerSecret.existingSecret=agentbox-runner
for f in "$chart"/ci/*.yaml; do check "$(basename "$f")" -f "$f" --set runnerSecret.existingSecret=agentbox-runner; done

# What the chart must refuse.
expect_refusal() { # expect_refusal <text the error must have> [helm flags]
  local want=$1 out
  shift
  # Unless it is the one under test, a runner secret keeps its error from being the first.
  [ "$want" = 'no runner secret' ] || set -- --set runnerSecret.existingSecret=x "$@"
  if out=$(render "$@" 2>&1); then fail "rendered, but should have been refused: $*"; fi
  grep -qF -- "$want" <<<"$out" || fail "refused $*, but not with \"$want\": $out"
}
expect_refusal 'database.external.dsn' --set database.mode=external
expect_refusal '/database/mode' --set database.mode=mysql
expect_refusal '/keda/scalingStrategy' --set keda.scalingStrategy=default
expect_refusal 'no runner secret' # KEDA on (the default), no runnerSecret
expect_refusal 'no runner secret' --set keda.enabled=true --set runnerSecret.existingSecret=
expect_refusal 'hub.httpRoute.parentRefs' --set hub.httpRoute.enabled=true

# The deliberate hub with no runners, and a runner secret by either route.
render --set keda.enabled=false >/dev/null || fail 'keda.enabled=false must render with no runner secret'
if render --set keda.enabled=false | grep -q '^kind: ScaledJob'; then fail 'a ScaledJob without KEDA'; fi
render --set runnerSecret.existingSecret=x | grep -q '^kind: ScaledJob' || fail 'no ScaledJob with an existing runner secret'

# The Gateway API route and its Envoy policy, as applied by hand on AKS.
route=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/aks-gateway.yaml" -s templates/httproute.yaml)
for want in '^kind: HTTPRoute' '^kind: BackendTrafficPolicy' '^ +sectionName: http$' \
  '^ +requestTimeout: "0s"' '^ +streamIdleTimeout: "3600s"' '^ +value: /$' '^ +port: 8080$'; do
  grep -qE -- "$want" <<<"$route" || fail "the HTTPRoute lacks: $want"
done

# A runner pod's promises: no limits, no Kubernetes credentials, one runner per
# pending placement (counted pending until it claims) and 40 at most, a deadline, and a NetworkPolicy.
# The hub: replicas rolled without downtime on Postgres, one replaced on SQLite.
hub=$(render --set runnerSecret.existingSecret=x -s templates/hub.yaml -s templates/hub-cluster.yaml)
for want in '^  replicas: 2$' '^    type: RollingUpdate$' '^      maxUnavailable: 0$' '^      maxSurge: 1$' \
  '^kind: PodDisruptionBudget$' '^  minAvailable: 1$' '^kind: NetworkPolicy$' '^  name: ci-agentbox-pool-hub-internal$' \
  'path: /readyz' 'name: AGENTBOX_HUB_INTERNAL_LISTEN' 'fieldPath: status.podIP' 'name: internal$' \
  'terminationGracePeriodSeconds: 120' 'podAntiAffinity:' 'topologySpreadConstraints:'; do
  grep -qE -- "$want" <<<"$hub" || fail "the hub on Postgres lacks: $want"
done
hub=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/sqlite.yaml" -s templates/hub.yaml)
for want in '^  replicas: 1$' '^    type: Recreate$'; do
  grep -qE -- "$want" <<<"$hub" || fail "the hub on SQLite lacks: $want"
done
for unwanted in 'AGENTBOX_HUB_INTERNAL' 'RollingUpdate' 'podAntiAffinity'; do
  if grep -q -- "$unwanted" <<<"$hub"; then fail "the hub on SQLite has $unwanted"; fi
done
if render --set runnerSecret.existingSecret=x -f "$chart/ci/sqlite.yaml" | grep -qE '^kind: PodDisruptionBudget|hub-internal'; then
  fail 'a PodDisruptionBudget or replicas secret on SQLite'
fi
if render --set runnerSecret.existingSecret=x --set hub.replicas=1 | grep -q '^kind: PodDisruptionBudget'; then
  fail 'a PodDisruptionBudget with one replica blocks every drain'
fi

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
# The runner reports its node to the hub (the Pool panel's nodes in use) from
# the downward API, with no Kubernetes API and no RBAC.
grep -A2 -E '^ +- name: AGENTBOX_RUNNER_NODE$' <<<"$runner" | grep -qE '^ +fieldRef:|^ +valueFrom:' \
  && grep -A4 -E '^ +- name: AGENTBOX_RUNNER_NODE$' <<<"$runner" | grep -qE '^ +fieldPath: spec.nodeName$' \
  || fail "the runner pods don't get their node name from spec.nodeName"
# No CPU, memory or disk limit (an agent bursts, and must have all the disk it
# needs); the disk has a 5Gi request, so the scheduler counts each runner.
if grep -qE '^ +(cpu|memory): .*' <<<"$(sed -n '/^ *limits:/,/^ *requests:/p' <<<"$runner")"; then
  fail "the runner pods have CPU or memory limits"
fi
has '^ +ephemeral-storage: 5Gi$' 'an ephemeral-storage request'
if grep -qE '^ *limits:' <<<"$runner"; then fail "the runner pods have resource limits"; fi
[ "$(grep -cE '^ *automountServiceAccountToken: false' <<<"$runner")" -ge 2 ] \
  || fail "the runner pods (and their ServiceAccount) must not mount a token"
if grep -qE 'privileged|AGENTBOX_RUNNER_DOCKER|/var/lib/docker' <<<"$runner"; then
  fail "the runner pods are privileged or run Docker by default"
fi

# runner.docker.enabled: privileged, Docker's storage on an emptyDir, the env var.
runner=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/runner-docker.yaml" -s templates/runner.yaml)
has '^ +privileged: true$' 'privileged with runner.docker.enabled'
has '^ +- name: AGENTBOX_RUNNER_DOCKER$' 'AGENTBOX_RUNNER_DOCKER with runner.docker.enabled'
has '^ +mountPath: /var/lib/docker$' 'the /var/lib/docker mount'
has '^ +ephemeral-storage: 5Gi$' 'the docker ephemeral-storage request'
if grep -qE '^ *limits:' <<<"$runner"; then fail "the docker runner pods have resource limits"; fi
if grep -qE 'AGENTBOX_DOCKER_SIZE_LIMIT' <<<"$runner"; then fail "AGENTBOX_DOCKER_SIZE_LIMIT with no runner.docker.sizeLimit"; fi
runner=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/runner-docker.yaml" --set runner.docker.sizeLimit=40Gi -s templates/runner.yaml)
grep -A1 -- '- name: AGENTBOX_DOCKER_SIZE_LIMIT$' <<<"$runner" | grep -q 'value: "40Gi"' \
  || fail "the runner pods lack AGENTBOX_DOCKER_SIZE_LIMIT from runner.docker.sizeLimit"

# runner.diskEncryption.enabled: privileged, required, and one volume for all the pod
# writes: a workspace or Docker volume beside it would be in the clear.
runner=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/runner-disk-encryption.yaml" -s templates/runner.yaml)
has '^ +privileged: true$' 'privileged with runner.diskEncryption.enabled'
has '^ +mountPath: /agentbox/disk$' 'the encrypted disk'"'"'s mount'
grep -A1 -- '- name: AGENTBOX_RUNNER_DISK_ENCRYPTION$' <<<"$runner" | grep -q 'value: required' \
  || fail "the runner pods don't require encryption with runner.diskEncryption.enabled"
if grep -qE 'mountPath: (/workspace|/var/lib/docker)$|name: (workspace|docker)$' <<<"$runner"; then
  fail "the encrypted runner pods still have a volume in the clear"
fi
runner=$(render --set runnerSecret.existingSecret=x --set runner.diskEncryption.enabled=true -s templates/runner.yaml)
has '^ +privileged: true$' 'privileged with runner.diskEncryption.enabled and no Docker'

# The runner image's entrypoint.sh: where Docker's storage goes (Kata's
# virtio-fs gets a loop-mounted ext4 image, runc nothing new).
packaging/runner/entrypoint_test.sh >/dev/null || { packaging/runner/entrypoint_test.sh | grep -vE '^ok' >&2; fail "packaging/runner/entrypoint_test.sh failed"; }

# server.enabled (an AgentBox server): the server image with --agentbox, its
# data volume, one hub replaced with Recreate, server.resources, a writable
# root, and the leads' container. Refused with more than one replica; off, none of it.
expect_refusal 'set hub.replicas=1' --set server.enabled=true
expect_refusal 'set hub.replicas=1' -f "$chart/ci/server.yaml" --set hub.replicas=3
expect_refusal '/server/persistence' --set server.enabled=true --set hub.replicas=1 --set server.persistence.size=
hub=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml" -s templates/hub.yaml -s templates/server-pvc.yaml)
for want in '^  replicas: 1$' '^    type: Recreate$' 'image: "ghcr.io/[^"]+/agentbox-hub:[^"]+-server"' \
  '^ +- --agentbox$' '^ +- --agentbox-data$' '^ +- /var/lib/agentbox$' '^ +mountPath: /var/lib/agentbox$' \
  '^ +claimName: ci-agentbox-pool-server-data$' '^kind: PersistentVolumeClaim$' '^ +storage: 100Gi$' \
  '^ +storageClassName: "managed-csi-premium"$' '^ +memory: 2Gi$' 'readOnlyRootFilesystem: false' \
  '^ +- --web$' '^ +- /usr/local/share/agentbox/web$' '^ +fsGroup: 65532$' '^ +fsGroupChangePolicy: OnRootMismatch$'; do
  grep -qE -- "$want" <<<"$hub" || fail "the AgentBox server lacks: $want"
done
# Its leads in a container of their own (server.leads.resources), started
# through the sandbox's socket, with only part of the data volume: never
# config/ (credentials, the pool token) or all of it (state.db).
leads=$(awk '/^        - name: leads$/{p=1} p && /^      [a-zA-Z]/{exit} p' <<<"$hub")
[[ -n $leads ]] || fail "the AgentBox server has no leads container"
for want in 'lead-sandbox, serve, /run/agentbox-leads/sandbox.sock' '^ +memory: 6Gi$' '^ +mountPath: /run/agentbox-leads$' \
  '^ +subPath: data/projects$' '^ +subPath: data/run$' 'drop: \[ALL\]' 'allowPrivilegeEscalation: false'; do
  grep -qE -- "$want" <<<"$leads" || fail "the leads container lacks: $want"
done
if grep -qE '^ +subPath: config|^ +mountPath: /var/lib/agentbox$|^ +mountPath: /data$|^ +- name: AGENTBOX_HUB_' <<<"$leads"; then
  fail "the leads container has the hub's secrets or all its data"
fi
grep -qE '^ +- name: AGENTBOX_LEAD_SANDBOX$' <<<"$hub" || fail "the hub isn't told where its leads run"
if grep -qE 'RollingUpdate' <<<"$hub"; then fail "the AgentBox server is rolled"; fi
# On Postgres (ci/server.yaml's, the default) it is still one hub: the hub
# refuses --agentbox with --internal-listen, so none of the replicas' machinery.
all=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml")
if grep -qE 'AGENTBOX_HUB_INTERNAL_LISTEN|AGENTBOX_HUB_REPLICA_|containerPort: 8081|hub-internal|kind: PodDisruptionBudget|podAntiAffinity' <<<"$all"; then
  fail "the AgentBox server on Postgres is set up as one replica of several"
fi
hub=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml" --set server.persistence.existingClaim=mine -s templates/hub.yaml)
grep -qE '^ +claimName: mine$' <<<"$hub" || fail "the AgentBox server ignores server.persistence.existingClaim"
if render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml" --set server.persistence.existingClaim=mine | grep -q 'server-data'; then
  fail "a server PVC beside server.persistence.existingClaim"
fi
hub=$(render --set runnerSecret.existingSecret=x)
if grep -qE -- '--agentbox|--web|/var/lib/agentbox|-server"|server-data|fsGroupChangePolicy' <<<"$hub"; then fail "an AgentBox server with server.enabled off"; fi
grep -qE 'AGENTBOX_HUB_INTERNAL_LISTEN' <<<"$hub" || fail "the hub on Postgres isn't one replica of several with server.enabled off"
grep -qE 'readOnlyRootFilesystem: true' <<<"$hub" || fail "the hub's root is writable with server.enabled off"

# hub.auth.entra: off by default; on, its client secret only by reference to a
# Secret made by hand, never a value or a Secret of the chart's.
expect_refusal '/hub/auth/entra/clientSecret/existingSecret' --set hub.auth.entra.enabled=true
expect_refusal '/hub/auth/entra/tenantId' --set hub.auth.entra.tenantId=common
if render --set runnerSecret.existingSecret=x -s templates/hub.yaml | grep -q AGENTBOX_HUB_ENTRA; then fail "the hub signs in with Microsoft by default"; fi
hub=$(render --set runnerSecret.existingSecret=x -f "$chart/ci/entra.yaml" -s templates/hub.yaml)
grep -qE '^ +- name: AGENTBOX_HUB_ENTRA_TENANT$' <<<"$hub" || fail "the hub lacks AGENTBOX_HUB_ENTRA_TENANT"
grep -qE '^ +- name: AGENTBOX_HUB_ENTRA_CLIENT_ID$' <<<"$hub" || fail "the hub lacks AGENTBOX_HUB_ENTRA_CLIENT_ID"
grep -A4 -E '^ +- name: AGENTBOX_HUB_ENTRA_CLIENT_SECRET$' <<<"$hub" | grep -qE '^ +name: "agentbox-hub-entra"$' \
  || fail "the Entra client secret isn't read from the Secret agentbox-hub-entra"
grep -A5 -E '^ +- name: AGENTBOX_HUB_ENTRA_CLIENT_SECRET$' <<<"$hub" | grep -qE '^ +key: "client-secret"$' \
  || fail "the Entra client secret's key isn't client-secret"
if render --set runnerSecret.existingSecret=x -f "$chart/ci/entra.yaml" | grep -q 'name: agentbox-hub-entra$'; then fail "the chart makes the Entra Secret"; fi

# runner.pools: one ScaledJob per pool, each polling its own pending count and
# telling its runners their pool. Empty, it is one pool, "default", of
# runner.*: the same ScaledJob, URL and no RuntimeClass as before pools.
runner=$(render --set runnerSecret.existingSecret=x -s templates/runner.yaml)
has '^  name: ci-agentbox-pool-runner$' 'the default pool'"'"'s ScaledJob ci-agentbox-pool-runner'
has '/v1/pool/pending"$' 'the default pool'"'"'s pending URL with no pool'
grep -A1 -E '^ +- name: AGENTBOX_RUNNER_POOL$' <<<"$runner" | grep -qE '^ +value: "default"$' || fail 'the default runners are not told their pool'
if grep -qE 'runtimeClassName|pool=' <<<"$runner"; then fail 'the default pool has a RuntimeClass or a pool query'; fi
grep -qF 'value: "[{\"arch\":\"arm64\",\"isolation\":\"runc\",\"maxRunners\":40,\"name\":\"default\"}]"' <<<"$(render --set runnerSecret.existingSecret=x -s templates/hub.yaml)" \
  || fail 'the hub is not told of the default pool'
example=$chart/examples/aks-organic-dev.yaml
check "$(basename "$example")" -f "$example"
runner=$(render -f "$example" -s templates/runner.yaml)
[ "$(grep -c '^kind: ScaledJob$' <<<"$runner")" -eq 2 ] || fail 'examples/aks-organic-dev.yaml does not make two ScaledJobs'
# A pool's own ScaledJob (spaces keeps the single pool's name), URL, label, env and maxReplicaCount.
spaces=$(awk 'BEGIN{RS="\n---\n"} /\n  name: agentbox-pool-runner\n/' <<<"$runner")
kata=$(awk 'BEGIN{RS="\n---\n"} /\n  name: ci-agentbox-pool-runner-kata\n/' <<<"$runner")
[[ -n $spaces && -n $kata ]] || fail 'the example lacks the spaces or the kata ScaledJob'
for want in 'pending\?pool=spaces"$' '^ +agentbox.io/pool: "spaces"$' '^ +value: "spaces"$' '^  maxReplicaCount: 85$' '^ +kubernetes.io/arch: arm64$'; do
  grep -qE -- "$want" <<<"$spaces" || fail "the spaces pool lacks: $want"
done
if grep -qE '^ *limits:|runtimeClassName|amd64' <<<"$spaces"; then fail 'the spaces pool has limits, a RuntimeClass or amd64'; fi
for want in 'pending\?pool=kata"$' '^ +value: "kata"$' '^  maxReplicaCount: 4$' '^ +runtimeClassName: kata-vm-isolation$' \
  '^ +kubernetes.io/arch: amd64$' '^ +value: kata$' '^ +limits:$' '^ +memory: 6Gi$' '^ +privileged: true$'; do
  grep -qE -- "$want" <<<"$kata" || fail "the kata pool lacks: $want"
done
if grep -qE 'arm64|value: spaces' <<<"$kata"; then fail 'the kata pool kept the spaces pool'"'"'s arm64 or toleration'; fi
hub=$(render -f "$example" -s templates/hub.yaml)
grep -qE '"name\\":\\"spaces\\".*"name\\":\\"kata\\"' <<<"$hub" || fail 'the hub is not told of both pools'
# hub.ParsePools' names: description, isolation runc or kata, and a cost that
# carries the pool's own requests; hub.cost is then only the fixed part.
for want in '\"description\":\"Everyday agents' '\"isolation\":\"runc\",\"maxRunners\":85' '\"isolation\":\"kata\"' \
  '\"runner\":{\"cpu\":\"200m\"' '\"runner\":{\"cpu\":\"1\",\"ephemeral-storage\":\"5Gi\",\"memory\":\"6Gi\"}' '\"spotPerHour\":0.076261'; do
  grep -A1 'name: AGENTBOX_HUB_POOLS$' <<<"$hub" | grep -qF -- "$want" || fail "AGENTBOX_HUB_POOLS lacks: $want"
done
if grep -q 'name: AGENTBOX_HUB_POOL_MAX$' <<<"$hub"; then fail 'AGENTBOX_HUB_POOL_MAX is set beside runner.pools'; fi
grep -A1 'name: AGENTBOX_HUB_POOL_COST$' <<<"$hub" | grep -qF 'value: "{\"budgetPerMonth\":300,\"databasePerMonth\":10,\"hubDiskPerMonth\":9.9,\"hubPerHour\":0.062}"' \
  || fail 'with runner.pools, AGENTBOX_HUB_POOL_COST is not the fixed part only'
expect_refusal '/runner/pools/0/descriptor/isolation' --set 'runner.pools[0].name=a' --set 'runner.pools[0].descriptor.isolation=container'
expect_refusal '/runner/pools/0/descriptor/cost' --set 'runner.pools[0].name=a' --set 'runner.pools[0].descriptor.cost.spotPerHour=0.1'
# The pool's label wins over runner.podLabels' entry of the same key: one key, the pool's.
labels=$(render --set runnerSecret.existingSecret=x --set 'runner.podLabels.agentbox\.io/pool=x' --set runner.podLabels.team=y -s templates/runner.yaml)
[ "$(grep -cE '^ +agentbox.io/pool: "default"$' <<<"$labels")" -eq 1 ] || fail 'the pool label is missing or twice'
if grep -qE '^ +agentbox.io/pool: "?x"?$' <<<"$labels"; then fail 'runner.podLabels overrides or duplicates the pool label'; fi
grep -qE '^ +team: "?y"?$' <<<"$labels" || fail 'runner.podLabels is dropped'
grep -A1 'name: AGENTBOX_HUB_POOLS$' <<<"$hub" | grep -qF '\"nodeSize\":\"Standard_D8pds_v6\"' || fail 'the spaces pool is not D8pds_v6'
grep -A1 'name: AGENTBOX_HUB_POOLS$' <<<"$hub" | grep -qF '\"default\":true,\"description\":\"Everyday agents' || fail 'the spaces pool is not marked default'
[ "$(grep -A1 'name: AGENTBOX_HUB_POOLS$' <<<"$hub" | grep -oF '\"default\":true' | wc -l)" -eq 1 ] || fail 'the example marks other than one default pool'
expect_refusal 'at most one pool is the default' --set 'runner.pools[0].name=a' --set 'runner.pools[0].default=true' --set 'runner.pools[1].name=b' --set 'runner.pools[1].default=true'
expect_refusal '/runner/pools/0/default' --set 'runner.pools[0].name=a' --set-string 'runner.pools[0].default=yes'
expect_refusal 'named twice' --set 'runner.pools[0].name=a' --set 'runner.pools[1].name=a'
expect_refusal '/runner/pools/0/name' --set 'runner.pools[0].name=Kata'
expect_refusal 'have the ScaledJob' --set 'runner.pools[0].name=a' --set 'runner.pools[1].name=default' --set 'runner.pools[0].scaledJobName=ci-agentbox-pool-runner'

# End-to-end encryption: off unless there is a runner key; with one, only an init
# container of the runner's pod has it, the hub is told the pool is encrypted
# and given no key, and a server needs a connect key of its own.
plain=$(render --set runnerSecret.existingSecret=x)
if grep -qE 'AGENTBOX_RUNNER_KEY|initContainers|"encrypted' <<<"$plain"; then fail 'encryption is on with no runner key'; fi
runner=$(render --set runnerSecret.existingSecret=x --set encryption.existingSecret=rk -s templates/runner.yaml)
init=$(sed -n '/^ *initContainers:/,/^ *containers:/p' <<<"$runner")
main=$(sed -n '/^ *containers:/,$p' <<<"$runner")
grep -qE '^ +name: rk$' <<<"$init" || fail "the init container doesn't get the runner key"
grep -qF '"32400s"' <<<"$init" || fail "a runner's identity doesn't last as long as its pod may"
if grep -qE 'name: rk$|AGENTBOX_RUNNER_KEY$' <<<"$main"; then fail "the agent's container gets the pool's runner key"; fi
grep -q 'name: AGENTBOX_RUNNER_KEY_FILE$' <<<"$main" || fail 'the runner gets no identity'
hub=$(render --set runnerSecret.existingSecret=x --set encryption.existingSecret=rk -s templates/hub.yaml)
if grep -qE 'name: rk$|AGENTBOX_POOL_KEY' <<<"$hub"; then fail 'the hub gets a key'; fi
grep -A1 'name: AGENTBOX_HUB_POOLS$' <<<"$hub" | grep -qF '\"encrypted\":true' || fail "the hub isn't told that the pool is encrypted"
expect_refusal 'encryption.server.existingSecret' --set encryption.existingSecret=rk -f "$chart/ci/server.yaml"
render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml" --set encryption.existingSecret=rk --set encryption.server.existingSecret=ck -s templates/hub.yaml \
  | grep -A4 'name: AGENTBOX_POOL_KEY$' | grep -qE '^ +name: ck$' || fail "the server's AgentBox gets no connect key"
render --set runnerSecret.existingSecret=x -f "$chart/ci/server.yaml" -s templates/hub.yaml \
  | grep -A1 'name: AGENTBOX_POOL_KEY$' | grep -qE '^ +value: none$' || fail "a server isn't told that its pool is not encrypted"

echo "helm-check: ok"
