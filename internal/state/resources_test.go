package state_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/state"
)

func TestResourceRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	hour := time.Now().Truncate(time.Hour)
	old := hour.Add(-state.KeepTiming - time.Hour)
	row := state.ResourceTime{Project: "acme", Agent: "agent-1", AgentID: "id1", Hour: hour, Model: time.Second,
		CPU: state.ResourceStall{Full: time.Millisecond, Measured: time.Second}}
	vm := state.ResourceTime{Hour: hour, Steal: time.Second, StealMeasured: time.Minute}
	gone := row
	gone.Hour, gone.AgentID = old, "old"
	st.RecordResources([]state.ResourceTime{row, row, vm, gone}, []state.ResourceCall{
		{Project: "acme", Agent: "agent-1", AgentID: "id1", Command: "a", At: hour, Waited: 6 * time.Second},
		{Project: "acme", Agent: "agent-1", AgentID: "id1", Command: "b", At: hour, Waited: 9 * time.Second},
		{Project: "acme", Agent: "agent-1", AgentID: "id1", Command: "old", At: old, Waited: time.Hour},
	})
	if err := st.FlushTiming(ctx); err != nil {
		t.Fatal(err)
	}
	sums, err := st.ResourceSums(ctx, state.ResourceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 1 || sums[0].Model != 2*time.Second || sums[0].CPU.Full != 2*time.Millisecond || sums[0].AgentID != "id1" {
		t.Errorf("sums = %+v", sums)
	}
	vms, err := st.ResourceSums(ctx, state.ResourceFilter{VM: true})
	if err != nil || len(vms) != 1 || vms[0].Steal != time.Second {
		t.Errorf("vm = %+v, %v", vms, err)
	}
	calls, err := st.ResourceCalls(ctx, state.ResourceFilter{Project: "acme"}, 1)
	if err != nil || len(calls) != 1 || calls[0].Command != "b" || calls[0].Waited != 9*time.Second {
		t.Errorf("calls = %+v, %v", calls, err)
	}
}

func TestAFailedWriteKeepsItsResourceRows(t *testing.T) {
	t.Parallel()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	failing, cancel := context.WithCancel(context.Background())
	cancel()
	hour := time.Now().Truncate(time.Hour)
	st.RecordResources([]state.ResourceTime{{Project: "acme", Agent: "agent-1", AgentID: "id1", Hour: hour, Model: time.Second}},
		[]state.ResourceCall{{Project: "acme", Agent: "agent-1", AgentID: "id1", Command: "a", At: hour, Waited: 6 * time.Second}})
	// Failing on the resource rows themselves, then on the timing ones
	// written before them.
	if err := st.FlushTiming(failing); err == nil {
		t.Fatal("a write with no time to happen in succeeded")
	}
	st.RecordTiming(state.TimingRow{Kind: state.TimingTurn, At: hour})
	if err := st.FlushTiming(failing); err == nil {
		t.Fatal("a write with no time to happen in succeeded")
	}
	if err := st.FlushTiming(context.Background()); err != nil {
		t.Fatal(err)
	}
	sums, err := st.ResourceSums(context.Background(), state.ResourceFilter{})
	if err != nil || len(sums) != 1 || sums[0].Model != time.Second {
		t.Errorf("sums = %+v, %v", sums, err)
	}
	calls, err := st.ResourceCalls(context.Background(), state.ResourceFilter{}, 5)
	if err != nil || len(calls) != 1 {
		t.Errorf("calls = %+v, %v", calls, err)
	}
}

// The calls listed are of the same hours as the time added up.
func TestResourceCallsCoverTheSameHoursAsTheSums(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	hour := time.Now().Truncate(time.Hour)
	st.RecordResources(nil, []state.ResourceCall{
		{AgentID: "id1", Command: "in", At: hour.Add(30 * time.Minute), Waited: time.Second},
		{AgentID: "id1", Command: "next", At: hour.Add(time.Hour), Waited: time.Second},
	})
	if err := st.FlushTiming(ctx); err != nil {
		t.Fatal(err)
	}
	for _, f := range []state.ResourceFilter{{Since: hour.Add(45 * time.Minute), Until: hour.Add(time.Hour)}, {Since: hour, Until: hour.Add(15 * time.Minute)}} {
		calls, err := st.ResourceCalls(ctx, f, 5)
		if err != nil || len(calls) != 1 || calls[0].Command != "in" {
			t.Errorf("%v to %v: calls = %+v, %v", f.Since, f.Until, calls, err)
		}
	}
}
