package chat

import (
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// Timing (state/timing.go): where a turn's time goes. ACP carries no timing
// of its own, so the turn keeps its own clock on its updates as they
// arrive, under the lock that already holds for them: a few fields set per
// update, and a row queued for the store (state.Store.RecordTiming) as each
// tool call ends and as the turn does. Nothing here waits on the database.
//
// The model's time is what turn.generated already measures for the
// average TPS: from each request — the prompt, a tool's result — to the
// last token it streamed before handing over to a tool. Its wait for the
// first token is from the request to the first thing streamed. A tool
// call runs from when the tool says it does (in_progress), or else from
// the last the model wrote of it, to when it returned; a permission it
// waited for is not in that. Calls in parallel overlap, so the turn's tool
// time is when at least one ran.
//
// What is neither is named too (parts.go): waiting for the user, a silent
// model, subagents, a machine that slept.

// maxToolDetail is how much of a tool call's title a timing row keeps.
const maxToolDetail = 200

// writeEvery is how often, per call, the meter is told the model is still
// writing it: each time reads the agent's stall totals. The last write is
// never lost to this, as the call's end says when it was.
const writeEvery = time.Second

// Tool call phases, as one update about it says (toolPhase).
const (
	toolQuiet   = iota // says nothing of who's working: progress, output
	toolWriting        // the model writes it: it opens, its title or input streams
	toolRunning        // the tool runs it
	toolDone           // it returned: completed, failed, or an Agent call's subagent did
)

// toolPhase is which phase a tool_call or tool_call_update says its call is
// in. claude-agent-acp opens a call as the model starts writing it and
// refines it as its input streams; codex-acp opens it as it runs.
func toolPhase(u acp.SessionUpdate) int {
	switch {
	case u.Status == "completed" || u.Status == "failed" || u.Returned():
		return toolDone
	case u.Status == "in_progress":
		return toolRunning
	case u.SessionUpdate == "tool_call" || len(u.RawInput) > 0 || (u.Title != nil && *u.Title != "") || u.Kind != "":
		return toolWriting
	}
	return toolQuiet
}

// toolClock times one tool call until it returns.
type toolClock struct {
	wrote time.Time // when the model last wrote it
	ran   time.Time // when the tool said it runs; zero until then
	told  time.Time // the last write the meter was told of
}

// from is when the call started running, as far as its updates say.
func (k *toolClock) from() time.Time {
	if !k.ran.IsZero() {
		return k.ran
	}
	return k.wrote
}

// span is a stretch of time, and what it was: the tool that ran, as a turn's
// toolSpans have it.
type span struct {
	from, to time.Time
	what     string
}

// clockTool times tool, which u just updated, keyed in clocks; open is
// whether it hadn't returned before u. Once it returns its row is queued,
// made by sub (a subagent's name, "" for the main loop) in turn, and the
// stretch it ran is returned. Caller holds c.mu.
func (c *conversation) clockTool(clocks map[string]*toolClock, tool *api.ChatTool, open bool, u acp.SessionUpdate, sub, turn string, now time.Time) (span, bool) {
	if !open {
		return span{}, false // it returned already, and was timed then
	}
	if t := c.turn; sub == "" && t != nil && t.left[tool.CallID] {
		return span{}, false // it runs on in the background, timed until it went there
	}
	k := clocks[tool.CallID]
	if k == nil {
		k = &toolClock{wrote: now}
		clocks[tool.CallID] = k
	}
	switch toolPhase(u) {
	case toolDone:
		delete(clocks, tool.CallID)
		ran := span{from: k.from(), to: now}
		c.recordTool(tool, sub, turn, ran, tool.Status)
		c.measureTool(meter.ToolEnd, tool, ran.from, now)
		// The turn's tools have it from when the model handed it over: what
		// is between that and running is the call's, but for the permission
		// it waited for, which is a part of its own.
		return span{from: k.wrote, to: now, what: toolWhat(tool)}, true
	case toolRunning:
		if k.ran.IsZero() {
			k.ran = now
			c.measureTool(meter.ToolBegin, tool, time.Time{}, now)
		}
	case toolWriting:
		if k.ran.IsZero() {
			k.wrote = now
			if k.told.IsZero() || now.Sub(k.told) >= writeEvery {
				k.told = now
				c.measureTool(meter.ToolWrite, tool, time.Time{}, now)
			}
		}
	}
	return span{}, false
}

// toolOpen reports whether a tool call hasn't returned.
func toolOpen(t *api.ChatTool) bool { return t.Status == "pending" || t.Status == "in_progress" }

// recordTool queues a tool call's timing row. Caller holds c.mu.
func (c *conversation) recordTool(tool *api.ChatTool, sub, turn string, ran span, status string) {
	c.m.recordTiming(state.TimingRow{
		Kind: state.TimingTool, Project: c.agent.Project, Agent: c.agent.Name, AgentID: c.agent.ID, AI: c.agent.AI,
		Turn: turn, Name: cmp(tool.Name, tool.Kind, "other"), Detail: headText(firstLine(tool.Title), maxToolDetail),
		Sub: sub, Status: status, At: ran.from, Wall: ran.to.Sub(ran.from),
	})
}

// stopClock ends the timing of a main-loop tool call still running as its
// turn ends at now. Caller holds c.mu.
func (c *conversation) stopClock(t *turn, tool *api.ChatTool, now time.Time) {
	k := t.clocks[tool.CallID]
	if k == nil {
		return
	}
	delete(t.clocks, tool.CallID)
	t.toolSpans = append(t.toolSpans, span{from: k.wrote, to: now, what: toolWhat(tool)})
	c.recordTool(tool, "", t.id, span{from: k.from(), to: now}, "stopped")
	c.measureTool(meter.ToolEnd, tool, k.from(), now)
}

// leaveCall ends the timing of a main-loop tool call whose work went to the
// background: a Monitor, which claude-agent-acp keeps in_progress until the
// monitor ends though the model has its result and goes on, or a command
// codex-acp left in a terminal. Counted to its end, the call hid everything
// the turn did meanwhile. Caller holds c.mu.
func (c *conversation) leaveCall(callID string) {
	t := c.turn
	if t == nil || t.left[callID] {
		return
	}
	it := c.tools[callID]
	if it == nil || it.Tool == nil || !toolOpen(it.Tool) {
		return
	}
	now := time.Now()
	// Kept on the call, for a daemon that adopts this turn (carryCall).
	it.Tool.Background = true
	c.touch(it)
	var from time.Time
	if k := t.clocks[callID]; k != nil {
		delete(t.clocks, callID)
		t.toolSpans = append(t.toolSpans, span{from: k.wrote, to: now, what: toolWhat(it.Tool)})
		from = k.from()
		c.recordTool(it.Tool, "", t.id, span{from: from, to: now}, "background")
	}
	// Even with no clock: an adopted turn's call runs without one.
	c.measureTool(meter.ToolEnd, it.Tool, from, now)
	if t.left == nil {
		t.left = map[string]bool{}
	}
	t.left[callID] = true
	if len(t.clocks) == 0 && t.genFrom.IsZero() {
		t.asked(now)
	}
}

// toolWhat is a tool call in a log line: its tool, never what it was given.
func toolWhat(t *api.ChatTool) string {
	if isCompaction(t) {
		return compactionTitle
	}
	return cmp(t.Name, t.Kind, "a tool call")
}

// timeTurn queues t's timing row and those of its long waits, and says in the
// log what can't be explained: it ended at now, as ended says
// (api.ChatTurnResult.State). It returns the parts, for the turn's result.
// Caller holds c.mu.
func (c *conversation) timeTurn(t *turn, ended string, now time.Time) map[string]time.Duration {
	if t.startedAt.IsZero() {
		return nil
	}
	if last := c.m.lookedAt.Load(); last != nil && slept(*last, now) {
		// It ended as the machine woke, before the watch could look.
		t.others = append(t.others, &wait{span{from: *last, to: now}, api.PartAsleep})
	}
	row, stretches := turnTiming(t, now)
	row.Project, row.Agent, row.AgentID, row.AI = c.agent.Project, c.agent.Name, c.agent.ID, c.agent.AI
	row.Name, row.Status = optionValueOf(c.session.Options, "model"), ended
	rows := []state.TimingRow{row}
	for _, s := range stretches {
		long := s.to.Sub(s.from)
		if long < longWait || !waited(s.part) {
			continue
		}
		rows = append(rows, c.waitRow(t.id, s, ""))
		if unexplained(s.part) {
			c.m.logf("chat %s: %s of its turn went by with nothing to show for it (%s), from %s to %s, %s",
				c.agent.Ref(), long.Round(time.Second), s.part, s.from.Format(time.TimeOnly), s.to.Format(time.TimeOnly), t.after(s.from))
		}
	}
	c.m.recordTiming(rows...)
	return row.Parts
}

// waitRow is the timing row of s, a long wait. Caller holds c.mu.
func (c *conversation) waitRow(turn string, s stretch, status string) state.TimingRow {
	return state.TimingRow{
		Kind: state.TimingWait, Project: c.agent.Project, Agent: c.agent.Name, AgentID: c.agent.ID, AI: c.agent.AI,
		Turn: turn, Name: s.part, Detail: s.what, Status: status, At: s.from, Wall: s.to.Sub(s.from),
	}
}

// turnTiming is t's timing row, as it ends at now, who ran it left out, and
// the stretches its parts are made of.
func turnTiming(t *turn, now time.Time) (state.TimingRow, []stretch) {
	from := wall(t.timedFrom())
	if wall(now).Before(from) {
		now = from // the clock was set back
	}
	row := state.TimingRow{
		Kind: state.TimingTurn, Turn: t.id, At: from, Wall: wall(now).Sub(from),
		FirstToken: t.firstToken, TTFT: t.ttft, ModelCalls: t.modelCalls, ToolCalls: len(t.toolSpans),
		Parts: map[string]time.Duration{},
	}
	stretches := t.stretches(now)
	for _, s := range stretches {
		long := s.to.Sub(s.from)
		switch s.part {
		case partStart:
			row.Start += long
		case partModel:
			row.Model += long
		case partTools:
			row.Tools += long
		default:
			row.Parts[s.part] += long
		}
	}
	return row, stretches
}

// recordTiming queues timing rows for the store, when there is one.
func (m *Manager) recordTiming(rows ...state.TimingRow) {
	if m.Store != nil {
		m.Store.RecordTiming(rows...)
	}
}
