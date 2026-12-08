package daemon

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// A pool agent's runner can be taken away: its spot node preempted, its pod
// evicted, its node drained or scaled down, or lost with its node. The pool
// runtime notices with nobody looking — on the socket it keeps to every pool
// agent's runner, which drops with it — ends the placement (at once when the
// runner said it was stopping, after pool.RunnerGoneAfter when it vanished)
// and calls poolMachineLost, which places the agent again on a new runner
// (agent.Manager.ReplaceLost): its work in progress comes back from its last
// push, and a turn the loss cut short carries on there, the model told in a
// line what happened. Nothing is placed again for an agent somebody stopped,
// released or retired, nor more than agent.ReplaceAttempts times in
// agent.ReplaceWithin; the agent then stays stopped, and says why.

// poolTurnLostFor is how long an agent's AI tool that exited with its pool
// machine going waits for the machine to be replaced before its lost turn is
// seen to as any other (agentLost): long enough for a runner that vanished to
// be given up on.
var poolTurnLostFor = pool.RunnerGoneAfter + time.Minute

// poolMachineLost is pool.Runtime.OnLost: name's runner was taken away, and
// its placement has ended.
func (s *Server) poolMachineLost(name string, lost pool.Lost) {
	base := s.runCtx
	if base == nil {
		base = context.Background()
	}
	ctx := context.WithoutCancel(base)
	a, err := s.store.AgentByInstance(ctx, name)
	if err != nil {
		s.logf("pool machine %s lost (%s), and its agent can't be found: %v", name, lost.Reason(), err)
		return
	}
	ref := a.Ref()
	if !lost.Involuntary() {
		s.logf("%s: %s; it stays stopped until it is needed", ref, lost.Reason())
		s.refreshAgents(ctx)
		return
	}
	s.mu.Lock()
	retired := s.retired[ref]
	s.mu.Unlock()
	if s.stopExpected(ref) || retired {
		s.logf("%s: its machine went (%s) as it was being stopped or after it was retired: not placing it again", ref, lost.Reason())
		return
	}
	// One wake at a time (wakeNow): a message's wake that runs already
	// starts it, and one that comes now leaves its message held, which
	// Release below hands over.
	s.mu.Lock()
	if s.waking == nil {
		s.waking = map[string]bool{}
	}
	if s.waking[ref] {
		s.mu.Unlock()
		return
	}
	s.waking[ref] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waking, ref)
		s.mu.Unlock()
	}()

	midTurn := s.takePoolTurnLost(ref)
	m := s.manager(s.cfg.Log)
	if err := s.serveAgentAPI(a.Instance); err != nil {
		s.logf("%s: serving its in-agent API: %v", ref, err)
	}
	s.refreshAgents(ctx)
	replaced, err := m.ReplaceLost(ctx, a, lost)
	midTurn = s.takePoolTurnLost(ref) || midTurn
	if err != nil {
		s.poolMachineNotReplaced(ctx, a, lost, err, midTurn)
		return
	}
	if !replaced {
		return
	}
	s.agentBack(ref)
	s.touchIdle(ref)
	s.refreshAgents(ctx)
	s.captureEvent(ctx, a.Project, a.Name, "agent_machine_replaced", map[string]any{"why": lost.Why, "pushed": lost.Pushed, "pod": lost.Pod, "node": lost.Node, "mid_turn": midTurn}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: ref, Title: a.Title,
		Kind: api.AgentMachineReplaced, Summary: "Its machine was replaced: " + lost.Reason(), At: time.Now(),
	})
	if midTurn {
		if a, err := s.store.Agent(ctx, a.Project, a.Name); err == nil {
			if _, err := s.chat.ResumeReplaced(a, lost.Reason()); err != nil {
				s.logf("chat %s: resuming its turn on its new machine: %v", ref, err)
			}
		}
	}
	if err := s.chat.Release(a); err != nil {
		s.logf("%s: handing over what was held for it: %v", ref, err)
	}
}

// poolMachineNotReplaced records that a's machine was lost and couldn't be
// placed again: it stays stopped, the app shows why, and the project's chat
// is told.
func (s *Server) poolMachineNotReplaced(ctx context.Context, a state.Agent, lost pool.Lost, err error, midTurn bool) {
	ref := a.Ref()
	s.logf("%s: placing it again after its machine was lost: %v", ref, err)
	summary := "Its machine was lost (" + lost.Reason() + ") and couldn't be replaced: " + err.Error()
	if errors.Is(err, agent.ErrReplaceExhausted) {
		summary = fmt.Sprintf("Its machine was lost (%s) after %d replacements in %s: it stays stopped until started again",
			lost.Reason(), agent.ReplaceAttempts, agent.ReplaceWithin)
	}
	s.setOutcome(a, api.AgentOutcomeFailed, headWords(summary, 200))
	s.captureEvent(ctx, a.Project, a.Name, "agent_machine_lost", map[string]any{"why": lost.Why, "error": err.Error(), "mid_turn": midTurn}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: ref, Title: a.Title,
		Kind: api.AgentMachineLost, Outcome: api.AgentOutcomeFailed, Summary: headWords(summary, 200), At: time.Now(),
	})
	s.refreshAgents(ctx)
	name := a.Name
	if a.Title != "" {
		name = fmt.Sprintf("%s (%q)", a.Name, a.Title)
	}
	s.stallTell(ctx, a, fmt.Sprintf("[machine lost] %s's pool machine was taken away and AgentBox couldn't place it again: %s. "+
		"Its work up to its last push is on refs/agentbox/wip/%s. tell_agent starts it again on a new runner.", name, headWords(err.Error(), 300), a.Branch))
}

// poolTurnLost is agentLost for a pool agent whose AI tool exited because its
// machine is going: it reports whether it took the turn, which the machine's
// replacement then carries on (poolMachineLost). Should no replacement come
// within poolTurnLostFor — the runner came back, or the hub can't say — the
// turn is seen to as any lost turn.
func (s *Server) poolTurnLost(a state.Agent, why string) bool {
	if _, pooled := agent.PoolOf(a); !pooled || s.pools == nil {
		return false
	}
	base := s.runCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), 10*time.Second)
	defer cancel()
	if !s.pools.Going(ctx, a.Instance) {
		return false
	}
	ref := a.Ref()
	s.logf("%s: its AI tool exited as its pool machine went (%s): its turn carries on once the machine is replaced", ref, headWords(why, 200))
	s.lostMu.Lock()
	if s.poolTurnsLost == nil {
		s.poolTurnsLost = map[string]time.Time{}
	}
	s.poolTurnsLost[ref] = time.Now()
	s.lostMu.Unlock()
	time.AfterFunc(poolTurnLostFor, func() {
		s.mu.Lock()
		replacing := s.waking[ref]
		s.mu.Unlock()
		if replacing {
			return // the replacement under way takes it as it ends
		}
		if s.takePoolTurnLost(ref) {
			s.turnLost(a, why)
		}
	})
	return true
}

// takePoolTurnLost reports whether ref's turn was lost with its pool machine
// (poolTurnLost), and forgets it.
func (s *Server) takePoolTurnLost(ref string) bool {
	s.lostMu.Lock()
	defer s.lostMu.Unlock()
	_, ok := s.poolTurnsLost[ref]
	delete(s.poolTurnsLost, ref)
	return ok
}
