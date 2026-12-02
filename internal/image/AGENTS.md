# The base image

Setup downloads it (`internal/image/published.go`), adding the Codex and OpenCode tools on top when they
are on, unless Android, dev caches or Incus are (`Components.NeedsLocalBuild`), from the
`image-<version>` prerelease on this repository's GitHub releases, split in parts under GitHub's 2 GiB
asset cap and joined and checked by Setup (`scripts/github-images.sh` publishes it, and keeps only the
newest image release; app releases, release-please and the update check never see it), and
`agentbox image build` makes it on the user's machine from Debian and
[`internal/image/provision.sh`](provision.sh) otherwise, or when the download fails.

- **What may be published**: only what the [Published image](../../.github/workflows/published-image.yml)
  workflow builds on `main`, the image with no components and without `unpublished`
  (`published.go`): Claude Code, its ACP adapter (it bundles Anthropic's Agent SDK) and Cursor's
  SDK, which we may not redistribute, and which each machine installs itself. Every other tool in
  `tools.txt` must be in `toolLicenses` with a license that allows it (`TestEveryToolIsPublishedOrNot`).
  Its Debian packages are GPL and others, so the exact package list and where their sources are
  (snapshot.debian.org) go next to it, as the GPL asks. **Never publish an image built any other
  way**, such as a user's own, which has Claude Code in it.
- **Agent tools** (Go, Node, pnpm, Claude Code, gh, Codex, OpenCode, the ACP adapters, the Playwright
  MCP server) are pinned in [`tools.txt`](tools.txt), one per line with the command
  that proves it works. **To move one on, change its line and nothing else**; don't bump
  `image.Version`. A daemon finding other tools on its base updates them in place in the background
  (`image.UpdateTools`, `internal/daemon/imagetools.go`), swapping the copy in only when every tool
  checks out (`image.UseBase`); on failure the base stays and Setup offers a rebuild.
  `internal/agent/chat.go` takes the ACP adapters' versions from the same file.
- **Anything in `provision.sh`** means bumping `image.Version` in
  [`image.go`](image.go), which makes Setup ask for a rebuild, as does turning an
  optional component on or off. The [Base image](../../.github/workflows/base-image.yml) workflow builds it
  on every PR that changes `internal/image/`.

Agents' temporary files, including `t.TempDir()`, go to a tmpfs on `/t` (`TMPDIR`), capped at 2 GiB as each
machine starts (`agent.CapTmp`, no rebuild): a unix socket's
path must stay under 107 bytes, and `/tmp` is where Incus mounts worktrees. `--dev-caches` fills the
Go, npm and Electron caches from this repository at build time. `sudo scripts/check-personalise.sh`
checks `personalise.sh` without Incus.
