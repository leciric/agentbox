package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"agentbox/internal/state"
)

// A quiet lead (state.SettingQuietLead, internal/chat/quiet.go) is told by its
// brief to write to the user with message_user, a tool `agentbox mcp` serves
// only with QuietEnv set. Both are read as the lead's AI tool starts, and both
// come from leadQuiet, so the lead is never told of a tool it doesn't have:
// whatever rewrites a running lead's HOME writes what that lead was started
// with, and ReadyLead writes what the next one is.

// QuietEnv, set to "1" in the lead's MCP server's environment, gives the lead
// message_user.
const QuietEnv = "AGENTBOX_QUIET_LEAD"

func quietEnv(quiet bool) map[string]string {
	if !quiet {
		return nil
	}
	return map[string]string{QuietEnv: "1"}
}

// leadQuiet is whether a lead's HOME is to be a quiet one's: never without
// the MCP server that has its tool.
func (m *Manager) leadQuiet(a state.Agent) bool {
	return m.LeadQuiet != nil && m.Binary != "" && m.LeadSocket(a) != "" && m.LeadQuiet(a)
}

// quietMark is a file in a lead's HOME while what is written there is, or may
// be, a quiet lead's.
const quietMark = ".agentbox-quiet-lead"

// markQuiet makes or removes quietMark: made before the HOME is written and
// removed after, so a write cut short leaves one that is written again.
func markQuiet(home string, quiet bool) error {
	path := filepath.Join(home, quietMark)
	if !quiet {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o600)
}

// ReadyLead makes a project's lead's brief and tools the ones its AI tool,
// about to launch, is to start with. Only the quiet setting changes under a
// running session, so with it off, and nothing left of it in the lead's HOME,
// that is already so.
func (m *Manager) ReadyLead(ctx context.Context, a state.Agent) error {
	unlock, err := lockLead(ctx, m.Paths.Worktree(a.Project, a.Name))
	if err != nil {
		return err
	}
	defer unlock()
	if !m.leadQuiet(a) {
		if _, err := os.Stat(filepath.Join(m.leadHome(a), quietMark)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	p, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	return m.configureLead(ctx, a, p, repo.Root, m.LeadSocket(a))
}
