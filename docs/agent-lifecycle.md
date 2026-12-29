# An agent's lifecycle

[← back to the index](README.md)

An agent is a git worktree, a branch, an Incus container and a tmux session with an AI tool
running in it, all created together by `agentbox create` and torn down together by
`agentbox destroy`.

## What an agent is

The `Agent` row (`internal/state/state.go`) has, among others:

- `Project`, `Name` — identity.
- `Instance` — the Incus container name, `"ab-<project>-<agent>"` (`internal/agent/agent.go`).
- `Branch` — the git branch: the project's branch prefix (`agentbox/` unless it was changed) and the agent's name.
- `Worktree` — `<data>/worktrees/<project>/<agent>` (`internal/paths`): on a host install,
  `~/.local/share/agentbox/worktrees`; in AgentBox's VM, the VM's own disk
  (`/var/lib/agentbox/worktrees` on Linux), with agents made before that keeping theirs in
  the host's home. The agent's machine mounts it at the same path.
- `Status` — `AgentCreating` or `AgentReady` (`state.go`). This is not the container's power
  state: `agentbox stop`/`pause`/`resume` (`internal/agent/agent.go`, `Manager.Stop`/`Pause`/
  `Resume`) act on the Incus instance directly (`incus stop`/`pause`/`resume`) and don't change
  this column.
- `AI` — which tool it runs: `"claude"`, `"codex"`, `"opencode"`, or `"none"`.
- `Autonomous` — whether its AI tool starts unattended.
- `Role` — `RoleWorker` for a normal agent, or `RoleLead` for the project's chat, which has no
  Incus instance at all (see [The lead and its MCP tools](lead.md)).
- `ClaudeAccount`, `GitHubAccount`, `Interface`, `FinishNotice` — configuration.

```mermaid
stateDiagram-v2
    [*] --> creating: agentbox create
    creating --> ready: build() succeeds
    creating --> [*]: build() fails, undo functions unwind
    ready --> running: incus start (default after create)
    running --> stopped: agentbox stop
    running --> paused: agentbox pause
    paused --> running: agentbox resume
    stopped --> running: agentbox start
    ready --> destroyed: agentbox destroy
    running --> destroyed: agentbox destroy
    stopped --> destroyed: agentbox destroy
```

`Status` only ever holds the top row of the diagram (`creating`/`ready`); the container states
below it (`running`/`stopped`/`paused`) are read from Incus, not from `state.db`.

## Files git ignores

A new worktree has none of the files git ignores, so each agent is given copies of some from your
project's folder: its `.env` and `.env.*` files (not `.env.example` and the like).

A repository can ask for more with a `.worktreeinclude` file at its root, the one Claude Code and
Orca read. It uses `.gitignore` syntax:

```gitignore
**/.envrc
certs/*.pem
# A "!" line leaves a file out, a .env file too.
!.env.local
```

- Only files git ignores are copied: a tracked file is in the worktree already, and an untracked one
  that isn't ignored is yours. Nothing outside the repository is copied, through a link or otherwise.
- `node_modules`, build output folders git ignores as a whole (`dist/`, `build/`, `target/`, …; a
  folder that also holds tracked files isn't one), files over 10 MB, and anything past
  1,000 files or 100 MB in all are skipped, as is a file that can't be read (a root-owned `0600` key,
  say). The log of the create says what was skipped. Without a
  `.worktreeinclude`, the `.env` files are copied as they always were, whatever their size or wherever
  a link of yours leads.
- A folder git ignores as a whole is searched only when a line reaches into it: by naming it
  (`certs/`, `vendor/**/key.pem`), or with `**/` followed by a folder in its path
  (`**/.claude/*.md`). So `**/.envrc` never walks `node_modules`. What is found by searching such a
  folder must match a line itself: `vendor/**/*.pem` doesn't also copy `vendor/x/.env`.
- As in `.gitignore`, a `!` line can't leave out a file whose whole folder an earlier line matched:
  write `certs/*` rather than `certs/` before `!certs/old.pem`.
- With a `.worktreeinclude`, and on a pool or another computer, a file the branch already has is
  left as the branch has it.

The file is read from your project's folder as it is now, not from the agent's branch. Anyone who can
change it chooses what your agents see, so the project's settings list what would be copied now
(**Files agents get**, or `agentbox project files <project>`), and a create's log names what is new
since the last agent.

Each copy is ignored where it lands before it is written, so that it isn't committed. A rule can be
yours alone (`.git/info/exclude`, your global excludes, an uncommitted `.gitignore`): then AgentBox
adds the file to the `info/exclude` of the repository it lands in, the other computer's or the pool
clone's when it is sent there. A file the branch's own `.gitignore` brings back with `!` is left out,
and the create's log says so. So is a file sent to another computer whose checkout has one of that
name it doesn't ignore, and a `.gitignore` is never copied.

These are often secrets, so they stay on your computer. Turn on **Send these files off this
computer** (`agentbox project files <project> --send`) to give them to agents on a
[hub's pool](hub.md) and to agents you move to another computer. An agent you create on another
computer gets that computer's own files.

On a hub, a `0600` file is a link out of the worktree, so a Docker bind mount of the worktree can't
follow it.

`agentbox create --no-env` gives an agent none of them, wherever it goes later.

## `create_agent`, end to end

Creating an agent is triggered from the lead over its `create_agent` MCP tool (see
[The lead and its MCP tools](lead.md)), or from the CLI/app calling the same daemon endpoint
directly.

```mermaid
sequenceDiagram
    participant Lead as Lead (MCP create_agent)
    participant API as Daemon HTTP API
    participant Mgr as agent.Manager (internal/agent)
    participant Git as internal/gitrepo
    participant Incus as internal/incus
    participant Container as Agent's container

    Lead->>API: create_agent(name?, ai, ...)
    API->>Mgr: createAgentFrom() -> Create() -> build()
    Mgr->>Mgr: pick agent name, build Instance/Branch/Worktree names
    Mgr->>Mgr: store agent row, status = creating
    Mgr->>Git: AddWorktree(path, branch, commit)
    Git-->>Mgr: git worktree add -b <branch> <path> <commit>
    Mgr->>Incus: copy agentbox-base/ready (or project's own base) -> instance
    Incus->>Container: incus copy, mount worktree + .git as disk devices
    Mgr->>Incus: start instance
    Incus->>Container: incus start
    Mgr->>Container: wait for boot + IPv4 (WaitReady, 2 minute timeout)
    Mgr->>Container: verify git mount (git rev-parse --git-dir), fix ownership
    Mgr->>Container: push in-agent API binary, configure git/logins/brief
    Mgr->>Container: start tmux session "main", launch AI tool in window 1
    Mgr->>Incus: snapshot "initial"
    Mgr->>Mgr: status = ready
    Mgr-->>API: Agent
    API-->>Lead: Agent
```

Steps, from `build()` in `internal/agent/agent.go`:

1. Pick an agent name if none was given (next free `agent-NN`), and derive `Instance`, `Branch`
   and `Worktree`.
2. Validate the name and check the branch and worktree don't already exist.
3. Store the agent row with `Status = AgentCreating`, registering an undo function.
4. For a Claude Code agent, save its chat defaults.
5. Create the git worktree and branch: `internal/gitrepo`'s `AddWorktree(path, branch, commit)`
   runs `git worktree add --quiet -b <branch> <path> <commit>`; its undo removes the worktree and
   deletes the branch.
6. Copy [the gitignored files agents get](#files-git-ignores) into the worktree.
7. Create the Incus container: copy from a snapshot (the project's own saved base, or
   `agentbox-base/ready` — see [The base image](base-image.md)), strip devices carried over from
   the clone, mount the worktree and its `.git` as disk devices so git crosses the container
   boundary, and start it. `WaitReady()` (`internal/incus`) waits up to
   two minutes for systemd and an IPv4 address.
8. Verify the git mount works (`git rev-parse --git-dir` as the agent user) and fix `.git`
   ownership for tools that write next to it.
9. Push the in-agent API binary and set up its proxy device (`internal/agent/agentapi.go`).
10. Configure git, logins and render the brief into the container (`configure()`; see
    [Project notes and the brief](notes-and-brief.md)).
11. Start the tmux session: `ensureSession()` creates a session named `"main"` with a shell
    window, and — for a CLI-interfaced agent — a second window running the AI tool
    (`toolWindowScript()` in `internal/agent/chat.go`), with an `--autonomous` variant when
    `Autonomous` is set.
12. Take an Incus snapshot named `"initial"`.
13. Set `Status = AgentReady` and return the agent.

Any failure before the last step unwinds through the undo functions registered along the way
(dropping the worktree/branch, the database row, and so on), so a failed create doesn't leave a
half-built agent behind.

## Goals

An agent can have a goal: what done looks like, with checks AgentBox runs itself each time the
agent ends a turn: shell commands that must each exit 0 in its worktree. While a check fails, the
agent is sent back with what is missing, up to its budget (10 times by default, at most 50). A
goal with no checks is met when the agent says it is done. When every check passes the goal is
met and the agent finishes as usual; when the budget runs out, or the agent ends a message with
`GOAL BLOCKED: <what it needs>`, the goal is blocked and the agent waits for you.

Goals don't check pull requests or CI: the pull request watcher already sends an agent back when
its pull request's checks fail or it conflicts. The `pr_open` and `ci_green` checks of earlier
releases are refused, and dropped from goals that had them; a goal left with no checks is
cleared.

- **When creating a task**: the New task form's Goal, `agentbox create --goal "…" --goal-check …`,
  or `create_agent`'s `goal` from the project's chat or the Home chat.
- **On an agent that exists**: its page's Goal card (set, edit, clear),
  `agentbox goal <project/agent> "…" --check "go test ./..."`, the project chat's `tell_agent` with a
  `goal`, or the Home chat's `set_goal`. An idle or finished agent goes back to work on it; a
  working one reads it mid-turn. A new goal replaces the old one with its whole budget, and
  `agentbox goal <project/agent> --clear` stops the checks.
- **The AI tool's own `/goal`** (Claude Code, Codex), typed in an agent's chat, shows as its goal
  too; the tool checks it itself, and it is cleared with `/goal clear` in the chat.

`agentbox list` shows each agent's goal state, and `agentbox goal <project/agent>` its checks and
budget left.

## Steering from a pull request comment

Somebody reviewing an agent's pull request can tell the agent what to change from there, if you let
them. In the project's **Settings → Pull requests → Steer from pull request comments**, turn it on
and list their GitHub usernames, or use `agentbox pr-steering <project> on` and
`agentbox pr-steering <project> add <login>`. It is off, with nobody listed, until you do, and only
you can change it: the project's chat and the agents can't.

A listed person steers with a comment that **begins with `/agentbox`**, in the conversation, on a
line of the diff or as a review's text:

```
/agentbox call the flag --quiet instead of --silent
```

The agent gets it as a message from them, usually within two minutes: it joins what the agent is
doing, starts a turn when it is idle, and starts its machine when it was stopped. The chat shows who
wrote it, with a link to the comment. They can't approve anything, answer the agent's questions,
permission or credential requests, or give it access it doesn't have.

| Comment | What happens |
|---|---|
| By a listed person, beginning with `/agentbox` | Steers the agent, once |
| By anybody else, a bot included | Starts nothing |
| With `/agentbox` anywhere but at the start, as in a quoted reply | Starts nothing |
| Edited before AgentBox read it, or sent by replying to an email | Starts nothing: write a new one |
| Edited or deleted after it steered | Changes nothing |
| From before you turned this on or listed the person | Starts nothing |
| On a pull request from a fork | Starts nothing |
| By a GitHub account AgentBox is signed in to | Starts nothing |

The last one includes your own account: agents comment on GitHub as you, so AgentBox can't tell your
comment from an agent's. Write to the agent in the app or on your phone instead.

People are kept by GitHub's account number, so someone who renames their account stays listed, and
whoever takes the old name doesn't. It needs the pull request watch on, and works on GitHub only; a
comment written while the watch is off counts once it is on again.

## Pull requests from forks

A pull request whose branch is in another repository is code and text from somebody you may not know.
The Pull requests tab marks each one and, when you open it, says whose fork it is and whether you
allowed it. `agentbox forks <project>` lists them.

An agent made for one you haven't allowed is **untrusted**, however it was made: from the app, by the
project's chat, by a trigger, or because its task names the pull request (`#12`) or starts from its
branch. It:

- has no secrets, env files, connectors, GitHub or GitLab access or project memory, and can't ask for
  them;
- is signed in to its own AI tool only (with OpenCode, to its model's provider), and can't switch
  tools. It can't run on GitHub Copilot, which signs in with a GitHub token: creating one is refused;
- starts from the base image rather than the project's saved base, and shares no package caches;
- can read and change files but can't commit: the repository's `.git` is read-only to it;
- has none of the files that tools load by themselves in its folder, the project's included: AI tools'
  settings, hooks, instructions and MCP servers, git hook managers', `.env`, `mise.toml`;
- is told so, and marked "Untrusted fork" in the app.

You can allow a pull request two ways:

| | Holds for |
|---|---|
| **Allow at this commit**, on the pull request, or `agentbox forks <project> allow <number>` | That pull request as it is: after a push, allow it again |
| **Always allow** its author, there or in the project's **Settings → Pull requests**, or `agentbox forks <project> always <login>` | Everything they open from a fork of their own, on GitHub |

Allowing changes the agents made from then on. One already made stays untrusted, since the fork's code
may have run in its machine. Only you can allow: the project's chat, the agents and a phone can't.
People are kept by GitHub's account number, on a list apart from who may steer agents. Your own
accounts' forks count as yours.

**What this doesn't stop.** An untrusted agent can still decide to run the fork's code: its tests, its
install scripts. That code can read the login of the agent's AI tool and use the network. An agent
that already has the project's access isn't affected either: don't give it a fork's pull request to
work on.

## Links in an agent's terminal

In the desktop app, rest the pointer on a link in an agent's terminal to see where it goes, and
Ctrl+click it (⌘+click on a Mac) to open it. A plain click never opens anything.

| Link | Opens |
| --- | --- |
| A web address, also one wrapped over several rows | your browser |
| `http://localhost:5173`, `127.0.0.1` | the agent’s preview address (`http://5173.<agent>.<project>.localhost:7777`), never your own computer |
| A GitHub or GitLab pull request or issue: its address, or `#123` in the project's own repository (`!123` for a GitLab merge request) | the app, for a pull request of one of your projects and for this project's open issues; else your browser |
| A path with a line, `internal/chat/chat.go:572`, for a file the agent's worktree has | the file panel, at that line |

A program can also give a link a text of its own (OSC 8). Its card shows the real address, and it
opens only once that has been on screen for a moment. No other kind of address opens from a terminal.

## Jobs

Anything this slow runs as a job (`internal/daemon/jobs.go`), so the caller isn't blocked and can
follow progress over the event stream or `GET /v1/jobs`:

```mermaid
stateDiagram-v2
    [*] --> running: jobs.start()
    running --> succeeded: handler returns nil
    running --> failed: handler returns an error
    running --> cancelled: caller cancels
    succeeded --> [*]
    failed --> [*]
    cancelled --> [*]
```

`create_agent`, `agentbox image build`, and taking or restoring a snapshot are all jobs; their
result is persisted to the `jobs` table (`internal/state`) once they finish, and the job status
matches `internal/api/types.go`'s `JobRunning`/`JobSucceeded`/`JobFailed`/`JobCancelled`.
