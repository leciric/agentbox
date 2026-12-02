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
	mu      sync.Mutex
	empty   int
	claims  int
	claimed bool
	events  []string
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
