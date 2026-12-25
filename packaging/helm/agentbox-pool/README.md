# agentbox-pool

A pool of machines for AgentBox agents, in a Kubernetes cluster: the hub that
brokers them, its database, and a [KEDA](https://keda.sh) ScaledJob that starts
one runner pod for each placement waiting in the hub's queue. A runner pod
serves one agent, pushes its work and exits, and its node goes back to the
autoscaler.

| What | Where |
|------|-------|
| The hub, 2 replicas rolled one at a time on Postgres (1, `Recreate`, on SQLite), `/readyz` and `/healthz` probes, non-root, read-only root filesystem | `templates/hub.yaml` |
| The replicas' shared secret, a PodDisruptionBudget, and a NetworkPolicy keeping their internal port to themselves | `templates/hub-cluster.yaml` |
| Postgres StatefulSet with a PVC, and its Secret holding the DSN (`database.mode: postgres`, the default) | `templates/postgres.yaml`, `database-secret.yaml` |
| An external Postgres by DSN or Secret (`external`), or SQLite on a PVC (`sqlite`) | `templates/database-secret.yaml`, `sqlite-pvc.yaml` |
| ScaledJob (metrics-api on the hub's pending count, `accurate`, at most 40), the runner pod, a ServiceAccount, a NetworkPolicy | `templates/runner.yaml` |

Runner pods ask for 100m CPU and 2 GiB (memory, not CPU, decides how many
fit on a node) and have no limits, never get a Kubernetes
token, run at most `runner.activeDeadlineSeconds`, and may reach the hub, DNS
and the internet, nothing else. Every value is documented in
[`values.yaml`](values.yaml).

## Install

KEDA 2.12 or newer must be in the cluster first (`helm install keda
kedacore/keda -n keda --create-namespace`), and the images (`ghcr.io/<owner>/agentbox-hub`
and `agentbox-runner`) pullable by it: public, or with `imagePullSecrets`.

```bash
helm install pool oci://ghcr.io/leciric/charts/agentbox-pool --version <version> \
  -n agentbox-pool --create-namespace \
  --set keda.enabled=false \
  --set hub.url=https://pool.example.com \
  --set hub.ingress.enabled=true --set hub.ingress.host=pool.example.com
```

That installs the hub and its database only: `keda.enabled=false` is how the
chart runs a hub with no runners. With KEDA enabled (the default) the chart
**refuses to render** (`helm template`, `install`, `upgrade`) unless it has a
runner secret, so an upgrade can't silently drop the ScaledJob; on upgrades keep
your earlier values (`--reset-then-reuse-values`). The runner pieces appear once
the chart is given the pool's **runner secret**, which the hub makes (the chart can't
invent one: the hub has to know it), and shows once:

```bash
kubectl -n agentbox-pool exec deploy/pool-agentbox-pool-hub -- /agentbox-hub pool runner-secret aks-arm64
kubectl -n agentbox-pool create secret generic agentbox-runner --from-literal=secret=abx_q_…
helm upgrade pool oci://ghcr.io/leciric/charts/agentbox-pool --version <version> \
  -n agentbox-pool --reset-then-reuse-values --set keda.enabled=true --set runnerSecret.existingSecret=agentbox-runner
```

Each user's pool token, for `agentbox pool connect`, comes from the same place:
`… -- /agentbox-hub pool token <label>`. The hub's page (`/hub/`, signed in as its
owner) does both too.

## End-to-end encryption

`encryption.existingSecret` names a Secret with the pool's runner key (`abx_rk_…`, under
`encryption.key`), which `agentbox pool key new` makes on your computer. Everything
between a user's computer and its agents' pods is then encrypted past the hub and the
ingress, and the runners refuse a computer with no connect key: how to make those, and what
the hub still sees, is in [docs/hub.md](../../../docs/hub.md#encrypt-a-pool-end-to-end).

- Only an init container of each runner pod reads the key: it makes the pod an identity
  that lasts `runner.activeDeadlineSeconds` and an hour, on a memory volume.
- The hub gets no key: it is only told `"encrypted": true` for its pools, and refuses a
  computer that has none before a pod starts.
- With `server.enabled`, set `encryption.server.existingSecret` too: a connect key for the
  server's own AgentBox.
- To turn it off, stop the pool's agents and unset `encryption.existingSecret`: computers
  connected with a key then refuse the pool until they disconnect it and connect it
  without one. A server's own AgentBox follows the chart by itself.

## Upgrades without downtime

On Postgres (`database.mode` `postgres` or `external`) the hub runs as
`hub.replicas` (2) pods, and `helm upgrade` rolls them one at a time: a new
pod is ready before an old one goes (`maxSurge: 1`, `maxUnavailable: 0`), so
daemons, the web UI and runners are never left without a hub, and no agent is
lost.

- A runner's (and an environment's) tunnel is a WebSocket, held by one pod.
  Every pod records in the database which tunnels it holds, and passes a
  request for a tunnel another pod holds to that pod, on the internal port
  8081, with a secret only the pods share (`<release>-agentbox-pool-hub-internal`,
  made once and kept).
- A pod told to stop answers 503 on `/readyz` at once, keeps serving for
  `hub.drain.delay` while the Service drops it, then asks each runner and
  environment to open a new tunnel (it lands on another pod) and closes the
  old one once nothing is left on it, within `hub.drain.timeout`. A stream
  still open then (a terminal, an agent's chat with its runner) is cut, and its
  client connects again, as after any network drop.
- Pairings, sign-ins with Microsoft and MCP codes are in the database, so they
  finish on whichever pod the next request reaches.
- The hub's database migrations are additive only: the old version runs on
  the migrated database until its pods are gone.

The first upgrade from a chart with one hub (`Recreate`) is a rolling update
like any other, except that the old pod's hub predates all this: while it
runs beside the new ones, a request reaching a new pod for a runner the old
pod holds answers 503 (a daemon retries), and when it goes its runners dial
again, a few seconds later, to the new pods. Runner pods started before the
upgrade can't be asked to move, so each one's tunnel closes once it is idle
or at the drain's end, and it dials again. From the next upgrade on, none of
this happens.

SQLite is one process's: with it the hub is 1 replica replaced with
`Recreate`, and an upgrade drops every connection for the time it takes.

## Sign in with Microsoft

`hub.auth.entra.enabled` (off by default) adds **Sign in with Microsoft** (Entra
ID) to the hub's sign-in and connect pages. The setup link still claims the
hub, and its owner chooses **Link Microsoft account** on the Devices page. The
owner adds teammates by email on the **Users** page; they sign in with
Microsoft, and the first time, the hub links the Microsoft account whose email
matches. Only `tenantId`'s own accounts are matched: another tenant's sign-in
is refused outright, and a guest of the tenant (B2B), whose email the tenant
never checked, isn't matched. An email nobody added is refused, and signing in
never makes an account. See the hub's README for the details.

1. Register a single-tenant app in Entra ID, with a **Web** redirect URI of
   `<hub.url>/hub/auth/entra/callback` (like
   `https://pool.example.com/hub/auth/entra/callback`), and give it a client
   secret. `hub.url` must be set: it's where the redirect URI comes from.
2. Put the client secret in a Secret yourself; the chart never makes it, nor
   takes its value:

   ```bash
   kubectl -n agentbox-pool create secret generic agentbox-hub-entra --from-literal=client-secret=<the client secret>
   ```

3. Upgrade with the tenant and client IDs:

   ```bash
   helm upgrade pool oci://ghcr.io/leciric/charts/agentbox-pool --version <version> \
     -n agentbox-pool --reset-then-reuse-values \
     --set hub.auth.entra.enabled=true \
     --set hub.auth.entra.tenantId=<directory (tenant) ID> \
     --set hub.auth.entra.clientId=<application (client) ID> \
     --set hub.auth.entra.clientSecret.existingSecret=agentbox-hub-entra
   ```

The key in the Secret is `client-secret` unless `hub.auth.entra.clientSecret.key`
says otherwise. See `ci/entra.yaml`.

### Everyone an admin

On a team's hub, `hub.auth.everyoneAdmin: true` (off by default) gives every
signed-in user, that is everyone the owner added on the **Users** page, the
owner's rights: the agent pool's Agents, Graph and Secrets pages (its tokens,
queue, history and report) and adding and removing users. Two things stay the
owner's alone: nobody can remove the owner, and the setup link
(`agentbox-hub link`) only ever signs the owner in. Each user's own
environments, devices and Microsoft account stay theirs.

### Behind an Ingress

Set `hub.trustedProxies` to the Ingress controller's addresses, usually the
cluster's pod CIDR (`["10.244.0.0/16"]`). The hub then reads who each request
is from in the `X-Forwarded-For` the controller adds. Without it every browser
and phone is the controller to the hub: a few wrong sign-ins, or wrong phone
pairing codes on an AgentBox server, lock everyone out for ten minutes. Never
list a range that clients connect from directly, or they can claim any address.

## AgentBox server

`server.enabled` (off by default) makes
the hub an AgentBox of its own: an AgentBox daemon in the hub's process, its
agents all on this pool, its leads (each project's chat) running their AI tools
in the hub's container. It needs `hub.replicas: 1`, or the chart refuses to
render: one daemon owns the data. The hub then runs the server image
(`<hub.image.repository>:<tag>-server`), with `--agentbox --agentbox-data
/var/lib/agentbox`, a PVC there (`server.persistence`, owned by the hub's
user through `fsGroup`), strategy `Recreate`, `server.resources` instead of
`hub.resources`, and a writable root filesystem. It serves the app at its root
(`--web`, the image's build of it). There is one hub, so none of the replicas'
machinery: no internal port or secret, PodDisruptionBudget or NetworkPolicy,
on Postgres as on SQLite. The first start installs Claude Code on that volume;
Codex and its adapter, and gh, are in the image. See `ci/server.yaml` and
the hub's documentation (docs/hub.md, "AgentBox server").

## Docker in runner pods

`runner.docker.enabled` (off by default) gives each agent Docker and Docker
Compose: the runner pod runs `dockerd` itself, with `/var/lib/docker` on an
`emptyDir` (`runner.docker.sizeLimit`, no limit by default). On a Kata pool
that emptyDir is virtio-fs, which overlayfs can't use, so the runner
loop-mounts a sparse ext4 image made on it (see `runner.docker` in
`values.yaml`).

**It makes the runner pods privileged**, and a privileged container can reach
its node: its devices and kernel, every other pod on it, and the node's
credentials. The agent runs code a model wrote, with sudo. Only turn it on with
`runner.nodeSelector` and `runner.tolerations` pointing at a dedicated node pool,
tainted so nothing else is scheduled there, and a namespace whose Pod Security
level allows privileged pods. See `ci/runner-docker.yaml`.

## Encrypted runner disks

`runner.diskEncryption.enabled` (off by default) encrypts everything a runner pod
writes to its node's disk with a key made in the pod for that one agent, which
only the node kernel's memory holds: with fscrypt when the node's disk has it,
else with dm-crypt on a file in the pod's `emptyDir`. A pod on a node that can
do neither ends before it claims an agent, with the reason in its log; it never
runs in the clear. It also makes the runner pods **privileged**: the same
advice as for Docker applies. See `runner.diskEncryption` in `values.yaml`,
`ci/runner-disk-encryption.yaml`, and "Encrypted disks" in docs/hub.md for what it
doesn't protect.

## Several runner pools

`runner.pools` makes one KEDA ScaledJob per entry, each with its own node
selector, tolerations, affinity, `runtimeClassName`, resources, Docker and
`maxReplicaCount`. Each polls the hub's `/v1/pool/pending?pool=<name>`, its
runners get `AGENTBOX_RUNNER_POOL=<name>`, and the hub gets every pool's name,
size and descriptor (description, arch, isolation `runc` or `kata`, spot, node
size and its nodes' cost) in `AGENTBOX_HUB_POOLS`. With `runner.pools`,
`hub.cost` gives only the fixed part and the budget; each pool prices its own
nodes in `descriptor.cost`, and the chart adds that pool's requests.
Left empty, `runner.*` is one pool named `default`, rendered as before. A pool
that was the single pool keeps its old ScaledJob with `scaledJobName`: a new
name deletes the old ScaledJob and the runner Jobs at work with it.
`default: true` marks the pool that placements and runners naming no pool go
to, older daemons' included; at most one pool sets it, and with none the first
listed is the default.

A pool on Kata (`runtimeClassName: kata-vm-isolation`, AKS Pod Sandboxing) needs
a memory limit, since Kata sizes each pod's VM from its limits; the trade-off is
in `values.yaml` under `runner.pools`. `examples/aks-organic-dev.yaml` has two
pools: arm64 Spot on runc and amd64 Spot on Kata. The runner image is multi-arch
(linux/amd64 and linux/arm64), so every pool uses the same tag.

## Disk

A runner must have all the disk its agent needs, so there is **no disk limit**.
Runner pods only *request* `ephemeral-storage` (`runner.resources`, 5Gi by
default): the scheduler keeps about 5Gi per runner and spreads them by disk,
instead of packing them onto one node. It is a floor, not a cap; no pod is
evicted for crossing a limit of its own. Under DiskPressure the kubelet evicts
first whoever is furthest above their request.

| | request | limit | emptyDir `sizeLimit` |
|---|---|---|---|
| default | 5Gi (`runner.resources`) | none | none |
| `runner.docker.enabled` | 5Gi (`runner.docker.resources` is empty) | none | none |

On a **96 GiB OS disk** (about 80 GiB allocatable after the system's share)
that is 16 runners per node: allocatable / request. Raise the request if
agents use more (Docker images, say), and with Docker on set
`runner.docker.resources` to replace the same keys of `runner.resources`
(Helm can't add quantities).

Whoever wants a cap can set one in values: `runner.resources.limits`
(`ephemeral-storage`), or `runner.workspace.sizeLimit` and
`runner.docker.sizeLimit` for the emptyDirs.

## Autoscaler

Runner pods carry `cluster-autoscaler.kubernetes.io/safe-to-evict: "false"` and
`karpenter.sh/do-not-disrupt: "true"` (`runner.podAnnotations`). A runner is an
agent at work and asks for little CPU, so a node full of them looks
underutilized, and AKS's autoscaler (which runs with
`skip-nodes-with-local-storage=false`, so emptyDirs protect nothing) removed a
node with 6 working agents on it. With the annotations it leaves such a node
alone until its runners end (`runner.activeDeadlineSeconds`, `--idle`). They do
not stop a Spot eviction, a node upgrade or `kubectl drain`. To allow scale-down
over runners, set a key to `"true"` or `null` in `runner.podAnnotations`.

## AKS

- **A dedicated nodepool.** Taint it (`agentbox.dev/pool=runners:NoSchedule`) and
  label it, then set `nodeSelector` and `tolerations` on every component, as each
  has its own: `hub.*`, `database.postgres.*` and `runner.*` (the runner's default
  selector is `kubernetes.io/arch: arm64`; keep it if you override). A component
  without them lands on any node. See `ci/aks-gateway.yaml`.
- **Gateway API instead of an Ingress.** `hub.httpRoute.enabled` makes an
  HTTPRoute to the hub's Service: give it `hostnames` and `parentRefs` (with
  `sectionName` for the listener). With Envoy Gateway, `hub.httpRoute.envoyTrafficPolicy.enabled`
  adds a BackendTrafficPolicy with `requestTimeout: 0s` and `streamIdleTimeout: 3600s`:
  a policy on a route replaces the Gateway-wide one, and runner tunnels are long-lived.
  To adopt a route made by hand, set `hub.httpRoute.name` to its name.
- **Owner sign-in recovery.** If the owner's sign-in is lost, make a new link from
  the hub itself:
  `kubectl -n agentbox-pool exec deploy/pool-agentbox-pool-hub -- /agentbox-hub link`

## Notes

- **Uninstalling keeps data**: the Postgres PVC (a StatefulSet's claims always
  survive), the SQLite PVC and the Postgres password Secret. Delete them by hand
  to start over.
- **Postgres password and GitOps**: left empty, the password is made once and
  read back from the cluster on upgrades with `lookup`. A tool that renders the
  chart without a cluster (Argo CD, `helm template | kubectl apply`) cannot, and
  would change it on every sync: set `database.postgres.password`.
- **The versions**: a release's or nightly's chart has its version as `version`
  and `appVersion`, and the images' tags default to `appVersion`. A checkout's
  `0.0.0-dev` has no images: set `hub.image.tag` and `runner.image.tag`.
- **Checks**: `scripts/helm-check.sh` (CI's) lints and renders the chart with
  each file in `ci/`, and holds it to the promises above.
