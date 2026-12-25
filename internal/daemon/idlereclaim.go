package daemon

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Idle reclaim ("reclaim idle agents' memory", Settings.IdleReclaim, on
// until somebody turns it off: state.Store.IdleReclaim reads it with FlagOn,
// so a new install has it on): most of what fills the VM is what agents
// hold while nobody uses them — their AI tool, the desktop's Xvnc and
// Chromium, dev servers, watchers, Docker, and the file cache of everything
// they read. The VM has no swap (19 Nov 2026), so none of what their
// processes hold can be moved anywhere: only their file cache can be given
// back while they run, and the rest by stopping the machine. Three steps:
//
//   - An agent whose chat has been idle state.DefaultIdleReclaimAfter gives
//     back the file cache it hasn't used lately (agent.ReclaimIdle, a
//     bounded memory.reclaim): nothing is stopped or frozen, and the VM can
//     shrink by it.
//   - One idle IdleFreezeSeconds (no turn, no background work, no job, no
//     question waiting, no recording, nobody on its desktop or terminal) has
//     what it left running frozen (agent.FreezeIdle), which stops it using
//     the CPU and growing, and its cold cache taken again. It wakes as soon
//     as anything touches it: a message or tell_agent, a turn starting by
//     itself, its preview, its desktop or its terminal opened, a heavy
//     command, stopping it. What can't be frozen without the chat is left
//     running: nothing is ever stopped for being unfreezable.
//   - An agent that finished (its last turn judged done or idle) and stayed
//     idle IdleStopSeconds has its machine stopped, which is what gives its
//     processes' memory back, as auto-stop idle agents would after hours,
//     without the retired mark: the next message or tell_agent starts it
//     again (tellAgentMessage).
//
// This is kept to small functions of its own beside the governor's: what it
// freezes is never a heavy run's cgroup, and an agent with a heavy run going
// is left alone.

// idleReclaimInterval is how often idle agents are looked at, when the
// setting is on. Waits are counted in minutes.
const idleReclaimInterval = time.Minute

// idleCgroups is what idle reclaim does to an agent's machine: agent's
// functions, or a test's.
type idleCgroups interface {
	Freeze(instance string) (*agent.IdleFreeze, error)
	Thaw(instance string, f *agent.IdleFreeze) error
	Reclaim(ctx context.Context, instance string) (before, after int64, err error)
}

type agentIdleCgroups struct{}

func (agentIdleCgroups) Freeze(instance string) (*agent.IdleFreeze, error) {
	return agent.FreezeIdle(instance)
}
func (agentIdleCgroups) Thaw(instance string, f *agent.IdleFreeze) error {
	return agent.ThawIdle(instance, f)
}
func (agentIdleCgroups) Reclaim(ctx context.Context, instance string) (int64, int64, error) {
	return agent.ReclaimIdle(ctx, instance)
}

// idleState is idle reclaim's, under mu.
type idleState struct {
	// step is held through a step, so the loop's and the one a change of
	// the setting starts don't both freeze the same machine.
	step sync.Mutex
	mu   sync.Mutex
	// frozen is what was frozen in each agent's machine, by ref.
	frozen map[string]*idleFrozen
	// stopped are the agents whose machines it stopped, by ref.
	stopped map[string]time.Time
	// touched is when each agent was last touched from outside its chat (its
	// preview), and open how many of its views (desktop, terminal) are open:
	// either keeps it from freezing.
	touched map[string]time.Time
	open    map[string]int
	// recovered is whether what a daemon before this one froze was woken,
	// on its first step.
	recovered bool
	// reclaimed is when each agent's cold file cache was last taken while
	// it sat idle, the first tier, by ref.
	reclaimed map[string]time.Time
}

type idleFrozen struct {
	instance string
	f        *agent.IdleFreeze
	at       time.Time
}

func newIdleState() *idleState {
	return &idleState{
		frozen:  map[string]*idleFrozen{},
		stopped: map[string]time.Time{},
		touched: map[string]time.Time{},
		open:    map[string]int{},

		reclaimed: map[string]time.Time{},
	}
}

// runIdleReclaim steps idle reclaim until ctx ends.
func (s *Server) runIdleReclaim(ctx context.Context) {
	ticker := time.NewTicker(idleReclaimInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.stepIdleReclaim(ctx, time.Now())
		}
	}
}

// stepIdleReclaim looks at every running agent once, as of now: freezes the
// idle, stops the finished, and wakes what shouldn't stay frozen. Off, it
// only wakes what it froze before it was turned off.
func (s *Server) stepIdleReclaim(ctx context.Context, now time.Time) {
	s.idle.step.Lock()
	defer s.idle.step.Unlock()
	on, freezeAfter, stopAfter, err := s.store.IdleReclaim(ctx)
	reclaimAfter := min(state.DefaultIdleReclaimAfter, freezeAfter)
	if err != nil {
		s.logf("idle reclaim: %v", err)
		return
	}
	s.idle.mu.Lock()
	first := !s.idle.recovered
	s.idle.recovered = true
	s.idle.mu.Unlock()
	if !on {
		s.wakeAllIdle()
		if !first {
			return
		}
	}
	projects, err := s.store.Projects(ctx)
	if err != nil {
		s.logf("idle reclaim: %v", err)
		return
	}
	changed := false
	m := s.manager(s.cfg.Log)
	for _, p := range projects {
		statuses, err := m.List(ctx, p.Name)
		if err != nil {
			s.logf("idle reclaim in %s: %v", p.Name, err)
			continue
		}
		questions, _ := s.store.Questions(ctx, p.Name, true)
		waiting := map[string]bool{}
		for _, q := range questions {
			if q.Waiting() {
				waiting[q.Agent] = true
			}
		}
		for _, st := range statuses {
			if st.IsLead() || st.Status != state.AgentReady {
				continue
			}
			if st.Unreachable {
				continue // as it was: its State is only what it last was
			}
			if st.State != "running" {
				s.forgetFrozen(st.Ref()) // stopped or paused by something else
				continue
			}
			if first && !onPool(st.Agent) {
				// What a daemon before this one froze and didn't get to
				// wake: this one knows nothing of it.
				if err := s.idleCgroups.Thaw(st.Instance, nil); err != nil {
					s.logf("idle reclaim: waking what an earlier daemon froze in %s: %v", st.Ref(), err)
				}
			}
			if !on {
				continue
			}
			if s.stepIdleAgent(ctx, m, st, waiting[st.Name], idleTiers{reclaimAfter, freezeAfter, stopAfter}, now) {
				changed = true
			}
		}
	}
	if changed {
		s.refreshSoon()
	}
}

// stepIdleAgent is stepIdleReclaim for one running agent; it says whether
// anything changed.
func (s *Server) stepIdleAgent(ctx context.Context, m *agent.Manager, st agent.Status, question bool, tiers idleTiers, now time.Time) bool {
	ref := st.Ref()
	freezeAfter, stopAfter := tiers.freeze, tiers.stop
	idle := s.idle
	idle.mu.Lock()
	touched := idle.touched[ref]
	viewed := idle.open[ref] > 0 || s.viewed() == ref
	_, frozen := idle.frozen[ref]
	reclaimedAt := idle.reclaimed[ref]
	idle.mu.Unlock()
	if viewed || question || s.chatBusy(ref) || s.heavyHeld(ref) {
		return frozen && s.wakeIdle(ref) // a turn the hook missed, say
	}
	o := s.outcomeOf(ctx, st.Project, ref)
	finished := o.kind == api.AgentOutcomeDone || o.kind == api.AgentOutcomeIdle
	if frozen && !finished {
		// Nothing more to do until it is touched: no need to ask its
		// machine what it is doing.
		return false
	}
	since, busy := s.autoStopIdleSince(ctx, m, st, question, now)
	if touched.After(since) {
		since = touched
	}
	if busy || since.IsZero() {
		return frozen && s.wakeIdle(ref)
	}
	idleFor := now.Sub(since)
	// The third tier: its machine stopped, the agent On hold until something
	// touches it. Sooner once it finished; an agent that ended its turn
	// without finishing gets longer, for whoever reads it to answer.
	if idleFor >= stopAfter && (finished || idleFor >= max(idleUnfinishedStop, stopAfter)) {
		return s.stopFinishedIdle(ctx, m, st.Agent, idleFor)
	}
	// A pool's machine is a pod, whose cgroups aren't this machine's: it
	// is only ever stopped, which hands the pod back.
	if onPool(st.Agent) {
		return false
	}
	if !frozen && idleFor >= freezeAfter {
		return s.freezeIdle(ctx, st.Agent, idleFor)
	}
	// The first tier: the file cache it hasn't used lately given back,
	// nothing stopped or frozen, so it carries on as before.
	if !frozen && idleFor >= tiers.reclaim && reclaimedAt.Before(since) {
		s.idle.mu.Lock()
		s.idle.reclaimed[ref] = now
		s.idle.mu.Unlock()
		go func() {
			if !s.mayReclaim(context.WithoutCancel(ctx), st.Instance) {
				return
			}
			before, after, err := s.idleCgroups.Reclaim(s.background(), st.Instance)
			if err != nil {
				s.logf("idle reclaim: taking %s's cold file cache: %v", ref, err)
				return
			}
			s.logf("idle reclaim: %s idle %s: its machine's file cache taken, down from %s to %s", ref, idleFor.Round(time.Minute), agent.HumanBytes(before), agent.HumanBytes(after))
		}()
		return false
	}
	return false
}

// idleTiers are how long an agent sits idle before its cold file cache is
// taken, before what it left running is frozen, and before its machine stops.
type idleTiers struct{ reclaim, freeze, stop time.Duration }

// idleUnfinishedStop is how long an agent that hasn't finished sits idle
// before its machine stops: what it left running is frozen long before, but
// with no swap still holds all its memory, and this is what gives it back;
// long, as someone may still come back to answer it.
const idleUnfinishedStop = 3 * time.Hour

// freezeIdle freezes what an idle agent left running and takes its cold file
// cache, aside.
func (s *Server) freezeIdle(ctx context.Context, a state.Agent, idleFor time.Duration) bool {
	if s.diskHeld(a.Instance) {
		return false // its writers are paused in turns (diskcap.go)
	}
	f, err := s.idleCgroups.Freeze(a.Instance)
	if err != nil {
		s.logf("idle reclaim: freezing %s: %v", a.Ref(), err)
		return false
	}
	s.idle.mu.Lock()
	s.idle.frozen[a.Ref()] = &idleFrozen{instance: a.Instance, f: f, at: time.Now()}
	s.idle.mu.Unlock()
	s.countIdleFreeze()
	go func() {
		left := ""
		if f.Left > 0 {
			left = fmt.Sprintf(", %d that couldn't be frozen left running", f.Left)
		}
		if !s.mayReclaim(context.WithoutCancel(ctx), a.Instance) {
			s.logf("idle reclaim: froze %s after %s idle (%s%s)", a.Ref(), idleFor.Round(time.Minute), frozenWords(f.Frozen), left)
			return
		}
		before, after, err := s.idleCgroups.Reclaim(s.background(), a.Instance)
		if err != nil {
			s.logf("idle reclaim: taking %s's cold file cache: %v", a.Ref(), err)
		}
		s.logf("idle reclaim: froze %s after %s idle (%s%s), its machine's file cache down from %s to %s",
			a.Ref(), idleFor.Round(time.Minute), frozenWords(f.Frozen), left, agent.HumanBytes(before), agent.HumanBytes(after))
	}()
	s.captureEvent(ctx, a.Project, a.Name, "idle_frozen", map[string]any{"processes": len(f.Frozen), "left": f.Left}, "")
	return true
}

// stopFinishedIdle stops the machine of an agent that finished and stayed
// idle, as auto-stop idle agents does, but without the retired mark: the
// next message starts it again.
func (s *Server) stopFinishedIdle(ctx context.Context, m *agent.Manager, a state.Agent, idleFor time.Duration) bool {
	if err := s.stopAgent(ctx, m, a, "the agent finished and went idle"); err != nil {
		s.logf("idle reclaim: stopping %s: %v", a.Ref(), err)
		return false
	}
	s.idle.mu.Lock()
	s.idle.stopped[a.Ref()] = time.Now()
	s.idle.mu.Unlock()
	if err := s.store.SetHold(ctx, a.Project, a.Name, state.HoldIdle); err != nil {
		s.logf("idle reclaim: putting %s on hold: %v", a.Ref(), err)
	}
	s.countIdleStop()
	s.logf("idle reclaim: stopped %s's machine, %s after it finished", a.Ref(), idleFor.Round(time.Minute))
	// Not "agent_retired", as it was: the agent is On hold with everything
	// kept, and its next message starts it; project memory read each of
	// these as an agent that had gone.
	s.captureEvent(ctx, a.Project, a.Name, "agent_idle_stopped", map[string]any{"how": "idle_reclaim", "branch": a.Branch, "idle_seconds": int(idleFor.Seconds())}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
		Kind: api.AgentIdleStopped, Summary: fmt.Sprintf("Machine stopped %s after it finished, to free its memory; a message starts it again", idleDurationWords(idleFor)), At: time.Now(),
	})
	return true
}

// wakeIdle wakes what idle reclaim froze in an agent's machine, at once;
// it says whether anything was frozen. Every way of touching an agent calls
// it: it costs a map lookup when nothing is.
func (s *Server) wakeIdle(ref string) bool {
	s.idle.mu.Lock()
	fr := s.idle.frozen[ref]
	delete(s.idle.frozen, ref)
	s.idle.mu.Unlock()
	if fr == nil {
		return false
	}
	start := time.Now()
	if err := s.idleCgroups.Thaw(fr.instance, fr.f); err != nil {
		s.logf("idle reclaim: waking %s: %v", ref, err)
	} else {
		s.logf("idle reclaim: woke %s after %s frozen, in %s", ref, time.Since(fr.at).Round(time.Second), time.Since(start).Round(time.Millisecond))
	}
	s.refreshSoon()
	return true
}

// touchIdle is an agent touched from outside its chat (a request to its
// preview): it wakes, and its idle time starts again.
func (s *Server) touchIdle(ref string) {
	s.idle.mu.Lock()
	s.idle.touched[ref] = time.Now()
	s.idle.mu.Unlock()
	s.wakeIdle(ref)
}

// viewIdle is one of an agent's views (its desktop, its terminal) opened: it
// wakes, and stays awake until the returned func closes the view.
func (s *Server) viewIdle(ref string) func() {
	s.idle.mu.Lock()
	s.idle.open[ref]++
	s.idle.mu.Unlock()
	s.wakeIdle(ref)
	return func() {
		s.idle.mu.Lock()
		defer s.idle.mu.Unlock()
		if s.idle.open[ref]--; s.idle.open[ref] <= 0 {
			delete(s.idle.open, ref)
		}
		s.idle.touched[ref] = time.Now()
	}
}

// startedIdle forgets that idle reclaim stopped an agent's machine, as it
// starts again.
func (s *Server) startedIdle(ref string) {
	s.idle.mu.Lock()
	delete(s.idle.stopped, ref)
	s.idle.mu.Unlock()
}

// forgetFrozen forgets what was frozen in a machine that is no longer
// running: stopping it ended all of it.
func (s *Server) forgetFrozen(ref string) {
	s.idle.mu.Lock()
	delete(s.idle.frozen, ref)
	s.idle.mu.Unlock()
}

// wakeAllIdle wakes every agent idle reclaim froze, as it is turned off.
func (s *Server) wakeAllIdle() {
	s.idle.mu.Lock()
	refs := make([]string, 0, len(s.idle.frozen))
	for ref := range s.idle.frozen {
		refs = append(refs, ref)
	}
	clear(s.idle.stopped)
	s.idle.mu.Unlock()
	for _, ref := range refs {
		s.wakeIdle(ref)
	}
}

// reclaimedOf is how idle reclaim holds an agent's memory (Agent.Reclaimed):
// "" for not at all.
func (s *Server) reclaimedOf(ref, machine string) string {
	s.idle.mu.Lock()
	defer s.idle.mu.Unlock()
	if _, ok := s.idle.frozen[ref]; ok && machine == "running" {
		return api.ReclaimedFrozen
	}
	if _, ok := s.idle.stopped[ref]; ok && machine == "stopped" {
		return api.ReclaimedStopped
	}
	return ""
}

// heavyHeld says whether any of an agent's heavy commands goes: that agent
// isn't idle.
func (s *Server) heavyHeld(ref string) bool {
	h := s.heavy
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.g.Running() {
		if r.Agent == ref {
			return true
		}
	}
	return false
}

// frozenWords names the biggest of the processes frozen, for the log.
func frozenWords(ps []agent.IdleProcess) string {
	if len(ps) == 0 {
		return "nothing to freeze"
	}
	var names []string
	for _, p := range ps[:min(len(ps), 4)] {
		names = append(names, fmt.Sprintf("%s %s", p.Name, agent.HumanBytes(p.RSS)))
	}
	more := ""
	if len(ps) > 4 {
		more = fmt.Sprintf(" and %d more", len(ps)-4)
	}
	return fmt.Sprintf("%d processes: %s%s", len(ps), strings.Join(names, ", "), more)
}

// onPool says a's machine is a pool's pod rather than one of this machine's.
func onPool(a state.Agent) bool {
	_, ok := agent.PoolOf(a)
	return ok
}
