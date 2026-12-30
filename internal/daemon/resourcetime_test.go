package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

func TestResourceTimeReports(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	store := d.srv.store
	if err := store.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []state.Agent{
		{Project: "p", Name: "agent-1"},
		{Project: "p", Name: "agent-2", Placement: "pool:gke"},
	} {
		a.ID, a.Instance, a.Status, a.CreatedAt = "id-"+a.Name, "p_"+a.Name, state.AgentReady, time.Now()
		a.AI, a.Interface = "claude", state.InterfaceChat
		a.Branch, a.Worktree = "agentbox/"+a.Name, "/workspace/"+a.Name
		if err := store.AddAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	store.RecordResources([]state.ResourceTime{
		{Project: "p", Agent: "agent-1", AgentID: "id-agent-1", Hour: now.Truncate(time.Hour),
			Model: sec(1), Compute: sec(2), ResourceWait: sec(3), Waiting: sec(4), Idle: sec(5), Unmeasured: sec(6),
			IO: state.ResourceStall{Some: sec(4), Full: sec(3), Measured: sec(15)}},
		{Hour: now.Truncate(time.Hour), Steal: sec(1), StealMeasured: sec(60),
			CPU: state.ResourceStall{Some: sec(2), Measured: sec(60)}},
	}, []state.ResourceCall{{Project: "p", Agent: "agent-1", AgentID: "id-agent-1", Tool: "Bash", Command: "go test", At: now.Add(-time.Second), Wall: sec(9), Waited: sec(6)}})

	split := api.ResourceSplit{ModelMS: 1000, ComputeMS: 2000, ResourceWaitMS: 3000, WaitingMS: 4000, IdleMS: 5000, MeasuredMS: 15000, UnmeasuredMS: 6000}
	q := api.ResourceQuery{Since: now.Add(-time.Hour)}
	a, err := d.client.AgentResourceReport(ctx, "p", "agent-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if a.Split != split || a.NotMeasured != "" || a.Stalls.Disk == nil || a.Stalls.Disk.FullMS != 3000 || a.Stalls.Memory != nil {
		t.Errorf("agent = %+v, stalls %+v", a.Split, a.Stalls)
	}
	if len(a.Commands) != 1 || a.Commands[0].Command != "go test" || a.Commands[0].WaitMS != 6000 {
		t.Errorf("commands = %+v", a.Commands)
	}
	p, err := d.client.ProjectResourceReport(ctx, "p", q)
	if err != nil {
		t.Fatal(err)
	}
	if p.Split != split || len(p.Agents) != 2 {
		t.Fatalf("project = %+v", p)
	}
	for _, at := range p.Agents {
		if (at.Agent == "agent-2") != (at.NotMeasured != "") {
			t.Errorf("%s: not measured %q", at.Agent, at.NotMeasured)
		}
	}
	vm, err := d.client.VMResourceReport(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if vm.Agents != split || vm.StealMS == nil || *vm.StealMS != 1000 || vm.Stalls.CPU == nil || vm.Stalls.CPU.SomeMS != 2000 || vm.Stalls.Disk != nil {
		t.Errorf("vm = %+v", vm)
	}
	// A removed agent had agent-1's name before it: its time isn't this one's.
	store.RecordResources([]state.ResourceTime{{Project: "p", Agent: "agent-1", AgentID: "id-gone", Hour: now.Truncate(time.Hour), Model: sec(100)}},
		[]state.ResourceCall{{Project: "p", Agent: "agent-1", AgentID: "id-gone", Command: "old", At: now.Add(-time.Second), Waited: sec(60)}})
	a, err = d.client.AgentResourceReport(ctx, "p", "agent-1", q)
	if err != nil {
		t.Fatal(err)
	}
	if a.Split != split || len(a.Commands) != 1 || a.Commands[0].Command != "go test" {
		t.Errorf("with a namesake: %+v, commands %+v", a.Split, a.Commands)
	}
	p, err = d.client.ProjectResourceReport(ctx, "p", q)
	if err != nil {
		t.Fatal(err)
	}
	var mine, gone []api.ResourceSplit
	for _, at := range p.Agents {
		switch {
		case at.Agent != "agent-1":
		case at.Removed:
			gone = append(gone, at.Split)
		default:
			mine = append(mine, at.Split)
		}
	}
	if len(mine) != 1 || mine[0] != split || len(gone) != 1 || gone[0].ModelMS != 100_000 || p.Split.ModelMS != 101_000 {
		t.Errorf("project with a namesake: %+v, agents %+v", p.Split, p.Agents)
	}
	if _, err := d.client.AgentResourceReport(ctx, "p", "nobody", q); err == nil {
		t.Error("a report of an agent there isn't")
	}

	// In the terminal it isn't measured, and what was before stays; back in
	// the chat it is again.
	for _, to := range []struct{ iface, why string }{{state.InterfaceCLI, "terminal agents aren't measured"}, {state.InterfaceChat, ""}} {
		if _, err := d.client.UpdateAgent(ctx, "p/agent-1", api.UpdateAgentRequest{Interface: &to.iface}); err != nil {
			t.Fatal(err)
		}
		a, err := d.client.AgentResourceReport(ctx, "p", "agent-1", q)
		if err != nil {
			t.Fatal(err)
		}
		if a.NotMeasured != to.why || a.Split != split {
			t.Errorf("%s: not measured %q, split %+v", to.iface, a.NotMeasured, a.Split)
		}
		p, err := d.client.ProjectResourceReport(ctx, "p", q)
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range p.Agents {
			want := to.why
			if at.Agent == "agent-2" {
				want = notMeasuredPool
			} else if at.Removed {
				want = ""
			}
			if at.NotMeasured != want {
				t.Errorf("%s: the project says %s (removed %v) isn't measured for %q, want %q", to.iface, at.Agent, at.Removed, at.NotMeasured, want)
			}
		}
	}
}

// An agent that goes to the terminal in mid-turn has that turn's time and no
// more, until it is back in the chat.
func TestAnAgentSwitchedToTheTerminalIsNotMeasuredThere(t *testing.T) {
	t.Parallel()
	var got state.ResourceTime
	var boot time.Duration
	s := &Server{meter: meter.New(func(rows []state.ResourceTime, _ []state.ResourceCall) {
		for _, r := range rows {
			got.Add(r)
		}
	})}
	s.meter.Boot = func() time.Duration { return boot }
	s.meter.VM = func() (meter.VMReading, bool) { return meter.VMReading{}, false }
	s.meter.Read = func(string) (agent.AgentStalls, bool) {
		return agent.AgentStalls{Cgroup: 1, CPU: &agent.Stall{}, IO: &agent.Stall{}, Memory: &agent.Stall{}}, true
	}
	a := state.Agent{ID: "id", Project: "p", Name: "agent-1", Instance: "p_agent-1", Role: state.RoleWorker}
	tell := func(at int, iface string, kind meter.Kind) {
		boot = time.Duration(at) * time.Second
		a.Interface = iface
		s.measureAgent(a, meter.Event{Kind: kind, At: time.Now(), ID: "x"})
	}
	tell(0, state.InterfaceChat, meter.TurnBegin)
	tell(10, state.InterfaceCLI, meter.TurnEnd) // 10 model
	s.meter.Forget(a.ID)
	tell(20, state.InterfaceCLI, meter.TurnBegin)
	tell(30, state.InterfaceCLI, meter.PauseEnd)
	tell(100, state.InterfaceChat, meter.TurnBegin)
	tell(105, state.InterfaceChat, meter.TurnEnd) // 5 model
	s.meter.Flush()
	if got.Model != 15*time.Second || got.Idle != 0 || got.Unmeasured != 0 {
		t.Errorf("model %v, idle %v, unmeasured %v; want 15s of model alone", got.Model, got.Idle, got.Unmeasured)
	}
}
