# AgentBox

A Go daemon and command-line tool (`cmd/agentbox`, `internal/`) and an Electron desktop app (`desktop/`). Go and Node come from mise (`mise.toml`).

## What it is

AgentBox runs several AI coding agents against one project at the same time, each in a Linux
container of its own.

- **The daemon owns the state.** `internal/daemon` is the control plane: every agent operation goes
  through it (slow ones as jobs), and it serves the HTTP API from `internal/api` over a unix socket
  at `~/.local/share/agentbox/run/agentbox.sock`. All state is one SQLite database, `state.db`
  (`internal/state`). The CLI and the app are both clients of that socket (D15).
- **The desktop app is a thin client**: its main process only relays the socket to the renderer, with
  no AgentBox logic, Incus or git (D19). The renderer's API types are **generated from Go** into
  [`desktop/src/shared/api.ts`](desktop/src/shared/api.ts): after changing `internal/api`, run
  `UPDATE_TS=1 go test ./internal/api` or `TestTypeScriptTypesAreUpToDate` fails (D18).
- **An agent is a machine, a worktree and a branch**: an Incus container, a git worktree on
  `agentbox/<slug>` (prefix configurable, `internal/agent/branch.go`), its own network and a tmux
  terminal with its AI tool running. `agent.Manager` reaches machines through `agentrt.Runtime`
  (`internal/agentrt`), whose devices, snapshots and storage are optional capabilities:
  `agentrt.Incus`, and `agentrt.Placed`, which sends a pool agent's machine to `pool.Runtime`;
  only the base image needs Incus itself (`IncusOf`).
- **Pools** (`placement` `pool:<name>`, on a project or an agent): the machine is a runner pod in
  a Kubernetes cluster behind a hub (`hubapi/pool.go`). `agentbox runner` (`internal/runner`)
  claims a placement, clones the GitHub repository and serves `internal/runnerapi` through the
  hub; `internal/pool` is the daemon's side, and `hub/internal/hub/pool.go` the hub's (the queue in
  its database, runners' tunnels in its memory). No worktree here, snapshots, devices, GPU or
  Android; work in progress goes to `refs/agentbox/wip/<branch>`. Its image is `packaging/runner/`.
  `internal/` tests use the stand-in `internal/hubtest`; `TestPoolAgentMachine` runs against a real
  hub with `AGENTBOX_TEST_POOL_HUB`, `_TOKEN` and `_RUNNER_SECRET` set.
  A project's **lead** is its chat: it runs on the host with no machine, directs the agents over
  MCP and never does the work itself.
- **Six AI tools**: Claude Code, Codex, OpenCode, Cursor, Gemini CLI and GitHub Copilot CLI, driven by the app's chat through **ACP**
  adapters (`internal/acp`, `ChatAdapters` in `internal/agent/chat.go`, D40).
- **Project memory** (`internal/memory`, D72): events, memories, tasks, artifacts and reports in the
  same database, searched with FTS5; no model calls or embeddings in the store. Capture from the
  daemon's chokepoints, consolidation on the tool's cheap model, and a context builder that gives
  each agent the slice its task needs.
- **Token ledger**: `token_usage`, one row per model per turn (`internal/chat/tokens.go`), read by
  `agentbox tokens` and each project's Tokens tab. Claude Code chats compact at the installation's
  compact window (500k by default); the desktop tools and Playwright belong to a `desktop` subagent,
  searches go to an `Explore` subagent on Haiku, at most three subagents at once (D83–D86).
- **The brief** is the instructions each AI tool gets about its machine, rendered by `internal/brief`
  from [`brief.md.tmpl`](internal/brief/brief.md.tmpl) (agents) and `lead.md.tmpl` (the lead), with
  the project's notes (`internal/notes`) and memory folded in. It is resent with every model call,
  so keep it short. Golden tests: `go test ./internal/brief -update` after changing a template.

## Where it runs

AgentBox runs in a VM, and the `agentbox` on the user's machine is that VM's front end
(`internal/hostvm`): `agentbox vm …` manages the VM, and every other command runs inside it.

- **Linux**: Cloud Hypervisor (`internal/hostvm/chv`); host mode only for older installs.
- **Mac** (D92): Lima, with krunkit or vz. **Windows** (D94): a WSL 2 distro (`internal/hostwsl`).
- **Installing**: `install.sh` and `install.ps1` in `internal/installsh`.
- **The native app** (`native/`, Rust and GPUI, experimental): a second client of the socket; CI doesn't build it.

Details, VM disks and worktrees: [`internal/hostvm/AGENTS.md`](internal/hostvm/AGENTS.md).

## Conventions

- **The app's text is translated**: every user-visible string is a key in `en-US.ts` and `pt-BR.ts`; details in [`desktop/AGENTS.md`](desktop/AGENTS.md).
- **The look is one set of tokens for both apps**: `desktop/src/shared/design-tokens.json`; details in [`desktop/AGENTS.md`](desktop/AGENTS.md).
- **Migrations are appended, never edited**: `migrations` in
  [`internal/state/state.go`](internal/state/state.go), tracked with `PRAGMA user_version`.
- **Decisions and features are explained in their pull request**: context, what was decided and
  rejected, what was checked, where the code is, what it still can't do. The code cites decisions by
  number (D1–D95); their records aren't in this repository.
- **[`CHANGELOG.md`](CHANGELOG.md) is generated** by release-please (D95) from conventional-commit PR
  titles, so a PR's title is its changelog line: write it for a user. `feat:` is Added, `fix:`/`perf:`
  Fixed, `refactor:` Changed; `test:`, `ci:`, `docs:` and `chore:` don't appear.

## Build and test

```bash
go test ./internal/cli ./internal/brief   # the packages you changed
go build -o bin/agentbox ./cmd/agentbox   # "agentbox version dev"; bin/ is gitignored
npm --prefix desktop start                # build and launch the app unpacked, in seconds
npm --prefix desktop run dist             # installers in desktop/dist/: minutes, only when packaging changed
```

Run only the tests your change touches: `go test` on the packages you changed (and on those that use
an exported API you changed), and for the app the test files of what you changed (`cd desktop && node
--test src/…/x.test.ts`), plus `typecheck` and `lint`. CI runs no Go tests, so the packages you
changed are tested only by you, before the change lands. Don't run `go test ./...` or a bare
`npm --prefix desktop test`: on an agent's VM it takes every other agent's memory. Run it only when your task, or a message from the lead or the user, asks for it by name. The slow
packages (`internal/daemon`, `internal/chat`, `internal/agent`) run tests in parallel, and
`internal/state`/`internal/memory` migrate a template database once per binary.

CI is billed by the minute and runs only what a change can break, as `scripts/ci-changes.sh` decides;
the rules, caches and releasing are in [`.github/AGENTS.md`](.github/AGENTS.md).

## Testing against a real daemon

An agent's own machine has no Incus, so image builds, devices and networking can only be unit-tested
there, against fakes. **Nesting** gives an agent a real Incus of its own (`agentbox image build --incus`,
then turn it on in the project's Settings); details in [`internal/agent/AGENTS.md`](internal/agent/AGENTS.md).

## Commits

Conventional commits: `feat: ...`, `fix: ...`, `refactor: ...`, `docs: ...`, and `chore(release): <version>` for a release.

## More detail, in nested files

- [`.github/AGENTS.md`](.github/AGENTS.md): CI job by job, caches, and Releasing.
- [`desktop/AGENTS.md`](desktop/AGENTS.md): translation, design tokens, and previewing the sidebar and the right-hand panel.
- [`internal/image/AGENTS.md`](internal/image/AGENTS.md): the agents' base image, what may be published, `/t` tmpfs.
- [`hub/AGENTS.md`](hub/AGENTS.md): the hub, its tests and CI.
- [`internal/hostvm/AGENTS.md`](internal/hostvm/AGENTS.md): where it runs, per OS.
- [`internal/agent/AGENTS.md`](internal/agent/AGENTS.md): nesting, testing against a real Incus.
