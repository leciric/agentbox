package daemon

import (
	"context"
	"errors"
	"fmt"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Telling an agent whose machine isn't running. Its chat runs its AI tool
// inside that machine, so the machine has to run first: the chat preparing
// the model, then launching the tool, in a stopped machine only fails. Every
// path that sends an agent a message — the lead's tell_agent, the app's send
// box, the pull request watch, an answer to a question the agent can no
// longer be waiting on — goes through tellAgent, which starts the machine
// the way `agentbox start` does, or resumes it, before the chat sees the
// message. Its boot may wait its turn, a few seconds, or for the user's
// computer to be over its hard floor (admission.go): the message is held in
// its chat meanwhile, and nobody waits on it.

// told is what became of a message sent to an agent.
type told struct {
	item api.ChatItem
	// woke is what its machine needed first: "" when it was running,
	// "started" or "resumed".
	woke string
}

// tellAgent sends a message to an agent's chat, starting or resuming its
// machine first when it isn't running. A lead has no machine of its own: the
// chat has its messages as ever. An agent that isn't ready (queued, being made)
// has no machine yet: its chat holds them until it has.
func (s *Server) tellAgent(ctx context.Context, a state.Agent, text string, images ...api.ChatImageUpload) (told, error) {
	return s.tellAgentMessage(ctx, a, api.ChatMessageRequest{Text: text, Images: images})
}

// errMessageLost answers a message sent again that its chat took and lost.
var errMessageLost = errors.New("AgentBox restarted before the AI tool had this message: send it again")

// tellAgentMessage is tellAgent for a message with files as well as pictures.
func (s *Server) tellAgentMessage(ctx context.Context, a state.Agent, msg api.ChatMessageRequest) (told, error) {
	// Sent again, and here already: its machine isn't started for it, which
	// may have been stopped since. One still held for its machine goes on
	// below, where the machine is seen to and the message isn't held twice.
	had, ok, err := s.chat.Sent(a, msg.ID)
	if ok && had.Delivery == api.ChatAsideLost {
		// It arrived, and AgentBox stopped before the tool had it.
		return told{}, errMessageLost
	}
	if err != nil || (ok && had.Delivery != api.ChatAsideStarting && had.Delivery != api.ChatAsideWaking) {
		return told{item: had}, err
	}
	s.wakeIdle(a.Ref())
	if !a.IsLead() && (a.Status == state.AgentCreating || a.Status == state.AgentQueued) {
		// Its machine is still being made, and its AI tool can't start in it:
		// the message waits in the chat, marked starting, and createJob
		// releases it once the agent is ready.
		item, err := s.chat.HoldStarting(a, msg)
		if err == nil && s.unfinished(ctx, a) {
			// Nothing is making it: AgentBox stopped while it was being
			// made. The message finishes making it, as it would start a
			// stopped machine, and goes after its task.
			if _, err := s.finishCreate(a); err != nil {
				s.logf("%s: finishing making it for a message: %v", a.Ref(), err)
			}
		}
		return told{item: item}, err
	}
	if a.IsLead() || a.Status != state.AgentReady {
		item, err := s.chat.SendMessage(a, msg)
		return told{item: item}, err
	}
	if s.isMoving(a.Ref()) {
		// Its machine is being swapped for one somewhere else: the message
		// waits in its chat, and the move hands it over there.
		item, err := s.chat.HoldMessage(a, msg)
		return told{item: item}, err
	}
	// A machine that is stopping still says Running, and its chat would take
	// the message and die with it: wait for the stop, then start it again
	// below, as for any stopped machine.
	if err := s.waitStopped(ctx, a.Ref()); err != nil {
		return told{}, err
	}
	// Most messages go to a machine that runs: no lock for those.
	if inst, err := s.runtime().Instance(ctx, a.Instance); err == nil && inst.Status == "Running" {
		item, err := s.chat.SendMessage(a, msg)
		return told{item: item}, err
	}
	// One wake at a time, so two messages to the same stopped agent don't
	// both start its machine.
	defer s.wakes.lock(a.Ref())()
	m := s.manager(s.cfg.Log)
	inst, err := s.runtime().Instance(ctx, a.Instance)
	if err != nil {
		// Its runtime can't say: the chat takes the message as it always
		// has, and says what went wrong if its machine can't be reached.
		s.logf("%s: looking at its machine before telling it something: %v", a.Ref(), err)
		item, err := s.chat.SendMessage(a, msg)
		return told{item: item}, err
	}
	var woke string
	switch inst.Status {
	case "Running":
	case "Frozen":
		if err := s.diskPausedRefusal(a.Ref()); err != nil {
			return told{}, err
		}
		if err := m.Resume(ctx, a); err != nil {
			return told{}, err
		}
		s.agentBack(a.Ref())
		woke = "resumed"
	default:
		if err := s.diskPausedRefusal(a.Ref()); err != nil {
			return told{}, err
		}
		if _, pooled := agent.PoolOf(a); s.bootWaits() || pooled {
			// Its boot may wait its turn, or for the user's computer
			// (admitBoot), and a pool's machine for a runner, minutes on a
			// cluster adding a node: the message waits in its chat
			// meanwhile, and nobody waits on it.
			item, err := s.chat.HoldMessage(a, msg)
			if err != nil {
				return told{}, err
			}
			s.wakeAside(ctx, m, a, "a message: "+headWords(msg.Text, 60))
			return told{item: item, woke: "started"}, nil
		}
		if err := s.startMachine(ctx, m, a, "a message: "+headWords(msg.Text, 60)); err != nil {
			return told{}, err
		}
		woke = "started"
	}
	if woke != "" {
		s.refreshAgentsBehind()
	}
	item, err := s.chat.SendMessage(a, msg)
	return told{item: item, woke: woke}, err
}

// wakeAside starts a stopped agent's machine aside, once at a time for each
// agent, and hands its chat what was held for it once it runs.
func (s *Server) wakeAside(ctx context.Context, m *agent.Manager, a state.Agent, why string) {
	go s.wakeNow(context.WithoutCancel(ctx), m, a, why)
}

// wakeNow is wakeAside, waiting for it: it reports whether it started a's
// machine, which it doesn't when another wake of it already runs.
func (s *Server) wakeNow(ctx context.Context, m *agent.Manager, a state.Agent, why string) bool {
	ref := a.Ref()
	s.mu.Lock()
	if s.waking == nil {
		s.waking = map[string]bool{}
	}
	already := s.waking[ref]
	s.waking[ref] = true
	s.mu.Unlock()
	if already {
		return false
	}
	defer func() {
		s.mu.Lock()
		delete(s.waking, ref)
		s.mu.Unlock()
	}()
	if err := s.startMachine(ctx, m, a, why); err != nil {
		s.logf("%s: starting its machine for %s: %v", ref, why, err)
		return false
	}
	s.refreshAgents(ctx)
	if err := s.chat.Release(a); err != nil {
		s.logf("%s: handing over what was held for it: %v", ref, err)
	}
	return true
}

// startMachine starts a stopped agent's machine, with its in-agent API: what
// `agentbox start` does.
// why goes to the log: a machine that someone retired and that runs again
// should leave a line saying who started it.
func (s *Server) startMachine(ctx context.Context, m *agent.Manager, a state.Agent, why string) error {
	s.logf("starting %s's machine for %s", a.Ref(), why)
	s.markRetired(a.Ref(), false)
	s.agentBack(a.Ref())
	s.startedIdle(a.Ref())
	if err := s.serveAgentAPI(a.Instance); err != nil {
		return err
	}
	if _, err := m.Start(ctx, a); err != nil {
		return err
	}
	// Started on purpose: its idle time counts from now, not from its last
	// turn, which idle reclaim would otherwise stop it for again at once.
	// From the end of the start, which a pool agent waits in the queue for.
	s.touchIdle(a.Ref())
	return nil
}

// prTellAgent is tellAgent for the pull request watch. An agent that isn't
// ready can't be told: the watch tells the lead instead.
func (s *Server) prTellAgent(ctx context.Context, a state.Agent, text string) (told, error) {
	return s.prSendAgent(ctx, a, api.ChatMessageRequest{Text: text})
}

// prSendAgent is prTellAgent for a message with more than its text.
func (s *Server) prSendAgent(ctx context.Context, a state.Agent, msg api.ChatMessageRequest) (told, error) {
	if a.Status != state.AgentReady {
		return told{}, fmt.Errorf("%s is %s", a.Ref(), a.Status)
	}
	// Nor can one whose machine can't be found: tellAgent would leave the
	// message in its chat, where nobody would see it fail.
	if _, err := s.runtime().Instance(ctx, a.Instance); err != nil {
		return told{}, err
	}
	return s.tellAgentMessage(ctx, a, msg)
}

// markStopping records that an agent's machine is stopping, until done is
// called (stopAgent). A second stop of the same agent at once waits for the
// first's mark to go rather than sharing it.
func (s *Server) markStopping(ref string) (done func()) {
	ch := make(chan struct{})
	for {
		s.mu.Lock()
		prev, busy := s.stopWaits[ref]
		if !busy {
			if s.stopWaits == nil {
				s.stopWaits = map[string]chan struct{}{}
			}
			s.stopWaits[ref] = ch
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		<-prev
	}
	return func() {
		s.mu.Lock()
		delete(s.stopWaits, ref)
		s.mu.Unlock()
		close(ch)
	}
}

// waitStopped waits while an agent's machine is stopping, so that a message
// for it reaches the chat of a machine started again rather than the one
// going away.
func (s *Server) waitStopped(ctx context.Context, ref string) error {
	for {
		s.mu.Lock()
		ch, busy := s.stopWaits[ref]
		s.mu.Unlock()
		if !busy {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s's machine to stop: %w", ref, ctx.Err())
		}
	}
}

// markRetired remembers that a retire stopped or paused an agent, so that
// automatic messages (an answer, a memory notice) don't start its machine
// again. Anything that starts the machine clears it (startMachine).
func (s *Server) markRetired(ref string, retired bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if retired {
		if s.retired == nil {
			s.retired = map[string]bool{}
		}
		s.retired[ref] = true
		return
	}
	delete(s.retired, ref)
}

// tellUnlessRetired is tellAgent for messages nobody asked for: an agent
// retired with how=stop stays stopped rather than being started to hear them.
func (s *Server) tellUnlessRetired(ctx context.Context, a state.Agent, text string) (told, error) {
	// A retire under way has to finish before it can be told apart from a
	// machine that merely runs.
	if err := s.waitStopped(ctx, a.Ref()); err != nil {
		return told{}, err
	}
	s.mu.Lock()
	retired := s.retired[a.Ref()]
	s.mu.Unlock()
	if retired {
		if inst, err := s.runtime().Instance(ctx, a.Instance); err == nil && inst.Status != "Running" {
			s.logf("%s was retired and its machine is %s: not starting it for %s", a.Ref(), inst.Status, headWords(text, 60))
			return told{}, nil
		}
	}
	return s.tellAgent(ctx, a, text)
}
