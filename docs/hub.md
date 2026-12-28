# A hub: your environments in one place

A hub puts every machine running AgentBox in one place — a VPS, another PC, the one you're on — so
the app, the CLI and a browser reach any of them from anywhere. Each machine, an **environment**,
connects out to the hub, so nothing on it has to be reachable. The hub is optional, and a separate
program: `agentbox-hub`.

Nothing on a hub has a password. Whoever opens its **setup link** first becomes its owner, and from
then on everything that connects — the app on another computer, a phone, a browser, an environment —
asks, shows a short code, and is let in once a device already connected **approves** it.

## Run one

```bash
npx agentbox-hub
```

With no flags it keeps its data in SQLite in AgentBox's data directory
(`~/.local/share/agentbox/hub.db`), listens on `127.0.0.1:8080`, and the first time it starts
prints a setup link and its QR code:

```
This hub has no owner yet. Whoever opens this link first becomes its owner:

  http://localhost:8080/hub/setup#abx_l_…
```

Open it in a browser, or paste it into the app's **Connect to a hub…**: you're the owner, and that
browser or app is your first device. The link works once; lost it before using it?
`npx agentbox-hub link` prints another and makes the old one stop working. Once the hub has an owner,
`agentbox-hub link` prints a link that signs the owner in once, within 15 minutes: the way back in
when every device you had is gone.

To reach it from other machines:

- **On your network**: `npx agentbox-hub --listen 0.0.0.0:8080`. The link it prints uses this
  machine's LAN address.
- **On a server**: keep it on `127.0.0.1`, put a TLS proxy such as Caddy in front of it, and give it
  its public address, which goes in the links it makes: `--url https://hub.example.com` (or
  `AGENTBOX_HUB_URL`). `--db postgres://…` keeps its data in Postgres instead.

`npx agentbox-hub --help` lists the rest. `agentbox-hub` is also a single binary, for a service
manager: the npm package only fetches the one for your platform.

## Connect the app

In the app, open the environment menu (top of the sidebar) and choose **Connect to a hub…**:

- Paste the hub's **setup link**, and you're connected as its owner.
- Or type its **address** (`https://hub.example.com`). The app shows a code like `BCDF-GHJK` and its
  QR code, and opens the hub's approval page in your browser. Approve it there (a browser that's
  connected to the hub), scan the QR code with a phone that is, or type the code into the app on a
  computer that is (**Approve a device…**). The app connects as soon as it's approved.

The CLI does the same: `agentbox login https://hub.example.com` prints the code, the approval link
and the QR code, and waits; `agentbox login <setup link>` uses the link. Then `agentbox env list`,
and `--env <name>` on any command.

## Connect an environment

On the machine you want to reach, open its AgentBox app, and in the environment menu, under the hub,
choose **Connect this AgentBox to the hub**. That's it: its AgentBox asks the hub, the app approves
the request itself since it's connected to the hub, and the machine connects, as an environment
named after its hostname. It reconnects by itself, also after restarts.

A machine without the app, like a VPS:

```bash
agentbox remote connect https://hub.example.com
```

It prints a code, the approval link and its QR code, and connects once you approve it from any
connected device. `agentbox remote status` says how it's doing, `agentbox remote disconnect` leaves.

## Approve, list and revoke devices

- **Approve a device…** (in the app, under the hub) takes the code a phone, a computer or a machine
  shows, says what it is and where it's asking from, and approves or denies it. Approve only what
  you started yourself, just now: an approved device can use every environment on the hub. Codes
  last 10 minutes.
- **Devices…** lists what's connected, and when each was last used; **Revoke** signs one out for
  good. It can ask again, and needs approving again.
- In a browser, the hub's own console (`https://hub.example.com/hub/`) does both: **Devices**
  approves a code and lists what's signed in, and **Environments** lists the machines that connect,
  online or not. A browser that isn't connected yet connects at `/hub/connect`.

An unused device signs out after 90 days.

## Accounts from before

Hubs used to have accounts with an email and a password (`agentbox-hub user add`). Those keep
working: the oldest one is the hub's owner, and approves devices like any other; their sessions
show up in **Devices…**; and they can still sign in with their password — the app's **Use a
password instead**, `agentbox login <hub> --email you@example.com`, or the hub's page — so nobody is
locked out by updating the hub. `agentbox-hub user password` still resets one. New accounts aren't
made with a password any more, and `--open-signup` does nothing.

## Phones

An environment's phones pair with it directly, not through the hub: see [Chatting from your phone](phone.md). A
hub with a Cloudflare zone gives each environment a stable address for them, on the internet. A hub
on Tailscale puts each environment in your tailnet instead, where only your own devices reach it.

## Other apps

An assistant such as Claude, ChatGPT or Poke can use an environment over remote MCP, at the hub's
`/mcp`: see [Using AgentBox from another app](other-apps.md). The environment's owner pairs each app
on the machine itself, and the hub only relays.

## An agent pool on Kubernetes

A hub can hand out machines from a Kubernetes cluster: an agent placed on its **pool** runs in a
runner pod of its own instead of on the user's machine. The hub keeps the queue and passes everything
through; it never calls Kubernetes itself. (No cluster? It can run agents
[on its own machine](#without-kubernetes-on-the-hubs-own-machine).) [KEDA](https://keda.sh) starts a pod for each queued agent,
and the pod claims it from the hub.

Two kinds of secret make it work, which the hub's owner makes on the hub's page (signed in, under
**Pool tokens and runner secrets**) or on the hub's machine, with the hub's `--db`:

```bash
npx agentbox-hub pool runner-secret aks-arm64   # what the pods claim agents with
npx agentbox-hub pool token ana-laptop          # one per user: places agents on the pool
npx agentbox-hub pool tokens                    # lists them; pool revoke <id> revokes one
npx agentbox-hub pool queue                     # what is queued, running, or ended today
```

Each is shown once.

- **The runner secret** (`abx_q_…`) goes in a Kubernetes Secret. Each runner pod gets it in
  `AGENTBOX_RUNNER_SECRET`, along with the hub's address in `AGENTBOX_POOL_HUB` (the runner image is
  `packaging/runner/`). KEDA's `metrics-api` scaler reads `<hub>/v1/pool/pending` with it as a bearer
  token, with `valueLocation: pending`. That count leaves out agents a pod has claimed already, so
  give the ScaledJob `scalingStrategy: accurate`. To change the secret, make another, put it in the
  Secret, then revoke the old one: pods that claimed an agent already keep it.
- **A pool token** (`abx_k_…`) is one user's. Their AgentBox connects to the pool with it:
  `agentbox pool connect team https://hub.example.com --token-stdin`, then allows it in an account
  profile, `agentbox profile places <profile> --allow pool:team`: no agent goes there before. The
  profile's projects can then put one agent there with `agentbox create --placement pool:team`, or
  all their new ones (see [Where agents run](places.md)). A token sees and ends only the agents it placed.
  Revoking it ends them all: their runners push their work in progress and exit.

If the pool is yours, for your own computers, skip the tokens: put the hub on your AgentBox Connect
account with `agentbox connect hub add https://hub.example.com`, and each computer signed in to the
account gets a pool token of its own, listed under the computer's name. See
[A hub on your account](connect.md#a-hub-on-your-account).

- The hub must be reachable from the internet over `https`, at the address it is told it has (`--url`),
  and must itself reach `https://connect.useagentbox.dev`: it asks it as it starts, and every five
  minutes, which computers may still use the hub. If it can't ask, it goes on with those it knew.
- **Secrets** lists the accounts the hub is on, and takes it off one, which ends the tokens of all its
  computers. Revoking one computer's token there keeps that computer out until you add the hub to the
  account again. Removing a user takes the hub off the accounts they added.
- The hub trusts only AgentBox's own Connect service to say who an account is. For a service of your
  own, name it with `--connect-services https://connect.example.com` (or
  `AGENTBOX_HUB_CONNECT_SERVICES`), a list separated by commas that replaces the default.

The hub's owner sees the pool in the hub's console. **Overview** counts what runs, starts and waits,
against the pool's size when the hub knows it (`--pool-max 40`, or `AGENTBOX_HUB_POOL_MAX`; the Helm
chart sets it from `keda.maxReplicaCount`). Its **Pool** panel shows the runners active against that
size and, when the hub was given prices (the chart's `hub.cost`, passed as JSON in
`AGENTBOX_HUB_POOL_COST` or `--pool-cost`), an estimate of what the pool costs an hour and a month:
the fixed part (the hub's node, its disk and the database) plus the runners' nodes, priced per node.
The hub works out how many runners fit on a node from the runners' requests against the node's
allocatable resources, between the node pool's least and most nodes, and shows the pool now and full
on Spot, the worst case of every node at the pay-as-you-go price, and each against a monthly budget.
Without prices it shows no cost. **Agents** lists every agent running or queued, with its
repository, branch, pool token, runner pod and when its AgentBox last reached it, and ends any of them;
its **History** tab lists the agents that ended in the last 30 days, with how and why, to search and
page through. **Graph** draws the same agents under the pool tokens that placed them, and **Secrets**
makes and revokes pool tokens and runner secrets, each shown once, and says when each was last used.

An agent that has waited two minutes for a pod says **waiting for a machine**, which usually means the
cluster is adding a node, or can't. Nothing in the queue expires. A pod that claims an agent and never
connects back within five minutes is taken to have died: the agent goes back to its place in the queue
for another pod, and fails after three.

The hub keeps runners' connections in memory, as it does environments': run one hub process, not
several behind a load balancer.

### Encrypt a pool end to end

Without a key, what goes between your computer and an agent on a pool is encrypted only as far as the
hub, or as far as whatever ends TLS in front of it (a cloud provider's proxy, an Ingress). They can
read it: the GitHub token, the AI tools' logins, your secrets, the terminal, the files. With a key it is
encrypted from your computer to the agent's machine, and they pass on what they can't read or change.

It takes two keys, made on the computer of whoever sets up the pool's machines, never on the hub:

```bash
agentbox pool key new > runner.key                  # the runner key (abx_rk_…), once for a pool
agentbox pool key connect ana-laptop < runner.key   # a connect key (abx_ck_…), one per computer
```

- **The runner key** goes to the pool's machines. With the Helm chart, put it in a Secret and name it:

  ```bash
  kubectl -n agentbox-pool create secret generic agentbox-runner-key --from-file=key=runner.key
  helm upgrade pool oci://ghcr.io/leciric/charts/agentbox-pool -n agentbox-pool --reset-then-reuse-values \
    --set encryption.existingSecret=agentbox-runner-key
  ```

  The key stays in an init container, which makes each pod an identity of its own from it: the agent,
  which has root in its pod, never sees the key. It can read its own pod's identity, though: one that
  leaked to whoever runs the hub would let the hub pose as any of the pool's machines until it expires,
  an hour after the pod must have ended, or after 90 days outside the chart (`--good-for` changes it).
  [On the hub's own machine](#without-kubernetes-on-the-hubs-own-machine), `--runner-key-file` does all this.
  With runners you start yourself, give `agentbox runner` the same
  kind of identity in the file `AGENTBOX_RUNNER_KEY_FILE` names, made with `agentbox runner identity
  --out <file>` somewhere the agents can't reach, and mark the pool `"encrypted": true` in the hub's
  `AGENTBOX_HUB_POOLS`.
- **A connect key** goes to one computer, with its pool token. Send it as you would a password, and not
  through the hub:

  ```bash
  agentbox pool connect team https://hub.example.com --token-stdin --key-file connect.key
  ```

  A pool that came with a hub on your AgentBox Connect account has its token already, and takes only the
  key: `agentbox pool key use team connect.key`.

Your computer then takes only machines with an identity made from that runner key, and a machine
serves only the first computer that proves it has a connect key, the one that started its agent. A hub
that puts itself in between has neither, and is refused before anything is sent. `agentbox pool list`
says whether each pool is encrypted, and what is wrong when it can't be.

**It never falls back.** A pool connected with a key is reached encrypted or not at all, and one that was
can't be connected again without its key until you disconnect it. Machines with a key refuse everything
else. So give out connect keys before you turn the chart's `encryption` on, stop a pool's agents before
you connect it with a key, and update AgentBox on the computers and the runner image first: an
AgentBox without a key is told that it needs one. The hub's version doesn't matter, except that an older
one can't say so before a machine starts.

To change a leaked runner key, make a new one, replace the Secret, stop the agents, and connect each
computer again with a new connect key. There is no way yet to take back one computer's connect key alone:
revoke its pool token, which the hub checks.

#### What the hub still sees

Someone with the hub, its database or a proxy in front of it still sees:

- the **repository** and **branch** of each agent, the project's and the agent's name, the commit it
  started from and the temporary ref that holds it;
- **whose** it is: the pool token and its label, and the computer's and the machine's IP addresses;
- **when**: when each agent was asked for, started, was last reached and ended, why its machine went
  and whether it had pushed its work, and the size and timing of what goes through, which show when
  somebody is working;
- the **machine**: its pod's and node's names, its processor architecture and its AgentBox version;
- the **load**: how much processor and memory its node and its pod use, each minute;
- of each **Claude Code session** kept for the agent's next machine: its ID, its size and when it was
  saved. Sessions are encrypted on the machine with a key that only your computer and that agent's
  machines have, whether or not the pool has a key; on a pool without one, that key goes through the
  hub like everything else. Sessions an older hub kept in the clear are deleted when it is upgraded, but
  not from backups of its database.

It can also still refuse, delay or end agents, start machines for nothing, delete a session, or give an
agent back an older version of its own.

**Whoever controls the machine itself can still read everything on it**, its memory included: whoever
administers the cluster or the node, the cloud provider under it, and an agent on the same node
where Docker is on without Kata, since its pod is privileged. A hub that runs on the same machine as
its runners, or an [AgentBox server](#agentbox-server), whose AgentBox is the hub's own process, is in
that position: encryption then protects only from what is between it and you.

### Without Kubernetes: on the hub's own machine

One Linux machine can be the whole pool: with `--runners`, the hub starts the runners itself with that
machine's Docker, one container for each queued agent, and deletes a runner's files once it is gone.
Install Docker Engine, take the hub out of its public image, and install it as a systemd service. Any
[release](https://github.com/leciric/agentbox/releases) from 0.21.0 on has `install`; until that one is out,
use the newest nightly, like `0.21.0-nightly.…`:

```bash
version=0.21.0
id=$(docker create ghcr.io/leciric/agentbox-hub:$version)
docker cp "$id":/agentbox-hub . && docker rm "$id"

sudo ./agentbox-hub install -- --url https://hub.example.com \
  --runners 3 --runner-memory 4g --runner-data /data/agentbox
```

Everything after `--` is the hub's own flags:

| Flag | |
|---|---|
| `--runners` | the most agents at once; without it the hub starts none |
| `--runner-memory` | each agent's memory, with no swap (`4g` when left out) |
| `--runner-data` | the directory for agents' files: a directory of their own in a disk with room for them, not where the disk is mounted |
| `--runner-disk-encryption` | `required` (the default) or `off`: see [Encrypted disks](#encrypted-disks) |
| `--runner-key-file` | a full path to the pool's runner key, to [encrypt it end to end](#encrypt-a-pool-end-to-end) as well |
| `--runner-hub-url` | where the containers reach the hub, when that isn't `--url` |

`install` puts the hub in `/usr/local/bin`, with its data in `/var/lib/agentbox-hub` and settings that are
secrets in `/etc/agentbox-hub.env`. `journalctl -fu agentbox-hub` shows its log, with a new hub's setup
link, and says when the runners are ready or why they can't be. On a machine without systemd, run
`agentbox-hub` with the same flags. For commands about its pool, use the service's user and database:

```bash
sudo -u agentbox-hub agentbox-hub --db sqlite:/var/lib/agentbox-hub/hub.db pool token ana-laptop
```

- **The first start takes a few minutes**: the hub gets the runner image of its own version and makes an
  image for this machine from it, with the AI tools installed. Agents then start in seconds and share it.
- **Small system disks**: agents' files go in `--runner-data`, but Docker keeps images, about 9 GB, in its own
  directory, and as much again while an update is prepared. Move that to the bigger disk too, with
  `"data-root"` in `/etc/docker/daemon.json` (and containerd's `root` in `/etc/containerd/config.toml` when
  Docker uses containerd's image store).
- **If the data disk goes away**, no agent starts on the wrong one: before each runner the hub looks at whether
  the directory is still there, on the same disk, and can still be encrypted. If not, the agents that wait
  and new ones fail with the reason, until it is right again. In the hub's first minute they wait instead, for
  a disk that is mounted late.
- **To update**, take the newer hub out of its image and install it again with the same flags.
  Agents at work go on, new ones get the new runner image, and the old one is removed once nothing uses it
  and the hub starts again.
- **To stop having runners**, install again without `--runners`: agents at work go on until they end, and
  their files stay for you to delete. `sudo agentbox-hub uninstall` removes the service instead: its
  runners push their work and stop, their files and disk image are deleted, and the hub's data stays.

**Whoever can place an agent here is trusted with the machine.** Runners are privileged containers, since
agents have Docker, and an agent that sets out to can reach the machine and the other agents on it. The
hub's own user can use Docker, which is as good as root. Give the machine no other work.

### Encrypted disks

With `--runner-disk-encryption required`, everything an agent's machine writes to disk is encrypted with a
key made for that agent alone: the workspace, home, `/tmp`, Docker's images and volumes, and whatever it
changes in the rest of the system. The key is only ever in the kernel's memory and is forgotten when the
agent ends, so a copy of the disk, a snapshot or a disk that is thrown away says nothing of what agents did.
Agents have no swap and leave no core dumps. After a crash or a power cut the files are unreadable, also
to you: what an agent hadn't pushed is lost, as it is when a machine goes.

The hub tries it out when it starts. **A machine that can't encrypt starts no runner**, and an agent placed on
it fails with the reason; nothing goes on unencrypted unless you say `off`. It uses the first of:

1. **fscrypt**, the filesystem's own encryption, on ext4 or f2fs. It needs no kernel modules. On ext4 it has
   to be turned on once. Do it with the disk unmounted: on a mounted one, a crash can undo it.

   ```bash
   sudo umount /data && sudo tune2fs -O encrypt /dev/sdb && sudo mount /data
   ```

   A disk that can't be unmounted, such as one a cloud provider mounts with your home folder on it, can hold
   a **disk image** instead: an ext4 of its own, in a file, with encryption on. Give `install` its size:

   ```bash
   sudo ./agentbox-hub install --disk-image 12g -- --url https://hub.example.com \
     --runners 3 --runner-memory 4g --runner-data /data/agentbox
   ```

   It takes that space at once, for all the agents together, and is mounted before the hub at every boot, also
   when `/data` itself is mounted late. It needs loop devices in the kernel. Its size can't be changed:
   uninstall the hub, which deletes it, and install again.

   Docker also needs a kernel that can use it under overlayfs. Linux 6.1 and 6.12 can; the hub checks yours.
2. **dm-crypt**, on a file in the same directory, for other filesystems. It needs the kernel to have dm-crypt
   and loop devices, as most distributions' do.

On Kubernetes, `runner.diskEncryption.enabled` in the Helm chart does the same in each runner pod, and makes
the pods privileged. There the hub doesn't know: a pod that can't encrypt ends before it takes an agent, with the
reason only in its log, and **the agent keeps waiting** for a machine.

With fscrypt, writing a big file took 1.04 times as long and many small files 1.13 times; with dm-crypt, 1.2 and
1.4 times. Reading many small files that aren't in memory yet is where it shows: 1.5 times with fscrypt and
4.3 times with dm-crypt. That was in an emulated machine, without hardware help. `scripts/bench/runner-disk/run.sh` measures yours.

It doesn't protect:

- **a running machine's memory**, which has the keys and what agents are working on. Whoever runs the
  machine, such as root on it or its cloud provider, can read it;
- **memory that a provider saves to disk** when it pauses, hibernates, snapshots or moves the machine: that
  copy has the keys too, and opens a copy of the disk made at the same time. Turn off automatic pausing and
  memory snapshots, or stop the hub's runners first;
- **what isn't an agent's file**: the hub's database, the runner key, and the runners' logs in Docker, which
  name repositories and branches;
- on Kubernetes, **the key of a pod that was killed** rather than stopped, with fscrypt: it stays in the
  node's memory until the node restarts, though the pod's files are deleted.

### AgentBox server

> Coming: the hub's `--agentbox` flag is not in a released hub yet. The image and the chart are ready
> for it.

A hub can also be an AgentBox of its own: `agentbox-hub --agentbox --agentbox-data <dir>` runs an
AgentBox daemon in the hub's process, with every agent on the hub's own pool and each project's chat
(its lead) running its AI tools in the hub's container. Nobody's machine has to stay on.

It runs from the hub's **server image**, `agentbox-hub:<version>-server` (`packaging/hub/Dockerfile`,
target `server`): Debian instead of distroless, with git, ssh, Node, gh, Codex and its ACP adapter
at the versions the agents' image pins, which the leads use as they are. Claude Code and its adapter, which may not be redistributed,
are installed on the data volume the first time the container starts. It runs as an unprivileged user
whose home is on that volume, so the AI tools' sign-ins survive restarts.

With the Helm chart, turn on `server.enabled` and set `hub.replicas=1`, which the chart insists on: one
daemon owns the data. The hub then gets the server image, `--agentbox --agentbox-data
/var/lib/agentbox` and `--web` (the app, built into the image, at the hub's root), a PVC of its own there (`server.persistence`: size, storage class or an existing
claim), is replaced rather than rolled on upgrade, and has `server.resources` (a few GB of memory, for
the leads) instead of `hub.resources`. The hub's database is unchanged; on Postgres it is still one hub,
with none of the replicas' internal port.

```bash
helm upgrade --install pool oci://ghcr.io/leciric/charts/agentbox-pool -n agentbox --reset-then-reuse-values \
  --set server.enabled=true --set hub.replicas=1 --set server.persistence.size=100Gi \
  --set runnerSecret.existingSecret=agentbox-runner
```

### Behind an Ingress

Set `hub.trustedProxies` (`--trusted-proxies`, or `AGENTBOX_HUB_TRUSTED_PROXIES`, outside the chart)
to the addresses of the Ingress controller or load balancer in front of the hub, usually the cluster's
pod CIDR:

```bash
helm upgrade pool oci://ghcr.io/leciric/charts/agentbox-pool -n agentbox --reset-then-reuse-values \
  --set 'hub.trustedProxies={10.244.0.0/16}'
```

The hub then takes each request's client from the `X-Forwarded-For` those proxies add, read from the
right, and ignores whatever a client put there itself. Without it, every request seems to come from
the Ingress controller. Every phone behind it shares that one address for the pairing limiter, so a
few wrong pairing codes from one phone lock every phone out of pairing with the AgentBox server for ten
minutes. The same goes for the hub's limits on failed sign-ins. Never list a range that clients
connect from directly: they could then claim any address.

### Continue in another place

An agent moves between your machine and a pool, and carries on there from where it was: right-click it
and choose **More → Continue in another place…**, run `agentbox move <project/agent> --to pool:team`
(or `--to local`), or ask the project's chat, which has `move_agent` for it. A turn it was in the
middle of continues on the new machine.

Its branch, its commits, its uncommitted changes and its untracked files come along, and so does its
conversation; a Claude Code agent's session comes along too, so it resumes that session. Other AI
tools start a new session there that is told the conversation so far. Running processes, Docker
containers and images, ignored files, anything else outside the worktree, and its desktop stay
behind. The exception is the [files agents get](agent-lifecycle.md#files-git-ignores), `.env` among
them: a project that sends them off your computer gives them to its pool agents too. Moving an agent
back to your machine doesn't copy them into its new worktree. It stays the same agent: its chat, timeline, checkpoints, pull
request and review are its own wherever it runs.

The new machine is checked before the old one goes: if the move fails, the agent stays where it was,
stopped, with its work there. Moving to a pool needs the agent's branch on GitHub to have nothing its
worktree lacks; pull or push first if it has. An agent moves from one pool to another by way of your
machine.

#### To a paired AgentBox

An agent on your machine can also move to another AgentBox paired with this one (Settings → Other AgentBoxes),
one whose link this AgentBox pasted: pick it in the same dialog, run
`agentbox move <project/agent> --to "Ana's MacBook"` (its name or ID), or ask the project's chat. It
becomes that AgentBox's agent, runs on its machine with its AI accounts and GitHub login, and is a
past agent here, whose chat says where it went.

The other AgentBox has to allow it first: there, in Settings → Other AgentBoxes, turn on **May send agents
here** for this one. It takes the agent only into a project it shares with this AgentBox whose GitHub
repository is the agent's project's, and keeps the agent's name when it is free there (else it gets
the next `agent-NN`).

What comes along is what a move to a pool carries, and also its timeline, memory events, checkpoints,
the pull request it watches and whether it merges when green, its review and review notes, and its
reports, goal and task. Its git state goes in the move itself, not through GitHub, so the other
AgentBox needs no access to this one's. Its secrets, its own connectors and its media stay here.

Nothing here goes until the other AgentBox says it has the agent: if the move fails there, the agent
stays here, stopped, with its work in its worktree. An agent on a pool moves to your machine first.
Messages sent to it while it moves stay in its chat here.

## Tailscale instead of Cloudflare

```bash
AGENTBOX_HUB_TAILSCALE_AUTHKEY=tskey-auth-… npx agentbox-hub --transport tailscale --tailscale-tailnet example.com
```

With `--transport tailscale` (or `AGENTBOX_HUB_TRANSPORT=tailscale`), each environment that asks
for its phones' address gets a key into your [tailnet](https://tailscale.com/kb/1136/tailnet)
instead of a Cloudflare Tunnel. Its AgentBox joins the tailnet as a machine of its own, named
`agentbox-<name>-<id>`, serves its phone page there with `tailscale serve`, and tells the hub its
address, like `https://agentbox-vps-3fa9c0.tail1234.ts.net/`. Nothing is on the internet: only
devices signed in to your tailnet reach it, and the hub sees none of that traffic. Pairing works
exactly as with Cloudflare: a QR code from the environment, which the hub can't make.

The environment runs Tailscale itself, downloaded the first time (checked against its published
checksum), in userspace mode, next to AgentBox: it needs no root, adds no network interface, and
leaves a Tailscale you run yourself on that machine alone. A device not on the tailnet can't open
the address; the phone app says so and asks you to turn Tailscale on.

### Set up the tailnet

In Tailscale's admin console:

1. **DNS**: turn on **MagicDNS** and **HTTPS Certificates**. The environment's address is its
   MagicDNS name, with a certificate from Let's Encrypt; that name is published in public
   certificate logs, like any certificate's.
2. **Access controls**: add a tag for environments, and let your devices reach it on port 443:

   ```json
   {
     "tagOwners": {
       "tag:agentbox": ["autogroup:admin"]
     },
     "grants": [
       { "src": ["autogroup:member"], "dst": ["tag:agentbox"], "ip": ["tcp:443"] }
     ]
   }
   ```

   Merge these into the policy you have. With only this grant, environments can't reach your
   devices or each other. A tailnet still on the default allow-all policy lets everything through;
   the tag is needed either way.

3. Give the hub a way to add environments, one of:
   - **An auth key** (Settings → Keys → Generate auth key): **Reusable**, **Pre-approved**, and
     **Tags** `tag:agentbox`. Put it in `AGENTBOX_HUB_TAILSCALE_AUTHKEY`, or in a file named by
     `AGENTBOX_HUB_TAILSCALE_AUTHKEY_FILE`. Every environment gets this key. Keys expire (90 days
     at most): when it does, make another and restart the hub. Environments already in the tailnet
     stay, since a tagged machine's own key doesn't expire.
   - **An OAuth client** (Settings → OAuth clients): scopes **Auth Keys** (write) and **Devices →
     Core** (write), with the tag `tag:agentbox`. Give the hub its ID, `--tailscale-oauth-client`
     or `AGENTBOX_HUB_TAILSCALE_OAUTH_CLIENT`, and its secret in
     `AGENTBOX_HUB_TAILSCALE_OAUTH_SECRET` (or `…_SECRET_FILE`). The hub makes each environment a
     key of its own that works once, within an hour, and removes an environment's machine from the
     tailnet when you delete the environment, or after 60 days unseen.

Keys and secrets are read from the environment or a file, never from a flag, and never logged.
`--tailscale-tailnet` (or `AGENTBOX_HUB_TAILSCALE_TAILNET`) is the tailnet's name from Settings →
General, `-` (the key's own) by default. `--tailscale-tag` uses another tag than `tag:agentbox`.

### On your devices

Install Tailscale on the phone (or the other computer) and sign in to the same tailnet. Pair as
usual: **Settings → Places** on the environment shows the tailnet address in its QR code.

A hub moved from Cloudflare to Tailscale replaces each environment's tunnel the next time it asks,
and removes the old tunnel from Cloudflare if you leave it its zone and token. Moved back, it makes
them tunnels again. Phones pair again after either move: the address changed.
