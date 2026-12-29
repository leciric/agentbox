package daemon

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// Where agents' time goes: the daemon feeds the meter (internal/meter) what
// the chats do and a sample a minute from the usage loop, and answers GET
// …/resource-time. Only agents with a machine on this host are measured: a
// pool agent's cgroup is its runner's. And only those in the chat, which tells
// of their turns: a terminal agent's work would all look idle.

// Why an agent isn't measured. The app knows these words, to translate them.
const (
	notMeasuredPool     = "pool agents aren't measured"
	notMeasuredTerminal = "terminal agents aren't measured"
)

// notMeasured is why a isn't measured, "" when it is.
func notMeasured(a state.Agent) string {
	switch {
	case onPool(a):
		return notMeasuredPool
	case a.Interface == state.InterfaceCLI:
		return notMeasuredTerminal
	}
	return ""
}

// measureAgent is the chat's Activity.
func (s *Server) measureAgent(a state.Agent, e meter.Event) {
	if a.IsLead() {
		return
	}
	// The end of a turn that ran as the agent went to the terminal still
	// counts: without it, the turn would never be over.
	if why := notMeasured(a); why != "" && (why != notMeasuredTerminal || e.Kind != meter.TurnEnd) {
		return
	}
	s.meter.Event(meterTarget(a), e)
}

// measurePause tells the meter that a's machine was paused, or resumed, in a
// turn or between two.
func (s *Server) measurePause(a state.Agent, paused bool) {
	kind := meter.PauseEnd
	if paused {
		kind = meter.PauseBegin
	}
	s.measureAgent(a, meter.Event{Kind: kind, At: time.Now()})
}

func meterTarget(a state.Agent) meter.Target {
	return meter.Target{ID: a.ID, Project: a.Project, Name: a.Name, Instance: a.Instance}
}

// meterTick samples the running agents and the VM, once every meter.Every
// however often the usage loop ticks. It reads cgroup files, never Incus.
func (s *Server) meterTick(ctx context.Context, now time.Time) {
	// The loop's ticks drift: a little under the interval is the interval.
	if now.Sub(s.meterTicked) < meter.Every-5*time.Second {
		return
	}
	s.meterTicked = now
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		s.logf("resource time: %v", err)
		return
	}
	var running []meter.Target
	for _, a := range agents {
		if a.IsLead() || notMeasured(a) != "" {
			continue
		}
		if up, frozen := agent.MachineRunning(a.Instance); up && !frozen {
			running = append(running, meterTarget(a))
		}
	}
	s.meter.Tick(now, running)
}

// resourceRequest reads since, until and top, and writes what the meter has
// measured so far, so it counts.
func (s *Server) resourceRequest(r *http.Request) (state.ResourceFilter, int, error) {
	now := time.Now()
	q := r.URL.Query()
	f := state.ResourceFilter{Until: now}
	for name, to := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		raw := strings.TrimSpace(q.Get(name))
		if raw == "" {
			continue
		}
		at, err := parseSince(raw, now)
		if err != nil {
			return f, 0, err
		}
		*to = at
	}
	top := timingTop
	if raw := q.Get("top"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return f, 0, errors.New("top is how many of the calls that waited most to list: a whole number over 0")
		}
		top = min(n, maxTimingTop)
	}
	s.meter.Flush()
	if err := s.store.FlushTiming(r.Context()); err != nil {
		s.logf("resource time: %v", err)
	}
	return f, top, nil
}

func (s *Server) agentResourceTime(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	f, top, err := s.resourceRequest(r)
	if err != nil {
		return err
	}
	f.Project, f.AgentID = a.Project, a.ID
	sums, calls, err := s.resourceRows(r.Context(), f, top)
	if err != nil {
		return err
	}
	out := api.AgentResourceReport{Since: sinceOf(f), Until: f.Until, Commands: calls}
	out.AgentResourceTime = agentResourceTimeOf(a.Project, a.Name, addResourceTimes(sums))
	out.NotMeasured = notMeasured(a)
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) projectResourceTime(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	f, top, err := s.resourceRequest(r)
	if err != nil {
		return err
	}
	f.Project = project
	sums, calls, err := s.resourceRows(r.Context(), f, top)
	if err != nil {
		return err
	}
	agents, err := s.store.Agents(r.Context(), project)
	if err != nil {
		return err
	}
	out := api.ProjectResourceReport{Project: project, Since: sinceOf(f), Until: f.Until, Commands: calls,
		Agents: projectAgentTimes(project, agents, sums)}
	for _, a := range out.Agents {
		addSplit(&out.Split, a.Split)
	}
	out.Stalls = stallsOf(addResourceTimes(sums))
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) vmResourceTime(w http.ResponseWriter, r *http.Request) error {
	f, top, err := s.resourceRequest(r)
	if err != nil {
		return err
	}
	sums, calls, err := s.resourceRows(r.Context(), f, top)
	if err != nil {
		return err
	}
	f.VM = true
	vm, err := s.store.ResourceSums(r.Context(), f)
	if err != nil {
		return err
	}
	total := addResourceTimes(vm)
	out := api.VMResourceReport{Since: sinceOf(f), Until: f.Until, Commands: calls, Stalls: stallsOf(total)}
	if total.StealMeasured > 0 {
		steal := total.Steal.Milliseconds()
		out.StealMS, out.StealMeasuredMS = &steal, total.StealMeasured.Milliseconds()
	}
	for _, r := range sums {
		addSplit(&out.Agents, splitOf(r))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) resourceRows(ctx context.Context, f state.ResourceFilter, top int) ([]state.ResourceTime, []api.ResourceCall, error) {
	sums, err := s.store.ResourceSums(ctx, f)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.store.ResourceCalls(ctx, f, top)
	if err != nil {
		return nil, nil, err
	}
	calls := make([]api.ResourceCall, 0, len(rows))
	for _, c := range rows {
		calls = append(calls, api.ResourceCall{Project: c.Project, Agent: c.Agent, Tool: c.Tool, Command: c.Command,
			At: c.At, MS: c.Wall.Milliseconds(), WaitMS: c.Waited.Milliseconds(),
			CPUMS: c.CPU.Milliseconds(), DiskMS: c.IO.Milliseconds(), MemoryMS: c.Memory.Milliseconds()})
	}
	return sums, calls, nil
}

// projectAgentTimes is each agent of a project: those it has, measured or
// not, and those it had that have time in the range. By id: a removed agent's
// name may have been taken since.
func projectAgentTimes(project string, agents []state.Agent, sums []state.ResourceTime) []api.AgentResourceTime {
	byID := map[string]state.ResourceTime{}
	for _, r := range sums {
		byID[r.AgentID] = r // one each (ResourceSums)
	}
	out := []api.AgentResourceTime{}
	for _, a := range agents {
		if a.IsLead() {
			continue
		}
		t := agentResourceTimeOf(project, a.Name, byID[a.ID])
		t.NotMeasured = notMeasured(a)
		out = append(out, t)
		delete(byID, a.ID)
	}
	// In the sums' order, so namesakes don't swap places between calls.
	for _, r := range sums {
		if _, gone := byID[r.AgentID]; gone {
			t := agentResourceTimeOf(project, r.Agent, r)
			t.Removed = true
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b api.AgentResourceTime) int { return strings.Compare(a.Agent, b.Agent) })
	return out
}

func sinceOf(f state.ResourceFilter) *time.Time {
	if f.Since.IsZero() {
		return nil
	}
	return &f.Since
}

func addResourceTimes(rows []state.ResourceTime) (t state.ResourceTime) {
	stall := func(to *state.ResourceStall, s state.ResourceStall) {
		to.Some, to.Full, to.Measured = to.Some+s.Some, to.Full+s.Full, to.Measured+s.Measured
	}
	for _, r := range rows {
		t.Model, t.Compute, t.ResourceWait = t.Model+r.Model, t.Compute+r.Compute, t.ResourceWait+r.ResourceWait
		t.Waiting, t.Idle, t.Unmeasured = t.Waiting+r.Waiting, t.Idle+r.Idle, t.Unmeasured+r.Unmeasured
		t.Steal, t.StealMeasured = t.Steal+r.Steal, t.StealMeasured+r.StealMeasured
		stall(&t.CPU, r.CPU)
		stall(&t.IO, r.IO)
		stall(&t.Memory, r.Memory)
	}
	return t
}

func agentResourceTimeOf(project, name string, t state.ResourceTime) api.AgentResourceTime {
	return api.AgentResourceTime{Project: project, Agent: name, Split: splitOf(t), Stalls: stallsOf(t)}
}

// splitOf is t in milliseconds. MeasuredMS is what the parts add up to, so
// that they are exactly all of it.
func splitOf(t state.ResourceTime) api.ResourceSplit {
	s := api.ResourceSplit{ModelMS: t.Model.Milliseconds(), ComputeMS: t.Compute.Milliseconds(),
		ResourceWaitMS: t.ResourceWait.Milliseconds(), WaitingMS: t.Waiting.Milliseconds(), IdleMS: t.Idle.Milliseconds(),
		UnmeasuredMS: t.Unmeasured.Milliseconds()}
	s.MeasuredMS = s.ModelMS + s.ComputeMS + s.ResourceWaitMS + s.WaitingMS + s.IdleMS
	return s
}

func addSplit(to *api.ResourceSplit, s api.ResourceSplit) {
	to.ModelMS += s.ModelMS
	to.ComputeMS += s.ComputeMS
	to.ResourceWaitMS += s.ResourceWaitMS
	to.WaitingMS += s.WaitingMS
	to.IdleMS += s.IdleMS
	to.MeasuredMS += s.MeasuredMS
	to.UnmeasuredMS += s.UnmeasuredMS
}

func stallsOf(t state.ResourceTime) api.ResourceStalls {
	of := func(s state.ResourceStall) *api.ResourceStall {
		if s.Measured == 0 {
			return nil
		}
		return &api.ResourceStall{SomeMS: s.Some.Milliseconds(), FullMS: s.Full.Milliseconds(), MeasuredMS: s.Measured.Milliseconds()}
	}
	return api.ResourceStalls{CPU: of(t.CPU), Disk: of(t.IO), Memory: of(t.Memory)}
}
