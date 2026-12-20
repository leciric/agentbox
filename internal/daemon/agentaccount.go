package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Moving a running agent to another account of its AI tool, as a lead's
// composer moves the lead (leadrunner.go): from the agent's own composer, or
// the lead's switch_agent_account, typically when the account it was on hit
// its usage limit. The tool stays; the login is swapped in its machine
// (agent.Manager.SetAccount) and its chat restarts on it, resuming the same
// session where the adapter can (chat.Manager.AccountChanged).

// switchAgentAccount moves a to the account want names for its tool. It is
// refused while a turn runs: the tool reads its login only as it starts, and
// Codex rewrites its own login file as it refreshes its token, so swapping
// the file under a working turn could have the old account written back.
// What the chat did is returned as its notice says it, "" when no chat was
// running to restart.
func (s *Server) switchAgentAccount(ctx context.Context, a state.Agent, want agent.Logins) (state.Agent, string, error) {
	if s.chat.Busy(a) {
		return a, "", fmt.Errorf("%s is in the middle of a turn: switch its account once the turn ends, or once it stops on its usage limit", a.Name)
	}
	moved, err := s.manager(s.cfg.Log).SetAccount(ctx, a, want)
	if err != nil {
		return a, "", err
	}
	note := s.accountChanged(moved)
	s.logf("Moved %s to the %s account %s", a.Ref(), agent.ChatAdapters[a.AI].Tool, accountOf(moved))
	s.events.publish(api.EventAgent, api.AgentChange{Ref: a.Ref()})
	return moved, note, nil
}

// accountChanged tells the chat that a, an agent or a lead, now runs on the
// account its row names (chat.Manager.AccountChanged), and takes the old
// account's usage-limit pause off it once the chat has dropped that limit:
// the limit was the old account's, and a "limited" left on the agent would
// say it still waits on it. It returns the chat's notice.
func (s *Server) accountChanged(a state.Agent) string {
	// outcomeOf, not the map: a daemon that has just started has the pause
	// only in the events until something reads them.
	wasLimited := s.outcomeOf(context.Background(), a.Project, a.Ref()).kind == api.AgentOutcomeLimited
	note := s.chat.AccountChanged(a)
	if !wasLimited {
		return note
	}
	if session, err := s.chat.Session(a); err == nil && !session.Limited {
		s.setOutcome(a, "", "")
	}
	return note
}

// accountOf is the account an agent's tool runs on, as the lead and the log
// say it.
func accountOf(a state.Agent) string {
	switch a.AI {
	case "claude":
		return cmpOr(a.ClaudeAccount, "(the machine's default)")
	case "codex":
		return a.CodexAccount
	case "cursor":
		return a.CursorAccount
	case "gemini":
		return a.GeminiAccount
	case "copilot":
		return a.CopilotAccount
	case "opencode":
		return formatOpenCode(a.OpenCodeAccounts)
	}
	return ""
}

// loginsFor names account for tool, as agent.Logins has it.
func loginsFor(tool, account string, openCode map[string]string) agent.Logins {
	switch tool {
	case "claude":
		return agent.Logins{Claude: account}
	case "codex":
		return agent.Logins{Codex: account}
	case "cursor", "gemini", "copilot":
		return agent.LoginsFor(tool, account)
	}
	return agent.Logins{OpenCode: state.AccountMap(openCode)}
}

// leadSwitchAccount answers the lead's POST /v1/project/agents/{agent}/account
// (switch_agent_account).
func (s *Server) leadSwitchAccount(w http.ResponseWriter, r *http.Request) error {
	var req api.AgentAccountRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	account := strings.TrimSpace(req.Account)
	if a.AI == "opencode" && account != "" {
		return errors.New("OpenCode has an account per provider: pass opencode_accounts, like {\"anthropic\": \"work\"}")
	}
	if a.AI != "opencode" && len(req.OpenCodeAccounts) > 0 {
		return fmt.Errorf("%s runs %s: pass account, not opencode_accounts", a.Name, agent.ChatAdapters[a.AI].Tool)
	}
	moved, note, err := s.switchAgentAccount(r.Context(), a, loginsFor(a.AI, account, req.OpenCodeAccounts))
	if err != nil {
		return err
	}
	out := api.AgentAccountSwitch{Agent: a.Name, Tool: agent.ChatAdapters[a.AI].Tool, Account: accountOf(moved), Note: note}
	if session, err := s.chat.Session(moved); err == nil {
		out.Resumes = !session.NoResume
	}
	return writeJSON(w, http.StatusOK, out)
}
