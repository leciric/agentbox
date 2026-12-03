//go:build linux

package pool_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
)

// TestPoolMachineReportsItsUsage has a real runner sample its own cgroup and
// the daemon's runtime read it through the hub, once per maxAge.
func TestPoolMachineReportsItsUsage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTBOX_POD_CPU_REQUEST", "100")
	t.Setenv("AGENTBOX_POD_MEMORY_REQUEST", "2147483648")
	t.Setenv("AGENTBOX_POD_NAME", "runner-abc")
	hub := hubtest.New(t)
	repo, _ := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "usage", Repo: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		dir := t.TempDir()
		_ = runner.Run(rctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, PushEvery: time.Hour, Log: logWriter{t},
		})
	}()
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	rt := &pool.Runtime{PoolsFile: pools}
	rt.Add("m", pool.Machine{Pool: "team", Placement: p.ID})

	u, err := rt.Usage(ctx, "m", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if u.At.IsZero() || u.EverySeconds != 2 || u.Limits.Pod != "runner-abc" || u.Limits.CPURequest != 100 || u.Limits.MemoryRequest != 2<<30 {
		t.Fatalf("usage = %+v", u)
	}
	if u.Limits.NodeCores == 0 || u.Limits.NodeMemory == 0 || len(u.Top) == 0 {
		t.Fatalf("usage without the node or processes: %+v", u)
	}
	again, err := rt.Usage(ctx, "m", time.Minute)
	if err != nil || !again.At.Equal(u.At) {
		t.Fatalf("within maxAge = %v, %v; want the same report", again.At, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, err := rt.Usage(ctx, "m", 0)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.At.After(u.At) {
			if fresh.CPUUsec < u.CPUUsec {
				t.Fatalf("cpu went back: %d then %d", u.CPUUsec, fresh.CPUUsec)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the runner never sampled again")
		}
		time.Sleep(200 * time.Millisecond)
	}
	rt.Forget("m")
	if _, err := rt.Usage(ctx, "m", time.Minute); err == nil {
		t.Fatal("a forgotten machine still reports")
	}
}
