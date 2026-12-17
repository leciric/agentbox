#!/usr/bin/env bash
# The pool scenarios, against the cluster up.sh made. Each writes its log to
# $LOGS/<case>.log (the driver's timestamped lines, plus kubectl's) and ends
# with a one-line verdict.
#
#   scripts/pool-local/cases.sh a-delete   # runner pod deleted mid-work (SIGTERM)
#   scripts/pool-local/cases.sh a-drain    # its node drained
#   scripts/pool-local/cases.sh a-kill     # pod killed without SIGTERM (vanished)
#   scripts/pool-local/cases.sh b          # SIGTERM between claim and connect (F5)
#   scripts/pool-local/cases.sh c          # the hub starting before Postgres (F6)
#   scripts/pool-local/cases.sh d          # the chart without a runner secret (F15)
#   scripts/pool-local/cases.sh e          # node memory pressure (OOM victim)
#
# HUB_TAG / RUNNER_TAG pick the images (up.sh's TAG, or a branch's: see
# README.md); the case switches the release to them first.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
SRC=$(cd "$here/../.." && pwd)
STATE=${STATE:-$HOME/.cache/pool-local}
LOGS=${LOGS:-$STATE/logs}
NS=${NS:-agentbox}
REL=${REL:-pool}
CLUSTER=${CLUSTER:-agentbox-pool}
HUB_TAG=${HUB_TAG:-main}
RUNNER_TAG=${RUNNER_TAG:-main}
CHART=${CHART:-$SRC/packaging/helm/agentbox-pool}
mkdir -p "$LOGS"
. "$STATE/env.sh"
k() { kubectl -n "$NS" "$@"; }
ts() { date -u +%T; }
note() { printf '[k8s %s] %s\n' "$(ts)" "$*"; }
driver=$STATE/driver
(cd "$SRC" && go build -o "$driver" ./scripts/pool-local/driver)

runner_pods() { k get pods -l app.kubernetes.io/component=runner --field-selector=status.phase=Running -o name; }
hub_ready() { k get pods -l app.kubernetes.io/component=hub -o jsonpath='{.items[*].status.containerStatuses[0].ready}' | grep -q true; }

# use_images switches the release to HUB_TAG/RUNNER_TAG (loaded into kind),
# keeping every other value.
use_images() {
  kind load docker-image --name "$CLUSTER" "local/agentbox-hub:$HUB_TAG" "local/agentbox-runner:$RUNNER_TAG" >/dev/null 2>&1 \
    || TMPDIR=$STATE kind load docker-image --name "$CLUSTER" "local/agentbox-hub:$HUB_TAG" "local/agentbox-runner:$RUNNER_TAG" >/dev/null
  helm upgrade "$REL" "$CHART" -n "$NS" --reset-then-reuse-values \
    --set hub.image.tag="$HUB_TAG" --set runner.image.tag="$RUNNER_TAG" --wait --timeout 5m >/dev/null
  k rollout status "deploy/$REL-agentbox-pool-hub" --timeout=180s >/dev/null
  note "images: hub $HUB_TAG, runner $RUNNER_TAG"
}

# agent NAME ARGS…: the driver in the background, its output in the case log.
agent() {
  local name=$1; shift
  "$driver" agent -name "$name" "$@" &
  DRIVER=$!
}
wait_log() { # wait_log FILE REGEX TIMEOUT_S
  local i
  for ((i = 0; i < $3; i++)); do grep -qE "$2" "$1" && return 0; sleep 1; done
  return 1
}

# The runner the driver's agent was last set up on, and its placement.
serving_pod() { grep -oE 'SET UP plc_[0-9a-f]+ on [^ ]+' "$1" | tail -1 | awk '{print $5}'; }
serving_placement() { grep -oE 'SET UP plc_[0-9a-f]+' "$1" | tail -1 | awk '{print $3}'; }
# give_up ends the agent's placement: a case that fails leaves no runner busy.
give_up() { kill "$DRIVER" 2>/dev/null || true; local p; p=$(serving_placement "$1"); [[ -z $p ]] || "$driver" end -placement "$p" >/dev/null 2>&1 || true; }

case_a() { # a-delete | a-drain | a-kill
  local mode=$1 log=$LOGS/$1.log name pod node
  name=$mode-$(date +%s)
  : >"$log"
  exec > >(tee -a "$log") 2>&1
  use_images
  agent "$name" -work -replace 1 -for 12m
  wait_log "$log" "WIP pushed|FAIL" 600
  grep -q "WIP pushed" "$log" || { note "FAIL: no WIP push"; give_up "$log"; return 1; }
  sleep 3
  pod=$(serving_pod "$log")
  node=$(k get pod "$pod" -o jsonpath='{.spec.nodeName}')
  case $mode in
    a-delete) note "deleting $pod (graceful, SIGTERM)"; k delete pod "$pod" --wait=false ;;
    a-kill)   note "SIGKILL to $pod's runner (no leaving message, no final push), then the pod force-deleted"
              "$driver" exec -placement "$(serving_placement "$log")" -- sh -c 'kill -KILL $(pgrep -x agentbox)' >/dev/null 2>&1 || true
              k delete pod "$pod" --grace-period=0 --force --wait=false >/dev/null 2>&1 || true ;;
    a-drain)  note "draining $node (runs $pod)"
              kubectl drain "$node" --ignore-daemonsets --delete-emptydir-data --timeout=300s >/dev/null 2>&1 &
              DRAIN=$!
              ;;
  esac
  wait $DRIVER || true
  [[ $mode == a-drain ]] && { wait "$DRAIN" || true; kubectl uncordon "$node" >/dev/null; note "uncordoned $node"; }
  note "hub: $(k logs "deploy/$REL-agentbox-pool-hub" --since=15m | grep -E "$pod" | tr '\n' '|' | cut -c1-600)"
  if grep -q "WIP CHECK: WORK.md is back" "$log"; then note "PASS $mode: replaced, WIP back"; else note "FAIL $mode"; fi
}

case_b() { # SIGTERM while the runner prepares (claimed, not connected)
  local log=$LOGS/b-$RUNNER_TAG.log name pod
  name=b-$(date +%s)
  : >"$log"
  exec > >(tee -a "$log") 2>&1
  use_images
  agent "$name" -for 30s -wait 12m
  wait_log "$log" ": claimed runner=" 600 || { note "FAIL: never claimed"; give_up "$log"; return 1; }
  pod=$(grep -oE 'claimed runner="[^"]+"' "$log" | head -1 | cut -d'"' -f2)
  note "deleting $pod while it prepares (claimed, not connected)"
  k delete pod "$pod" --wait=false
  wait $DRIVER || true
  note "runner log: $(k logs "$pod" 2>/dev/null | grep -iE 'SIGTERM|hand|claim' | tr '\n' '|' | cut -c1-400)"
  note "hub: $(k logs "deploy/$REL-agentbox-pool-hub" --since=15m | grep -E "$pod|expired|lease" | tr '\n' '|' | cut -c1-600)"
  grep -E "SET UP|FAIL" "$log" | tail -1
}

case_c() { # the hub starting while Postgres is down, then Postgres back
  local log=$LOGS/c-$HUB_TAG.log hub i t0
  : >"$log"
  exec > >(tee -a "$log") 2>&1
  use_images
  note "Postgres down, then a hub restart"
  k scale statefulset "$REL-agentbox-pool-postgres" --replicas=0 >/dev/null
  k wait --for=delete pod/"$REL-agentbox-pool-postgres-0" --timeout=120s >/dev/null 2>&1 || true
  k delete pod -l app.kubernetes.io/component=hub --wait=false >/dev/null
  for i in $(seq 1 12); do
    sleep 10
    note "hub: $(k get pods -l app.kubernetes.io/component=hub --no-headers | awk '{print $2, $3, "restarts=" $4}')"
  done
  note "hub log: $(k logs -l app.kubernetes.io/component=hub --tail=3 2>&1 | tr '\n' '|' | cut -c1-400)"
  note "hub previous log: $(k logs -l app.kubernetes.io/component=hub --previous --tail=2 2>&1 | tr '\n' '|' | cut -c1-400)"
  note "Postgres back"
  t0=$(date +%s)
  k scale statefulset "$REL-agentbox-pool-postgres" --replicas=1 >/dev/null
  for i in $(seq 1 300); do hub_ready && break; sleep 1; done
  note "hub Ready $(($(date +%s) - t0))s after Postgres was scaled up; $(k get pods -l app.kubernetes.io/component=hub --no-headers | awk '{print "restarts=" $4}')"
}

case_d() { # a helm upgrade that loses the runner secret, with an agent at work
  local tag=main name pod rc log
  [[ $CHART == "$SRC"/* ]] || tag=$(basename "$(cd "$CHART/../../.." && pwd)")
  log=$LOGS/d-$tag.log
  name=d-$(date +%s)
  : >"$log"
  exec > >(tee -a "$log") 2>&1
  agent "$name" -for 4m
  wait_log "$log" "SET UP" 600 || { note "FAIL: no runner"; give_up "$log"; return 1; }
  pod=$(serving_pod "$log")
  note "helm upgrade with the values file only (no runnerSecret), $CHART"
  set +e
  helm upgrade "$REL" "$CHART" -n "$NS" -f "$here/values-local.yaml" \
    --set hub.image.tag="$HUB_TAG" --set runner.image.tag="$RUNNER_TAG" 2>&1 | grep -vE '^\s*$' | head -20
  rc=${PIPESTATUS[0]}
  set -e
  note "helm upgrade exit $rc"
  sleep 20
  note "scaledjob: $(k get scaledjob -o name 2>&1 | tr '\n' ' ')  triggerauth: $(k get triggerauthentication -o name 2>&1 | tr '\n' ' ')"
  note "the serving pod $pod: $(k get pod "$pod" --no-headers 2>&1)"
  "$driver" agent -name "$name-2" -for 10s -wait 90s 2>&1 | grep -E "placed|SET UP|FAIL" || true
  wait $DRIVER || true
  note "restoring the runner secret"
  helm upgrade "$REL" "$CHART" -n "$NS" -f "$here/values-local.yaml" --set hub.image.tag="$HUB_TAG" \
    --set runner.image.tag="$RUNNER_TAG" --set runnerSecret.existingSecret=agentbox-runner --wait >/dev/null
}

case_e() { # node memory pressure: the hog dies, the runner and the tool live
  local log=$LOGS/e-$RUNNER_TAG.log name pod node other mem=${E_NODE_MEMORY:-5g} pid cg
  name=e-$(date +%s)
  : >"$log"
  exec > >(tee -a "$log") 2>&1
  use_images
  # One runner node, its memory capped like a small spot VM.
  node=$CLUSTER-worker2 other=$CLUSTER-worker3
  kubectl cordon "$other" >/dev/null
  docker update --memory "$mem" --memory-swap "$mem" "$node" >/dev/null
  # Kubelet's default on cgroup v2 sets memory.oom.group=1 on every container:
  # an OOM kill of any process takes the whole container (the runner too).
  # E_SINGLE_PROCESS_OOM_KILL=1 turns that off on the node, as
  # singleProcessOOMKill does; the case puts it back after.
  if [[ -n ${E_SINGLE_PROCESS_OOM_KILL:-} ]]; then
    docker exec "$node" sh -c 'grep -q singleProcessOOMKill /var/lib/kubelet/config.yaml || echo "singleProcessOOMKill: true" >>/var/lib/kubelet/config.yaml; systemctl restart kubelet'
    sleep 15
    note "$node: kubelet singleProcessOOMKill: true"
  fi
  note "$node capped at $mem (memory.max $(docker exec "$node" cat /sys/fs/cgroup/memory.max)); $other cordoned"
  agent "$name" -for 6m
  wait_log "$log" "SET UP" 600 || { note "FAIL: no runner"; give_up "$log"; return 1; }
  pod=$(serving_pod "$log")
  pl=$(serving_placement "$log")
  # The "AI tool": a process named claude (what oomGuard looks for), whose
  # child is a hog that grows by 100 MiB a second until something dies.
  "$driver" exec -placement "$pl" -- sh -c 'mkdir -p /opt/fake && cp /bin/bash /opt/fake/claude && cat >/tmp/hog.py <<EOF
import time
b=[]
while True:
    b.append(bytearray(100<<20)); time.sleep(0.2)
EOF'
  "$driver" exec -placement "$pl" -user -- 'setsid nohup /opt/fake/claude -c "python3 /tmp/hog.py & while sleep 1; do :; done" >/tmp/tool.log 2>&1 < /dev/null &'
  sleep 4
  note "before: $("$driver" exec -placement "$pl" -- sh -c 'for p in $(pgrep -f "agentbox runner|claude -c|hog.py"); do printf "%s:%s:%s " $p $(cat /proc/$p/oom_score_adj) "$(cat /proc/$p/comm)"; done')"
  note "the runner container's memory.oom.group: $("$driver" exec -placement "$pl" -- cat /sys/fs/cgroup/memory.oom.group)"
  cg=$("$driver" exec -placement "$pl" -- cat /sys/fs/cgroup/memory.events | tr '\n' ' ')
  note "pod memory.events before: $cg"
  for i in $(seq 1 90); do
    sleep 2
    "$driver" exec -placement "$pl" -- pgrep -f hog.py >/dev/null 2>&1 || break
  done
  note "after: $("$driver" exec -placement "$pl" -- sh -c 'for p in $(pgrep -f "agentbox runner|claude -c|hog.py"); do printf "%s:%s:%s " $p $(cat /proc/$p/oom_score_adj) "$(cat /proc/$p/comm)"; done' 2>&1)"
  note "pod memory.events after: $("$driver" exec -placement "$pl" -- cat /sys/fs/cgroup/memory.events 2>&1 | tr '\n' ' ')"
  note "pod: $(k get pod "$pod" --no-headers 2>&1)"
  note "node memory.events: $(docker exec "$node" cat /sys/fs/cgroup/memory.events | tr '\n' ' ')"
  note "runner log: $(k logs "$pod" --tail=200 | grep -iE 'oom|kill' | tail -5 | tr '\n' '|' | cut -c1-600)"
  kill $DRIVER 2>/dev/null || true; wait $DRIVER 2>/dev/null || true
  "$driver" end -placement "$pl" >/dev/null 2>&1 || true
  docker update --memory 0 --memory-swap 0 "$node" >/dev/null 2>&1 || docker update --memory -1 --memory-swap -1 "$node" >/dev/null 2>&1 || true
  if [[ -n ${E_SINGLE_PROCESS_OOM_KILL:-} ]]; then
    docker exec "$node" sh -c 'sed -i "/singleProcessOOMKill/d" /var/lib/kubelet/config.yaml; systemctl restart kubelet'
  fi
  kubectl uncordon "$other" >/dev/null
}

case ${1:-} in
  a-delete | a-drain | a-kill) case_a "$1" ;;
  b) case_b ;; c) case_c ;; d) case_d ;; e) case_e ;;
  *) sed -n '2,16p' "$0"; exit 2 ;;
esac
