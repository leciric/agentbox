package daemon

// Two things about an agent its lead and the app are told: how full its
// context is, and whether its worktree was left mid-rebase.

import (
	"math"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// contextOf is fill as an agent carries it, or nil without one: the percent
// the app's context ring draws.
func contextOf(fill chat.ContextFill) *api.AgentContext {
	if fill.Size <= 0 {
		return nil
	}
	out := &api.AgentContext{Percent: int(math.Round(min(float64(fill.Used)/float64(fill.Size), 1) * 100))}
	if !fill.At.IsZero() {
		out.At = &fill.At
	}
	return out
}

// stuckOf is the git operation st's worktree was left in the middle of, or nil.
// Only an idle agent is stuck: one that works, waits for an answer or for its
// background work is on it, and isn't looked at. One whose AI tool runs in its
// terminal says nothing of what it is doing, so only its stopped or paused
// machine makes it idle. A pool agent's worktree is in its pod.
func stuckOf(st agent.Status, info api.Agent) *api.AgentStuck {
	switch {
	case onPool(st.Agent) || len(info.Background) > 0:
		return nil
	case info.Chat == api.ChatRunning || info.Chat == api.ChatWaiting || info.Chat == api.ChatStarting:
		return nil
	case st.Interface == state.InterfaceCLI && !machineIdle(st):
		return nil
	}
	op, since := gitrepo.Unfinished(st.Worktree)
	if op == "" {
		return nil
	}
	return &api.AgentStuck{Git: op, Since: since}
}
