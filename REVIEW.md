# Reviewing a change to AgentBox

What a review of a pull request here checks, in this order. AgentBox's own finish review reads this
file from the base branch, and so should a person.

## 1. Correctness (blocking)

Bugs first; they are what a review is for.

- Logic that is wrong for an input the change will see: an edge case, an empty list, a nil, a
  missing file, a pool agent (its worktree is in a pod: diffs come from its pushed branch).
- Concurrency in `internal/daemon`: state read and written outside `s.mu`, a finish acted on after
  the agent moved on (finish generations, `claimFinish`), a goroutine the daemon's stop doesn't wait
  for, a context that outlives its request.
- Errors dropped or turned into success; a failure the user can't see or act on.
- Security: a secret logged, printed, committed or sent to a model; a path that escapes the
  worktree; a command built from input without quoting; an agent reaching what isn't its own.
- Data: a migration that loses or misreads existing rows; a setting whose zero value means
  something other than its default.
- What the task asked for and the change doesn't do, or a description that claims more than the
  diff and media show.

## 2. The project's rules (blocking)

From `AGENTS.md`; breaking one is a problem, not a style note.

- **Migrations are appended, never edited** (`migrations` in `internal/state/state.go`).
- **The app's text is translated**: every user-visible string in `desktop/` is a key in both
  `en-US.ts` and `pt-BR.ts`, shown with `useT()`/`t()`. The CLI, the brief and the chats stay in English.
- **`desktop/src/shared/api.ts` is generated** from `internal/api`: changed together
  (`UPDATE_TS=1 go test ./internal/api`), never edited by hand.
- **The brief is golden-tested** and resent with every model call: a template change comes with
  `go test ./internal/brief -update`, and stays short.
- **`hubapi/` imports nothing of `internal/`**, and `internal/` never imports the hub.
- **Tools in the base image** move by their line in `internal/image/tools.txt` alone; a change to
  `provision.sh` bumps `image.Version`.
- **The PR title is a conventional commit written for a user**: it becomes the changelog line.
- **A visible change has proof**: a screenshot or recording of the result (and of the bug first,
  for a fix). Tests for what changed.
- **Files that make tools run code** (`.github/workflows/`, `.claude/settings*.json`, hooks,
  `.mcp.json`, …) are changed only when the task needs it, and the description says why.
- **`docs/` is user-facing documentation only**; design reasoning goes in the PR description and
  code comments.
- Narrow columns (the rail, the sidebar): a flex or grid child needs `min-w-0`, long text must wrap.

## 3. Style (never blocking)

At most five notes, marked non-blocking: naming, comments that say what instead of why, a simpler
way to write the same thing. Comments here are full sentences that explain intent; match the code
around the change. Don't send work back for any of these.

## Not a problem

More tests than the change needs, refactors outside the task, and anything you can't tell from the
diff, the description and the media: say what you couldn't check rather than guessing.
