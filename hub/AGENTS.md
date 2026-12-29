# The hub

The hub, the server half (D44), is its own program in [`hub/`](./), in this module:
`hub/cmd/agentbox-hub` and `hub/internal/hub`, with the npm launcher `npx agentbox-hub` in
`hub/npm/` (`hub/scripts/npm-build.sh` builds it, `hub/npm/PUBLISHING.md` publishes it). It was
lintingdotdev/agentbox-hub until #547 brought it back. The two halves share only
[`hubapi/`](../hubapi/), the protocol: the hub imports it, and nothing else of AgentBox
(`TestHubImportsOnlyHubapi`). `internal/` can't import the hub, which Go's `internal/` rule
enforces, and `hubapi/` must never import `internal/` or the rest of this module.

The one exception is `agentbox-hub --agentbox` (an AgentBox server): the hub runs AgentBox's
daemon in its own process, and only `cmd/agentbox-hub/agentbox_daemon.go`, built on Linux,
imports it. The daemon is served as one more environment of the hub's owner, through a tunnel
made in memory (`hub.ServeLocal`, `internal/hub/local.go`), and phones reach it at `/phone/`. The
daemon is in only with `-tags agentbox` (the server image's build): without it, the hub builds
from `hub/` and `hubapi/` alone, at half the size, as its image and npm packages do.
Its leads never run in the hub's container, whose environment and files hold the hub's secrets:
the daemon starts them through `agentbox lead-sandbox` (`internal/leadsandbox`) in the chart's
`leads` container, which sees only part of the data volume; `scripts/lead-isolation/check.sh`
checks that in kind.

```bash
go test ./hub/... ./hubapi/...
go test -tags agentbox ./hub/cmd/agentbox-hub   # the AgentBox server, on Linux
go build -o bin/agentbox-hub ./hub/cmd/agentbox-hub
hub/scripts/npm-build.sh 0.0.0-dev     # the npm packages, in hub/npm/dist/
```

CI runs no Go tests, the hub's included; a change to `hub/`, `hubapi/` or `go.mod`
builds its npm packages and runs `npx agentbox-hub --version` from them (the Hub job).

`agentbox-hub --runners` (`hub/internal/runners`, `cmd/agentbox-hub/runners.go`) runs the pool's runners on
the hub's own machine through the `docker` command. The hub never touches agents' files itself: all of it is
`agentbox runner-disk` (`internal/runnerdisk`) in the runner image, which Kubernetes pods use too. Try it
for real with `AGENTBOX_TEST_MACHINE_HUB` (`internal/pool/machinehub_test.go`), on ext4 with `encrypt`.
