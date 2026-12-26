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
- A project's **lead** is its chat: it runs on the host with no machine, directs the agents over
  MCP and never does the work itself.
- **Six AI tools**: Claude Code, Codex, OpenCode, Cursor, Gemini CLI and GitHub Copilot CLI, driven by the app's chat through **ACP**
  adapters (`internal/acp`, `ChatAdapters` in `internal/agent/chat.go`, D40).
- **Project memory** (`internal/memory`, D72): events, memories, tasks, artifacts and reports in the
  same database, searched with FTS5; no model calls or embeddings in the store. Capture from the
  daemon's chokepoints, consolidation on the tool's cheap model, and a context builder that gives
  each agent the slice its task needs.
- **The brief** is the instructions each AI tool gets about its machine, rendered by `internal/brief`
  from [`brief.md.tmpl`](internal/brief/brief.md.tmpl) (agents) and `lead.md.tmpl` (the lead), with
  the project's notes (`internal/notes`) and memory folded in. It is resent with every model call,
  so keep it short. Golden tests: `go test ./internal/brief -update` after changing a template.

## Where it runs

AgentBox runs in a VM, and the `agentbox` on the user's machine is that VM's front end
(`internal/hostvm`): `agentbox vm …` manages the VM, and every other command runs inside it.

Details, VM disks and worktrees: [`internal/hostvm/AGENTS.md`](internal/hostvm/AGENTS.md).

## Conventions

- **The app's text is translated**: every user-visible string is a key in `en-US.ts` and `pt-BR.ts`; details in [`desktop/AGENTS.md`](desktop/AGENTS.md).
- **The look is one set of tokens for both apps**: `desktop/src/shared/design-tokens.json`; details in [`desktop/AGENTS.md`](desktop/AGENTS.md).
- **Migrations are appended, never edited**: `migrations` in
  [`internal/state/state.go`](internal/state/state.go), tracked with `PRAGMA user_version`. One that does
  more than add a table, a column or an index has the daemon copy the database first
  (`internal/state/copy.go`), and goes on `TestMigrationsThatCopy`'s list.
- **Decisions and features are explained in their pull request**: context, what was decided and
  rejected, what was checked, where the code is, what it still can't do. The code cites decisions by
  number (D1–D95); their records aren't in this repository.
- **[`CHANGELOG.md`](CHANGELOG.md) is generated** by release-please (D95) from conventional-commit PR
  titles, so a PR's title is its changelog line: write it for a user. `feat:` is Added, `fix:`/`perf:`
  Fixed, `refactor:` Changed; `test:`, `ci:`, `docs:` and `chore:` don't appear.

## Done means every surface

Before calling a feature or fix done, do what applies here, and name in the PR what doesn't and why.

- **Desktop app** (`desktop/src/renderer`): every screen that shows or starts the same thing.
- **Phone app** (`mobile/src/features`) and **phone web page** (`desktop/src/renderer/web`): whether
  each needs it; a new call from the page must be allowed in `internal/daemon/lan.go`.
- **Linux, Mac, Windows**: paths, shells and the VM front end (`internal/hostvm`, `internal/hostwsl`).
- **Every AI tool** (`ChatAdapters` in `internal/agent/chat.go`): works with each one listed there.
- **A way back**: what you added can be undone or turned off.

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

Tests can't reach the machine they run on, even in AgentBox's VM: `internal/testguard`, on in every
test binary, hides the VM, its cgroups, the agents' disk and Incus, and `hostos.Sudo` refuses. Keep it
so: run root commands with `hostos.Sudo`, wrap a new fixed path in `testguard.Path`, and gate what
changes the whole VM on `hostos.OwnsVM()` (the installation's own daemon), never on `InVM()`.

CI is billed by the minute and runs only what a change can break, as `scripts/ci-changes.sh` decides;
the rules, caches and releasing are in [`.github/AGENTS.md`](.github/AGENTS.md).

## Commits

Conventional commits: `feat: ...`, `fix: ...`, `refactor: ...`, `docs: ...`, and `chore(release): <version>` for a release.

## More detail, in nested files

- [`.github/AGENTS.md`](.github/AGENTS.md): CI job by job, caches, and Releasing.
- [`desktop/AGENTS.md`](desktop/AGENTS.md): translation, design tokens, and previewing the sidebar and the right-hand panel.
- [`internal/image/AGENTS.md`](internal/image/AGENTS.md): the agents' base image, what may be published, `/t` tmpfs.
- [`hub/AGENTS.md`](hub/AGENTS.md): the hub, its tests and CI.
- [`internal/hostvm/AGENTS.md`](internal/hostvm/AGENTS.md): where it runs, per OS.
- [`internal/agent/AGENTS.md`](internal/agent/AGENTS.md): nesting, testing against a real Incus.
- [`internal/pool/AGENTS.md`](internal/pool/AGENTS.md): pool agents, on runner pods behind a hub.
- [`internal/chat/AGENTS.md`](internal/chat/AGENTS.md): the token ledger, compaction and subagents.
