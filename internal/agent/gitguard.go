package agent

import (
	"context"
	"os"
	"path/filepath"

	"agentbox/internal/state"
)

// An agent's machine mounts the project's .git read-write, since it commits,
// fetches and pushes there. Its config and hooks are mounted again on top,
// read-only: what they name is run by whoever runs git in the repository next,
// the user's own git and editor on the host included (AgentBox's daemon is
// guarded by internal/gitsafe either way). Agents need neither: their
// ~/.gitconfig has their identity, credential helper and hooks, and
// push.autoSetupRemote stands in for the upstream git push -u can't record.
const (
	gitConfigDevice = "gitconfig"
	gitHooksDevice  = "githooks"
)

type gitGuardDevice struct {
	name    string
	options []string
}

func gitGuardDevices(gitDir string) []gitGuardDevice {
	config, hooks := filepath.Join(gitDir, "config"), filepath.Join(gitDir, "hooks")
	// A repository made without hooks has no folder to mount over.
	_ = os.MkdirAll(hooks, 0o755)
	return []gitGuardDevice{
		{gitConfigDevice, []string{"source=" + config, "path=" + config, "readonly=true"}},
		{gitHooksDevice, []string{"source=" + hooks, "path=" + hooks, "readonly=true"}},
	}
}

// ensureGitGuard adds the read-only mounts to a machine made before them. It
// logs rather than fails: the agent works without them, as it always has.
func (m *Manager) ensureGitGuard(ctx context.Context, a state.Agent) {
	if !m.hasDevices() {
		return
	}
	devices, err := m.devices().Devices(ctx, a.Instance)
	if err != nil {
		return
	}
	if _, ok := devices["gitdir"]; !ok {
		return // a pool agent's, or one with no checkout of the project
	}
	_, hasConfig := devices[gitConfigDevice]
	_, hasHooks := devices[gitHooksDevice]
	if hasConfig && hasHooks {
		return
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return
	}
	for _, d := range gitGuardDevices(repo.GitDir) {
		if _, ok := devices[d.name]; ok {
			continue
		}
		if err := m.devices().AddDevice(ctx, a.Instance, d.name, "disk", d.options...); err != nil {
			m.logf("making %s's %s read-only: %v", a.Ref(), d.name, err)
		}
	}
}
