package chat

import (
	"context"
	"fmt"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Switching an agent's AI tool partway through its chat.
//
// A lead's switch waits for its next message and, when it can, has the old
// session write a summary into project memory (runner.go). An agent's is
// simpler and happens at once, between turns: the old session ends, and the
// new tool's first prompt carries the conversation so far (Handoff), as after
// a rollback. Its machine, logins and record are the daemon's to move
// (agent.Manager.SwitchTool), which prepare does with the conversation held,
// so no turn can start on the old tool in between.

// SwitchTool moves an agent's chat to tool. prepare moves the agent itself —
// its machine's logins and its record — and returns it as it runs now; it is
// called only once the chat is known to be idle, and a failure leaves the
// chat as it was. A running turn refuses the switch (ErrTurnRunning).
func (m *Manager) SwitchTool(a state.Agent, tool string, prepare func() (state.Agent, error)) (api.ChatSession, error) {
	if a.IsLead() {
		return api.ChatSession{}, fmt.Errorf("%s switches from its composer's next message, not at once", a.Ref())
	}
	to, ok := ToolNames[tool]
	if !ok {
		return api.ChatSession{}, fmt.Errorf("unknown AI tool %q", tool)
	}
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatSession{}, err
	}
	defer c.mu.Unlock()
	if c.turn != nil || c.rolling || c.compaction != nil {
		return api.ChatSession{}, fmt.Errorf("%s: %w", a.Ref(), ErrTurnRunning)
	}
	moved, err := prepare()
	if err != nil {
		return api.ChatSession{}, err
	}
	from := ToolNames[c.agent.AI]
	if c.agent.AI == tool {
		// Only the account changed: the session carries on, on the new one,
		// as AccountChanged has it.
		c.agent = moved
		c.syncRunner()
		c.markSession()
		c.flush(true)
		return clone(c.session), nil
	}
	c.stopAdapter()
	c.clearLimit()
	c.swapToolOptions(c.agent.AI, tool)
	c.agent = moved
	c.agent.AI = tool
	c.stored.SessionID, c.stored.Tool, c.stored.NextTool = "", "", ""
	c.stored.Handoff = ""
	notice := "Switched from " + from + " to " + to + ": a new session."
	if len(c.items) > 0 {
		c.stored.Handoff = Handoff(c.items, switchIntro(from, to))
		notice = switchNotice(from, to, false)
	}
	if err := m.Store.SaveChat(context.Background(), a.Project, a.Name, c.stored); err != nil {
		return api.ChatSession{}, err
	}
	c.tools, c.plan, c.open, c.openMessage = map[string]*api.ChatItem{}, nil, nil, ""
	c.session.TurnStartedAt, c.session.ContextUsed, c.session.ContextSize = nil, 0, 0
	c.resetToolSession(tool)
	c.session.State = c.stateNow()
	it := c.add("notice", c.lastTurn())
	it.Text, it.Handoff = notice, c.stored.Handoff
	c.markSession()
	c.flush(true)
	return clone(c.session), nil
}
