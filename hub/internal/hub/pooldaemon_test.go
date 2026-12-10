package hub

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agentbox/hubapi"
)

// A pool agent works on while its daemon is away — AgentBox closed, the
// laptop asleep for days — so the daemon's absence ends nothing: its
// placement stays connected and keeps its runner through the hub's upkeep,
// however long ago the daemon last reached it, and the daemon finds it
// where it was when it comes back. A runner that vanishes is still seen to.
func TestPoolPlacementOutlivesItsDaemon(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "away")
		c := h.claim("pod-1", 0)
		session, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		h.waitStatus(p.ID, hubapi.PoolConnected)

		// The daemon's stream to its runner, cut off without a word.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, hubapi.WebSocketURL(h.http.URL)+hubapi.PoolRunnerAPI(p.ID)+"/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + h.token}}})
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.CloseNow()

		// Days pass with no word from it.
		long := time.Now().Add(-72 * time.Hour).UnixMilli()
		h.sql(`UPDATE pool_placements SET created_at = ?, claimed_at = ?, connected_at = ? WHERE id = ?`, long, long, long, p.ID)
		h.server.poolMu.Lock()
		h.server.runners[p.ID].active.Store(long)
		h.server.poolMu.Unlock()
		// Upkeep runs as KEDA asks about the queue.
		if code := status(h.do("GET", hubapi.PathPoolPending, h.secret, nil)); code != http.StatusOK {
			t.Fatalf("pending = %d", code)
		}
		got := h.placement(p.ID)
		if got.Status != hubapi.PoolConnected || got.Left != "" || !got.EndedAt.IsZero() {
			t.Fatalf("after days without its daemon: %+v", got)
		}
		select {
		case <-session.CloseChan():
			t.Fatal("the hub closed the runner's tunnel without its daemon")
		default:
		}
		// It answers the daemon coming back.
		if code := status(h.do("GET", hubapi.PoolRunnerAPI(p.ID)+"/v1/runner", h.token, nil)); code != http.StatusOK {
			t.Fatalf("the daemon back, through the hub = %d", code)
		}

		// A runner that vanishes is still noticed.
		_ = session.Close()
		if left := h.waitLeft(p.ID, hubapi.PoolLeftVanished); left.Left != hubapi.PoolLeftVanished {
			t.Fatalf("a vanished runner: %+v", left)
		}
	})
}
