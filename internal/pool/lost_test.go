//go:build linux

package pool_test

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
)

// lostSetup is a machine "m" whose placement a real runner holds, with the
// daemon keeping its socket (KeepSocket), as every pool agent's is kept,
// and OnLost reporting on lost. Nothing asks about the machine (Instance):
// nobody is looking at it.
type lostSetup struct {
	hub     *hubtest.Hub
	rt      *pool.Runtime
	c       *pool.Client
	p       hubapi.PoolPlacement
	sigterm context.CancelFunc
	done    chan error
	lost    chan pool.Lost
}

func newLostSetup(t *testing.T, runnerGone time.Duration) *lostSetup {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	hub := hubtest.New(t)
	repo, _ := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken(), Key: testKeys.connect}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: t.Name(), Repo: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	rctx, sigterm := context.WithCancel(ctx)
	t.Cleanup(sigterm)
	s := &lostSetup{hub: hub, c: c, p: p, sigterm: sigterm, done: make(chan error, 1), lost: make(chan pool.Lost, 4)}
	go func() {
		dir := t.TempDir()
		s.done <- runner.Run(rctx, runner.Config{
			Key: testKeys.runner,
			Hub: hub.URL, Secret: hub.RunnerSecret(), Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, PushEvery: time.Hour, Log: logWriter{t},
			Hostname: "runner-0", Node: "aks-spot-0",
		})
	}()
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	s.rt = &pool.Runtime{PoolsFile: pools, RunnerGone: runnerGone, StatusFor: -1,
		OnLost: func(name string, l pool.Lost) {
			if name == "m" {
				s.lost <- l
			}
		}}
	s.rt.Add("m", pool.Machine{Pool: "team", Placement: p.ID})
	s.rt.KeepSocket("m", filepath.Join(t.TempDir(), "agentbox.sock"), func() (net.Conn, error) {
		a, b := net.Pipe()
		_ = a.Close()
		return b, nil
	})
	return s
}

// waitLost waits for OnLost, failing after within.
func (s *lostSetup) waitLost(t *testing.T, within time.Duration) pool.Lost {
	t.Helper()
	select {
	case l := <-s.lost:
		return l
	case <-time.After(within):
		t.Fatal("OnLost never heard of the machine")
	}
	return pool.Lost{}
}

func (s *lostSetup) assertEnded(t *testing.T) {
	t.Helper()
	if p, err := s.c.Placement(context.Background(), s.p.ID); err != nil || !hubapi.PoolEnded(p.Status) {
		t.Fatalf("placement = %+v, %v; want it ended", p, err)
	}
	if m, _ := s.rt.Machine("m"); m.Placement != "" {
		t.Fatalf("machine still holds %q", m.Placement)
	}
}

// TestLostDraining: a runner told to stop (SIGTERM) says so (it was never set
// up, so it has no clone and reports no push); the
// placement ends as soon as its tunnel is down, without waiting RunnerGone,
// and OnLost hears why, with nobody looking at the machine.
func TestLostDraining(t *testing.T) { bothWays(t, testLostDraining) }

func testLostDraining(t *testing.T) {
	s := newLostSetup(t, time.Hour)
	start := time.Now()
	s.sigterm()
	l := s.waitLost(t, 15*time.Second)
	if l.Why != hubapi.PoolLeftDraining || l.Pushed || l.Placement != s.p.ID || l.Pod != "runner-0" || !l.Involuntary() {
		t.Fatalf("lost = %+v", l)
	}
	t.Logf("noticed %s after SIGTERM: %s", time.Since(start).Round(time.Millisecond), l.Reason())
	s.assertEnded(t)
	if inst, err := s.rt.Instance(context.Background(), "m"); err != nil || inst.Status != "Stopped" {
		t.Fatalf("instance = %+v, %v", inst, err)
	}
}

// TestLostVanished: a runner gone without a word may dial again, so it is
// waited for, RunnerGone; then the placement ends and OnLost hears it
// vanished.
func TestLostVanished(t *testing.T) { bothWays(t, testLostVanished) }

func testLostVanished(t *testing.T) {
	s := newLostSetup(t, 500*time.Millisecond)
	start := time.Now()
	s.hub.Vanish(s.p.ID)
	l := s.waitLost(t, 15*time.Second)
	if l.Why != hubapi.PoolLeftVanished || l.Pushed || !l.Involuntary() {
		t.Fatalf("lost = %+v", l)
	}
	if took := time.Since(start); took < 500*time.Millisecond {
		t.Fatalf("lost after %s, before RunnerGone", took)
	}
	s.assertEnded(t)
}

// TestLostNotForAStop: a machine stopped through the runtime isn't lost,
// even though its runner then goes away.
func TestLostNotForAStop(t *testing.T) { bothWays(t, testLostNotForAStop) }

func testLostNotForAStop(t *testing.T) {
	s := newLostSetup(t, 200*time.Millisecond)
	if err := s.rt.Stop(context.Background(), "m"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.done:
	case <-time.After(15 * time.Second):
		t.Fatal("the released runner didn't exit")
	}
	select {
	case l := <-s.lost:
		t.Fatalf("a stopped machine was lost: %+v", l)
	case <-time.After(2 * time.Second):
	}
	if p, _ := s.c.Placement(context.Background(), s.p.ID); p.Left != hubapi.PoolLeftReleased {
		t.Fatalf("placement left = %q, want released", p.Left)
	}
}

// TestLostIdle: a runner that exits idle is noticed at once too, but isn't
// involuntary: nothing places it again.
func TestLostIdleIsNotInvoluntary(t *testing.T) {
	if (pool.Lost{Why: hubapi.PoolLeftIdle}).Involuntary() {
		t.Fatal("an idle runner counts as taken away")
	}
}

func TestTryReplace(t *testing.T) {
	rt := &pool.Runtime{}
	now := time.Now()
	for i := range 3 {
		if !rt.TryReplace("m", now.Add(time.Duration(i)*time.Minute), 3, 30*time.Minute) {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	if rt.TryReplace("m", now.Add(10*time.Minute), 3, 30*time.Minute) {
		t.Fatal("a fourth attempt in 30 minutes allowed")
	}
	if !rt.TryReplace("other", now, 3, 30*time.Minute) {
		t.Fatal("another machine's attempts counted")
	}
	if !rt.TryReplace("m", now.Add(31*time.Minute), 3, 30*time.Minute) {
		t.Fatal("an attempt after the first left the window refused")
	}
}

// TestReleasedNotVanishedWhenEndIsLate: the daemon releases the runner, but
// its end reaches the hub only after the runner has exited and its tunnel
// dropped (a runner that doesn't wait for it, or an end slower than it
// waits). The runner said it was released before answering, so the hub
// records it as released, not vanished, and nothing counts it lost.
func TestReleasedNotVanishedWhenEndIsLate(t *testing.T) {
	s := newLostSetup(t, time.Hour)
	ctx := context.Background()
	if _, err := s.c.Release(ctx, s.p.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.done:
	case <-time.After(15 * time.Second):
		t.Fatal("the released runner didn't exit")
	}
	// The runtime's watcher (KeepSocket) ends a placement whose runner said
	// it was released as soon as the tunnel is down, so the placement may
	// already be ended here: either way the hub must record it released.
	deadline := time.Now().Add(5 * time.Second)
	p, _ := s.c.Placement(ctx, s.p.ID)
	for p.Left != hubapi.PoolLeftReleased && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		p, _ = s.c.Placement(ctx, s.p.ID)
	}
	if p.Left != hubapi.PoolLeftReleased {
		t.Fatalf("tunnel down before the end: status %q, left %q, want left released", p.Status, p.Left)
	}
	ended, err := s.c.End(ctx, s.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Status != hubapi.PoolReleased || ended.Left != hubapi.PoolLeftReleased {
		t.Fatalf("ended: status %q, left %q, want released and released", ended.Status, ended.Left)
	}
	select {
	case l := <-s.lost:
		t.Fatalf("a released machine was lost: %+v", l)
	default:
	}
}
