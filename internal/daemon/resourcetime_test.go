package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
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
}
