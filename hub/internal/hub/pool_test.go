package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// poolHub is a hub with a pool: a user's pool token and the runners' secret.
type poolHub struct {
	*testHub
	token, secret string
}

// newPoolHub serves a pool hub with s, or with SQLite when s is nil.
func newPoolHub(t *testing.T, s Store) *poolHub {
	t.Helper()
	var th *testHub
	if s == nil {
		th = newTestHub(t)
	} else {
		th = newTestHubWith(t, s)
	}
	h := &poolHub{testHub: th}
	h.token = h.newToken(hubapi.PoolTokenUser, "ana")
	h.secret = h.newToken(hubapi.PoolTokenRunner, "")
	return h
}

func (h *poolHub) newToken(kind, label string) string {
	h.t.Helper()
	_, secret, err := NewPoolToken(context.Background(), h.store, kind, label, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return secret
}

// sql runs a statement on the hub's database, which is how a test makes a
// placement older than it is.
func (h *poolHub) sql(query string, args ...any) {
	h.t.Helper()
	if _, err := h.store.(*SQLStore).exec(context.Background(), query, args...); err != nil {
		h.t.Fatal(err)
	}
	// And upkeep may run again at once.
	h.server.poolMu.Lock()
	h.server.poolUpkept = time.Time{}
	h.server.poolMu.Unlock()
}

func (h *poolHub) place(token, key string) (hubapi.PoolPlacement, int) {
	h.t.Helper()
	resp := h.do("POST", hubapi.PathPoolPlacements, token, hubapi.PoolPlacementRequest{
		IdempotencyKey: key, Label: "agentbox/" + key, Repo: "https://github.com/o/r.git", Branch: "agentbox/" + key, Ref: "refs/agentbox/tmp/" + key, Commit: "abc",
	})
	code := resp.StatusCode
	return decode[hubapi.PoolPlacement](h.t, resp, code), code
}

func (h *poolHub) placement(id string) hubapi.PoolPlacement {
	h.t.Helper()
	return decode[hubapi.PoolPlacement](h.t, h.do("GET", hubapi.PathPoolPlacements+"/"+id, h.token, nil), 200)
}

// claim claims as a runner pod would, answering the claim, or a zero one on 204.
func (h *poolHub) claim(host string, wait int) hubapi.PoolClaim {
	h.t.Helper()
	resp := h.do("POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: host, Version: "1.2.3", Arch: "arm64", Wait: wait})
	if resp.StatusCode == http.StatusNoContent {
		_ = resp.Body.Close()
		return hubapi.PoolClaim{}
	}
	return decode[hubapi.PoolClaim](h.t, resp, 200)
}

// claimOn is claim from a pod on the Kubernetes node (""; an older runner).
func (h *poolHub) claimOn(host, node string) hubapi.PoolClaim {
	h.t.Helper()
	return decode[hubapi.PoolClaim](h.t, h.do("POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: host, Node: node}), 200)
}

func (h *poolHub) waitStatus(id, want string) hubapi.PoolPlacement {
	h.t.Helper()
	var p hubapi.PoolPlacement
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if p = h.placement(id); p.Status == want {
			return p
		}
	}
	h.t.Fatalf("placement %s is %q, want %q", id, p.Status, want)
	return p
}

// status answers the status code of a request, closing its body.
func status(resp *http.Response) int {
	_ = resp.Body.Close()
	return resp.StatusCode
}

// fakeRunner dials the hub as a runner pod would, and serves a tiny API on
// the tunnel: /v1/runner answers what it was sent, and /v1/ws echoes a
// message.
func (h *poolHub) fakeRunner(token string) (*yamux.Session, *http.Response, error) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h.t.Cleanup(cancel)
	conn, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(h.http.URL)+hubapi.PathPoolRunnerConnect, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		return nil, resp, err
	}
	conn.SetReadLimit(-1)
	session, err := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		h.t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/runner", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"auth": r.Header.Get("Authorization"), "cookie": r.Header.Get("Cookie"), "query": r.URL.RawQuery, "method": r.Method})
	})
	mux.HandleFunc("/v1/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		kind, msg, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), kind, msg)
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(session) }()
	h.t.Cleanup(func() { _ = srv.Close(); _ = session.Close() })
	return session, resp, nil
}

func TestPoolPlacementIsIdempotentAndScopedByToken(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		a, code := h.place(h.token, "one")
		if code != http.StatusCreated || a.Status != hubapi.PoolQueued || a.QueuePosition != 1 || a.Label != "agentbox/one" || a.Waiting || a.CreatedAt.IsZero() {
			t.Fatalf("place = %d %+v", code, a)
		}
		// The key in the header alone, as the daemon also sends it.
		again := decode[hubapi.PoolPlacement](t, h.do("POST", hubapi.PathPoolPlacements, h.token,
			hubapi.PoolPlacementRequest{Repo: "https://github.com/o/r.git", Branch: "b"}, hubapi.PoolIdempotencyHeader, "one"), 200)
		if again.ID != a.ID {
			t.Fatalf("the same key again made %s, not %s", again.ID, a.ID)
		}
		if code := status(h.do("POST", hubapi.PathPoolPlacements, h.token, hubapi.PoolPlacementRequest{IdempotencyKey: "one", Repo: "r", Branch: "b"},
			hubapi.PoolIdempotencyHeader, "two")); code != http.StatusBadRequest {
			t.Errorf("a key and a header that differ = %d", code)
		}
		if code := status(h.do("POST", hubapi.PathPoolPlacements, h.token, hubapi.PoolPlacementRequest{Repo: "r", Branch: "b"})); code != http.StatusBadRequest {
			t.Errorf("no key = %d", code)
		}
		if code := status(h.do("POST", hubapi.PathPoolPlacements, h.token, hubapi.PoolPlacementRequest{IdempotencyKey: "k"})); code != http.StatusBadRequest {
			t.Errorf("no repository = %d", code)
		}

		// The same key from another token is another placement, and neither
		// sees the other's.
		other := h.newToken(hubapi.PoolTokenUser, "bo")
		b, code := h.place(other, "one")
		if code != http.StatusCreated || b.ID == a.ID || b.QueuePosition != 2 {
			t.Fatalf("another token's = %d %+v", code, b)
		}
		if code := status(h.do("GET", hubapi.PathPoolPlacements+"/"+a.ID, other, nil)); code != http.StatusNotFound {
			t.Errorf("another token's placement = %d", code)
		}
		if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+a.ID, other, nil)); code != http.StatusNotFound {
			t.Errorf("ending another token's placement = %d", code)
		}
		if p := h.placement(a.ID); p.Status != hubapi.PoolQueued {
			t.Errorf("after another token tried to end it: %s", p.Status)
		}

		for name, token := range map[string]string{
			"no token":          "",
			"an unknown token":  hubapi.PoolTokenPrefix + "nope",
			"the runner secret": h.secret,
			"a session token":   hubapi.SessionTokenPrefix + "x",
		} {
			if code := status(h.do("POST", hubapi.PathPoolPlacements, token, hubapi.PoolPlacementRequest{IdempotencyKey: "z", Repo: "r", Branch: "b"})); code != http.StatusUnauthorized {
				t.Errorf("placing with %s = %d", name, code)
			}
		}
		if code := status(h.do("GET", hubapi.PathPoolPending, h.token, nil)); code != http.StatusUnauthorized {
			t.Errorf("the pending count with a pool token = %d", code)
		}
	})
}

func TestPoolQueuePositionsAndWaiting(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		a, _ := h.place(h.token, "a")
		b, _ := h.place(h.token, "b")
		c, _ := h.place(h.token, "c")
		if b.QueuePosition != 2 || c.QueuePosition != 3 {
			t.Fatalf("positions %d, %d", b.QueuePosition, c.QueuePosition)
		}
		h.sql(`UPDATE pool_placements SET created_at = ? WHERE id = ?`, millis(time.Now().Add(-hubapi.PoolWaitingAfter-time.Second)), a.ID)
		if p := h.placement(a.ID); !p.Waiting || p.QueuePosition != 1 {
			t.Fatalf("after %s: %+v", hubapi.PoolWaitingAfter, p)
		}
		if p := h.placement(b.ID); p.Waiting {
			t.Fatalf("b is waiting already: %+v", p)
		}

		// Cancelling the first moves the others up; an ended placement stays as it ended.
		ended := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+a.ID, h.token, nil), 200)
		if ended.Status != hubapi.PoolCancelled || ended.EndedAt.IsZero() || ended.QueuePosition != 0 || ended.Waiting {
			t.Fatalf("cancelled = %+v", ended)
		}
		if p := h.placement(c.ID); p.QueuePosition != 2 {
			t.Fatalf("c is at %d", p.QueuePosition)
		}
		if again := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+a.ID, h.token, nil), 200); again.Status != hubapi.PoolCancelled || !again.EndedAt.Equal(ended.EndedAt) {
			t.Fatalf("cancelled again = %+v", again)
		}
		// And its key answers it as it ended.
		if p, code := h.place(h.token, "a"); code != http.StatusOK || p.ID != a.ID || p.Status != hubapi.PoolCancelled {
			t.Fatalf("its key again = %d %+v", code, p)
		}
		if code := status(h.do("GET", hubapi.PathPoolPlacements+"/plc_nope", h.token, nil)); code != http.StatusNotFound {
			t.Errorf("no such placement = %d", code)
		}
	})
}

func TestPoolPendingAndClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		if c := h.claim("pod-0", 0); c.RunnerToken != "" {
			t.Fatalf("claimed %+v with nothing queued", c)
		}
		a, _ := h.place(h.token, "a")
		b, _ := h.place(h.token, "b")
		if got := decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending, h.secret, nil), 200); got.Pending != 2 {
			t.Fatalf("pending = %d", got.Pending)
		}
		c := h.claim("pod-1", 0)
		if c.Placement.ID != a.ID || c.Placement.Status != hubapi.PoolClaimed || c.Placement.Runner != "pod-1" || c.Placement.ClaimedAt.IsZero() || c.Placement.QueuePosition != 0 ||
			!strings.HasPrefix(c.RunnerToken, hubapi.RunnerTokenPrefix) {
			t.Fatalf("claim = %+v", c)
		}
		want := hubapi.PoolPlacementRequest{IdempotencyKey: "a", Label: "agentbox/a", Repo: "https://github.com/o/r.git", Branch: "agentbox/a", Ref: "refs/agentbox/tmp/a", Commit: "abc", Pool: hubapi.PoolDefault}
		if c.Request != want || c.Placement.Pool != hubapi.PoolDefault {
			t.Fatalf("claim's request = %+v", c.Request)
		}
		if got := decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending, h.secret, nil), 200); got.Pending != 1 {
			t.Fatalf("pending after a claim = %d", got.Pending)
		}
		if p := h.placement(a.ID); p.Status != hubapi.PoolClaimed || p.Runner != "pod-1" {
			t.Fatalf("claimed = %+v", p)
		}
		if p := h.placement(b.ID); p.QueuePosition != 1 {
			t.Fatalf("b = %+v", p)
		}
		for name, token := range map[string]string{"no secret": "", "a pool token": h.token, "an unknown secret": hubapi.RunnerSecretPrefix + "nope"} {
			if code := status(h.do("POST", hubapi.PathPoolClaim, token, hubapi.PoolClaimRequest{Hostname: "x"})); code != http.StatusUnauthorized {
				t.Errorf("claiming with %s = %d", name, code)
			}
		}
	})
}

// TestPoolClaimsWait has runners wait for placements, as many as there will
// be: each placement wakes a claim, and goes to one runner.
func TestPoolClaimsWait(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		const n = 6
		claims := make(chan hubapi.PoolClaim, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				claims <- h.claim("pod-"+string(rune('a'+i)), 10)
			}()
		}
		time.Sleep(200 * time.Millisecond)
		started := time.Now()
		want := map[string]bool{}
		for i := range n {
			p, _ := h.place(h.token, string(rune('a'+i)))
			want[p.ID] = true
		}
		wg.Wait()
		close(claims)
		for c := range claims {
			if !want[c.Placement.ID] {
				t.Errorf("a claim answered %q, which is no placement or another claim's", c.Placement.ID)
			}
			delete(want, c.Placement.ID)
		}
		if len(want) > 0 {
			t.Errorf("unclaimed: %v", want)
		}
		if d := time.Since(started); d > 3*time.Second {
			t.Errorf("the claims took %s to wake", d)
		}
	})
}

func TestPoolRunnerTunnel(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		api := hubapi.PoolRunnerAPI(p.ID)

		if code := status(h.do("GET", api+"/v1/runner", h.token, nil)); code != http.StatusServiceUnavailable {
			t.Fatalf("before a claim = %d", code)
		}
		if _, resp, err := h.fakeRunner(hubapi.RunnerTokenPrefix + "nope"); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("an unknown runner token: %v %v", resp, err)
		}
		if _, resp, err := h.fakeRunner(h.secret); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("the runner secret opening a tunnel: %v %v", resp, err)
		}

		c := h.claim("pod-1", 0)
		if code := status(h.do("GET", api+"/v1/runner", h.token, nil)); code != http.StatusServiceUnavailable {
			t.Fatalf("claimed, not connected = %d", code)
		}
		session, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.waitStatus(p.ID, hubapi.PoolConnected); got.ConnectedAt.IsZero() || got.Runner != "pod-1" {
			t.Fatalf("connected = %+v", got)
		}

		var seen map[string]string
		req, _ := http.NewRequest("POST", h.http.URL+api+"/v1/runner?x=1&y=a%20b", nil)
		req.Header.Set("Authorization", "Bearer "+h.token)
		req.Header.Set("Cookie", "s=1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewDecoder(resp.Body).Decode(&seen)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || seen["auth"] != "" || seen["cookie"] != "" || seen["query"] != "x=1&y=a%20b" || seen["method"] != "POST" {
			t.Fatalf("through the hub = %d %v", resp.StatusCode, seen)
		}
		if code := status(h.do("GET", api+"/v1/runner", h.newToken(hubapi.PoolTokenUser, "bo"), nil)); code != http.StatusNotFound {
			t.Fatalf("another token through the hub = %d", code)
		}

		// A WebSocket passes through.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, hubapi.WebSocketURL(h.http.URL)+api+"/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + h.token}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
			t.Fatal(err)
		}
		if _, msg, err := ws.Read(ctx); err != nil || string(msg) != "hello" {
			t.Fatalf("echo = %q, %v", msg, err)
		}
		_ = ws.CloseNow()

		// Releasing closes the tunnel, and the runner is told to go when it dials again.
		released := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		if released.Status != hubapi.PoolReleased || released.EndedAt.IsZero() {
			t.Fatalf("release = %+v", released)
		}
		select {
		case <-session.CloseChan():
		case <-time.After(5 * time.Second):
			t.Fatal("the runner's session stayed open")
		}
		if _, resp, err := h.fakeRunner(c.RunnerToken); err == nil || resp == nil || resp.StatusCode != http.StatusGone {
			t.Fatalf("dialling after the release: %v %v", resp, err)
		}
		if code := status(h.do("GET", api+"/v1/runner", h.token, nil)); code != http.StatusServiceUnavailable {
			t.Fatalf("after the release = %d", code)
		}
	})
}

func TestPoolRunnerMayDialAgain(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		session, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		h.waitStatus(p.ID, hubapi.PoolConnected)
		_ = session.Close()
		h.waitStatus(p.ID, hubapi.PoolClaimed)
		if _, _, err := h.fakeRunner(c.RunnerToken); err != nil {
			t.Fatal(err)
		}
		h.waitStatus(p.ID, hubapi.PoolConnected)
		// A second tunnel with the same token replaces the first.
		second, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		h.waitStatus(p.ID, hubapi.PoolConnected)
		if code := status(h.do("GET", hubapi.PoolRunnerAPI(p.ID)+"/v1/runner", h.token, nil)); code != http.StatusOK {
			t.Fatalf("through the second tunnel = %d", code)
		}
		_ = second.Close()
		h.waitStatus(p.ID, hubapi.PoolClaimed)
	})
}

// TestPoolClaimWithoutARunner puts a placement whose runner never connected
// back in the queue, for another pod, and fails it after three.
func TestPoolClaimWithoutARunner(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		later, _ := h.place(h.token, "b")
		var last hubapi.PoolClaim
		for attempt := 1; attempt <= maxClaimAttempts; attempt++ {
			c := h.claim("pod", 0)
			if c.Placement.ID != p.ID {
				t.Fatalf("attempt %d claimed %q, not the oldest", attempt, c.Placement.ID)
			}
			last = c
			h.sql(`UPDATE pool_placements SET claimed_at = ? WHERE id = ?`, millis(time.Now().Add(-claimLease-time.Second)), p.ID)
			pending := decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending, h.secret, nil), 200).Pending
			got := h.placement(p.ID)
			if attempt < maxClaimAttempts {
				if pending != 2 || got.Status != hubapi.PoolQueued || got.QueuePosition != 1 || got.Runner != "" {
					t.Fatalf("attempt %d: pending %d, placement %+v", attempt, pending, got)
				}
				// The runner that claimed it is told to go.
				if _, resp, err := h.fakeRunner(c.RunnerToken); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
					t.Fatalf("attempt %d: its runner dialling late: %v %v", attempt, resp, err)
				}
			} else if pending != 1 || got.Status != hubapi.PoolFailed || !strings.Contains(got.Error, "none connected") {
				t.Fatalf("attempt %d: pending %d, placement %+v", attempt, pending, got)
			}
		}
		if _, resp, err := h.fakeRunner(last.RunnerToken); err == nil || resp == nil || resp.StatusCode != http.StatusGone {
			t.Fatalf("the last runner dialling a failed placement: %v %v", resp, err)
		}
		if c := h.claim("pod", 0); c.Placement.ID != later.ID {
			t.Fatalf("next claim = %+v", c)
		}
	})
}

// adminHub is a pool hub whose owner is signed in.
func adminHub(t *testing.T, s Store) (*poolHub, string) {
	h := newPoolHub(t, s)
	return h, h.signIn("owner@example.com")
}

func TestPoolAdmin(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h, owner := adminHub(t, s)
		someone := h.signIn("someone@example.com")

		made := decode[hubapi.PoolTokenCreated](t, h.do("POST", hubapi.PathPoolTokens, owner, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenUser, Label: "cy"}), 201)
		if !strings.HasPrefix(made.Secret, hubapi.PoolTokenPrefix) || made.Label != "cy" || made.Kind != hubapi.PoolTokenUser || made.ID == "" {
			t.Fatalf("made = %+v", made)
		}
		if code := status(h.do("POST", hubapi.PathPoolTokens, owner, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenUser})); code != http.StatusBadRequest {
			t.Errorf("a pool token for nobody = %d", code)
		}
		runners := decode[hubapi.PoolTokenCreated](t, h.do("POST", hubapi.PathPoolTokens, owner, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenRunner, Label: "aks-arm64"}), 201)
		if !strings.HasPrefix(runners.Secret, hubapi.RunnerSecretPrefix) {
			t.Fatalf("runner secret = %+v", runners)
		}
		// The token works at once, and is listed without its secret.
		p, code := h.place(made.Secret, "x")
		if code != http.StatusCreated {
			t.Fatalf("placing with the new token = %d", code)
		}
		resp := h.do("GET", hubapi.PathPoolTokens, owner, nil)
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(raw), made.Secret) || strings.Contains(string(raw), runners.Secret) || strings.Contains(string(raw), "abx_") {
			t.Fatalf("the list shows a secret: %s", raw)
		}
		var tokens []hubapi.PoolToken
		_ = json.Unmarshal(raw, &tokens)
		byID := map[string]hubapi.PoolToken{}
		for _, x := range tokens {
			byID[x.ID] = x
		}
		if len(tokens) != 4 || byID[made.ID].Label != "cy" || byID[made.ID].LastUsedAt.IsZero() || byID[runners.ID].Kind != hubapi.PoolTokenRunner || !byID[runners.ID].LastUsedAt.IsZero() {
			t.Fatalf("tokens = %+v", tokens)
		}

		// Only the owner manages the pool.
		for _, req := range [][2]string{{"GET", hubapi.PathPoolTokens}, {"POST", hubapi.PathPoolTokens}, {"DELETE", hubapi.PathPoolTokens + "/" + made.ID}, {"GET", hubapi.PathPoolQueue}, {"DELETE", hubapi.PathPoolQueue + "/" + p.ID}} {
			if code := status(h.do(req[0], req[1], someone, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenUser, Label: "z"})); code != http.StatusForbidden {
				t.Errorf("%s %s as someone else = %d", req[0], req[1], code)
			}
			if code := status(h.do(req[0], req[1], made.Secret, nil)); code != http.StatusUnauthorized {
				t.Errorf("%s %s with a pool token = %d", req[0], req[1], code)
			}
		}

		// The queue: whose each placement is, and what it asked for.
		mine, _ := h.place(h.token, "y")
		c := h.claim("pod-7", 0)
		queue := decode[[]hubapi.PoolQueueEntry](t, h.do("GET", hubapi.PathPoolQueue, owner, nil), 200)
		if len(queue) != 2 || queue[0].ID != p.ID || queue[0].Token != "cy" || queue[0].Status != hubapi.PoolClaimed || queue[0].Runner != "pod-7" ||
			queue[0].RunnerVersion != "1.2.3" || queue[0].RunnerArch != "arm64" || queue[0].Repo != "https://github.com/o/r.git" || queue[0].Branch != "agentbox/x" ||
			queue[1].ID != mine.ID || queue[1].Token != "ana" || queue[1].QueuePosition != 1 ||
			queue[0].TokenID != made.ID || queue[1].TokenID == "" || queue[1].TokenID == made.ID {
			t.Fatalf("queue = %+v", queue)
		}
		// The admin ends any placement.
		if got := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolQueue+"/"+mine.ID, owner, nil), 200); got.Status != hubapi.PoolCancelled {
			t.Fatalf("the admin cancelling = %+v", got)
		}

		// Revoking a token ends its placements, closing their tunnels.
		session, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); h.server.poolRunner(p.ID) == nil; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the runner didn't connect")
			}
		}
		if code := status(h.do("DELETE", hubapi.PathPoolTokens+"/"+made.ID, owner, nil)); code != http.StatusNoContent {
			t.Fatalf("revoke = %d", code)
		}
		select {
		case <-session.CloseChan():
		case <-time.After(5 * time.Second):
			t.Fatal("the revoked token's runner stayed connected")
		}
		if code := status(h.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, made.Secret, nil)); code != http.StatusUnauthorized {
			t.Errorf("the revoked token = %d", code)
		}
		queue = decode[[]hubapi.PoolQueueEntry](t, h.do("GET", hubapi.PathPoolQueue, owner, nil), 200)
		if len(queue) != 2 || queue[0].Status != hubapi.PoolReleased || queue[0].Token != "" {
			t.Fatalf("queue after revoking = %+v", queue)
		}
		if code := status(h.do("DELETE", hubapi.PathPoolTokens+"/"+made.ID, owner, nil)); code != http.StatusNotFound {
			t.Errorf("revoking it again = %d", code)
		}
	})
}

// TestPoolEndedElsewhere: a placement ended by the hub's command line, which
// shares the database and not the tunnels, loses its tunnel at the next
// upkeep.
func TestPoolEndedElsewhere(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		c := h.claim("pod", 0)
		session, _, err := h.fakeRunner(c.RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		h.waitStatus(p.ID, hubapi.PoolConnected)
		h.sql(`UPDATE pool_placements SET status = 'released' WHERE id = ?`, p.ID)
		_ = status(h.do("GET", hubapi.PathPoolPending, h.secret, nil))
		select {
		case <-session.CloseChan():
		case <-time.After(5 * time.Second):
			t.Fatal("the tunnel of a placement released elsewhere stayed open")
		}
	})
}

// TestPoolPage: the hub's page has the pool's sections for its owner only.
func TestPoolPage(t *testing.T) {
	h, owner := adminHub(t, nil)
	someone := h.signIn("someone@example.com")
	get := func(path, token string) (int, string) {
		resp := h.do("GET", path, token, nil)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(body)
	}
	// The owner's console has the pool: its overview, agents and secrets.
	for path, want := range map[string]string{"/hub/": `id="st-running"`, "/hub/agents": `id="tab-history"`, "/hub/secrets": `id="pool-token-form"`} {
		if code, body := get(path, owner); code != http.StatusOK || !strings.Contains(body, want) || !strings.Contains(body, `href="/hub/secrets"`) {
			t.Errorf("owner %s: %d, %s shown = %v", path, code, want, strings.Contains(body, want))
		}
	}
	// Anyone else signed in has the rest of it, and not the pool.
	if code, body := get("/hub/", someone); code != http.StatusOK || strings.Contains(body, `id="st-running"`) || strings.Contains(body, `href="/hub/secrets"`) || !strings.Contains(body, `href="/hub/devices"`) {
		t.Errorf("someone's overview: %d", code)
	}
	for _, path := range []string{"/hub/agents", "/hub/secrets"} {
		if code, _ := get(path, someone); code != http.StatusNotFound {
			t.Errorf("someone %s: %d", path, code)
		}
	}
	for _, path := range []string{"/hub/devices", "/hub/environments"} {
		if code, body := get(path, someone); code != http.StatusOK || !strings.Contains(body, `class="active"`) {
			t.Errorf("someone %s: %d", path, code)
		}
	}
	// Signed out, every console page sends the browser to the home page,
	// which offers to connect it.
	for _, path := range []string{"/hub/agents", "/hub/secrets", "/hub/devices", "/hub/environments"} {
		resp := h.do("GET", path, "", nil)
		_ = resp.Body.Close()
		if resp.Request.URL.Path != "/hub/" {
			t.Errorf("signed out %s: ended at %s", path, resp.Request.URL.Path)
		}
	}
}

// TestPoolGraphPage: /hub/pool, the pool's graph, is the owner's alone, and
// the home page links to it.
func TestPoolGraphPage(t *testing.T) {
	h, owner := adminHub(t, nil)
	someone := h.signIn("someone@example.com")
	get := func(path, token string) (int, string) {
		resp := h.do("GET", path, token, nil)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(body)
	}
	if code, body := get("/hub/pool", owner); code != http.StatusOK || !strings.Contains(body, `id="graph"`) || !strings.Contains(body, "Show ended") {
		t.Errorf("owner: %d, graph shown = %v", code, strings.Contains(body, `id="graph"`))
	}
	if _, body := get("/hub/", owner); !strings.Contains(body, `href="/hub/pool"`) {
		t.Error("the owner's home page has no link to the graph")
	}
	if code, body := get("/hub/pool", someone); code != http.StatusNotFound || strings.Contains(body, `id="graph"`) {
		t.Errorf("someone else: %d", code)
	}
	// Signed out, it's sent to the home page, which offers to connect.
	resp := h.do("GET", "/hub/pool", "", nil)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.Request.URL.Path != "/hub/" || strings.Contains(string(body), `id="graph"`) {
		t.Errorf("signed out: ended at %s", resp.Request.URL.Path)
	}
}

// waitLeft waits for the placement's runner to have left for want.
func (h *poolHub) waitLeft(id, want string) hubapi.PoolPlacement {
	h.t.Helper()
	var p hubapi.PoolPlacement
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if p = h.placement(id); p.Left == want {
			return p
		}
	}
	h.t.Fatalf("placement %s left %q, want %q (%+v)", id, p.Left, want, p)
	return p
}

// TestPoolRunnerLeft has the placement say why its runner left: vanished when
// its tunnel dropped without a word, which dialling again undoes; draining
// when it said so, which its tunnel dropping doesn't turn into vanished; and
// released when its daemon ended it.
func TestPoolRunnerLeft(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)

		t.Run("vanished", func(t *testing.T) {
			p, _ := h.place(h.token, "vanished")
			c := h.claim("pod-v", 0)
			session, _, err := h.fakeRunner(c.RunnerToken)
			if err != nil {
				t.Fatal(err)
			}
			if got := h.waitStatus(p.ID, hubapi.PoolConnected); got.Left != "" {
				t.Fatalf("connected, left = %q", got.Left)
			}
			_ = session.Close()
			got := h.waitLeft(p.ID, hubapi.PoolLeftVanished)
			if got.Status != hubapi.PoolClaimed || got.LeftAt.IsZero() || got.LeftPushed {
				t.Fatalf("vanished = %+v", got)
			}
			// It dials again: it is back.
			if _, _, err := h.fakeRunner(c.RunnerToken); err != nil {
				t.Fatal(err)
			}
			if got := h.waitStatus(p.ID, hubapi.PoolConnected); got.Left != "" || !got.LeftAt.IsZero() {
				t.Fatalf("dialled again = %+v", got)
			}
		})

		t.Run("draining", func(t *testing.T) {
			p, _ := h.place(h.token, "draining")
			c := h.claim("pod-d", 0)
			session, _, err := h.fakeRunner(c.RunnerToken)
			if err != nil {
				t.Fatal(err)
			}
			h.waitStatus(p.ID, hubapi.PoolConnected)
			if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, c.RunnerToken, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftDraining})); code != http.StatusNoContent {
				t.Fatalf("leaving = %d", code)
			}
			// Still connected while it pushes.
			if got := h.placement(p.ID); got.Status != hubapi.PoolConnected || got.Left != hubapi.PoolLeftDraining || got.LeftPushed {
				t.Fatalf("draining = %+v", got)
			}
			if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, c.RunnerToken, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftDraining, Pushed: true})); code != http.StatusNoContent {
				t.Fatalf("pushed = %d", code)
			}
			_ = session.Close()
			got := h.waitStatus(p.ID, hubapi.PoolClaimed)
			if got.Left != hubapi.PoolLeftDraining || !got.LeftPushed {
				t.Fatalf("drained = %+v", got)
			}
			// What it said stays, ended or not.
			ended := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
			if ended.Left != hubapi.PoolLeftDraining {
				t.Fatalf("ended = %+v", ended)
			}
		})

		t.Run("refused", func(t *testing.T) {
			if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, h.secret, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftDraining})); code != http.StatusUnauthorized {
				t.Fatalf("with the runner secret = %d", code)
			}
			h.place(h.token, "refused")
			c := h.claim("pod-r", 0)
			if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, c.RunnerToken, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftVanished})); code != http.StatusBadRequest {
				t.Fatalf("saying it vanished = %d", code)
			}
		})

		t.Run("released", func(t *testing.T) {
			p, _ := h.place(h.token, "released")
			c := h.claim("pod-x", 0)
			if _, _, err := h.fakeRunner(c.RunnerToken); err != nil {
				t.Fatal(err)
			}
			h.waitStatus(p.ID, hubapi.PoolConnected)
			ended := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
			if ended.Left != hubapi.PoolLeftReleased || ended.LeftAt.IsZero() {
				t.Fatalf("released = %+v", ended)
			}
			// Its tunnel closing as it ends isn't vanishing.
			time.Sleep(100 * time.Millisecond)
			if got := h.placement(p.ID); got.Left != hubapi.PoolLeftReleased {
				t.Fatalf("after its tunnel closed = %+v", got)
			}
		})

		// Released by its daemon, the runner says so before answering; its
		// tunnel then drops before the daemon's end reaches the hub (the
		// runner exited first). That is no vanishing, before or after the end.
		t.Run("released, tunnel down before the end", func(t *testing.T) {
			p, _ := h.place(h.token, "released-early")
			c := h.claim("pod-e", 0)
			session, _, err := h.fakeRunner(c.RunnerToken)
			if err != nil {
				t.Fatal(err)
			}
			h.waitStatus(p.ID, hubapi.PoolConnected)
			if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, c.RunnerToken, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftReleased, Pushed: true})); code != http.StatusNoContent {
				t.Fatalf("leaving released = %d", code)
			}
			_ = session.Close()
			got := h.waitStatus(p.ID, hubapi.PoolClaimed)
			if got.Left != hubapi.PoolLeftReleased || !got.LeftPushed || got.LeftAt.IsZero() {
				t.Fatalf("tunnel down = %+v", got)
			}
			// The vanished write runs after the tunnel's close is noticed:
			// give it the time to, then see it didn't.
			time.Sleep(100 * time.Millisecond)
			if got := h.placement(p.ID); got.Left != hubapi.PoolLeftReleased {
				t.Fatalf("after its tunnel closed = %+v", got)
			}
			ended := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
			if ended.Status != hubapi.PoolReleased || ended.Left != hubapi.PoolLeftReleased || !ended.LeftPushed {
				t.Fatalf("ended = %+v", ended)
			}
		})
	})
}

// TestPoolStatsAndHistory: the console's counts, its history of ended
// placements, and when each live one was last reached.
func TestPoolStatsAndHistory(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h, owner := adminHub(t, s)
		h.server.PoolMax = 40
		someone := h.signIn("someone@example.com")
		for _, path := range []string{hubapi.PathPoolStats, hubapi.PathPoolHistory} {
			if code := status(h.do("GET", path, someone, nil)); code != http.StatusForbidden {
				t.Errorf("%s as someone else = %d", path, code)
			}
			if code := status(h.do("GET", path, h.token, nil)); code != http.StatusUnauthorized {
				t.Errorf("%s with a pool token = %d", path, code)
			}
		}

		running, _ := h.place(h.token, "running")
		starting, _ := h.place(h.token, "starting")
		ended, _ := h.place(h.token, "ended")
		h.place(h.token, "queued")
		session, _, err := h.fakeRunner(h.claim("pod-1", 0).RunnerToken)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = session.Close() }()
		h.waitStatus(running.ID, hubapi.PoolConnected)
		h.claim("pod-2", 0)
		if got := decode[hubapi.PoolPlacement](t, h.do("DELETE", hubapi.PathPoolQueue+"/"+ended.ID, owner, nil), 200); got.Status != hubapi.PoolCancelled {
			t.Fatalf("ended = %+v", got)
		}

		stats := decode[hubapi.PoolStats](t, h.do("GET", hubapi.PathPoolStats, owner, nil), 200)
		if want := (hubapi.PoolStats{Queued: 1, Starting: 1, Running: 1, Max: 40, Cancelled: 1, Pools: []hubapi.PoolStatsPool{{
			Name: hubapi.PoolDefault, PoolDescriptor: hubapi.PoolDescriptor{MaxRunners: 40}, Queued: 1, Starting: 1, Running: 1,
		}}}); !reflect.DeepEqual(stats, want) {
			t.Errorf("stats = %+v, want %+v", stats, want)
		}

		before := time.Now().Add(-time.Second)
		if code := status(h.do("GET", hubapi.PoolRunnerAPI(running.ID)+"/v1/runner", h.token, nil)); code != http.StatusOK {
			t.Fatalf("through the hub = %d", code)
		}
		for _, q := range decode[[]hubapi.PoolQueueEntry](t, h.do("GET", hubapi.PathPoolQueue, owner, nil), 200) {
			switch q.ID {
			case running.ID:
				if q.LastActiveAt.Before(before) {
					t.Errorf("last active = %v, before %v", q.LastActiveAt, before)
				}
			case starting.ID:
				if !q.LastActiveAt.IsZero() {
					t.Errorf("a runner that never connected was active at %v", q.LastActiveAt)
				}
			}
		}

		page := decode[hubapi.PoolHistory](t, h.do("GET", hubapi.PathPoolHistory+"?status=cancelled&q=ENDED&limit=10", owner, nil), 200)
		if page.Total != 1 || len(page.Placements) != 1 || page.Placements[0].ID != ended.ID || page.Placements[0].Token != "ana" || page.Placements[0].EndedAt.IsZero() {
			t.Errorf("history = %+v", page)
		}
		if page := decode[hubapi.PoolHistory](t, h.do("GET", hubapi.PathPoolHistory+"?status=failed", owner, nil), 200); page.Total != 0 || page.Placements == nil {
			t.Errorf("no failures = %+v", page)
		}
		for _, q := range []string{"?status=queued", "?limit=-1", "?offset=x"} {
			if code := status(h.do("GET", hubapi.PathPoolHistory+q, owner, nil)); code != http.StatusBadRequest {
				t.Errorf("history%s = %d", q, code)
			}
		}
	})
}

// TestPoolRunnerStoppingBeforeItConnects: a runner that got SIGTERM after its
// claim and before its tunnel says it is leaving, and the placement is queued
// again at once, in its place, rather than after the claim lease.
func TestPoolRunnerStoppingBeforeItConnects(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		_, _ = h.place(h.token, "b")
		c := h.claim("pod-a", 0)
		if c.Placement.ID != p.ID {
			t.Fatalf("claimed %q", c.Placement.ID)
		}
		start := time.Now()
		if code := status(h.do("POST", hubapi.PathPoolRunnerLeaving, c.RunnerToken, hubapi.PoolRunnerLeaving{Reason: hubapi.PoolLeftDraining})); code != http.StatusNoContent {
			t.Fatalf("leaving = %d", code)
		}
		got := h.placement(p.ID)
		if got.Status != hubapi.PoolQueued || got.QueuePosition != 1 || got.Runner != "" || got.Left != "" {
			t.Fatalf("after leaving = %+v", got)
		}
		if time.Since(start) > claimLease/10 {
			t.Fatalf("took %s", time.Since(start))
		}
		// It keeps its place, and the next runner gets it.
		if next := h.claim("pod-b", 0); next.Placement.ID != p.ID {
			t.Fatalf("next claim = %q", next.Placement.ID)
		}
		// The stopped runner's token is dead.
		if _, resp, err := h.fakeRunner(c.RunnerToken); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("its runner dialling late: %v %v", resp, err)
		}
	})
}

// A claim whose runner is gone before the answer is written is put back too.
func TestPoolClaimNobodyReceived(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		p, _ := h.place(h.token, "a")
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // the runner's request is already over
		req := httptest.NewRequest("POST", hubapi.PathPoolClaim, strings.NewReader(`{"hostname":"pod","wait":0}`)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+h.secret)
		h.server.Handler().ServeHTTP(httptest.NewRecorder(), req)
		if got := h.placement(p.ID); got.Status != hubapi.PoolQueued {
			t.Fatalf("after an undelivered claim = %+v", got)
		}
	})
}

// A pool whose machine can start no runner refuses an agent with the reason,
// rather than queue it for ever, and other pools go on.
func TestPoolRefuses(t *testing.T) {
	h := newPoolHub(t, nil)
	why := "this machine can't encrypt agents' files"
	h.server.PoolRefuses = func(pool string) string {
		if h.server.SamePool(pool, "") {
			return why
		}
		return ""
	}
	if _, code := h.place(h.token, "k1"); code != http.StatusConflict {
		t.Fatalf("placing = %d, want 409", code)
	}
	if n, err := h.server.PoolPending(context.Background(), ""); err != nil || n != 0 {
		t.Fatalf("%d queued, %v", n, err)
	}
	why = ""
	p, code := h.place(h.token, "k1")
	if code != http.StatusCreated {
		t.Fatalf("placing once it can = %d", code)
	}
	if err := h.server.FailQueued(context.Background(), "", "no encryption"); err != nil {
		t.Fatal(err)
	}
	if p := h.placement(p.ID); p.Status != hubapi.PoolFailed || p.Error != "no encryption" {
		t.Fatalf("queued before it was known: %+v", p)
	}
}

// Which runners ever claimed is told by their hostname, ended or not.
func TestRunnersClaimed(t *testing.T) {
	h := newPoolHub(t, nil)
	ctx := context.Background()
	p, _ := h.place(h.token, "k1")
	h.claim("runner-a", 0)
	for _, ended := range []bool{false, true} {
		got, err := h.store.RunnersClaimed(ctx, []string{"runner-a", "runner-b"})
		if err != nil || !got["runner-a"] || got["runner-b"] {
			t.Fatalf("ended %v: %v, %v", ended, got, err)
		}
		if _, err := h.store.EndPlacement(ctx, p.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := h.store.RunnersClaimed(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("none: %v, %v", got, err)
	}
}
