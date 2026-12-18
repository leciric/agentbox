package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"agentbox/internal/cursor"
)

// The daemon does three Cursor jobs on the host rather than in an agent:
// listing the models the sign-in can run (for Settings and the lead, before
// any Cursor chat has started), checking an API key someone typed in, and
// Cursor's browser sign-in. All three are the adapter script's own commands,
// so they need what it needs: Node and @cursor/sdk, installed the first time
// into AgentBox's tools directory beside the lead's Claude Code adapter
// (hosttools.go), never on the user's PATH.

func (m *Manager) cursorHome() string { return filepath.Join(m.toolsHome(), "cursor") }

// CursorHelper returns the script's host commands, installing Node and the
// pinned SDK first when this machine doesn't have them. status reports what
// it installs.
func (m *Manager) CursorHelper(ctx context.Context, status func(string)) (cursor.Helper, error) {
	ctx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
	defer cancel()
	nodeBin, err := m.ensureNode(ctx, status)
	if err != nil {
		return cursor.Helper{}, err
	}
	home := m.cursorHome()
	prefix := npmPrefix{root: home}
	broken := prefix.problem()
	if m.cursorSDKVersion() != cursor.SDKVersion() || broken != nil {
		if broken != nil {
			m.logf("Cursor's SDK's install is broken, installing it again: %v", broken)
		}
		status("Installing Cursor's SDK, once for this machine")
		if err := os.MkdirAll(home, 0o700); err != nil {
			return cursor.Helper{}, err
		}
		err := prefix.install(ctx, npmInstall{
			NPM: filepath.Join(nodeBin, "npm"), Env: m.npmEnv(nodeBin), Pkg: "@cursor/sdk@" + cursor.SDKVersion(), What: "@cursor/sdk", Fresh: broken != nil,
			Check: func(nodeModules string) error {
				return manifestProblem(filepath.Join(nodeModules, "@cursor", "sdk"))
			},
		})
		if err != nil {
			return cursor.Helper{}, err
		}
		if got := m.cursorSDKVersion(); got != cursor.SDKVersion() {
			return cursor.Helper{}, fmt.Errorf("installing @cursor/sdk: it reported success but %s has %q", home, got)
		}
	}
	// Written every time, so the script always matches this binary.
	script := filepath.Join(home, cursor.ScriptName)
	if err := os.WriteFile(script, cursor.Script, 0o600); err != nil {
		return cursor.Helper{}, err
	}
	return cursor.Helper{Node: filepath.Join(nodeBin, "node"), Script: script, SDK: home}, nil
}

// cursorSDKVersion is the version of the SDK in AgentBox's tools directory,
// or "" when there is none.
func (m *Manager) cursorSDKVersion() string {
	raw, err := os.ReadFile(filepath.Join(m.cursorHome(), "node_modules", "@cursor", "sdk", "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	return manifest.Version
}
