package chat

import (
	"fmt"
	"strings"

	"agentbox/internal/state"
)

// Following a Claude Code account change. The adapter reads its token once,
// when it starts: a lead's from its row (agent.LeadChatCommand), an agent's
// from the environment file its machine logs in with. So an agent or lead
// moved to another account — the project's account changed, its agents moved
// with it, or one agent set by hand — kept running on the old token until
// something happened to restart it, and a chat whose old account was at its
// usage limit stayed stuck there.
//
// AccountChanged restarts the adapter on the new account, resuming the
// session, the way a changed context window (window.go) or changed tools
// (tools.go) do: now when the chat is idle, before its next turn otherwise,
// and at once when a turn is waiting out the old account's usage limit, since
// the new account has no reason to wait.

// runsOn is the account an agent's tool signs in with: its Claude Code,
// Codex, Cursor, Gemini CLI or Copilot account, or its OpenCode accounts, one per provider.
func runsOn(a state.Agent) string {
	switch a.AI {
	case "claude":
		return a.ClaudeAccount
	case "codex":
		return a.CodexAccount
	case "cursor":
		return a.CursorAccount
	case "gemini":
		return a.GeminiAccount
	case "copilot":
		return a.CopilotAccount
	case "opencode":
		return a.OpenCodeAccounts.String()
	}
	return ""
}

// AccountChanged is told that an agent, or a project's lead, now runs on the
// account a names for its tool (runsOn). Call it once the change is stored,
// and for an agent once its machine's environment has the new token
// (agent.SetClaudeAccount); a lead's other tools read their login from its
// HOME as they start (agent.writeLeadLogin). A chat already on that account,
// or with no adapter running, has nothing to do: the next adapter reads it as
// it starts. It returns the notice it put in the chat, "" when there was
// nothing to do.
func (m *Manager) AccountChanged(a state.Agent) string {
	c := m.existing(a.Ref())
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return ""
	}
	if c.agent.AI != a.AI {
		// Switching tools restarts it anyway (runner.go).
		return ""
	}
	c.agent.ClaudeAccount = a.ClaudeAccount
	c.agent.CodexAccount, c.agent.OpenCodeAccounts, c.agent.CursorAccount, c.agent.GeminiAccount, c.agent.CopilotAccount = a.CodexAccount, a.OpenCodeAccounts, a.CursorAccount, a.GeminiAccount, a.CopilotAccount
	ad := c.adapter
	asleepElsewhere := ad == nil && c.asleep && c.sleptOn != runsOn(a)
	if (ad == nil && !asleepElsewhere) || (ad != nil && ad.login == runsOn(a)) {
		c.accountRestart = false
		return ""
	}
	account := runsOn(a)
	if a.AI == "opencode" {
		account = strings.ReplaceAll(account, "=", ": ")
	}
	what := fmt.Sprintf("the %s account %q", ToolNames[a.AI], account)
	if a.AI == "opencode" {
		what = fmt.Sprintf("the OpenCode accounts %s", strings.ReplaceAll(account, ",", ", "))
	}
	if asleepElsewhere {
		// Its tool sleeps (idle.go): the turn that wakes it starts on the
		// new account, so it says what an idle chat that restarted would.
		c.sleptOn = runsOn(a)
		c.accountRestart = false
		waiting := c.resumeTimer != nil
		c.clearLimit() // the old account's, like a running chat's below
		it := c.add("notice", c.lastTurn())
		it.Text = fmt.Sprintf(
			"This chat moved to %s: %s restarts on it and resumes this conversation.",
			what, ToolNames[c.agent.AI])
		if waiting {
			c.resumeNow()
		}
		c.flush(true)
		return it.Text
	}
	if !ad.resumable && ad.ready {
		// Restarting would lose the session: the next one starts on it.
		text := fmt.Sprintf(
			"This chat moved to %s. %s keeps the one it started with until the chat starts again, as its adapter can't resume a session.",
			what, ToolNames[c.agent.AI])
		if !c.accountRestart {
			c.accountRestart = true
			c.add("notice", c.lastTurn()).Text = text
			c.flush(true)
		}
		return text
	}
	c.accountRestart = true
	tool := ToolNames[c.agent.AI]
	// The usage limit, its reset time and the tries spent waiting on it were
	// the old account's: the new one starts with none of them. A turn running
	// now keeps its own until it ends (and a limit it hits on the old account
	// is carried on at once: planResume).
	waiting := c.turn == nil && c.resumeTimer != nil
	if c.turn == nil {
		c.clearLimit()
	} else {
		c.resumeTry = 0
	}
	it := c.add("notice", c.lastTurn())
	switch {
	case waiting:
		// A turn waiting out the old account's usage limit carries on now,
		// on the new one: the turn restarts the adapter as it begins.
		it.Text = fmt.Sprintf(
			"This chat moved to %s: %s restarts on it, resumes this conversation and carries on without waiting for the old account's limit.",
			what, tool)
		c.resumeNow()
	case c.turn == nil && len(c.session.Background) > 0 && ad.ready && !c.rolling && c.compaction == nil:
		// Restarting now would end the background work for nothing: the
		// next turn restarts it, ending that work then, since the turn
		// would otherwise run on the old account (accountRestartable).
		it.Text = fmt.Sprintf(
			"This chat moved to %s: %s restarts on it before its next turn and resumes this conversation. That restart ends what it has running in the background (%s): to keep it, let it finish before sending the next message.",
			what, tool, strings.Join(c.session.Background, ", "))
	case c.reloadRefused() != nil:
		it.Text = fmt.Sprintf(
			"This chat moved to %s: %s restarts on it before its next turn and resumes this conversation.",
			what, tool)
	default:
		it.Text = fmt.Sprintf(
			"This chat moved to %s: %s restarts on it and resumes this conversation.",
			what, tool)
		c.stopAdapter()
		c.accountRestart = false
		c.startAdapter()
	}
	c.markSession()
	c.flush(true)
	return it.Text
}

// AccountRenamed follows the account a lead or agent runs its tool on to its
// new name (a carries it): the login is the same, so a running session
// carries on untouched rather than restarting as AccountChanged would.
func (m *Manager) AccountRenamed(a state.Agent) {
	c := m.existing(a.Ref())
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone || c.agent.AI != a.AI {
		return
	}
	c.agent.CodexAccount, c.agent.OpenCodeAccounts, c.agent.CursorAccount, c.agent.GeminiAccount, c.agent.CopilotAccount = a.CodexAccount, a.OpenCodeAccounts, a.CursorAccount, a.GeminiAccount, a.CopilotAccount
	if c.adapter != nil {
		c.adapter.login = runsOn(c.agent)
	}
	c.syncRunner()
	c.markSession()
	c.flush(true)
}

// accountRestartable says the adapter can be restarted on the new account
// before a turn begins: it can resume, and no compaction is under way.
//
// Background work does not hold it back, unlike a tools reload
// (reloadBeforeTurn): a turn left on the old adapter runs on the old
// account's token, which is what the user moved away from — typically
// because it is at its usage limit, where the turn fails at once. Waiting for
// the work to end instead kept a lead whose own loop never ended on the old
// account for good. So the move's notice names the work the restart will end,
// and the restart ends it (restartAccountBeforeTurn). Caller holds c.mu.
func (c *conversation) accountRestartable() bool {
	ad := c.adapter
	return c.accountRestart && ad != nil && ad.ready && ad.resumable && !c.rolling && c.compaction == nil
}

// restartAccountBeforeTurn restarts the adapter before a turn begins, when the
// agent moved to another account since it started, saying what background
// work the restart ended. Caller holds c.mu.
func (c *conversation) restartAccountBeforeTurn() {
	if !c.accountRestartable() {
		return
	}
	if bg := c.session.Background; len(bg) > 0 {
		c.add("notice", c.turn.id).Text = fmt.Sprintf(
			"Restarting %s on its new account ends what it had running in the background: %s.",
			ToolNames[c.agent.AI], strings.Join(bg, ", "))
	}
	c.stopAdapter()
	c.accountRestart = false
}

// resumeNow carries a limited turn on now rather than when its wait ends.
// Caller holds c.mu, with no turn running.
func (c *conversation) resumeNow() {
	c.cancelResume()
	it := c.add("user", "")
	it.Turn, it.Text = it.ID, resumeNudge
	c.beginTurn(it, resumeNudge, attached{})
}
