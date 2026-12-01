package pool_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/pool"
)

// TestPlacedRoutesByMachine checks that a Placed runtime sends a pool's
// machines to the pool and the rest to Incus, and that what a pool's machines
// can't do is refused rather than tried on Incus.
func TestPlacedRoutesByMachine(t *testing.T) {
	ctx := context.Background()
	remote := &pool.Runtime{PoolsFile: pool.File(t.TempDir())}
	remote.Add("ab-pool", pool.Machine{Pool: "team"})
	rt := agentrt.Placed{Local: agentrt.Incus{Client: incus.Client{Bin: filepath.Join(t.TempDir(), "no-incus")}}, Remote: remote}

	if !agentrt.IsRemote(rt, "ab-pool") || agentrt.IsRemote(rt, "ab-local") {
		t.Fatal("IsRemote doesn't tell the pool's machine from Incus'")
	}
	if _, ok := agentrt.IncusOf(rt); !ok {
		t.Fatal("IncusOf doesn't see Incus behind Placed")
	}
	if _, ok := agentrt.PortsOf(rt, "ab-pool"); !ok {
		t.Fatal("a pool's machine has no ports")
	}
	if _, ok := agentrt.PortsOf(rt, "ab-local"); ok {
		t.Fatal("an Incus machine has ports")
	}
	// Holding no placement, it is stopped, which only the pool can say.
	if inst, err := rt.Instance(ctx, "ab-pool"); err != nil || inst.Status != "Stopped" {
		t.Fatalf("Instance = %+v, %v", inst, err)
	}
	for what, err := range map[string]error{
		"pause":    rt.Pause(ctx, "ab-pool"),
		"snapshot": rt.CreateSnapshot(ctx, "ab-pool", "x"),
		"device":   rt.AddDevice(ctx, "ab-pool", "gpu", "gpu"),
	} {
		if !errors.Is(err, agentrt.ErrUnsupported) {
			t.Errorf("%s on a pool's machine = %v, want ErrUnsupported", what, err)
		}
	}
	if _, err := rt.Exec(ctx, "ab-pool", "true"); !errors.Is(err, agentrt.ErrNotFound) {
		t.Errorf("Exec in a machine holding no placement = %v, want ErrNotFound", err)
	}
}
