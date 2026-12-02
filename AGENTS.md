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
  terminal with its AI tool running. A project's **lead** is its chat: it runs on the host with no
  machine, directs the agents over MCP and never does the work itself.
- **Three AI tools**: Claude Code, Codex and OpenCode, driven by the app's chat through **ACP**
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

- **Linux**: Cloud Hypervisor (`agentbox vm init`, `internal/hostvm/chv`). Host mode (Incus on the
  machine itself) is no longer offered, but still runs for installs from earlier releases until
  `agentbox vm migrate` moves them (`MovePrompt` in `desktop/src/renderer/components/RunInVM.tsx`),
  for root, inside agents, and with `AGENTBOX_FRONT_END=host` (CI); `hostvm.Front` decides.
- **Mac** (D92): Lima, with krunkit when installed (gives memory back) and vz otherwise
  (`internal/hostvm/krunkit.go`). The socket is forwarded to its usual path, the Mac's home is shared
  at the same path, and worktrees go there (`AGENTBOX_WORKTREES`). Android is off.
  `AGENTBOX_FRONT_END=vm AGENTBOX_VM_TYPE=qemu` tests the front end on Linux.

## Conventions

- **The app's text is translated**: every user-visible string is a key in `en-US.ts` and `pt-BR.ts`; details in [`desktop/AGENTS.md`](desktop/AGENTS.md).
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
go test ./...
go build -o bin/agentbox ./cmd/agentbox   # "agentbox version dev"; bin/ is gitignored
npm --prefix desktop start                # build and launch the app unpacked, in seconds
npm --prefix desktop run dist             # installers in desktop/dist/: minutes, only when packaging changed
```

Test the packages you changed while you work, and `go test ./...` once before you finish. The slow
packages (`internal/daemon`, `internal/chat`, `internal/agent`) run tests in parallel, and
`internal/state`/`internal/memory` migrate a template database once per binary.

CI is billed by the minute and runs only what a change can break, as `scripts/ci-changes.sh` decides;
the rules, caches and releasing are in [`.github/AGENTS.md`](.github/AGENTS.md).

## Testing against a real daemon

An agent's own machine has no Incus, so image builds, devices and networking can only be unit-tested
there, against fakes. **Nesting** gives an agent a real Incus of its own (`agentbox image build --incus`,
then turn it on in the project's Settings); details in [`internal/agent/AGENTS.md`](internal/agent/AGENTS.md).

## The hub is in another repository

The hub, the server half, is the private [leciric/agentbox-hub](https://github.com/leciric/agentbox-hub)
(D44). The two share [`hubapi/`](hubapi/), the protocol, of which the hub keeps a byte-identical
copy: when you change `hubapi/`, copy it to the hub (its README says how). `hubapi/` must never
import `internal/` or the rest of this module, and `internal/` must never import the hub.

## Commits

Conventional commits: `feat: ...`, `fix: ...`, `refactor: ...`, `docs: ...`, and `chore(release): <version>` for a release.

## More detail, in nested files

- [`.github/AGENTS.md`](.github/AGENTS.md): CI job by job, caches, and Releasing.
- [`desktop/AGENTS.md`](desktop/AGENTS.md): translation, and previewing the rail and the sidebar.
- [`internal/image/AGENTS.md`](internal/image/AGENTS.md): the agents' base image, what may be published, `/t` tmpfs.
- [`internal/agent/AGENTS.md`](internal/agent/AGENTS.md): nesting, testing against a real Incus.
