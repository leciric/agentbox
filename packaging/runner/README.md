# AgentBox pool runner image

The image of the Kubernetes pod that runs `agentbox runner`, in which an AI
coding agent works: terminal, git, tests, headless Chromium, a virtual X display
with a VNC server (TigerVNC), ffmpeg. Linux amd64 and arm64.

It follows the published agents' base image: Debian 13, the apt packages of
`internal/image/system.sh` (not sshd or Incus) and the tools
`internal/image/tools.txt` pins (Go, Node, pnpm, gh, Playwright MCP, Gemini CLI,
Codex and OpenCode with their ACP adapters), installed with mise into
`/opt/mise`, shared by every user. When `system.sh` or `tools.txt` change the
package list, copy it into the Dockerfile too.

Claude Code, its ACP adapter, Cursor's SDK and Copilot CLI are not in the image
(we may not redistribute them). The image's ENTRYPOINT is `tini` (PID 1: it reaps
orphaned processes, so none pile up as zombies, and forwards SIGTERM), which starts
`entrypoint.sh`; that execs `agentbox runner`, so SIGTERM reaches the runner and it
pushes the WIP. `entrypoint.sh` runs `agentbox runner "$@"` at
once, and the runner installs them, at the versions in `tools.txt` (copied to
`/usr/local/share/agentbox/tools.txt`), only after it has claimed a placement
(`--prepare`); the pod turns Ready at the claim (`--ready-file`), so KEDA starts
no second pod while the first installs. If that install fails it logs a warning
and serves the placement anyway. The pod needs network access to npm and GitHub then.

## Docker

The image carries Docker Engine, containerd, the compose plugin and buildx,
pinned, from Docker's apt repository (`DOCKER_VERSION` and its siblings in the
Dockerfile; amd64 and arm64 get the same versions). All are Apache-2.0, which
lets us redistribute them; their sources: [moby](https://github.com/moby/moby),
[docker/cli](https://github.com/docker/cli),
[containerd](https://github.com/containerd/containerd),
[docker/compose](https://github.com/docker/compose),
[docker/buildx](https://github.com/docker/buildx).

- With `AGENTBOX_RUNNER_DOCKER=1`, `entrypoint.sh` starts `dockerd` before the
  runner claims a placement and waits up to `AGENTBOX_DOCKER_TIMEOUT` seconds
  (60) for it. If it doesn't start the pod exits with the end of
  `/var/log/dockerd.log`. It needs a **privileged** container and
  `/var/lib/docker` on a volume (an `emptyDir`), not the container's overlay.
- When that volume is virtio-fs or 9p (a Kata pod: overlayfs can't use it as
  its upper dir), `entrypoint.sh` makes a sparse ext4 image on it, 90% of its
  free space or of `AGENTBOX_DOCKER_SIZE_LIMIT` (the chart's
  `runner.docker.sizeLimit`), and loop-mounts it on `/var/lib/docker`; a
  container restart in the same pod reuses it. If the loop mount fails,
  dockerd runs with fuse-overlayfs, or vfs without `/dev/fuse`, and the pod's
  log says which. Elsewhere (runc) nothing changes. Tests:
  `packaging/runner/entrypoint_test.sh` (run by `scripts/helm-check.sh`).
- The agent's user is in the `docker` group (useradd's `GROUPS` default), so
  `docker` and `docker compose` work for it as on a local agent.
- Without it nothing starts, and `/usr/local/bin/docker` says that this pool
  has no Docker, instead of the CLI's "Cannot connect to the Docker daemon".

The chart's `runner.docker.enabled` sets all three. A privileged pod can reach
its node: see the chart's README.

## The disk

With `AGENTBOX_RUNNER_DISK` naming a directory (a mount from the machine's disk),
`entrypoint.sh` first runs `agentbox runner-disk enter` (`internal/runnerdisk`):
everything the container writes goes in that directory, encrypted with a key made
there for it, unless `AGENTBOX_RUNNER_DISK_ENCRYPTION=off`; a container that can't
encrypt exits before it claims a placement. `AGENTBOX_RUNNER_DISK_LIMIT` caps it
when it is a file (dm-crypt). It needs a **privileged** container. The hub's
`--runners` and the chart's `runner.diskEncryption` set it.

`entrypoint.sh --bake-tools` installs the agent tools and exits: a hub that runs its
own runners makes its machine's image with it, once. Never push such an image.

## Build

From the repository root:

```bash
docker buildx build -f packaging/runner/Dockerfile \
  --platform linux/amd64,linux/arm64 \
  -t registry.example.com/agentbox-runner:dev --push .
```

For one platform, loaded locally: `--platform linux/amd64 --load`.

## The pod

- Runs as root, working directory `/workspace`. The runner creates the agent's
  user at setup and drops to it for commands.
  Those run in its login shell, which gets the tools from `/etc/skel`'s link
  to `/opt/mise` and its PATH and credentials from `/etc/profile.d/agentbox.sh`.
- `/run/agentbox/secrets` must be a memory-backed `emptyDir` (`medium: Memory`)
  in the pod spec, so credentials never reach a disk. The image creates the
  directory (mode 0700) for running outside Kubernetes.
- Arguments of the container are passed to `agentbox runner`. It reads the
  hub's URL from `AGENTBOX_POOL_HUB` (or `--hub`) and the pool's runner secret
  (`abx_q_…`) from `AGENTBOX_RUNNER_SECRET`, which should come from a
  Kubernetes Secret; it unsets it before running anything.
- With an identity in the file `AGENTBOX_RUNNER_KEY_FILE` names (or in
  `AGENTBOX_RUNNER_KEY`), it serves only computers with a connect key of the same
  pool, encrypted end to end. `agentbox runner identity --out <file>` makes one from
  the pool's runner key, which it also takes as it is: but an agent is root in its
  pod, so keep the runner key out of it, as the chart does. A variable that is set
  and empty, or a file that isn't there, stops the runner rather than run it in the clear.
- On SIGTERM it pushes the work in progress before exiting: give the pod a
  `terminationGracePeriodSeconds` of 120 or so for a large worktree.
- Chromium needs a large `/dev/shm`: mount a memory `emptyDir` there too.
