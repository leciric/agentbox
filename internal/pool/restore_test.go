package pool_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
)

// TestRestoreOnAnOldRunner: a runner whose image predates PathRestore answers
// 404 itself, which is ErrRunnerTooOld, not the hub's "no such placement".
func TestRestoreOnAnOldRunner(t *testing.T) {
	fromRunner := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromRunner {
			w.Header().Set(runnerapi.HeaderRunner, "0.16.0")
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &pool.Client{Pool: pool.Config{Name: "team", Hub: srv.URL, Token: "t"}, NoMux: true}
	in := runnerapi.Restore{Ref: runnerapi.RestoreRef("b"), Commit: "abc"}
	if _, err := c.Restore(context.Background(), "p1", in); !errors.Is(err, pool.ErrRunnerTooOld) {
		t.Fatalf("an old runner's 404 = %v", err)
	}
	fromRunner = false
	if _, err := c.Restore(context.Background(), "p1", in); !errors.Is(err, pool.ErrNoPlacement) {
		t.Fatalf("the hub's 404 = %v", err)
	}
}
