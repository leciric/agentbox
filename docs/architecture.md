# Architecture

[← back to the index](README.md)

AgentBox is a Go daemon and CLI (`cmd/agentbox`, `internal/`) plus an Electron desktop app
(`desktop/`). The daemon is the only thing that touches Incus, git or the database; the CLI and
the desktop app are both clients of its HTTP API over a unix socket.

```mermaid
flowchart TB
    CLI["CLI\ninternal/cli\ncmd/agentbox/main.go"]
    Main["Electron main process\ndesktop/src/main"]
    Preload["Preload bridge\ndesktop/src/preload"]
    Renderer["Renderer (React UI)\ndesktop/src/renderer"]
    API["HTTP API\ninternal/api"]
    Daemon["Daemon\ninternal/daemon"]
    Jobs["Jobs\ninternal/daemon/jobs.go"]
    Store["Store\ninternal/state"]
    DB[("state.db (SQLite)")]
    Incus["Incus containers"]

    Renderer --> Preload --> Main
    Main -- "unix socket" --> API
    CLI -- "unix socket, auto-starts daemon" --> API
    API --> Daemon
    Daemon --> Jobs
    Daemon --> Store --> DB
    Daemon -- "incus commands" --> Incus
```

## The daemon

[`internal/daemon`](../internal/daemon) is the control plane. `daemon.New(daemon.Config{...})`
builds a `Server` (`server.go`) holding the SQLite store, an event broker, a jobs manager, chat
sessions and the HTTP servers; `srv.Run(ctx)` starts it. It's launched by `internal/cli/daemon.go`,
directly or auto-started by any CLI command that needs it.

The daemon claims a unix socket at `~/.local/share/agentbox/run/agentbox.sock` (checked and
locked in `server.go` so two daemons can't run at once), and serves over 50 routes under `/v1/`
through a plain `http.ServeMux` (`server.routes()`), each handler wrapped to turn a returned error
into a JSON error response.

**Jobs** are how the daemon runs anything slow — creating an agent, building the base image,
running a snapshot — without blocking a request. Defined in
[`internal/daemon/jobs.go`](../internal/daemon/jobs.go): starting a job runs it in a goroutine,
publishes events as it progresses, and persists the result to the `jobs` table. A client polls
`GET /v1/jobs` or follows the event stream. See [An agent's lifecycle](agent-lifecycle.md) for the
job state diagram.

## The API

[`internal/api`](../internal/api) defines the wire types (`types.go`: `Project`, `Agent`, `Job`,
`ChatEvent`, memory types, and more) and a client (`client.go`) that dials the unix socket — or,
for a hub-connected project, an HTTPS base URL with a bearer token (`NewRemoteClient`). Handlers
in the daemon and the client both share these types, so there's one definition of the wire format.

The desktop app's TypeScript types are generated from these Go types, not hand-maintained.
`TestTypeScriptTypesAreUpToDate` in [`internal/api/typescript_test.go`](../internal/api/typescript_test.go)
reflects over the structs and constants listed there and writes
[`desktop/src/shared/api.ts`](../desktop/src/shared/api.ts); the test fails if the checked-in file
is stale, and `UPDATE_TS=1 go test ./internal/api` regenerates it after you change
`internal/api/types.go`.

## The CLI

[`internal/cli`](../internal/cli), entered from `cmd/agentbox/main.go` via `NewRootCmd()`
(`root.go`), is a client of the daemon's socket: `app.client()` builds an `api.Client` against it,
auto-starting the daemon (`a.startDaemon()`) if nothing answers, and restarting a stale one
(wrong version, or missing the `incus-admin`/`kvm` group) when no job is running.

Command groups include: project management (`add`, `projects`, `project`, `remove`, `notes`,
`brief`), agents (`create`, `list`, `retire`, `destroy`, `start`, `stop`, `pause`, `resume`),
communication (`shell`, `exec`, `chat`, `ask`, `questions`), auth (`auth`, `claude`, `github`),
utilities (`daemon`, `jobs`, `events`, `media`, `tokens`, `limits`), desktop-related
(`desktop`, `browser`, `android`, `ios`), the base image (`image`), and hub/remote (`env`, `login`,
`logout`).

## The desktop app is a thin client

- `desktop/src/main` is the Electron main process. It only relays the socket to the renderer —
  it holds no AgentBox logic, doesn't shell out to Incus or git, and doesn't touch the database.
  `connection.ts` builds the request options (socket path, or an HTTPS hub URL with a stored
  token) and manages hub credentials via the OS keyring.
- `desktop/src/preload` is the bridge exposed to the renderer through `contextBridge`:
  `agentbox.request()` for API calls, `agentbox.stream.*` for the WebSocket terminal/log streams,
  plus narrow helpers for the CLI, host setup, hubs and media (`agentbox-media://`).
- `desktop/src/renderer` is the React UI (Tailwind, Radix, xterm.js, noVNC). It never talks to the
  daemon directly — only through `window.agentbox.*` from the preload bridge — and imports its
  API types from the generated `desktop/src/shared/api.ts`.

## `state.db`

One SQLite database, `internal/state/state.go`, holds all of AgentBox's state. Migrations are an
append-only, numbered list tracked with `PRAGMA user_version`; a past entry is never edited. The
tables below are the core ones — project memory's tables (`events`, `memories`, `working_memory`,
`artifacts`, `agent_reports`, `memory_duplicates`, `consolidation_passes`, `tasks`,
`task_dependencies`) are covered in [Project memory](memory.md), and `token_usage` and
`claude_limits` in [The token ledger](tokens.md).

Before an update that changes or removes what's in the database, the daemon copies it beside itself,
as `state.db.copy-v<N>` in the data folder (`~/.local/share/agentbox`, inside the VM), and keeps only
the newest copy. If there's no room for one it updates anyway, and the app says so. To go back: quit
the app, run `agentbox daemon stop`, delete `state.db-wal` and `state.db-shm`, copy
`state.db.copy-v<N>` over `state.db`, and install the AgentBox version you had before opening it
again. What happened since the update is lost.

A day after an agent is archived, the daemon compresses its tool calls and thoughts, a little at a
time and slower while agents work. Nothing is lost: its chat opens, is searched, exported, restored
and continued as before. An AgentBox from before this opens the same database, but shows
`[compressed by a newer AgentBox]` in place of a compressed call's output and diffs, and of a
compressed thought, and exports them so. Update again and they are back.

The file itself only shrinks when its free space is given back. A database made by this version or a
later one does that by itself. For an older one, use Settings → Storage and machine → AgentBox's database →
Reclaim space, which rebuilds it: it needs about twice the database's size of free disk space, and
until it is done nothing can be saved, though chats can be read. AgentBox never does that by itself.

```mermaid
erDiagram
    projects ||--o{ agents : "has"
    projects ||--o{ jobs : "targets"
    projects ||--o{ chats : "one per agent"
    agents ||--|| chats : "has"
    chats ||--o{ chat_items : "contains"
    chat_packs ||--o{ chat_items : "compresses"
    projects ||--o{ questions : "asks"
    projects ||--o{ agent_events : "logs"
    projects ||--o{ media : "stores"
    projects ||--o{ secrets : "stores"
    projects ||--o{ project_sections : "grouped by"

    projects {
        string name PK
        string root
        string claude_account
        string claude_accounts
        string github_account
        string autonomy
        int rollover_threshold
        int context_budget
        string consolidation
        string consolidation_model
    }
    agents {
        string project FK
        string name PK
        string instance
        string ai
        bool autonomous
        string branch
        string base_ref
        string base_commit
        string worktree
        string status
        string role
        string claude_account
        string github_account
        string interface
    }
    jobs {
        string id PK
        string kind
        string target
        string status
        string error
        string result
        string log
    }
    chats {
        string project FK
        string agent PK
        string session_id
        string options
    }
    chat_items {
        string project FK
        string agent FK
        string id PK
        int position
        string data
        int pack FK
    }
    chat_packs {
        int id PK
        blob data
    }
    questions {
        string id PK
        string project FK
        string agent FK
        string text
        string status
        string answer
    }
    media {
        string id PK
        string project FK
        string agent FK
        string kind
        string file
        string sha256
    }
    secrets {
        string project FK
        string agent FK
        string name PK
        blob value
        string inject_host
        string inject_header
        string inject_prefix
        bool expose_env
    }
```

- **projects** — one row per project; `claude_account`/`claude_accounts` and `github_account`
  govern which credentials new agents may use (see [The token ledger](tokens.md)), and
  `consolidation`/`consolidation_model`/`context_budget` tune [project memory](memory.md).
- **agents** — one row per agent (and one per project for its lead, with `role = "lead"` and no
  Incus instance). `status` is only `"creating"` or `"ready"` (`state.go`, `AgentCreating`/
  `AgentReady`); stopped/paused/running is Incus container state, not a column here — see
  [An agent's lifecycle](agent-lifecycle.md).
- **jobs** — a slow daemon operation; `status` is `"running"`, `"succeeded"`, `"failed"` or
  `"cancelled"` (`internal/api/types.go`: `JobRunning`, `JobSucceeded`, `JobFailed`,
  `JobCancelled`).
- **chats** / **chat_items** — one chat session per agent (including the lead), and its ordered
  transcript. See [Chat over ACP](chat.md). A row with a `pack` holds only the start of its item; the
  whole is in **chat_packs**, compressed.
- **questions** — an agent's `agentbox ask` to the lead, and its answer.
- **media**, **secrets**, **project_sections** — screenshots/recordings, per-project/per-agent
  secrets, and the app's project grouping. **secret_shares** links a project's secret to another
  project that gets it too (`project`, `name`, `peer`); it holds no value.

## The hub, from this side

A hub is the optional server half of AgentBox, a separate program in [`hub/`](../hub)
(`npx agentbox-hub`). The two halves share only the protocol, in [`hubapi/`](../hubapi):

- `hubapi.go` defines the token prefixes (`abx_s_` for a device, `abx_e_` for an environment,
  `abx_p_` for a pairing's secret, `abx_l_` for a setup link's), the session cookie name, the hub's
  own endpoints (`/v1/hub`, `/v1/setup`, `/v1/pair`, `/v1/pairings`, `/v1/devices`,
  `/v1/environments`, `/v1/connect`, `/healthz`), its pages (`/hub/setup`, `/hub/approve`), and
  `EnvironmentAPI(id)` — the prefix under which a hub passes a
  request through to that environment's daemon, exactly as it would arrive over the daemon's own
  socket.
- `tunnel.go` frames the WebSocket tunnel an environment dials to a hub.
- `types.go` is the shared request/response shapes.

Nothing in `internal/` imports anything from the hub itself — only from `hubapi/`. How to run one
and connect to it: [A hub](hub.md).
