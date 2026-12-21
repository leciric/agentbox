//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

func claimCfg(url string) Config {
	return Config{Hub: url, Secret: hubapi.RunnerSecretPrefix + "s", Hostname: "pod", Version: "v1", Node: "n1", HTTP: http.DefaultClient, ClaimFor: time.Minute}
}

func TestClaimOnceAnswers(t *testing.T) {
	t.Parallel()
	good := hubapi.PoolClaim{RunnerToken: hubapi.RunnerTokenPrefix + "t", Placement: hubapi.PoolPlacement{ID: "p1"}}
	for name, tc := range map[string]struct {
		status  int
		body    any
		raw     string
		ok      bool
		unauth  bool
		errPart string
	}{
		"a placement":               {status: 200, body: good, ok: true},
		"nothing to claim":          {status: 204},
		"a refused secret":          {status: 401, unauth: true},
		"a forbidden secret":        {status: 403, unauth: true},
		"a hub that is failing":     {status: 502, raw: "bad gateway\n", errPart: "bad gateway"},
		"a broken body":             {status: 200, raw: "{", errPart: "the hub's claim"},
		"a claim with no token":     {status: 200, body: hubapi.PoolClaim{Placement: hubapi.PoolPlacement{ID: "p"}}, errPart: "no placement or runner token"},
		"a claim with no placement": {status: 200, body: hubapi.PoolClaim{RunnerToken: hubapi.RunnerTokenPrefix + "t"}, errPart: "no placement or runner token"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got hubapi.PoolClaimRequest
			var auth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth = r.Header.Get("Authorization")
				_ = json.NewDecoder(r.Body).Decode(&got)
				w.WriteHeader(tc.status)
				if tc.raw != "" {
					_, _ = w.Write([]byte(tc.raw))
				} else if tc.body != nil {
					_ = json.NewEncoder(w).Encode(tc.body)
				}
			}))
			defer srv.Close()
			claim, ok, err := claimOnce(context.Background(), claimCfg(srv.URL), 7*time.Second)
			if auth != "Bearer "+hubapi.RunnerSecretPrefix+"s" || got.Hostname != "pod" || got.Wait != 7 || got.Node != "n1" {
				t.Errorf("request: auth %q, body %+v", auth, got)
			}
			switch {
			case tc.unauth:
				if !errors.Is(err, errUnauthorized) {
					t.Errorf("err = %v", err)
				}
			case tc.errPart != "":
				if err == nil || !strings.Contains(err.Error(), tc.errPart) {
					t.Errorf("err = %v, want %q", err, tc.errPart)
				}
			case err != nil:
				t.Errorf("err = %v", err)
			}
			if ok != tc.ok || (ok && claim.Placement.ID != "p1") {
				t.Errorf("ok = %v, claim = %+v", ok, claim)
			}
		})
	}
}

func TestClaimPlacementStopsOnAnUnknownSecret(t *testing.T) {
	t.Parallel()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := claimPlacement(context.Background(), claimCfg(srv.URL)); !errors.Is(err, errUnauthorized) || n != 1 {
		t.Errorf("err = %v after %d claims", err, n)
	}
}

func TestClaimPlacementGivesUpWhenClaimForPasses(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	cfg := claimCfg(srv.URL)
	cfg.ClaimFor = 30 * time.Millisecond
	if _, err := claimPlacement(context.Background(), cfg); !errors.Is(err, ErrNothingToClaim) {
		t.Errorf("err = %v", err)
	}
}

func TestClaimPlacementAfterSIGTERMClaimsNothing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := claimPlacement(ctx, claimCfg("http://127.0.0.1:1")); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A hub that is down is logged and retried after a backoff; SIGTERM during
// the backoff ends it at once.
func TestClaimPlacementStopsDuringBackoff(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var log strings.Builder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	cfg := claimCfg(srv.URL)
	cfg.Log = &log
	if _, err := claimPlacement(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
