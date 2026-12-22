# Export and import

Export writes an AgentBox's data into one file; import merges that file into another AgentBox, on
another computer or after a reinstall. The same file works from the CLI and from the app's
**Settings → Export / Import**.

## What goes in the file

Each project's data comes in kinds, each of which you can leave out:

| Kind | What it is |
| --- | --- |
| `repository` | The remote URL and branch, or, with `--bundle`, a git bundle of every branch |
| `settings` | The project's settings: accounts, autonomy, models, branch prefix and the rest |
| `sections` | The sidebar section it's in |
| `icon` | Its icon |
| `notes` | Its notes |
| `skills` | The skills switched on for it, and those on for every project |
| `schedules` | Its schedules |
| `memory` | Memories, events, agents' reports and token usage |
| `chats` | The lead's chat and every past agent's (often the largest part) |
| `connectors` | Its connectors and AgentBox-wide ones, as a list: each is signed in to again |
| `secrets` | Its secrets, only when asked for; never those another project shares with it |

Logins are only exported when asked for, each on its own: GitHub accounts, and the Claude Code,
Codex, OpenCode, Cursor, Gemini CLI and GitHub Copilot CLI accounts AgentBox keeps.

Machines, images and worktrees are never in it: the other AgentBox makes them again. Uncommitted
changes in a repository aren't either, bundled or not.

## Encryption

The file is encrypted with a passphrase you type (age's scrypt mode). Without the passphrase it
can't be opened, so keep it. `--no-encrypt` writes it in the clear, which is refused when it holds
secrets or logins.

## From the CLI

```bash
agentbox export --preview                       # what would go in, and how big
agentbox export ~/agentbox.agentbox             # everything but secrets and logins
agentbox export out.agentbox --bundle --secrets --login github,claude
agentbox export out.agentbox --project web --exclude chats,api:memory

agentbox import ~/agentbox.agentbox --dry-run   # what it holds, and what importing would do
agentbox import ~/agentbox.agentbox --repo web=/srv/src/web --exclude claude
```

`--exclude` takes a kind (`memory`), one project's kind (`web:chats`) or, on import, a login
(`github`). The passphrase is asked for, or read from `AGENTBOX_EXPORT_PASSPHRASE`.

## How an import merges

What is already here is skipped, so importing the same file twice changes nothing the second time.
What is here under the same name with other values is a conflict, and this AgentBox's own is kept.
The report lists, for each part, what was added, skipped and conflicted; it's saved under
`~/.local/share/agentbox/imports/`.

A project that isn't here yet needs its repository. Import looks where it was on the other
computer, or where you point it (`--repo name=/path`, or the path field in the app): a checkout
already there is used; otherwise the bundle is restored there when the file has one, else the
remote is cloned there. A project that is here already keeps its repository where it is.

An export from a newer AgentBox than this one is refused: update AgentBox, then import it.

## Syncing with a paired AgentBox

Two AgentBoxes that are [paired](../internal/daemon/sharepeers.go) (Settings → Other AgentBoxes: one makes a
link, the other pastes it) can merge their data without a file. It happens only when you click
**Sync**, on the AgentBox that pasted the link, beside the one it paired with; **Sync with all**
does it with every AgentBox it pasted a link from, so each ends up with what all of them had.

The other AgentBox has to allow it first: there, in Settings → Other AgentBoxes, turn on **May sync with this
AgentBox** for the paired one. It is off until then, since a sync copies the data of the projects
that AgentBox reaches and adds its projects there.

1. AgentBox fetches what the other shares and works out what a sync would do. Nothing changes yet.
2. It lists the projects, each with a checkbox, and everything both sides have with different
   contents (a project's notes, its settings, a memory, a skill). For each of those you choose whose
   version to keep; that one replaces the other on every AgentBox in the sync.
3. It merges both ways and says what was added and replaced on each side.

A sync carries what an export does by default, without schedules (they would run on both
computers): settings, folder, icon, notes, skills, memory, chats, connectors, and each repository
by its remote's URL, which the other side clones with its own access. Secrets and logins never go.
The plan names the secrets both sides have for a project, without their values, which are never
sent or compared: each side keeps its own.
Projects are matched by name; two of one name with different remotes aren't merged. What is each
computer's own is left alone and is no conflict: the accounts a project uses there, and a chat both
sides wrote in. The AgentBox that allowed the sync takes new projects, but merges only into those
it shares. The code is `internal/daemon/sync.go`.
