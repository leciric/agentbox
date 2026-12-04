# agentbox-pool

A pool of machines for AgentBox agents, in a Kubernetes cluster: the hub that
brokers them, its database, and a [KEDA](https://keda.sh) ScaledJob that starts
one runner pod for each placement waiting in the hub's queue. A runner pod
serves one agent, pushes its work and exits, and its node goes back to the
autoscaler.

| What | Where |
|------|-------|
| The hub, 1 replica (`Recreate`), `/healthz` probes, non-root, read-only root filesystem | `templates/hub.yaml` |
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

## Docker in runner pods

`runner.docker.enabled` (off by default) gives each agent Docker and Docker
Compose: the runner pod runs `dockerd` itself, with `/var/lib/docker` on an
`emptyDir` (`runner.docker.sizeLimit`, no limit by default).

**It makes the runner pods privileged**, and a privileged container can reach
its node: its devices and kernel, every other pod on it, and the node's
credentials. The agent runs code a model wrote, with sudo. Only turn it on with
`runner.nodeSelector` and `runner.tolerations` pointing at a dedicated node pool,
tainted so nothing else is scheduled there, and a namespace whose Pod Security
level allows privileged pods. See `ci/runner-docker.yaml`.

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
