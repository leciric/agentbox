package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// newPoolLostTest is a daemon with one pool agent holding the placement
// plc_1, and what its project's chat is told.
func newPoolLostTest(t *testing.T) (testDaemon, state.Agent, *[]string) {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), statefulIncus, testConfig{instances: "[]"})
	ctx := context.Background()
	if err := d.srv.store.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	a := state.Agent{
		Project: "p", Name: "a1", Instance: "ab-p-a1", AI: "none", Placement: "pool:team", PoolPlacement: "plc_1",
		Branch: "agentbox/a1", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, err := d.srv.store.Agent(ctx, "p", "a1"); err != nil || got.PoolPlacement != "plc_1" {
		t.Fatalf("stored %+v, %v", got, err)
	}
	var told []string
	d.srv.stallTell = func(_ context.Context, _ state.Agent, note string) { told = append(told, note) }
	return d, a, &told
}

func poolEvents(t *testing.T, d testDaemon, ref string) []api.AgentEvent {
	t.Helper()
	rows, err := d.srv.store.AgentEvents(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	var out []api.AgentEvent
	for _, row := range rows {
		var ev api.AgentEvent
		if json.Unmarshal(row.Data, &ev) == nil && ev.Ref == ref && (ev.Kind == api.AgentMachineReplaced || ev.Kind == api.AgentMachineLost) {
			out = append(out, ev)
		}
	}
	return out
}

// TestPoolMachineLostExhausted: past agent.ReplaceAttempts the agent stays
// stopped, holding no placement, and says why in its activity and to its
// project's chat.
func TestPoolMachineLostExhausted(t *testing.T) {
	t.Parallel()
	d, a, told := newPoolLostTest(t)
	for range agent.ReplaceAttempts {
		d.srv.pools.TryReplace(a.Instance, time.Now(), agent.ReplaceAttempts, agent.ReplaceWithin)
	}
	d.srv.poolMachineLost(a.Instance, pool.Lost{Placement: "plc_1", Why: hubapi.PoolLeftDraining, Pushed: true, Pod: "runner-x"})

	evs := poolEvents(t, d, a.Ref())
	if len(evs) != 1 || evs[0].Kind != api.AgentMachineLost || !strings.Contains(evs[0].Summary, "stays stopped") || !strings.Contains(evs[0].Summary, "runner-x") {
		t.Fatalf("events = %+v", evs)
	}
	if got, _ := d.srv.store.Agent(context.Background(), "p", "a1"); got.PoolPlacement != "" {
		t.Fatalf("an agent given up on holds %q", got.PoolPlacement)
	}
	if len(*told) != 1 || !strings.Contains((*told)[0], "[machine lost]") {
		t.Fatalf("the chat was told %q", *told)
	}
}

// TestPoolMachineLostLeftAlone: a machine that went idle, one stopped on
// purpose, and one that no longer holds the lost placement are not placed
// again, and nothing is recorded.
func TestPoolMachineLostLeftAlone(t *testing.T) {
	t.Parallel()
	d, a, told := newPoolLostTest(t)
	// Idle: nothing used it.
	d.srv.poolMachineLost(a.Instance, pool.Lost{Placement: "plc_1", Why: hubapi.PoolLeftIdle})
	// Stopped on purpose (expectStop), as a user's stop, release or
	// retire marks it.
	d.srv.expectStop(a.Ref())
	d.srv.poolMachineLost(a.Instance, pool.Lost{Placement: "plc_1", Why: hubapi.PoolLeftDraining})
	d.srv.agentBack(a.Ref())
	// Another placement than the one it holds: stopped and started since.
	d.srv.poolMachineLost(a.Instance, pool.Lost{Placement: "plc_0", Why: hubapi.PoolLeftVanished})

	if evs := poolEvents(t, d, a.Ref()); len(evs) != 0 {
		t.Fatalf("events = %+v", evs)
	}
	if got, _ := d.srv.store.Agent(context.Background(), "p", "a1"); got.PoolPlacement != "plc_1" {
		t.Fatalf("placement = %q", got.PoolPlacement)
	}
	if len(*told) != 0 {
		t.Fatalf("the chat was told %q", *told)
	}
}
