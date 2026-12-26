package chat

import (
	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Claude Code on bypass permissions still asks about what its own safety
// check stops (often rm -rf in a scratch folder), and the chat waits for the
// user. With the experimental setting on (state.SettingAutoApproveBypass),
// AgentBox answers those itself, once, and leaves the request in the chat as
// settled (ChatPermission.AutoApproved).
//
// A rule the user wrote under "ask" in Claude Code's settings reaches this in
// the same shape: claude-agent-acp's canUseTool folds matchedAskRule and
// suppressAlwaysAllowRule into one "no lasting option" and sends neither, so
// it is approved too.
//
// Neither AgentBox's own cards (Approve) nor an aside's requests
// (asideHandler) come through handler.Request, so neither is answered here.

// asksTheUser are Claude Code's tools whose request is a question to the
// user, not a check on what the tool does. AskUserQuestion is disabled for a
// client that shows no forms, as AgentBox is; it is named in case that changes.
var asksTheUser = map[string]bool{"AskUserQuestion": true, "ExitPlanMode": true}

// onBypass reports whether the chat runs on full access right now: the mode
// its tool is on, or the level beside Plan while it plans. A level chosen
// since, not yet taken by the tool, counts at once. Caller holds c.mu.
func (c *conversation) onBypass() bool {
	o, ok := c.modeOption()
	if !ok || o.Value == "" {
		return false
	}
	if o.Value == planChoice(o) {
		return c.levelKind(o) == "full_access"
	}
	full := func(value string) bool {
		for _, ch := range o.Choices {
			if ch.Value == value {
				return ch.Kind == "full_access"
			}
		}
		return false
	}
	if chosen, ok := c.stored.Options[o.ID]; ok && chosen != planChoice(o) && !full(chosen) {
		return false
	}
	return full(o.Value)
}

// autoApprove is the option that answers a request of Claude Code's by itself
// while the chat is on bypass permissions, if the user turned that on for it:
// always one that allows this once. tool is the name of the tool it asks
// about, "" when unknown. Caller holds c.mu.
func (c *conversation) autoApprove(tool string, options []acp.PermissionOption) (string, bool) {
	if c.m.AutoApprove == nil || c.agent.AI != "claude" || asksTheUser[tool] || isPlanApproval(options) || !c.onBypass() {
		return "", false
	}
	for _, o := range options {
		if o.Kind == "allow_once" {
			return o.OptionID, c.m.AutoApprove(c.agent)
		}
	}
	return "", false
}

// AutoApproveScope is which chats autoApprove applies to.
type AutoApproveScope struct {
	On, Agents, Leads bool
	Excluded          []string // projects left out
}

// Includes reports whether a's chat is in scope. The Home chat never is: it
// belongs to no project, so nobody could leave it out.
func (s AutoApproveScope) Includes(a state.Agent) bool {
	if !s.On || a.IsHome() {
		return false
	}
	for _, p := range s.Excluded {
		if p == a.Project {
			return false
		}
	}
	if a.IsLead() {
		return s.Leads
	}
	return s.Agents
}

// addAutoApproved leaves the request in the chat as already answered with
// option. It never waits, so it is in nobody's pending. Caller holds c.mu.
func (c *conversation) addAutoApproved(p api.ChatPermission, tool *api.ChatTool, option string) {
	p.Outcome, p.AutoApproved = option, true
	if tool != nil {
		p.Detail = tool.Command
	}
	c.closeOpen()
	it := c.add("permission", c.turn.id)
	it.Permission = &p
	c.flush(true)
}
