package daemon

import (
	"context"
	"fmt"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// The stall watch: an agent whose turn is running but no longer getting
// anywhere. Its chat says "running" until the turn's prompt is answered or the
// adapter's output closes, and an adapter behind a hung `incus exec`, in a
// frozen or unreachable machine, or wedged on its own, does neither — so the
// agent went on looking busy, its dot green, and the lead's recheck, which
// only looks at idle agents, never brought it up.
//
// A turn is stalled once, for stallAfter, nothing has shown it getting on:
//
//   - nothing from its adapter: every ACP message it sends while the turn
//     runs, a subagent's included, restarts the turn's clock (chat.Progress);
//   - and, while one of its tool calls runs (a subagent's counts, and is
//     named in the notice: one hung in a background subagent showed as no
//     call at all), no work on its machine either:
//     a build or a test suite can rightly run for longer than stallAfter
//     with nothing to say, and its CPU is what shows it working. That is read
//     from the machine's cgroup, not from Incus, so it answers when incusd
//     doesn't. With no tool call running, CPU proves nothing: whatever the
//     machine runs beside the AI tool — a browser, a dev server — keeps it
//     busy while the tool itself is stuck.
//
// A turn waiting on a person — a permission request, a question or a
// credential request — is never stalled, nor is one on a paused machine. A
// stalled turn is marked on the chat's session (ChatSession.StalledSince),
// which the app shows instead of "Working", and the project's chat is woken
// with a line naming the agent. The mark comes off the moment the turn shows
// progress again, and nothing that runs is stopped or killed: a false alarm
// costs the lead a look, where a wrong kill would cost the agent its work.
//
// A turn with nothing running at all, no tool call, subagent or command in
// the background, has nothing to kill: it waits for a model that doesn't
// answer. The chat says so after quietAfter (ChatSession.QuietSince), the log
// says all that is known of it, and after stallAfter the turn is stopped and
// carried on (chat.CarryOnSilent). Only when that can't be is it stalled.
// A lead's silent turn is carried on the same way; its tool calls run on the
// host, whose CPU says nothing, so they are left alone.
//
// And a turn that waits for the user is nobody's stall, but it is time lost
// all the same when the user doesn't know: once it has waited waitTellAfter,
// on a permission request or one for a credential, the project's chat is told
// (tellWaits).

const (
	// stallAfter is how long a turn may go without progress. Claude Code's
	// and OpenCode's shell tools stop a command after ten minutes at most,
	// and the model streams every step it takes, so a healthy turn is never
	// silent for that long; the rest is room for the quiet a tool leaves
	// running — an automatic compaction, the API's own retries.
	stallAfter = 15 * time.Minute
	// quietAfter is how long the model may say nothing, with nothing
	// running, before the chat and the log say so.
	quietAfter = 5 * time.Minute
	// waitTellAfter is how long a request may wait for the user before the
	// project's chat is told that the agent stands still.
	waitTellAfter = 5 * time.Minute
	// stallInterval is how often the watch looks, and so what each CPU
	// reading is taken over.
	stallInterval = time.Minute
	// stallBusyCPU is the share of one core, over a stallInterval, that
	// counts as the machine doing work: well above what an idle Node process
	// and a shell use, well below any build, test or install.
	stallBusyCPU = 0.05
)

// stallTrack is what the watch keeps about one agent's turn between looks.
type stallTrack struct {
	turn   string
	cpu    time.Duration   // the machine's CPU time at the last reading
	cpuAt  time.Time       // when that was; zero when it couldn't be read
	busyAt time.Time       // when the machine was last seen working, this turn
	told   map[string]bool // what was said of the turn once, and need not be again
}

// watchStalls looks for stalled turns every stallInterval.
func (s *Server) watchStalls(ctx context.Context) {
	ticker := time.NewTicker(stallInterval)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			if slept(last, now) {
				// Every turn's silence would count the sleep, and look
				// stalled at once: they all start over.
				s.logf("stall watch: nothing ran on this machine for %s, until now: it slept, or was stopped or starved", shortDuration(now.Sub(last)))
				s.chat.Slept(last, now)
			}
			last = now
			s.checkStalls(ctx, now)
			last = time.Now()
		}
	}
}

// slept reports whether so much more than stallInterval went by between two
// looks that this machine can't have been running.
func slept(last, now time.Time) bool { return now.Sub(last) >= 3*stallInterval }

// stallFrom is when a turn last showed progress: what its adapter last sent,
// or, while a tool call runs, when its machine was last seen working, if that
// is later.
func stallFrom(p chat.Progress, busyAt time.Time) time.Time {
	if p.ToolRunning && busyAt.After(p.LastProgress) {
		return busyAt
	}
	return p.LastProgress
}

// checkStalls does one look, as of now. It asks nothing of Incus: the agents
// come from the state database and each machine's CPU from its cgroup, so the
// watch goes on when incusd hangs, which is one of the things it is for.
func (s *Server) checkStalls(ctx context.Context, now time.Time) {
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		s.logf("stall watch: %v", err)
		return
	}
	asking := map[string][]state.Question{} // the questions waiting, by ref
	silent := 0                             // turns the model has left without an answer
	read := map[string]bool{}               // projects whose questions were read
	turns := map[string]bool{}
	for _, a := range agents {
		ref := a.Ref()
		p, ok := s.chat.Progress(ref)
		if !ok {
			continue
		}
		turns[ref] = true
		busyAt := s.machineBusyAt(ref, a.Instance, p.Turn, now)
		if !read[a.Project] {
			read[a.Project] = true
			if questions, err := s.store.Questions(ctx, a.Project, true); err == nil {
				for _, q := range questions {
					if q.Waiting() {
						asking[q.Ref()] = append(asking[q.Ref()], q)
					}
				}
			}
		}
		if a.IsLead() && p.ToolRunning {
			continue
		}
		s.tellWaits(ctx, a, p, asking[ref], now)
		from := stallFrom(p, busyAt)
		free := !p.Waiting && len(asking[ref]) == 0 && a.PausedAt.IsZero()
		quiet := free && !p.ToolRunning && !p.Starting && now.Sub(from) >= quietAfter
		if quiet {
			silent++
		}
		switch {
		case quiet && p.Quiet == nil:
			if s.chat.SetQuiet(a, p.Turn, &from) {
				s.logSilence(ref, p, from, now)
			}
		case !quiet && p.Quiet != nil:
			s.chat.SetQuiet(a, p.Turn, nil)
		}
		stalled := free && now.Sub(from) >= stallAfter
		if stalled && quiet {
			carried, why := s.chat.CarryOnSilent(a, p.Turn, stallAfter)
			if carried {
				s.captureEvent(ctx, a.Project, a.Name, "agent_silent_turn_resumed", map[string]any{
					"quiet_minutes": int(now.Sub(from) / time.Minute), "turn_minutes": int(now.Sub(p.StartedAt) / time.Minute),
				}, "")
				continue
			}
			if s.firstTold(ref, "left") {
				s.logf("stall watch: %s's silent turn is left as it is: %s", ref, why)
			}
		}
		if a.IsLead() {
			continue // nobody above it to tell
		}
		switch {
		case stalled && p.Stalled == nil:
			if s.chat.SetStalled(a, p.Turn, &from) {
				s.agentStalled(ctx, a, p, from, now)
			}
		case !stalled && p.Stalled != nil:
			if s.chat.SetStalled(a, p.Turn, nil) {
				s.logf("stall watch: %s is getting on again", ref)
			}
		}
	}
	if silent > 1 && silent != s.silentTurns {
		s.logf("stall watch: %d of %d running turns are silent at once, which points at the network or the provider rather than any of them", silent, len(turns))
	}
	s.silentTurns = silent
	s.mu.Lock()
	for ref := range s.stalls {
		if !turns[ref] {
			delete(s.stalls, ref)
		}
	}
	s.mu.Unlock()
}

// logSilence says in the log all that is known of a turn that just went
// quiet, so that what it waited for can be told afterwards.
func (s *Server) logSilence(ref string, p chat.Progress, from, now time.Time) {
	doing, stderr := s.chat.Doing(ref)
	line := fmt.Sprintf("stall watch: %s has said nothing for %s, %s into its turn, with no known reason: %s",
		ref, shortDuration(now.Sub(from)), shortDuration(now.Sub(p.StartedAt)), doing)
	if stderr != "" {
		line += "; last on its AI tool's stderr: " + headWords(stderr, 200)
	}
	s.logf("%s", line)
}

// tellWaits tells the project's chat, once for each, that an agent has stood
// still for waitTellAfter for want of the user's answer: to a permission
// request, or to one for a credential. The user has a card for either, and a
// push on their phone, but may be looking at neither, and the chat is where
// somebody can say so, or plan around it. A question of the agent's own woke
// the chat as it was asked.
func (s *Server) tellWaits(ctx context.Context, a state.Agent, p chat.Progress, asked []state.Question, now time.Time) {
	if a.IsLead() {
		return
	}
	type waiting struct {
		id, what string
		since    time.Time
	}
	var waits []waiting
	if p.Waiting && !p.WaitingSince.IsZero() {
		waits = append(waits, waiting{"permission " + p.WaitingSince.String(), "a permission request (" + p.WaitingFor + ")", p.WaitingSince})
	}
	for _, q := range asked {
		if q.Credential() && !s.leadManaged(ctx, q) {
			waits = append(waits, waiting{q.ID, credentialWanted(q), q.CreatedAt})
		}
	}
	for _, w := range waits {
		if now.Sub(w.since) < waitTellAfter {
			continue
		}
		if s.firstTold(a.Ref(), w.id) {
			s.logf("stall watch: %s has waited %s for the user: %s", a.Ref(), shortDuration(now.Sub(w.since)), w.what)
			s.stallTell(ctx, a, waitNotice(a, w.what, now.Sub(w.since)))
		}
	}
}

// firstTold reports whether what hasn't been told yet of ref's running turn,
// and notes that it has been now.
func (s *Server) firstTold(ref, what string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.stalls[ref]
	if t == nil || t.told[what] {
		return false
	}
	if t.told == nil {
		t.told = map[string]bool{}
	}
	t.told[what] = true
	return true
}

// waitNotice is what the project's chat is told about an agent that waits for
// the user.
func waitNotice(a state.Agent, what string, long time.Duration) string {
	name := a.Name
	if a.Title != "" {
		name = fmt.Sprintf("%s (%q)", a.Name, a.Title)
	}
	return fmt.Sprintf("[waiting] %s has stood still for %s, waiting for the user to answer: %s. "+
		"Only the user can answer it, on its card in this chat or the agent's; you can't. Tell the user in one line what waits, "+
		"and don't count on this agent until they have.", name, shortDuration(long), what)
}

// machineBusyAt reads the machine's CPU time and says when, during this turn,
// the machine was last seen working: using at least stallBusyCPU of a core
// since the previous reading. Zero means not once yet.
func (s *Server) machineBusyAt(ref, instance, turn string, now time.Time) time.Time {
	used, ok := s.cpuTime(instance)
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.stalls[ref]
	if t == nil || t.turn != turn {
		t = &stallTrack{turn: turn}
		s.stalls[ref] = t
	}
	if ok && !t.cpuAt.IsZero() && used >= t.cpu {
		if elapsed := now.Sub(t.cpuAt); elapsed > 0 && float64(used-t.cpu) >= stallBusyCPU*float64(elapsed) {
			t.busyAt = now
		}
	}
	if ok {
		t.cpu, t.cpuAt = used, now
	} else {
		t.cpuAt = time.Time{}
	}
	return t.busyAt
}

// agentStalled acts on a turn that has just been found stalled: the log, the
// project's memory and the agent's own thread say so, and the project's chat
// is woken to look at it.
func (s *Server) agentStalled(ctx context.Context, a state.Agent, p chat.Progress, from, now time.Time) {
	quiet := now.Sub(from)
	running, _ := s.chat.Doing(a.Ref())
	if p.ToolRunning {
		running = "running " + p.RunningTool
	}
	s.logf("stall watch: %s has made no progress for %s, %s into its turn (%s)",
		a.Ref(), shortDuration(quiet), shortDuration(now.Sub(p.StartedAt)), running)
	s.captureEvent(ctx, a.Project, a.Name, "agent_stalled", map[string]any{
		"quiet_minutes": int(quiet / time.Minute), "turn_minutes": int(now.Sub(p.StartedAt) / time.Minute), "tool_running": p.ToolRunning, "tool": p.RunningTool,
	}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
		Kind: api.AgentStalled, Summary: "No progress for " + shortDuration(quiet), At: now,
	})
	s.stallTell(ctx, a, stallNotice(a, p, from, now))
}

// stallNotice is what the project's chat is told about a stalled agent.
func stallNotice(a state.Agent, p chat.Progress, from, now time.Time) string {
	name := a.Name
	if a.Title != "" {
		name = fmt.Sprintf("%s (%q)", a.Name, a.Title)
	}
	silent := "its AI tool has sent nothing"
	if p.Starting {
		silent = "its AI tool hasn't finished starting"
	}
	if p.ToolRunning {
		silent = "a tool call is running, but its AI tool has sent nothing and its machine has done no work"
		if p.RunningTool != "" {
			silent = fmt.Sprintf("a tool call is running (%s), but its AI tool has sent nothing and its machine has done no work", p.RunningTool)
		}
	}
	return fmt.Sprintf("[stall] %s looks stuck: its turn has run %s, and for the last %s %s. "+
		"Its machine may be locked up or out of reach (Incus hung, the machine frozen), or its AI tool wedged. "+
		"Look with read_agent. A message to it won't get through while the turn is stuck: if it stays stuck, tell the user, "+
		"who can stop the turn from its chat or restart the agent. Never retire it with uncommitted or unpushed work.",
		name, shortDuration(now.Sub(p.StartedAt)), shortDuration(now.Sub(from)), silent)
}

// agentLost acts on an agent whose AI tool exited in the middle of a turn —
// killed (exit status 137 or 143), crashed, or cut off along with its machine.
// The turn has failed, so the agent no longer looks busy, but it looks idle
// rather than stopped, and it stopped in the middle of its work: the project's
// chat is woken to see to it, the way it is for a stall.
func (s *Server) agentLost(a state.Agent, why string) {
	if s.stopExpected(a.Ref()) {
		// Cut off along with its machine, which somebody stopped on purpose
		// (expectStop): nobody needs to see to it.
		s.logf("%s: its AI tool exited as it was stopped on purpose: %s", a.Ref(), headWords(why, 200))
		return
	}
	if s.poolTurnLost(a, why) {
		// Its pool machine is going: the machine's replacement carries the
		// turn on (poolreplace.go).
		return
	}
	s.turnLost(a, why)
}

// turnLost is agentLost for a turn nobody else will carry on.
func (s *Server) turnLost(a state.Agent, why string) {
	s.recordError(errAdapterCrashed, a.AI, s.lostClass(a, why), s.errorReason(why, agentNames(a)...))
	s.setOutcome(a, api.AgentOutcomeFailed, headWords(why, 200))
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.runCtx), 30*time.Second)
	defer cancel()
	s.captureEvent(ctx, a.Project, a.Name, "agent_chat_lost", map[string]any{"why": why}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
		Kind: api.AgentChatLost, Outcome: api.AgentOutcomeFailed, Summary: headWords(why, 200), At: time.Now(),
	})
	resumed := s.resumeLost(a)
	s.stallTell(ctx, a, lostNotice(a, why, resumed))
}

// lostResumeEvery is how often an agent's lost turn is resumed by itself: once
// gets it past a stall that broke its connection; a tool that dies again
// soon after is left for the project's chat to see to.
const lostResumeEvery = 30 * time.Minute

// resumeLost carries on a's lost turn, unless one of its turns was already
// resumed so in the last lostResumeEvery, and reports whether it will.
func (s *Server) resumeLost(a state.Agent) bool {
	s.lostMu.Lock()
	if s.lostResumed == nil {
		s.lostResumed = map[string]time.Time{}
	}
	if last, ok := s.lostResumed[a.Ref()]; ok && time.Since(last) < lostResumeEvery {
		s.lostMu.Unlock()
		return false
	}
	s.lostResumed[a.Ref()] = time.Now()
	s.lostMu.Unlock()
	time.Sleep(s.lostResumeDelay)
	ok, err := s.chat.ResumeLost(a)
	if err != nil {
		s.logf("chat %s: resuming its lost turn: %v", a.Ref(), err)
	}
	return ok
}

// lostNotice is what the project's chat is told about an agent whose AI tool
// exited mid-turn.
func lostNotice(a state.Agent, why string, resumed bool) string {
	name := a.Name
	if a.Title != "" {
		name = fmt.Sprintf("%s (%q)", a.Name, a.Title)
	}
	if resumed {
		return fmt.Sprintf("[chat lost] %s stopped in the middle of its turn: %s. AgentBox started its AI tool again and resumed the turn once; "+
			"look with read_agent that it carries on. If it stops again it is left stopped, for you to see to.",
			name, headWords(why, 300))
	}
	return fmt.Sprintf("[chat lost] %s stopped in the middle of its turn: %s. Nothing is running on it now. "+
		"Look with read_agent; tell_agent starts its AI tool again with your message, to carry on from where it stopped.",
		name, headWords(why, 300))
}
