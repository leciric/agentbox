package hub

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

// sessionReq sends body (nil for a GET) to one session of the runner token's
// agent, answering the status and what came back.
func (h *poolHub) sessionReq(method, token, id string, body []byte) (int, []byte) {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, _ := http.NewRequest(method, h.http.URL+hubapi.PoolRunnerSession(id), r)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, got
}

// sealed is a session as a runner sends it, as far as the hub can tell.
func sealed(s string) []byte { return []byte(hubapi.PoolSessionSealed + s) }

// A runner keeps its agent's session on the hub, and the agent's next runner
// — a new placement of the same pool token, repository and branch — gets it
// back; another agent's runner doesn't.
func TestPoolRunnerSession(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		h.place(h.token, "a")
		first := h.claim("pod-1", 0)
		if code, _ := h.sessionReq("GET", first.RunnerToken, "s1", nil); code != http.StatusNotFound {
			t.Fatalf("before any save: %d, want 404", code)
		}
		if code, _ := h.sessionReq("PUT", first.RunnerToken, "s1", sealed("one")); code != http.StatusNoContent {
			t.Fatalf("save = %d", code)
		}
		if code, _ := h.sessionReq("PUT", first.RunnerToken, "s1", sealed("two")); code != http.StatusNoContent {
			t.Fatalf("save again = %d", code)
		}

		// The pod is gone; the daemon places the agent again.
		h.place(h.token, "a-again")
		h.sql(`UPDATE pool_placements SET branch = ? WHERE idempotency_key = ?`, "agentbox/a", "a-again")
		next := h.claim("pod-2", 0)
		if code, got := h.sessionReq("GET", next.RunnerToken, "s1", nil); code != http.StatusOK || !bytes.Equal(got, sealed("two")) {
			t.Fatalf("next runner gets %d %q, want the latest save", code, got)
		}

		// Another agent (branch), or another user's token, has none of it.
		h.place(h.token, "b")
		other := h.claim("pod-3", 0)
		if code, _ := h.sessionReq("GET", other.RunnerToken, "s1", nil); code != http.StatusNotFound {
			t.Fatalf("another agent's runner gets %d, want 404", code)
		}
		bo := h.newToken(hubapi.PoolTokenUser, "bo")
		h.place(bo, "a")
		theirs := h.claim("pod-4", 0)
		if code, _ := h.sessionReq("GET", theirs.RunnerToken, "s1", nil); code != http.StatusNotFound {
			t.Fatalf("another user's runner on the same branch gets %d, want 404", code)
		}

		for _, c := range []struct {
			token, id string
			body      []byte
			want      int
		}{
			{h.secret, "s1", []byte("x"), http.StatusUnauthorized},
			{hubapi.RunnerTokenPrefix + "nope", "s1", []byte("x"), http.StatusUnauthorized},
			{next.RunnerToken, "a.b", []byte("x"), http.StatusBadRequest},
			{next.RunnerToken, "clear", []byte("\x1f\x8bgzip"), http.StatusNotFound}, // an older runner's
			{next.RunnerToken, "s1", []byte{}, http.StatusBadRequest},
			{next.RunnerToken, "big", make([]byte, hubapi.PoolSessionMax+1), http.StatusRequestEntityTooLarge},
		} {
			if code, _ := h.sessionReq("PUT", c.token, c.id, c.body); code != c.want {
				t.Errorf("PUT %s with %.12s… = %d, want %d", c.id, c.token, code, c.want)
			}
		}
	})
}

// The hub keeps an agent's latest sessions, and forgets old ones.
func TestPoolSessionStoreKeepsTheLatest(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		at := time.UnixMilli(1_700_000_000_000)
		save := func(branch, id string, i int) {
			t.Helper()
			if err := s.SavePoolSession(ctx, PoolSession{TokenID: "t", Repo: "r", Branch: branch, ID: id, Data: []byte(id), SavedAt: at.Add(time.Duration(i) * time.Minute)}, 3); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 5 {
			save("b", fmt.Sprintf("s%d", i), i)
		}
		save("other", "s0", 0)
		save("b", "s1", 10) // saved again: the latest now
		for id, want := range map[string]bool{"s0": false, "s1": true, "s2": false, "s3": true, "s4": true} {
			_, err := s.PoolSession(ctx, "t", "r", "b", id)
			if got := err == nil; got != want {
				t.Errorf("%s kept = %t (%v), want %t", id, got, err, want)
			}
		}
		if ps, err := s.PoolSession(ctx, "t", "r", "other", "s0"); err != nil || string(ps.Data) != "s0" {
			t.Errorf("another branch's = %+v, %v", ps, err)
		}
		if err := s.PrunePoolSessions(ctx, at.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PoolSession(ctx, "t", "r", "b", "s3"); err != ErrNotFound {
			t.Errorf("an old session outlived the prune: %v", err)
		}
		if _, err := s.PoolSession(ctx, "t", "r", "b", "s1"); err != nil {
			t.Errorf("a recent one was pruned: %v", err)
		}
	})
}

// Sessions an older hub kept in the clear are gone once this one ran, and so
// is one a replica still on the older version saves during an upgrade.
func TestPoolSessionsInTheClearAreDeleted(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		h.sql(`INSERT INTO pool_sessions (token_id, repo, branch, id, data, size, saved_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			"t", "r", "b", "s", []byte("in the clear"), 12, time.Now().UnixMilli())
		if err := s.PrunePoolSessions(context.Background(), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.(*SQLStore).queryRow(context.Background(), `SELECT COUNT(*) FROM pool_sessions`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%d sessions in the clear are left, %v", n, err)
		}
	})
}

// An encrypted pool takes only daemons that say they are, before a machine
// starts for one that its runner would refuse.
func TestEncryptedPoolRefusesClearPlacements(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		h.server.Pools = []HubPool{{Name: "safe", PoolDescriptor: hubapi.PoolDescriptor{Encrypted: true}}}
		req := hubapi.PoolPlacementRequest{IdempotencyKey: "a", Repo: "https://github.com/o/r.git", Branch: "b"}
		if e := decode[hubapi.Error](t, h.do("POST", hubapi.PathPoolPlacements, h.token, req), http.StatusBadRequest); !strings.Contains(e.Error, "connect key") {
			t.Fatalf("a placement in the clear is refused with %q, want what it needs", e.Error)
		}
		req.Encrypted = true
		decode[hubapi.PoolPlacement](t, h.do("POST", hubapi.PathPoolPlacements, h.token, req), http.StatusCreated)
	})
}
