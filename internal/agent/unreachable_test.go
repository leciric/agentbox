package agent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// With its hub out of reach, a pool agent is neither placed again nor moved
// here: both would leave behind what its runner hasn't pushed.
func TestUnreachablePoolAgentKeepsItsMachine(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  query) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
  list) echo '[]' ;;
esac`))
	ctx := context.Background()
	pools := pool.File(f.m.Paths.Config)
	// Nothing listens there: refused at once.
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: "http://127.0.0.1:1", Token: hubapi.PoolTokenPrefix + "t"}); err != nil {
		t.Fatal(err)
	}
	f.m.Pools = &pool.Runtime{PoolsFile: pools}
	f.m.Runtime = agentrt.Placed{Local: f.m.Runtime, Remote: f.m.Pools}
	a := state.Agent{
		Project: "hello-stack", Name: "away", Instance: "ab-hello-stack-away", AI: "none", Branch: "agentbox/away",
		Placement: "pool:team", PoolPlacement: "plc_1", Worktree: "/workspace/app", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := f.st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	f.m.Pools.Add(a.Instance, pool.Machine{Pool: "team", Placement: "plc_1"})

	if _, err := f.m.Start(ctx, a); !errors.Is(err, agentrt.ErrUnreachable) {
		t.Errorf("Start = %v, want it refused as unreachable", err)
	}
	if _, err := f.m.Move(ctx, a, pool.Local); !errors.Is(err, agentrt.ErrUnreachable) {
		t.Errorf("Move = %v, want it refused as unreachable", err)
	}
	if got, err := f.st.Agent(ctx, a.Project, a.Name); err != nil || got.PoolPlacement != "plc_1" || got.Placement != "pool:team" {
		t.Errorf("the agent is %+v, %v; want it where it was", got, err)
	}
	if m, _ := f.m.Pools.Machine(a.Instance); m.Placement != "plc_1" {
		t.Errorf("its machine holds %q", m.Placement)
	}
	for _, rt := range []agentrt.Runtime{f.m.Runtime, agentrt.Placed{Local: agentrt.Incus{Client: fakeIncus(t, `echo '[]'`)}, Remote: failingList{}}} {
		f.m.Runtime = rt
		if list, err := f.m.List(ctx, a.Project); err != nil || len(list) != 1 || list[0].State != "unknown" || !list[0].Unreachable {
			t.Errorf("List = %+v, %v; want it there, unknown and unreachable", list, err)
		}
	}
}

// failingList is a remote that can't list its machines at all.
type failingList struct{ agentrt.Remote }

func (failingList) Has(string) bool { return true }
func (failingList) Instances(context.Context) ([]incus.Instance, error) {
	return nil, errors.New("boom")
}
