package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// Switching an agent's AI tool partway through its chat: the machine gets the
// login the new tool reads and, for Claude Code, its token; the record says
// which tool and accounts it runs. The chat's half, ending the old session
// and telling the new one the conversation, is chat.Manager.SwitchTool's.
// A lead switches differently, from its composer (leadtools.go).

// optionalInMachine are the tools a machine has only when its base image had
// them.
var optionalInMachine = map[string]bool{"codex": true, "opencode": true, "gemini": true, "copilot": true}

// ToolsInMachine says, for each AI tool, why an agent's machine can't run
// it, nil when it can: Claude Code is in every base image and Cursor's SDK is
// installed by the chat when missing, but OpenCode is an optional component,
// there only when the image the machine was made from had it, and Codex is
// missing from machines made before every image had it.
// A machine that isn't running can't be asked: that is the error, and the map
// is nil.
func (m *Manager) ToolsInMachine(ctx context.Context, a state.Agent) (map[string]error, error) {
	if err := m.requireRunning(ctx, a); err != nil {
		return nil, err
	}
	out := map[string]error{}
	var found strings.Builder
	err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "for c in codex opencode gemini copilot; do command -v \"$c\" >/dev/null && echo \"$c\"; done; true", nil, &found, io.Discard)
	if err != nil {
		// It hasn't said, which isn't that it has none of them.
		return nil, fmt.Errorf("asking %s's machine which AI tools it has: %w", a.Ref(), err)
	}
	have := strings.Fields(found.String())
	for tool, adapter := range ChatAdapters {
		out[tool] = nil
		if optionalInMachine[tool] && !slices.Contains(have, strings.Fields(Tools[tool].Command)[0]) {
			out[tool] = fmt.Errorf("%s's machine has no %s: it was made from a base image without it. Turn %s on under Settings, then make a new agent to run it",
				a.Ref(), adapter.Tool, adapter.Tool)
		}
	}
	return out, nil
}

// SwitchLogins resolves the accounts an agent would run tool on: account
// when one is named (which the project must allow), else the one it already
// holds for that tool, else the project's. It checks only the stored
// logins, not the machine.
func (m *Manager) SwitchLogins(ctx context.Context, a state.Agent, tool, account string) (Logins, error) {
	p, err := m.Store.Project(ctx, a.Project)
	if err != nil {
		return Logins{}, err
	}
	want := Logins{}
	switch tool {
	case "claude":
		want.Claude = cmpOr(account, a.ClaudeAccount)
	case "codex":
		want.Codex = cmpOr(account, a.CodexAccount)
	case "cursor":
		want.Cursor = cmpOr(account, a.CursorAccount)
	case "gemini":
		want.Gemini = cmpOr(account, a.GeminiAccount)
	case "copilot":
		want.Copilot = cmpOr(account, a.CopilotAccount)
	case "opencode":
		if account != "" {
			return Logins{}, errors.New("OpenCode runs on the project's accounts, one per provider: there is no account to choose")
		}
		want.OpenCode = a.OpenCodeAccounts
	}
	logins, err := m.CheckLogin(tool, p, want)
	if err != nil && account == "" {
		// The account it held may have gone since: the project's instead.
		return m.CheckLogin(tool, p, Logins{})
	}
	return logins, err
}

// SwitchTool moves an agent to tool, on account ("" for the one it holds
// for that tool, else the project's): it refuses a lead, an agent used from
// its terminal, a tool its machine doesn't have and one AgentBox has no login
// for; then writes the new tool's login into the running machine and records
// the tool and accounts. The caller holds the chat idle meanwhile.
func (m *Manager) SwitchTool(ctx context.Context, a state.Agent, tool, account string) (state.Agent, error) {
	if a.IsLead() {
		return a, errors.New("a project's chat switches its AI tool from its composer")
	}
	if a.Interface == state.InterfaceCLI {
		return a, fmt.Errorf("%s is used from its terminal: switch it to the chat first", a.Ref())
	}
	if err := RefuseUntrusted(a, "another AI tool's login beside its own"); err != nil {
		return a, err
	}
	if _, ok := ChatAdapters[tool]; !ok {
		return a, fmt.Errorf("unknown AI tool %q: use claude, codex, opencode, cursor, gemini or copilot", tool)
	}
	inMachine, err := m.ToolsInMachine(ctx, a)
	if err != nil {
		return a, err
	}
	if err := inMachine[tool]; err != nil {
		return a, err
	}
	logins, err := m.SwitchLogins(ctx, a, tool, account)
	if err != nil {
		return a, err
	}
	moved := a
	moved.AI = tool
	switch tool {
	case "claude":
		moved.ClaudeAccount = logins.Claude
	case "codex":
		moved.CodexAccount = logins.Codex
	case "cursor":
		moved.CursorAccount = logins.Cursor
	case "gemini":
		moved.GeminiAccount = logins.Gemini
	case "copilot":
		moved.CopilotAccount = logins.Copilot
	case "opencode":
		moved.OpenCodeAccounts = logins.OpenCode
	}
	// The env file carries Claude Code's token only for an agent that runs
	// it, so it is written again either way: on to Claude Code, or off it.
	if err := m.writeAgentEnv(ctx, moved); err != nil {
		return a, err
	}
	if slices.Contains(credentials.AccountTools, tool) {
		var p state.Project
		if p, err = m.Store.Project(ctx, a.Project); err != nil {
			return a, err
		}
		auth, err := m.toolLoginFile(p, moved, tool)
		if err != nil {
			return a, err
		}
		if auth != nil {
			if err := m.Runtime.WriteFile(ctx, a.Instance, "/home/"+m.User.Name+"/"+toolAuthFile(tool), auth, m.User.UID, m.User.GID, 0o600); err != nil {
				return a, fmt.Errorf("writing the %s login into %s: %w", ChatAdapters[tool].Tool, a.Ref(), err)
			}
		}
	}
	if err := m.Store.SetAgentToolAccounts(ctx, a.Project, a.Name, moved.CodexAccount, moved.OpenCodeAccounts, moved.CursorAccount, moved.GeminiAccount, moved.CopilotAccount); err != nil {
		return a, err
	}
	if err := m.Store.SetAgentClaudeAccount(ctx, a.Project, a.Name, moved.ClaudeAccount); err != nil {
		return a, err
	}
	if err := m.Store.SetAgentAI(ctx, a.Project, a.Name, tool); err != nil {
		return a, err
	}
	return moved, nil
}
