package chat

import (
	"time"

	"agentbox/internal/api"
	"agentbox/internal/meter"
)

// What the chat tells the meter (internal/meter) of an agent's turns. It is
// only queued there, so none of this waits on a read or a write. A lead has no
// machine to measure.

// measure tells the meter of e, which happened now. Caller holds c.mu.
func (c *conversation) measure(e meter.Event) {
	if c.m.Activity == nil || c.agent.IsLead() {
		return
	}
	e.At = time.Now()
	c.m.Activity(c.agent, e)
}

// measureTool is measure for a tool call that starts or ends, from when it ran
// for an ending one. The call that runs a subagent isn't one: the subagent's
// own calls are its tool time, and the rest of it is the model's. Caller holds
// c.mu.
func (c *conversation) measureTool(kind meter.Kind, tool *api.ChatTool, from time.Time) {
	if tool.Name == "Agent" || tool.Name == "Task" {
		return
	}
	e := meter.Event{Kind: kind, ID: tool.CallID}
	if kind == meter.ToolEnd {
		e.From, e.Tool, e.Command = from, cmp(tool.Name, tool.Kind, "other"), tool.Command
	}
	c.measure(e)
}
