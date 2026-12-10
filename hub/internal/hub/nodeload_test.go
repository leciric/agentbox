package hub

import (
	"context"
	"net/http"
	"testing"
	"time"

	"agentbox/hubapi"
)

// TestNodeLoadStore: a sample per node a minute, whatever how many runners
// report from it, added up per step by the database, on both stores.
func TestNodeLoadStore(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
		if first, err := s.FirstNodeLoad(ctx); err != nil || !first.IsZero() {
			t.Fatalf("first of none = %v, %v", first, err)
		}
		save := func(node, placement string, at time.Time, cpu, mem, podCPU float64) {
			t.Helper()
			if err := s.SaveNodeLoad(ctx, NodeLoadSample{Node: node, Placement: placement, At: at, CPU: cpu, Memory: mem, Cores: 8, MemoryBytes: 32 << 30, PodCPU: podCPU, PodMemory: 1 << 30}); err != nil {
				t.Fatal(err)
			}
		}
		// Two runners on node-a in the same minute: the first gives the
		// node's figures, both their pods'.
		save("node-a", "p1", day.Add(10*time.Second), 40, 50, 100)
		save("node-a", "p2", day.Add(50*time.Second), 99, 99, 50)
		save("node-a", "p1", day.Add(55*time.Second), 99, 99, 1000) // p1 again this minute: dropped
		save("node-a", "p1", day.Add(5*time.Minute+3*time.Second), 90, 60, 200)
		save("node-a", "p1", day.Add(70*time.Minute), 20, 30, 10)
		save("node-b", "p3", day.Add(time.Minute), 10, 20, 5)
		save("node-b", "p3", day.Add(-time.Minute), 100, 100, 5) // before the range

		steps, err := s.NodeLoadSteps(ctx, day, day.Add(2*time.Hour), time.Hour, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 3 {
			t.Fatalf("steps = %+v", steps)
		}
		a0 := steps[0]
		if a0.Node != "node-a" || a0.Step != 0 || a0.Samples != 2 || a0.MaxCPU != 90 || a0.MaxMemory != 60 || a0.SumCPU != 130 || a0.MaxRunners != 2 ||
			a0.SumPodCPU != 350 || a0.SumPodMemory != 3<<30 || a0.Cores != 8 || a0.MemoryBytes != 32<<30 {
			t.Errorf("node-a's first hour = %+v", a0)
		}
		if a1 := steps[1]; a1.Node != "node-a" || a1.Step != 1 || a1.Samples != 1 || a1.MaxCPU != 20 {
			t.Errorf("node-a's second hour = %+v", a1)
		}
		if b := steps[2]; b.Node != "node-b" || b.Step != 0 || b.MaxCPU != 10 {
			t.Errorf("node-b = %+v", b)
		}
		// The peak's minute, within its hour.
		if at, err := s.NodePeakAt(ctx, "node-a", day, day.Add(time.Hour), false, 90); err != nil || !at.Equal(day.Add(5*time.Minute)) {
			t.Errorf("node-a's peak CPU at = %v, %v", at, err)
		}
		if at, err := s.NodePeakAt(ctx, "node-a", day, day.Add(time.Hour), true, 77); err != nil || !at.IsZero() {
			t.Errorf("a value never reached at = %v, %v", at, err)
		}
		only, err := s.NodeLoadSteps(ctx, day, day.Add(2*time.Hour), time.Hour, "node-b")
		if err != nil || len(only) != 1 || only[0].Node != "node-b" {
			t.Errorf("node-b only = %+v, %v", only, err)
		}
		if first, err := s.FirstNodeLoad(ctx); err != nil || !first.Equal(day.Add(-time.Minute)) {
			t.Errorf("first = %v, %v", first, err)
		}
		if err := s.PruneNodeLoad(ctx, day); err != nil {
			t.Fatal(err)
		}
		if first, err := s.FirstNodeLoad(ctx); err != nil || !first.Equal(day) {
			t.Errorf("first after pruning = %v, %v", first, err)
		}
	})
}

func TestBuildNodeLoad(t *testing.T) {
	from := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	got := buildNodeLoad([]NodeLoadStep{
		{Node: "calm", Step: 0, Samples: 60, MaxCPU: 30, MaxMemory: 40, SumCPU: 600, SumMemory: 1800, MaxRunners: 1, SumPodCPU: 600, SumPodMemory: 60 << 20, Cores: 8},
		{Node: "busy", Step: 3, Samples: 30, MaxCPU: 97, MaxMemory: 70, SumCPU: 2400, SumMemory: 1500, MaxRunners: 4, SumPodCPU: 6000},
		{Node: "busy", Step: 1, Samples: 30, MaxCPU: 50, MaxMemory: 88, SumCPU: 600, SumMemory: 1500, MaxRunners: 2},
	}, from, time.Hour)
	if got.Step != 3600 || len(got.Nodes) != 2 || got.Nodes[0].Node != "busy" {
		t.Fatalf("node load = %+v", got)
	}
	b := got.Nodes[0]
	if b.PeakCPU != 97 || !b.PeakCPUAt.Equal(from.Add(3*time.Hour)) || b.PeakMemory != 88 || !b.PeakMemoryAt.Equal(from.Add(time.Hour)) ||
		b.MeanCPU != 50 || b.MeanMemory != 50 || b.Samples != 60 || b.PeakRunners != 4 || b.MeanPodCPU != 100 {
		t.Errorf("busy = %+v", b)
	}
	if len(b.Points) != 2 || !b.Points[0].Start.Equal(from.Add(time.Hour)) || b.Points[1].CPU != 97 {
		t.Errorf("busy's points = %+v", b.Points)
	}
	if c := got.Nodes[1]; c.MeanCPU != 10 || c.MeanMemory != 30 || c.Cores != 8 || c.MeanPodMemory != 1<<20 {
		t.Errorf("calm = %+v", c)
	}
	if empty := buildNodeLoad(nil, from, time.Hour); empty.Nodes == nil {
		t.Error("no nodes is nil, not []")
	}
	for _, c := range []struct {
		d    time.Duration
		want time.Duration
	}{{24 * time.Hour, 10 * time.Minute}, {48 * time.Hour, 10 * time.Minute}, {7 * 24 * time.Hour, time.Hour}, {90 * 24 * time.Hour, 6 * time.Hour}} {
		if got := loadStep(from, from.Add(c.d)); got != c.want {
			t.Errorf("step of %s = %s, want %s", c.d, got, c.want)
		}
	}
}

// TestRunnerLoadEndpoint: a runner reports with its runner token, the hub
// files it under the node it claimed with, and the report shows it.
func TestRunnerLoadEndpoint(t *testing.T) {
	h, owner := adminHub(t, nil)
	p, _ := h.place(h.token, "busy")
	claim := h.claimOn("pod-1", "node-1")
	session, _, err := h.fakeRunner(claim.RunnerToken)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	h.waitStatus(p.ID, hubapi.PoolConnected)

	load := hubapi.PoolRunnerLoad{NodeCPU: 87.5, NodeMemory: 61, NodeCores: 8, NodeMemoryBytes: 32 << 30, PodCPU: 150, PodMemory: 2 << 30}
	if code := status(h.do("POST", hubapi.PathPoolRunnerLoad, claim.RunnerToken, load)); code != http.StatusNoContent {
		t.Fatalf("reporting = %d", code)
	}
	if code := status(h.do("POST", hubapi.PathPoolRunnerLoad, "abx_r_nope", load)); code != http.StatusUnauthorized {
		t.Errorf("with an unknown token = %d", code)
	}
	if code := status(h.do("POST", hubapi.PathPoolRunnerLoad, h.token, load)); code != http.StatusUnauthorized {
		t.Errorf("with a pool token = %d", code)
	}
	if code := status(h.do("POST", hubapi.PathPoolRunnerLoad, claim.RunnerToken, hubapi.PoolRunnerLoad{NodeCPU: 140})); code != http.StatusBadRequest {
		t.Errorf("CPU over 100%% = %d", code)
	}

	rep := decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport, owner, nil), 200)
	nl := rep.NodeLoad
	if nl.Step != 3600 || nl.Since == nil || len(nl.Nodes) != 1 {
		t.Fatalf("node load = %+v", nl)
	}
	if n := nl.Nodes[0]; n.Node != "node-1" || n.PeakCPU != 87.5 || n.MeanMemory != 61 || n.Cores != 8 || n.PeakRunners != 1 || n.MeanPodCPU != 150 || len(n.Points) != 1 {
		t.Errorf("node-1 = %+v", n)
	}
	if at := nl.Nodes[0].PeakCPUAt; time.Since(at) > 2*time.Minute || at.Second() != 0 {
		t.Errorf("peak CPU at %v, not the minute it was reported", at)
	}
	// The node filter narrows it; nothing else does.
	rep = decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport+"?node=node-2", owner, nil), 200)
	if len(rep.NodeLoad.Nodes) != 0 || rep.NodeLoad.Nodes == nil {
		t.Errorf("another node's = %+v", rep.NodeLoad)
	}
	rep = decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport+"?repo=x/none", owner, nil), 200)
	if len(rep.NodeLoad.Nodes) != 1 {
		t.Errorf("with a repository filter = %+v", rep.NodeLoad)
	}

	// Once its placement ended, a late report is dropped.
	if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil)); code != http.StatusOK {
		t.Fatalf("ending = %d", code)
	}
	h.sql(`DELETE FROM pool_node_load`)
	if code := status(h.do("POST", hubapi.PathPoolRunnerLoad, claim.RunnerToken, load)); code != http.StatusNoContent {
		t.Errorf("after the end = %d", code)
	}
	if steps, _ := h.server.Store.NodeLoadSteps(context.Background(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour), time.Hour, ""); len(steps) != 0 {
		t.Errorf("kept after the end: %+v", steps)
	}
}
