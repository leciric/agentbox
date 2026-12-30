package chat

import (
	"time"

	"agentbox/internal/api"
	"agentbox/internal/meter"
)

// What the chat tells the meter (internal/meter) of an agent's turns. It is
// only queued there, so none of this waits on a read or a write. A lead has no
// machine to measure.

// measure tells the meter of e, which happened at e.At, or now. Caller holds
// c.mu.
func (c *conversation) measure(e meter.Event) {
	if c.m.Activity == nil || c.agent.IsLead() {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	c.m.Activity(c.agent, e)
}

// measureTool is measure for a tool call that starts or ends, from when it ran
// for an ending one; at is when that happened, zero for now. The call that runs a subagent isn't one: the subagent's
// own calls are its tool time, and the rest of it is the model's. Caller holds
// c.mu.
func (c *conversation) measureTool(kind meter.Kind, tool *api.ChatTool, from, at time.Time) {
	if tool.Name == "Agent" || tool.Name == "Task" {
		return
	}
	e := meter.Event{Kind: kind, At: at, ID: tool.CallID}
	if kind == meter.ToolEnd {
		if c.turn != nil && c.turn.carried[tool.CallID] {
			// It ran before this daemon's first sight of it.
			from = time.Time{}
		}
		e.From, e.Tool, e.Command = from, cmp(tool.Name, tool.Kind, "other"), tool.Command
	}
	c.measure(e)
}

// carryCall takes on a tool call of an adopted turn: one still running is tool
// time from now, not from its next update, which may be its last. One that had
// gone to the background stays out. Caller holds c.mu.
//
// Only a pool agent's chat is adopted today (internal/daemon/pooldetached.go),
// and pool agents aren't measured, so this changes no report yet.
func (c *conversation) carryCall(t *turn, tool *api.ChatTool) {
	if !toolOpen(tool) {
		return
	}
	ids := &t.carried
	if tool.Background {
		ids = &t.left
	}
	if *ids == nil {
		*ids = map[string]bool{}
	}
	(*ids)[tool.CallID] = true
	if !tool.Background {
		c.measureTool(meter.ToolBegin, tool, time.Time{}, time.Time{})
	}
}
