# The base image

Setup downloads it (`internal/image/published.go`), adding the OpenCode tools on top when it
is on, unless Android, dev caches or Incus are (`Components.NeedsLocalBuild`), from the
`image-<version>` prerelease on this repository's GitHub releases, compressed with zstd and split in
128 MiB parts that Setup downloads at once, resumes, joins and checks (`internal/image/download.go`;
`scripts/github-images.sh` publishes it, and keeps only the newest image release and the newest of the
version before; app releases, release-please and the update check never see it), and
`agentbox image build` makes it on the user's machine from Debian and
[`internal/image/provision.sh`](provision.sh) otherwise, or when the download fails.

- **Delta updates** (`delta.go`): CI publishes next to the image a delta from the newest image of the
  version before (`scripts/github-image-delta.sh`, `agentbox image make-delta`): the new tarball with
  every regular file the old one also has named by its SHA256 instead, zstd-compressed, and left out
  when it isn't under 75% of the image. A machine keeps the `.tar.zst` it last made its base from as
  `published-<arch>.tar.zst` in the download directory (about 1 GB), rebuilds the new tarball from it
  and the delta, checks it against `delta.tarSha256`, and imports that; anything wrong means the whole
  image. Only machines whose kept image is of `delta.from`'s version try.

- **On a first Windows install** `agentbox wsl init` downloads the parts to
  `%LOCALAPPDATA%\AgentBox\images` while it makes the distro (`image.Prefetch`, `internal/hostwsl/prefetch.go`),
  and stops when the daemon starts, which is told the folder (`AGENTBOX_IMAGE_PREFETCH_DIR`, through `/mnt/c`):
  its download copies in what's there, checks it like its own kept parts, fetches the rest and deletes
  the Windows copy (`adopt`).
- **Before it downloads or builds**, `EnsureHost` (`internal/hostincus`, which `agentbox host setup` and
  the doctor's `incus-root`/`incus-bridge`/`incus-nic` fixes run too) checks what host setup makes in
  Incus (a storage pool, `incusbr0`, the default profile's root disk and eth0) and makes again what's
  missing; on WSL with mirrored networking `incusbr0`'s dnsmasq serves DHCP only (`port=0`), handing
  out Windows' own DNS servers (read through interop) before public ones, never WSL's DNS tunnel,
  which containers can't reach there (`bridgecheck.DHCPOnlyRaw`, `bridgecheck.WindowsDNS`). What it can't make fails the build at once
  with a `HostError`. A failure Incus has for every instance (no root disk) doesn't send the
  published image to a local build, and the checked download (or the `.tar` unpacked from it
  without zstd) stays for the next build to reuse. The daemon backs off retrying a failed build for
  what needs the image (`imageRetryRefusal`).
- **What may be published**: only what the [Published image](../../.github/workflows/published-image.yml)
  workflow builds on `main`, the image with no components and without `unpublished`
  (`published.go`): Claude Code, its ACP adapter (it bundles Anthropic's Agent SDK) and Cursor's
  SDK, which we may not redistribute, and which each machine installs itself. Every other tool in
  `tools.txt` must be in `toolLicenses` with a license that allows it (`TestEveryToolIsPublishedOrNot`):
  Codex, its ACP adapter and Gemini CLI are, so they are in every image, published one included.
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
- **Codex was a component** (`Components.Codex`, `--codex`, `state.SettingImageCodex`) and is in every
  image now: the field, flag and setting are still read but change nothing, so an older setting or a
  saved project base never asks for a rebuild or a local build. A base built before gets Codex from
  its tools update in place; until then `Installed.HasCodex` refuses `--ai codex` with `CodexComing`.
- **OpenCode 2 is the exception**: it is not in `tools.txt` nor in the image. Each agent installs its
  npm platform package at its first OpenCode 2 start (`ensureOpenCode2InAgent`,
  `internal/agent/toolaccounts.go`), pinned by `image.OpenCode2Version` and linked as `opencode2`
  (needs the network then); the host's lead installs it the first time it needs it. An installation
  chooses with `state.SettingOpenCodeVersion`; OpenCode 1 is the default.
- **Anything in `provision.sh`** means bumping `image.Version` in
  [`image.go`](image.go), which makes Setup ask for a rebuild, as does turning an
  optional component on or off. The [Base image](../../.github/workflows/base-image.yml) workflow builds it
  on every PR that changes `internal/image/`.

Agents' temporary files, including `t.TempDir()`, go to a tmpfs on `/t` (`TMPDIR`), capped at 2 GiB as each
machine starts (`agent.CapTmp`, no rebuild): a unix socket's
path must stay under 107 bytes, and `/tmp` is where Incus mounts worktrees. `--dev-caches` fills the
Go, npm and Electron caches from this repository at build time. `sudo scripts/check-personalise.sh`
checks `personalise.sh` without Incus.
