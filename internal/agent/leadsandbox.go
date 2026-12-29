package agent

import (
	"context"
	"os"
	"os/exec"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/leadsandbox"
	"agentbox/internal/shim"
	"agentbox/internal/state"
)

// LeadCommand makes cmd, something a lead controls (its chat, the commands
// its schedules run, a tool run in its HOME), run in the leads' sandbox when
// there is one (LeadSandbox): on an AgentBox server, the hub's process is
// the daemon's, and anything run from it could read the hub's secrets
// (package leadsandbox). Elsewhere cmd is returned as it is. Call it once
// cmd's environment and directory are set and before its stdio is.
func (m *Manager) LeadCommand(cmd *exec.Cmd) *exec.Cmd {
	if m.LeadSandbox != "" {
		leadsandbox.Wrap(cmd, m.Binary, m.LeadSandbox)
	}
	return cmd
}

// forChat marks a command the daemon runs for a's chat, for the daemon not to
// take what it asks for as the user's (internal/daemon/peer.go).
func forChat(a state.Agent) string { return api.ForChatEnv + "=" + a.Ref() }

// LeadShellCommand is LeadCommand for a shell command the lead wrote, such as
// a schedule's precheck, run as lead a's. In the leads' sandbox it gets the
// environment the lead's own shell has, set out here rather than the hub's:
// the lead's HOME, the daemon's PATH, the way to the daemon and the project's
// GitHub account (for gh). Elsewhere it runs in the daemon's, which is the
// user's own, marked as run for a chat.
func (m *Manager) LeadShellCommand(ctx context.Context, a state.Agent, cmd *exec.Cmd) (*exec.Cmd, error) {
	if m.LeadSandbox == "" {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = hostos.CrossWSL(append(cmd.Env, forChat(a)), api.ForChatEnv)
		return cmd, nil
	}
	if cmd.Env == nil {
		env, err := m.leadShellEnv(ctx, a)
		if err != nil {
			return nil, err
		}
		cmd.Env = env
	}
	return m.LeadCommand(cmd), nil
}

// leadShellEnv is the environment of a command run as lead a, without its AI
// tool's: what LeadChatCommand gives every lead.
func (m *Manager) leadShellEnv(ctx context.Context, a state.Agent) ([]string, error) {
	env := []string{
		"HOME=" + m.leadHome(a),
		"PATH=" + shim.WithoutShims(os.Getenv("PATH")),
		"LANG=C.UTF-8",
	}
	env = append(env, toolEnv()...)
	for _, name := range []string{hostos.Env, hostos.HomeEnv} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	env = append(env, "AGENTBOX_SOCKET="+m.Paths.Socket(), "AGENTBOX_NO_AUTOSTART=1", api.LeadEnv+"="+a.Ref())
	if m.PoolOnly != "" {
		env = append(env, "AGENTBOX_FRONT_END=host")
	}
	p := homeProject
	if !a.IsHome() {
		var err error
		if p, err = m.Store.Project(ctx, a.Project); err != nil {
			return nil, err
		}
	}
	if gh := m.leadGitHubToken(p); gh != "" {
		env = append(env, "GH_TOKEN="+gh, "GITHUB_TOKEN="+gh)
	}
	return env, nil
}
