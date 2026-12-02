# CI and releasing

How CI decides what to run, and how a release is made.

## CI

[CI](workflows/ci.yml) is billed by the minute (the repository is private; macOS 10x,
Windows 2x), so a run runs only what its files can break. A first job checks the PR title as a
conventional commit (`feat|fix|refactor|docs|chore|test|perf|ci`) and works out, with
[`scripts/ci-changes.sh`](../scripts/ci-changes.sh), what the change touches; the other jobs skip.
Go is anything but `desktop/`, `mobile/`, `docs/`, `promo/`, `packaging/`, `scripts/`, `.github/` and
root prose and every `AGENTS.md`/`CLAUDE.md`, plus `desktop/src/shared/api.ts`, `scripts/check-coverage.sh` and
`.github/coverage-floor.txt`: a file Go embeds or a test reads belongs under a package (or in that
list). The desktop app is `desktop/` and `vnc.js`; the phone app is `mobile/` and the desktop's
`shared/api.ts` and `shared/i18n/`. A change to `ci.yml` or `ci-changes.sh` runs everything, macOS
and Windows included. A new push cancels the run it supersedes.

- **Go tests and coverage**: `scripts/check-coverage.sh`, the one `go test ./...`, with a floor in
  [`.github/coverage-floor.txt`](coverage-floor.txt), bumped as coverage rises, never
  lowered. It includes `TestTypeScriptTypesAreUpToDate`. Packages a change doesn't reach come from
  the test cache, coverage included: CI sets each file's mtime from its git object id, since a
  test that opens a file is cached by that file's mtime and size.
- **Go vet, lint, tidy**: `go mod tidy` with no diff, `go vet ./...` (and with `-tags integration`:
  Incus tests are only vetted, D49), `golangci-lint` (`.golangci.yml`), every package vetted for
  darwin, and builds for darwin/arm64, linux/arm64 and Windows.
- **Desktop**: `npm --prefix desktop` `lint` (oxlint, [`desktop/.oxlintrc.json`](../desktop/.oxlintrc.json),
  used because typescript-eslint doesn't support TypeScript 7; only `react-hooks`' two rules from its
  React plugin), `typecheck`, `test` (Node's test runner, with coverage), `build`, and the committed
  `vnc.js` matching its build.
- **macOS** (cgo, signed, the vz driver) and **Windows** (the WSL front end): on pushes to `main`,
  and on a PR labelled `ci:full` (adding the label runs just these two, whatever changed), when the
  change reaches what they test: `go.mod`/`go.sum`, `mise.toml`, `cmd/`, a package their tests
  import (`go list -deps -test` of `internal/hostvm/...`, `internal/paths` and `internal/api` for
  darwin; `internal/hostos` and `internal/hostwsl/...` for Windows), a file only that OS builds,
  and for macOS `scripts/mac-sign.sh` and the entitlements.
- **govulncheck**: weekly, on `main`, and on PRs that change `go.mod`/`go.sum`.

Go caches are saved by `main`'s runs only and restored by PRs, so a PR's tests skip packages it
doesn't reach. [Base image](workflows/base-image.yml) runs on PRs that change
`internal/image/` (its tests aside), or by hand.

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
