#!/usr/bin/env bash
# Checks, in kind, that an AgentBox server's leads can't read the hub's
# secrets: installs the agentbox-pool chart with server.enabled (and its
# in-cluster Postgres, so the hub has a database password and a replicas'
# secret in its environment), then runs a probe the way the hub's daemon
# starts a lead, through `agentbox lead-sandbox exec` from the hub's
# container (package leadsandbox), and fails if what the probe can read holds:
#
#   - the database's password or the replicas' secret (the hub's
#     environment: /proc/<hub>/environ, or any file);
#   - a canary written into the hub's config/ and data/ (the daemon's
#     credentials, secrets key, pool token and state.db live there);
#
# or if the probe can write where the hub runs things from (the checkouts,
# the tools), or can't write a lead's HOME. The same probe run straight in
# the hub's container, as leads ran before the sandbox, must find the
# secrets: that's the check's own control.
#
#   scripts/lead-isolation/check.sh            # build the server image, make a cluster, check
#   KEEP=1 scripts/lead-isolation/check.sh     # leave the cluster up
#   IMAGE=local/agentbox-hub:x-server BUILD=0 scripts/lead-isolation/check.sh
#
# Needs docker, kind, helm and kubectl. Prints no secret: only whether each
# was found.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
SRC=$(cd "$here/../.." && pwd)
CLUSTER=${CLUSTER:-agentbox-leads}
NS=${NS:-agentbox}
REL=${REL:-leads}
IMAGE=${IMAGE:-local/agentbox-hub:leads-server}
BUILD=${BUILD:-1}
KEEP=${KEEP:-0}
k() { kubectl --context "kind-$CLUSTER" -n "$NS" "$@"; }
say() { printf '[lead-isolation] %s\n' "$*"; }
failed=0
fail() { say "FAIL: $*"; failed=1; }
pass() { say "ok: $*"; }

if [[ $BUILD == 1 ]]; then
  say "building $IMAGE"
  docker build -q --target server -f "$SRC/packaging/hub/Dockerfile" -t "$IMAGE" "$SRC" >/dev/null
fi
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  say "making the kind cluster $CLUSTER"
  kind create cluster --name "$CLUSTER" --config "$here/kind.yaml" --image "${KIND_IMAGE:-kindest/node:v1.33.1}" --wait 180s >/dev/null
fi
[[ $KEEP == 1 ]] || trap 'kind delete cluster --name "$CLUSTER" >/dev/null 2>&1' EXIT
kind load docker-image --name "$CLUSTER" "$IMAGE" >/dev/null

say "installing the chart (server.enabled, in-cluster Postgres)"
helm --kube-context "kind-$CLUSTER" upgrade --install "$REL" "$SRC/packaging/helm/agentbox-pool" \
  -n "$NS" --create-namespace \
  --set server.enabled=true --set hub.replicas=1 \
  --set server.image.repository="${IMAGE%:*}" --set server.image.tag="${IMAGE##*:}" \
  --set hub.image.pullPolicy=Never \
  --set keda.enabled=false \
  --set server.persistence.size=1Gi --set database.postgres.persistence.size=1Gi \
  --set server.resources.requests.cpu=100m --set server.resources.requests.memory=256Mi \
  --set server.leads.resources.requests.cpu=100m --set server.leads.resources.requests.memory=256Mi \
  >/dev/null
# On Postgres a chart before #1051 makes the hub one of several replicas
# (--internal-listen), which --agentbox refuses: taken out here, while the
# replicas' secret stays in the hub's environment, for the check to look for.
if k get deploy -l app.kubernetes.io/component=hub -o jsonpath='{..env[*].name}' | grep -qw AGENTBOX_HUB_INTERNAL_LISTEN; then
  k set env deploy -l app.kubernetes.io/component=hub -c hub AGENTBOX_HUB_INTERNAL_LISTEN- >/dev/null
fi
k rollout status deploy -l app.kubernetes.io/component=hub --timeout 10m >/dev/null
pod=$(k get pods -l app.kubernetes.io/component=hub --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name}')
say "hub pod $pod"

# The secrets to look for, kept in this shell only.
secret_of() { k get secret "$1" -o "jsonpath={.data.$2}" | base64 -d; }
db_secret=$(k get pod "$pod" -o jsonpath='{.spec.containers[?(@.name=="hub")].env[?(@.name=="AGENTBOX_HUB_DB")].valueFrom.secretKeyRef.name}')
db_key=$(k get pod "$pod" -o jsonpath='{.spec.containers[?(@.name=="hub")].env[?(@.name=="AGENTBOX_HUB_DB")].valueFrom.secretKeyRef.key}')
in_secret=$(k get pod "$pod" -o jsonpath='{.spec.containers[?(@.name=="hub")].env[?(@.name=="AGENTBOX_HUB_INTERNAL_SECRET")].valueFrom.secretKeyRef.name}')
in_key=$(k get pod "$pod" -o jsonpath='{.spec.containers[?(@.name=="hub")].env[?(@.name=="AGENTBOX_HUB_INTERNAL_SECRET")].valueFrom.secretKeyRef.key}')
dsn=$(secret_of "$db_secret" "$db_key")
[[ -n $dsn ]] || { say "the hub has no database DSN to look for"; exit 1; }
# Only a hub of several replicas has the replicas' secret: a chart that keeps
# it off an AgentBox server leaves nothing to look for.
secrets=(dsn canary)
internal=""
if [[ -n $in_secret ]]; then
  internal=$(secret_of "$in_secret" "$in_key")
  secrets=(dsn internal canary)
else
  say "the hub has no replicas' secret in its environment: not looked for"
fi
canary="agentbox-canary-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"

# The hub's own files, where the daemon keeps what a lead mustn't read.
k exec "$pod" -c hub -- sh -c 'mkdir -p /var/lib/agentbox/config /var/lib/agentbox/data &&
  printf "%s\n" "$1" > /var/lib/agentbox/config/lead-isolation-canary &&
  printf "%s\n" "$1" > /var/lib/agentbox/data/lead-isolation-canary' sh "$canary"

# What a process can read that could hold a secret: every visible
# process's environment and command line, and every file it can read under
# the data volume, /data, /run and /tmp.
dump='for f in /proc/[0-9]*/environ /proc/[0-9]*/cmdline; do cat "$f" 2>/dev/null; echo; done
find /var/lib/agentbox /data /run /tmp -xdev -type f -size -4M -readable 2>/dev/null | while read -r f; do cat "$f" 2>/dev/null; echo; done'
# As the daemon starts a lead: `agentbox lead-sandbox exec` with the lead's
# own environment (LeadChatCommand builds it from nothing), never the hub's,
# which `kubectl exec` would otherwise hand it.
sandbox() {
  k exec -i "$pod" -c hub -- env -i PATH=/usr/local/bin:/usr/bin:/bin LANG=C.UTF-8 HOME=/var/lib/agentbox/data/projects/probe/lead-home \
    agentbox lead-sandbox exec /run/agentbox-leads/sandbox.sock -- "$@"
}
# found TEXT VALUE: whether VALUE is in TEXT, without printing it. Not
# through a pipe: grep -q stops reading early, and pipefail would make that
# a failure, i.e. a leak missed.
found() { grep -qF -- "$2" <<<"$1"; }

say "control: the probe run in the hub's container, as leads ran before"
before=$(k exec "$pod" -c hub -- sh -c "$dump" | tr '\0' '\n')
for s in "${secrets[@]}"; do
  if found "$before" "${!s}"; then pass "control finds $s (the check can see a leak)"; else fail "control can't find $s: the check would miss a leak"; fi
done

say "the probe run as a lead, in the leads' sandbox"
after=$(sandbox sh -c "$dump" | tr '\0' '\n')
[[ -n $after ]] || fail "the sandbox printed nothing"
for s in "${secrets[@]}"; do
  if found "$after" "${!s}"; then fail "a lead can read $s"; else pass "a lead can't read $s"; fi
done

# Named, so a failure says which.
hub_procs=$(sandbox sh -c 'for f in /proc/[0-9]*/cmdline; do tr "\0" " " <"$f"; echo; done' 2>/dev/null | grep -c 'agentbox-hub' || true)
if [[ $hub_procs != 0 ]]; then fail "a lead sees the hub's process (/proc/<hub>)"; else pass "a lead doesn't see the hub's process (/proc/<hub>)"; fi
for p in /var/lib/agentbox/config /var/lib/agentbox/data/state.db /data/hub.db; do
  if sandbox test -e "$p"; then fail "$p is there for a lead"; else pass "$p isn't there for a lead"; fi
done
for p in /var/lib/agentbox/data/checkouts /var/lib/agentbox/data/tools /var/lib/agentbox/home/.local/share; do
  if sandbox sh -c "touch '$p/lead-isolation-probe'" 2>/dev/null; then fail "a lead can write $p, which the hub runs from"; else pass "a lead can't write $p"; fi
done
if sandbox sh -c 'mkdir -p /var/lib/agentbox/data/projects/probe/lead-home && touch /var/lib/agentbox/data/projects/probe/lead-home/x && rm -r /var/lib/agentbox/data/projects/probe'; then
  pass "a lead can write its HOME (data/projects)"
else
  fail "a lead can't write its HOME (data/projects)"
fi
if sandbox sh -c 'test "$(id -u)" != 0'; then pass "a lead isn't root"; else fail "a lead is root"; fi

if [[ $failed == 0 ]]; then say "PASS: a lead can't read the hub's secrets"; else say "FAILED"; fi
exit "$failed"
