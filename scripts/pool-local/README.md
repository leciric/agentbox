# pool-local: the agent pool on a local kind cluster

A stand-in for the aks-organic-dev pool to reproduce runner losses and check
fixes, on any machine with Docker (an AgentBox agent's machine included).

| AKS (aks-organic-dev) | here |
| --- | --- |
| system pool | the kind control plane (its NoSchedule taint removed) |
| `agentboxhub`, label/taint `agentbox.io/pool=hub` | `agentbox-pool-worker` |
| `agentboxsp` spot, `agentbox.io/pool=spaces` + `kubernetes.azure.com/scalesetpriority=spot` taints | `-worker2`, `-worker3` |
| arm64 | amd64 (`runner.nodeSelector` overridden) |
| GitHub | `pool-local-git`, a `git daemon` in the cluster (`git://`, push allowed) |
| the user's daemon | `driver/`, which places and replaces the machine through `internal/pool` as the daemon does |

The chart is installed from this tree with in-cluster Postgres and KEDA, and
the AKS runner values: `podAnnotations` (safe-to-evict false, do-not-disrupt),
`ephemeral-storage: 5Gi` requested with no limit, the spot tolerations
(`values-local.yaml`).

## Use

Needs docker, [kind](https://kind.sigs.k8s.io), kubectl, helm and Go.

```bash
scripts/pool-local/up.sh            # build both images, create the cluster, install (~10 min the first time)
. ~/.cache/pool-local/env.sh        # AGENTBOX_TEST_POOL_HUB/_TOKEN/_RUNNER_SECRET, the git URLs
scripts/pool-local/cases.sh a-delete
scripts/pool-local/down.sh          # after a reboot too: kind nodes come back with each other's IPs
```

`up.sh` reruns safely: `SKIP_BUILD=1` reuses the images, `SRC=<checkout>
TAG=<tag>` builds them from another checkout. `env.sh` also suits
`TestPoolAgentMachine` (`go test ./internal/pool -run TestPoolAgentMachine`),
which brings its own runner; set `keda.enabled=false` first or a pod races it.

The driver alone:

```bash
go run ./scripts/pool-local/driver agent -name a1 -work -replace 1   # place, set up, WIP, replace once
go run ./scripts/pool-local/driver exec -placement plc_… -- ps -eo pid,oom_score_adj,comm
go run ./scripts/pool-local/driver end -placement plc_…
```

## Cases

| case | what it does | passes when |
| --- | --- | --- |
| `a-delete`, `a-drain`, `a-kill` | the serving runner deleted (SIGTERM), its node drained, or killed with no SIGTERM | the driver's `OnLost` places it again and `WORK.md` comes back |
| `b` | the runner deleted between its claim and its tunnel (F5) | a new runner is set up in seconds, not after the hub's claim lease |
| `c` | Postgres scaled to 0, the hub restarted, Postgres back (F6) | the hub waits instead of crash-looping, Ready soon after Postgres |
| `d` | `helm upgrade` with no runner secret while an agent works (F15) | the upgrade is refused |
| `e` | the runner's node capped (`docker update --memory`), a hog under a process named `claude`; `E_SINGLE_PROCESS_OOM_KILL=1` sets kubelet's `singleProcessOOMKill: true` on that node for the run | the hog dies, the runner and the "tool" live |

Kubelet's default on cgroup v2 puts `memory.oom.group=1` on every container,
so any OOM kill in the runner's container takes all of it, whatever each
process's `oom_score_adj`: case e prints the value the runner pod has.

Testing a branch: build its images under a tag, then pick them per case.

```bash
git worktree add --detach ~/src/f5 origin/agentbox/fix-pool-claim-dying-runner
docker build -f ~/src/f5/packaging/hub/Dockerfile -t local/agentbox-hub:f5 ~/src/f5
docker build -f ~/src/f5/packaging/runner/Dockerfile -t local/agentbox-runner:f5 ~/src/f5
HUB_TAG=f5 RUNNER_TAG=f5 scripts/pool-local/cases.sh b
CHART=~/src/f15/packaging/helm/agentbox-pool scripts/pool-local/cases.sh d
```

## What it can't show

- Real spot evictions and node loss: a deleted pod or a drained node stands in.
- Kernel logs: dmesg is unreadable in a nested container, so case e reads memory.events and which processes are left.
- A node-wide OOM: case e caps the kind node's container, so the OOM is in an
  ancestor cgroup of the pod, not the kernel's global one (that would take this
  machine down with it). Kubelet still sees the host's memory, so the pod's
  `oom_score_adj` is computed against it.
- On an AgentBox machine Docker runs in a user namespace: kind needs
  `KubeletInUserNamespace` (`kind.yaml`), and kubelet can't lower its own
  `oom_score_adj`.
