package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/state"
)

// bareRuntime is a runtime with nothing past agentrt.Runtime — no devices,
// snapshots or storage — the shape of a machine with no Incus behind it. Its
// one machine runs; a call the test doesn't expect panics on the nil Runtime.
type bareRuntime struct {
	agentrt.Runtime
	paused []string
}

func (r *bareRuntime) Instance(_ context.Context, name string) (incus.Instance, error) {
	return incus.Instance{Name: name, Status: "Running"}, nil
}

// Instances lists the machine as one an earlier release gave a GPU device,
// which DropOldLimits would take off a machine that has devices.
func (r *bareRuntime) Instances(context.Context) ([]incus.Instance, error) {
	return []incus.Instance{{Name: "ab-p-agent-01", Status: "Running", Devices: map[string]map[string]string{oldGPUDevice: {"type": "gpu"}}}}, nil
}

func (r *bareRuntime) Pause(_ context.Context, name string) error {
	r.paused = append(r.paused, name)
	return nil
}

// TestARuntimeWithoutCapabilities: on a runtime with no devices, snapshots or
// storage, what needs them fails with agentrt.ErrUnsupported and what only
// reads or tidies them has nothing to do — nothing crashes, and nothing is
// half done first.
func TestARuntimeWithoutCapabilities(t *testing.T) {
	ctx := context.Background()
	rt := &bareRuntime{}
	st := openInternalStore(t)
	m := &Manager{
		Store:       st,
		Runtime:     rt,
		AgentSocket: func(string) string { return filepath.Join(t.TempDir(), "agent.sock") },
	}
	a := state.Agent{Project: "p", Name: "agent-01", Instance: "ab-p-agent-01", Worktree: t.TempDir(), Branch: "agentbox/agent-01", AI: "claude"}
	if err := st.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}

	unsupported := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, agentrt.ErrUnsupported) {
			t.Errorf("%s = %v, want agentrt.ErrUnsupported", what, err)
		}
	}
	_, err := m.Snapshot(ctx, a, "before", true)
	unsupported("Snapshot", err)
	if len(rt.paused) > 0 {
		t.Errorf("Snapshot paused %v for a snapshot it can't take", rt.paused)
	}
	unsupported("Restore", m.Restore(ctx, a, "before"))
	_, err = m.SaveBase(ctx, a)
	unsupported("SaveBase", err)
	_, err = m.BaseBehind(ctx, Base{})
	unsupported("BaseBehind", err)
	_, err = m.MachineDisk(ctx, a)
	unsupported("MachineDisk", err)
	unsupported("EnsureAgentAPI", m.EnsureAgentAPI(ctx, a))

	if snaps, err := m.Snapshots(ctx, a); err != nil || len(snaps) > 0 {
		t.Errorf("Snapshots = %v, %v; want none", snaps, err)
	}
	if changed, err := m.DropOldLimits(ctx); err != nil || changed != 0 {
		t.Errorf("DropOldLimits = %d, %v; want nothing to change", changed, err)
	}
	if changed, err := m.ApplyGPU(ctx); err != nil || changed != 0 {
		t.Errorf("ApplyGPU = %d, %v; want nothing to change", changed, err)
	}
	host, _, err := m.Usage(ctx, time.Millisecond)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if host.PoolUsed != 0 || host.PoolTotal != 0 {
		t.Errorf("Usage's pool = %d of %d, want none", host.PoolUsed, host.PoolTotal)
	}
}
