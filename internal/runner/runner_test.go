//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
)

// fakeHub answers claims with nothing for the first `empty` of them, then
// with a placement, and refuses the tunnel (410) so Run ends.
type fakeHub struct {
	mu     sync.Mutex
	empty  int
	claims int
	events []string
}

func (h *fakeHub) event(e string) {
	h.mu.Lock()
	h.events = append(h.events, e)
	h.mu.Unlock()
}

func (h *fakeHub) serve(readyFile string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc(hubapi.PathPoolClaim, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(readyFile); err == nil {
			h.event("ready before claim")
		}
		h.mu.Lock()
		h.claims++
		give := h.empty >= 0 && h.claims > h.empty
		h.mu.Unlock()
		if !give {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.event("claim")
		_ = json.NewEncoder(w).Encode(hubapi.PoolClaim{
			RunnerToken: hubapi.RunnerTokenPrefix + "t",
			Placement:   hubapi.PoolPlacement{ID: "p1"},
		})
	})
	mux.HandleFunc(hubapi.PathPoolRunnerConnect, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusGone)
	})
	return httptest.NewServer(mux)
}

func testConfig(t *testing.T, hub string) Config {
	dir := t.TempDir()
	return Config{
		Hub: hub, Secret: hubapi.RunnerSecretPrefix + "s", Hostname: "pod",
		Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
		AgentSocket: filepath.Join(dir, "a.sock"), ReadyFile: filepath.Join(dir, "ready"),
		ClaimFor: 5 * time.Second, PushEvery: time.Hour,
	}
}

// A runner claims before it prepares the machine (installs the tools), and is
// ready (for KEDA) only once it has claimed: a pod still starting or with
// nothing claimed counts as pending, so one placement gets one pod.
func TestRunnerClaimsBeforePrepareAndReadyFollowsClaim(t *testing.T) {
	h := &fakeHub{empty: 2}
	cfg := testConfig(t, "")
	srv := h.serve(cfg.ReadyFile)
	defer srv.Close()
	cfg.Hub = srv.URL
	cfg.Prepare = func(context.Context) error {
		if _, err := os.Stat(cfg.ReadyFile); err != nil {
			t.Errorf("not ready while preparing, after the claim: %v", err)
		}
		h.event("prepare")
		return errors.New("a tool failed to install") // a warning, not fatal
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.events) != 2 || h.events[0] != "claim" || h.events[1] != "prepare" {
		t.Fatalf("events = %q, want [claim prepare]", h.events)
	}
	if h.claims != 3 {
		t.Errorf("claims = %d, want 3", h.claims)
	}
	if _, err := os.Stat(cfg.ReadyFile); !os.IsNotExist(err) {
		t.Errorf("the ready file outlived Run: %v", err)
	}
}

// A runner with nothing to claim exits without preparing or turning ready.
func TestRunnerWithNothingToClaimExitsUnready(t *testing.T) {
	h := &fakeHub{empty: -1}
	cfg := testConfig(t, "")
	srv := h.serve(cfg.ReadyFile)
	defer srv.Close()
	cfg.Hub = srv.URL
	cfg.ClaimFor = 300 * time.Millisecond
	cfg.Prepare = func(context.Context) error { t.Error("prepared with nothing claimed"); return nil }
	if err := Run(context.Background(), cfg); !errors.Is(err, ErrNothingToClaim) {
		t.Fatalf("Run = %v, want ErrNothingToClaim", err)
	}
	if _, err := os.Stat(cfg.ReadyFile); !os.IsNotExist(err) {
		t.Errorf("ready with nothing claimed: %v", err)
	}
	var d Config
	d.defaults()
	if d.ClaimFor > time.Minute {
		t.Errorf("default ClaimFor = %s: a runner started for a placement another took should exit promptly", d.ClaimFor)
	}
}

// SIGTERM that lands right after a claim, before the tunnel is up (the claim
// raced with it): the runner hands the placement back at once (leaving,
// draining) instead of leaving it to the hub's claim lease, and doesn't dial.
func TestRunnerSIGTERMAfterClaimHandsPlacementBack(t *testing.T) {
	ctx, sigterm := context.WithCancel(context.Background())
	defer sigterm()
	var mu sync.Mutex
	var claims int
	var left []hubapi.PoolRunnerLeaving
	var leftAuth string
	mux := http.NewServeMux()
	mux.HandleFunc(hubapi.PathPoolClaim, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		claims++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(hubapi.PoolClaim{
			RunnerToken: hubapi.RunnerTokenPrefix + "t", Placement: hubapi.PoolPlacement{ID: "p1"},
		})
	})
	mux.HandleFunc(hubapi.PathPoolRunnerLeaving, func(w http.ResponseWriter, r *http.Request) {
		var req hubapi.PoolRunnerLeaving
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		left, leftAuth = append(left, req), r.Header.Get("Authorization")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(hubapi.PathPoolRunnerConnect, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a stopping runner dialled its tunnel")
		w.WriteHeader(http.StatusGone)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg := testConfig(t, srv.URL)
	cfg.Prepare = func(context.Context) error { sigterm(); return nil } // SIGTERM lands here
	if err := Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if claims != 1 {
		t.Errorf("claims = %d, want 1", claims)
	}
	if len(left) != 1 || left[0].Reason != hubapi.PoolLeftDraining || left[0].Pushed || leftAuth != "Bearer "+hubapi.RunnerTokenPrefix+"t" {
		t.Errorf("leaving = %+v with %q, want one draining call with the runner token", left, leftAuth)
	}
}

// A runner whose SIGTERM came before it claimed claims nothing.
func TestRunnerClaimsNothingAfterSIGTERM(t *testing.T) {
	h := &fakeHub{empty: 0}
	cfg := testConfig(t, "")
	srv := h.serve(cfg.ReadyFile)
	defer srv.Close()
	cfg.Hub = srv.URL
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if h.claims != 0 {
		t.Errorf("claims = %d, want 0", h.claims)
	}
}

// A runner that goes before it was ever set up (no clone) has nothing to push,
// and says so: its leaving message reports pushed false.
func TestRunnerLeavingWithoutAClonePushesNothing(t *testing.T) {
	var mu sync.Mutex
	var left []hubapi.PoolRunnerLeaving
	mux := http.NewServeMux()
	mux.HandleFunc(hubapi.PathPoolClaim, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(hubapi.PoolClaim{
			RunnerToken: hubapi.RunnerTokenPrefix + "t", Placement: hubapi.PoolPlacement{ID: "p1"},
		})
	})
	mux.HandleFunc(hubapi.PathPoolRunnerConnect, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // the tunnel never comes up
	})
	mux.HandleFunc(hubapi.PathPoolRunnerLeaving, func(w http.ResponseWriter, r *http.Request) {
		var req hubapi.PoolRunnerLeaving
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		left = append(left, req)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg := testConfig(t, srv.URL)
	cfg.IdleAfter = 40 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(left) != 2 || left[0].Reason != hubapi.PoolLeftIdle {
		t.Fatalf("leaving = %+v, want the idle call twice (before and after pushing)", left)
	}
	for _, l := range left {
		if l.Pushed {
			t.Errorf("leaving = %+v: it reports a push, but it had no clone", l)
		}
	}
}

// A runner names the pool it serves in its claim, and names none (the
// hub's default pool) when it wasn't given one.
func TestRunnerClaimsFromItsPool(t *testing.T) {
	t.Parallel()
	got := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req hubapi.PoolClaimRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		got <- req.Pool
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	for _, pool := range []string{"arm-kata", ""} {
		if _, ok, err := claimOnce(context.Background(), Config{Hub: srv.URL, HTTP: srv.Client(), Secret: hubapi.RunnerSecretPrefix + "x", Pool: pool}, 0); ok || err != nil {
			t.Fatalf("claim = %t, %v", ok, err)
		}
		if p := <-got; p != pool {
			t.Errorf("claimed from %q, want %q", p, pool)
		}
	}
}
