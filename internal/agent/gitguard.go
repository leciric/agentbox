package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// An agent's machine mounts the project's .git at the same path as on the
// host, so its worktree's .git pointer resolves. Whatever it could write at
// the top of that folder, the user's own git and editor on the host would
// read: config and hooks name commands, and a commondir file sends git to
// another folder's config altogether. So .git is mounted read-only and only
// what commits, fetches and pushes write is mounted again on top, read-write:
//
//   - objects, refs and logs, shared by every worktree;
//   - this agent's own folder under worktrees/ (its HEAD, index, FETCH_HEAD,
//     rebase state);
//   - packed-refs' folder (gitrepo.SharePackedRefs), which deleting a ref
//     rewrites;
//   - lfs, and rr-cache when the user has one.
//
// What agents lose: writing .git/config (git config, branch -m, the upstream
// push -u records: push.autoSetupRemote stands in for that), git worktree
// add, and gc (gc.auto is off in their ~/.gitconfig). AgentBox's daemon is
// guarded on its own side by internal/gitsafe.
const (
	gitDirDevice = "gitdir"
	// gitRWDevice prefixes the read-write mounts inside .git.
	gitRWDevice = "gitrw-"
	// The read-only config and hooks of the layout before this one.
	gitConfigDevice = "gitconfig"
	gitHooksDevice  = "githooks"
)

type gitGuardDevice struct {
	name    string
	options []string
}

// gitDirDevices are the devices that mount repo's .git into the machine of
// the agent whose worktree is worktree, parent first. An untrusted agent's
// (untrusted.go) are all read-only but its own folder: refs and objects are the
// project's and every other agent's too, so whatever a stranger's code wrote
// there, the next agent made would start from, with the project's secrets.
func gitDirDevices(repo gitrepo.Repo, worktree string, untrusted bool) ([]gitGuardDevice, error) {
	gitDir := repo.GitDir
	admin, err := repo.WorktreeAdminDir(worktree)
	if err != nil {
		return nil, err
	}
	packed, err := repo.SharePackedRefs()
	if err != nil {
		return nil, err
	}
	disk := func(name, path string, readonly bool) gitGuardDevice {
		opts := []string{"source=" + path, "path=" + path}
		if readonly {
			opts = append(opts, "readonly=true")
		}
		return gitGuardDevice{name, opts}
	}
	devices := []gitGuardDevice{disk(gitDirDevice, gitDir, true)}
	if untrusted {
		return append(devices, disk(gitRWDevice+"packed", packed, true), disk(gitRWDevice+"worktree", admin, false)), nil
	}
	for _, sub := range []string{"objects", "refs", "logs", "lfs", "rr-cache"} {
		path := filepath.Join(gitDir, sub)
		if sub == "rr-cache" {
			// Its presence turns rerere on: never make one.
			if _, err := os.Stat(path); err != nil {
				continue
			}
		} else if err := os.MkdirAll(path, 0o755); err != nil {
			return nil, err
		}
		devices = append(devices, disk(gitRWDevice+sub, path, false))
	}
	devices = append(devices,
		disk(gitRWDevice+"packed", packed, false),
		disk(gitRWDevice+"worktree", admin, false))
	return devices, nil
}

// isGitDevice reports whether a machine's device is one of the .git mounts,
// of this layout or an earlier one.
func isGitDevice(name string) bool {
	return name == gitDirDevice || name == gitConfigDevice || name == gitHooksDevice || strings.HasPrefix(name, gitRWDevice)
}

// guardGitDir moves a stopped machine made before .git was read-only to this
// layout, before it boots. It logs rather than fails: the agent works
// without it, as it always has.
func (m *Manager) guardGitDir(ctx context.Context, a state.Agent) {
	if !m.hasDevices() {
		return
	}
	devices, err := m.devices().Devices(ctx, a.Instance)
	if err != nil {
		return
	}
	gitdir, ok := devices[gitDirDevice]
	if !ok || gitdir["readonly"] == "true" {
		return // a pool agent's, one with no checkout, or guarded already
	}
	if err := m.mountGitDir(ctx, a, devices); err != nil {
		m.logf("making %s's .git read-only: %v", a.Ref(), err)
	}
}

func (m *Manager) mountGitDir(ctx context.Context, a state.Agent, devices map[string]map[string]string) error {
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	want, err := gitDirDevices(repo, a.Worktree, a.Untrusted != nil)
	if err != nil {
		return err
	}
	for name := range devices {
		if isGitDevice(name) {
			if err := m.devices().RemoveDevice(ctx, a.Instance, name); err != nil {
				return err
			}
		}
	}
	for _, d := range want {
		if err := m.devices().AddDevice(ctx, a.Instance, d.name, "disk", d.options...); err != nil {
			return fmt.Errorf("%s: %w", d.name, err)
		}
	}
	return nil
}

// ensureGitGuard, for a machine made before .git was read-only that is
// running, mounts its config and hooks read-only over the read-write .git
// until its next boot (guardGitDir) makes the whole of it so.
func (m *Manager) ensureGitGuard(ctx context.Context, a state.Agent) {
	if !m.hasDevices() {
		return
	}
	devices, err := m.devices().Devices(ctx, a.Instance)
	if err != nil {
		return
	}
	gitdir, ok := devices[gitDirDevice]
	if !ok || gitdir["readonly"] == "true" {
		return
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return
	}
	hooks := filepath.Join(repo.GitDir, "hooks")
	_ = os.MkdirAll(hooks, 0o755)
	for name, path := range map[string]string{gitConfigDevice: filepath.Join(repo.GitDir, "config"), gitHooksDevice: hooks} {
		if _, ok := devices[name]; ok {
			continue
		}
		if err := m.devices().AddDevice(ctx, a.Instance, name, "disk", "source="+path, "path="+path, "readonly=true"); err != nil {
			m.logf("making %s's %s read-only: %v", a.Ref(), name, err)
		}
	}
}
