package daemon

import (
	"context"
	"net/http"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// An agent's AI tool, switched from its chat's composer partway through: the
// same picker as a lead's (leadrunner.go), but the switch happens at once,
// between turns, with the new tool told the conversation so far
// (chat.Manager.SwitchTool), and only to a tool the agent's machine has.

// agentChatRunners answers GET /v1/agents/{project}/{agent}/chat/runners: the
// tools the agent's chat can switch to, whether its machine has each and
// AgentBox a login for it, and the accounts it may run each on.
func (s *Server) agentChatRunners(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	out, err := s.agentRunners(ctx, a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// poolToolsWait is how long the tool picker waits for a pool agent's machine
// to say which tools it has.
const poolToolsWait = 3 * time.Second

func (s *Server) agentRunners(ctx context.Context, a state.Agent) (api.LeadRunners, error) {
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return api.LeadRunners{}, err
	}
	m := s.manager(nil)
	out := api.LeadRunners{Tool: a.AI, ToolAccounts: map[string]string{}, ToolChosen: map[string]string{}}
	// A machine that isn't running can't say what it has: every tool is
	// offered on its logins, and the switch itself says to start it first.
	// Nor can a pool's that doesn't answer, which the picker doesn't wait for.
	mctx, cancel := ctx, context.CancelFunc(func() {})
	if onPool(a) {
		mctx, cancel = context.WithTimeout(ctx, poolToolsWait)
	}
	inMachine, _ := m.ToolsInMachine(mctx, a)
	cancel()
	claudeAccounts, err := s.leadAccountRows(ctx, p)
	if err != nil {
		return out, err
	}
	for _, tool := range agent.LeadTools {
		row := api.LeadRunner{Tool: tool, Name: agent.ChatAdapters[tool].Tool, Installed: inMachine != nil && inMachine[tool] == nil}
		logins, loginErr := m.SwitchLogins(ctx, a, tool, "")
		switch {
		case inMachine[tool] != nil:
			row.Missing, row.Reason = true, inMachine[tool].Error()
		case loginErr != nil:
			row.Reason = loginErr.Error()
		default:
			row.Ready = true
		}
		switch tool {
		case "claude":
			row.Accounts = claudeAccounts
			if loginErr == nil {
				out.Account = logins.Claude
			}
		case "codex", "cursor", "gemini", "copilot":
			if row.Accounts, err = s.leadToolRows(p, tool); err != nil {
				return out, err
			}
		}
		if loginErr == nil && tool != "claude" {
			out.ToolAccounts[tool] = map[string]string{"codex": logins.Codex, "cursor": logins.Cursor, "gemini": logins.Gemini, "copilot": logins.Copilot, "opencode": formatOpenCode(logins.OpenCode)}[tool]
		}
		out.Runners = append(out.Runners, row)
	}
	return out, nil
}

// setAgentChatRunner answers PUT /v1/agents/{project}/{agent}/chat/runner: it
// moves the agent's chat to another AI tool, or its tool to another account,
// now. A running turn, a tool the machine doesn't have and one AgentBox has
// no login for are refused, and leave the agent as it was.
func (s *Server) setAgentChatRunner(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var req api.LeadRunnerRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	tool, account := strings.TrimSpace(req.Tool), strings.TrimSpace(req.Account)
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	if tool == "" || tool == a.AI {
		// Only the account: the same session resumes on it (account.go).
		moved, _, err := s.switchAgentAccount(ctx, a, loginsFor(a.AI, account, nil))
		if err != nil {
			return err
		}
		session, err := s.chat.Session(moved)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, session)
	}
	m := s.manager(s.cfg.Log)
	from := a.AI
	session, err := s.chat.SwitchTool(a, tool, func() (state.Agent, error) {
		return m.SwitchTool(ctx, a, tool, account)
	})
	if err != nil {
		return err
	}
	s.logf("%s's chat switched from %s to %s", a.Ref(), agent.ChatAdapters[from].Tool, agent.ChatAdapters[tool].Tool)
	return writeJSON(w, http.StatusOK, session)
}
