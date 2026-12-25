# Pools

- **Pools** (`placement` `pool:<name>`, on a project or an agent): the machine is a runner pod in
  a Kubernetes cluster behind a hub (`hubapi/pool.go`). `agentbox runner` (`internal/runner`)
  claims a placement, clones the GitHub repository and serves `internal/runnerapi` through the
  hub; `internal/pool` is the daemon's side, and `hub/internal/hub/pool.go` the hub's (the queue in
  its database, runners' tunnels in its memory). No worktree here, snapshots, devices, GPU or
  Android; work in progress goes to `refs/agentbox/wip/<branch>`. Its image is `packaging/runner/`.
  `internal/` tests use the stand-in `internal/hubtest`; `TestPoolAgentMachine` runs against a real
  hub with `AGENTBOX_TEST_POOL_HUB`, `_TOKEN` and `_RUNNER_SECRET` set.
- **Encrypted pools** (`pool.Config.Key`, `internal/poolkey`): with a runner key, the daemon and the
  runner speak TLS 1.3 inside the hub's WebSocket (`runnerapi.PathSecure`), pinned to the pool's own
  authority. It fails closed: a new path to a runner must go through `Client.session` or
  `dialSecure`, never `runnerURL` on its own. Tests that must hold both ways use `bothWays`.
