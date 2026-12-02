# AgentBox pool runner image

The image of the Kubernetes pod that runs `agentbox runner`, in which an AI
coding agent works: terminal, git, tests, headless Chromium, a virtual X display
with a VNC server (TigerVNC), ffmpeg. Linux amd64 and arm64.

It follows the published agents' base image: Debian 13, the apt packages of
`internal/image/system.sh` (not Docker, sshd or Incus) and the tools
`internal/image/tools.txt` pins (Go, Node, pnpm, gh, Playwright MCP, Gemini CLI,
Codex and OpenCode with their ACP adapters), installed with mise into
`/opt/mise`, shared by every user. When `system.sh` or `tools.txt` change the
package list, copy it into the Dockerfile too.

Claude Code, its ACP adapter, Cursor's SDK and Copilot CLI are not in the image
(we may not redistribute them). `entrypoint.sh` runs `agentbox runner "$@"` at
once, and the runner installs them, at the versions in `tools.txt` (copied to
`/usr/local/share/agentbox/tools.txt`), only after it has claimed a placement
(`--prepare`); the pod turns Ready at the claim (`--ready-file`), so KEDA starts
no second pod while the first installs. If that install fails it logs a warning
and serves the placement anyway. The pod needs network access to npm and GitHub then.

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
- On SIGTERM it pushes the work in progress before exiting: give the pod a
  `terminationGracePeriodSeconds` of 120 or so for a large worktree.
- Chromium needs a large `/dev/shm`: mount a memory `emptyDir` there too.
