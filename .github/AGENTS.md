# CI and releasing

How CI decides what to run, and how a release is made.

## CI

[CI](workflows/ci.yml) is billed by the minute (the repository is private; Windows 2x), so a run runs only what its files can break. A first job checks the PR title as a
conventional commit (`feat|fix|refactor|docs|chore|test|perf|ci`) and works out, with
[`scripts/ci-changes.sh`](../scripts/ci-changes.sh), what the change touches; the other jobs skip.
Go is anything but `desktop/`, `mobile/`, `docs/`, `promo/`, `packaging/`, `scripts/`, `.github/` and
root prose and every `AGENTS.md`/`CLAUDE.md`, and `native/`, which no job builds, plus
`desktop/src/shared/api.ts`: a file Go embeds or a test reads belongs under a package (or in that
list). The desktop app is `desktop/` and `vnc.js`; the phone app is `mobile/` and the desktop's
`shared/api.ts` and `shared/i18n/`. A change to `ci.yml`, `ci-changes.sh` or `ci-go-cache.sh` runs everything,
Windows included. A new push cancels the run it supersedes.

- **Go vet, lint, tidy**: `go mod tidy` with no diff, `go vet ./...` (and with `-tags integration`:
  Incus tests are only vetted, D49), `golangci-lint` (`.golangci.yml`), every package vetted for
  darwin, and builds for darwin/arm64, linux/arm64 and Windows.
- **Desktop**: `npm --prefix desktop` `lint` (oxlint, [`desktop/.oxlintrc.json`](../desktop/.oxlintrc.json),
  used because typescript-eslint doesn't support TypeScript 7; only `react-hooks`' two rules from its
  React plugin), `typecheck`, `test` (Node's test runner, with coverage), `build`, and the committed
  `vnc.js` matching its build.
- **Windows** (the WSL front end): on pushes to `main`, and on a PR labelled `ci:full` (adding the
  label runs just it, whatever changed), when the change reaches what it tests: `go.mod`/`go.sum`,
  `mise.toml`, `cmd/`, a package its tests import (`go list -deps -test` of `internal/hostos` and
  `internal/hostwsl/...`), a file only Windows builds, and `install.ps1`.
- **Go on macOS** (cgo for both arches, signed, the unit tests of `internal/hostvm/...`,
  `internal/paths`, `internal/api` and `internal/iossim`, the signed vz test) isn't CI's: at 10x it cost
  more than all of CI's other jobs together. It runs in every nightly ([nightly.yml](workflows/nightly.yml))
  and release ([release.yml](workflows/release.yml)), and their Publish waits for it. It and both Mac app
  jobs run on `macos-15-intel`, since GitHub is short of Apple silicon runners: they build and sign arm64
  but can only run amd64. A change to the
  Mac front end is checked for darwin by the cross builds only, until the next nightly.
- **govulncheck**: weekly, on `main`, and on PRs that change `go.mod`/`go.sum`.

Go vet, lint, tidy and the cross builds (Go builds for a Mac, its VM, and Windows) run as two jobs side by side.
Go caches are saved by `main`'s runs only, trimmed to what that run used (`scripts/ci-go-cache.sh`; untrimmed, go-check's
reached 5.5 GB and took two minutes to restore), and restored by PRs. Go on macOS sets files' mtimes from their git
object ids, so unchanged packages' test results come from the cache. [Base image](workflows/base-image.yml) runs on PRs that change
`internal/image/` (its tests aside), or by hand. [Pool images](workflows/pool-images.yml) builds the hub and runner
images and the chart on PRs that change `packaging/runner/`, `packaging/hub/`, `packaging/helm/` or `tools.txt`; the
hub's AgentBox server image (`--target server`, tag `<version>-server`) only when `packaging/hub/`, `tools.txt` or
the workflow changed. A release builds and pushes all three; a Release run that published nothing (any push but release-please's merge)
skips it without a runner, and Release itself skips its resolve job then.

## Releasing

Releasing is merging release-please's PR (D95, `.github/workflows/release.yml`, configured in
`.github/release-please-config.json` and `.release-please-manifest.json`). It keeps one open release
PR that bumps `version` in `desktop/package.json` and `desktop/package-lock.json` and rewrites
`CHANGELOG.md`, minor if any `feat:` landed, patch otherwise.

1. Land the changes on `main`, each PR titled for a user.
2. Find the release PR (`gh pr list --search "head:release-please--branches--main"`) and fix any
   `CHANGELOG.md` line that reads like a commit message.
3. CI doesn't run on it (a bot's push can't trigger workflows): close and reopen it to get a run.
4. Merge it. The release workflow tags the merge, opens a draft release, and builds the AppImage,
   `.deb`, `.pacman`, the Windows setup and portable `.exe`, the CLI for linux/darwin × amd64/arm64,
   and the signed Mac `.dmg`/`.zip` when Apple's signing secrets are set (skipped otherwise). Only
   when every build succeeds does it upload, write `SHA256SUMS` and publish (D49, D92, D94, D95).

Every build goes through `scripts/release-build.sh`: nothing uncommitted, and a version matching the
tag. A failed build leaves the release a draft; rerunning the workflow picks up where it stopped.

Model release notes on [v0.1.0](https://github.com/leciric/agentbox/releases/tag/v0.1.0). The
history here starts from one commit; never link to leciric/agentbox-private, the old history.
