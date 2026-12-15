package agent

import (
	"os/exec"

	"agentbox/internal/leadsandbox"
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
