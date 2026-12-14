package hubtest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
)

// do sends a JSON request to the hub and decodes the answer into out, if any.
func do(t *testing.T, h *hubtest.Hub, method, path, token string, in, out any, headers ...string) int {
	t.Helper()
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, h.URL+path, &body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil && resp.StatusCode/100 == 2 && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode
}

func place(t *testing.T, h *hubtest.Hub, token, key string) hubapi.PoolPlacement {
	t.Helper()
	var p hubapi.PoolPlacement
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, token, hubapi.PoolPlacementRequest{IdempotencyKey: key, Label: "agentbox/" + key, Repo: "https://github.com/o/r.git", Branch: "b-" + key}, &p); code != http.StatusCreated {
		t.Fatalf("place %s: status %d", key, code)
	}
	return p
}

func claim(t *testing.T, h *hubtest.Hub, wait int) (hubapi.PoolClaim, int) {
	t.Helper()
	var c hubapi.PoolClaim
	code := do(t, h, "POST", hubapi.PathPoolClaim, h.RunnerSecret(), hubapi.PoolClaimRequest{Hostname: "pod-1", Wait: wait}, &c)
	return c, code
}

func TestPlacementIsIdempotentAndScopedByToken(t *testing.T) {
	h := hubtest.New(t)
	first := place(t, h, h.PoolToken(), "k1")
	if first.ID != "plc_1" || first.Status != hubapi.PoolQueued || first.QueuePosition != 1 {
		t.Fatalf("first placement = %+v", first)
	}

	var again hubapi.PoolPlacement
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, h.PoolToken(), hubapi.PoolPlacementRequest{}, &again, hubapi.PoolIdempotencyHeader, "k1"); code != http.StatusOK || again.ID != first.ID {
		t.Fatalf("repeat = %d %+v", code, again)
	}
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, h.PoolToken(), hubapi.PoolPlacementRequest{IdempotencyKey: "k1"}, nil, hubapi.PoolIdempotencyHeader, "other"); code != http.StatusBadRequest {
		t.Fatalf("disagreeing key = %d", code)
	}
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, h.PoolToken(), hubapi.PoolPlacementRequest{}, nil); code != http.StatusBadRequest {
		t.Fatalf("no key = %d", code)
	}
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, "", hubapi.PoolPlacementRequest{IdempotencyKey: "k2"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("no token = %d", code)
	}
	if code := do(t, h, "POST", hubapi.PathPoolPlacements, h.RunnerSecret(), hubapi.PoolPlacementRequest{IdempotencyKey: "k2"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("runner secret = %d", code)
	}

	// The same key from another token is another placement, and it can't see the first.
	other := hubapi.PoolTokenPrefix + "other"
	if second := place(t, h, other, "k1"); second.ID == first.ID {
		t.Fatal("another token's placement has the same ID")
	}
	if code := do(t, h, "GET", hubapi.PathPoolPlacements+"/"+first.ID, other, nil, nil); code != http.StatusNotFound {
		t.Fatalf("other token's GET = %d", code)
	}
	if code := do(t, h, "DELETE", hubapi.PathPoolPlacements+"/"+first.ID, other, nil, nil); code != http.StatusNotFound {
		t.Fatalf("other token's DELETE = %d", code)
	}
	if got := len(h.Placements()); got != 2 {
		t.Fatalf("placements = %d", got)
	}
}

func TestQueuePositionsAndWaiting(t *testing.T) {
	h := hubtest.New(t)
	a, b := place(t, h, h.PoolToken(), "a"), place(t, h, h.PoolToken(), "b")
	pos := func(id string) hubapi.PoolPlacement {
		var p hubapi.PoolPlacement
		do(t, h, "GET", hubapi.PathPoolPlacements+"/"+id, h.PoolToken(), nil, &p)
		return p
	}
	if pa, pb := pos(a.ID), pos(b.ID); pa.QueuePosition != 1 || pb.QueuePosition != 2 || pa.Waiting {
		t.Fatalf("positions = %+v %+v", pa, pb)
	}
	h.AgePlacement(a.ID, hubapi.PoolWaitingAfter+time.Second)
	if pa, pb := pos(a.ID), pos(b.ID); !pa.Waiting || pb.Waiting || pa.QueuePosition != 1 {
		t.Fatalf("after ageing = %+v %+v", pa, pb)
	}

	// Cancelling the first moves the second up, and an ended placement stays as it ended.
	var ended hubapi.PoolPlacement
	if code := do(t, h, "DELETE", hubapi.PathPoolPlacements+"/"+a.ID, h.PoolToken(), nil, &ended); code != http.StatusOK || ended.Status != hubapi.PoolCancelled || ended.EndedAt.IsZero() {
		t.Fatalf("cancel = %d %+v", code, ended)
	}
	if pb := pos(b.ID); pb.QueuePosition != 1 {
		t.Fatalf("b = %+v", pb)
	}
	var twice hubapi.PoolPlacement
	do(t, h, "DELETE", hubapi.PathPoolPlacements+"/"+a.ID, h.PoolToken(), nil, &twice)
	if twice.Status != hubapi.PoolCancelled || !twice.EndedAt.Equal(ended.EndedAt) {
		t.Fatalf("second cancel = %+v", twice)
	}
}

func TestPendingAndClaim(t *testing.T) {
	h := hubtest.New(t)
	var n hubapi.PoolPending
	if code := do(t, h, "GET", hubapi.PathPoolPending, "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("pending without secret = %d", code)
	}
	if code := do(t, h, "GET", hubapi.PathPoolPending, h.PoolToken(), nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("pending with pool token = %d", code)
	}
	if code := do(t, h, "GET", hubapi.PathPoolPending, h.RunnerSecret(), nil, &n); code != http.StatusOK || n.Pending != 0 {
		t.Fatalf("pending = %d %+v", code, n)
	}
	if _, code := claim(t, h, 0); code != http.StatusNoContent {
		t.Fatalf("empty claim = %d", code)
	}
	if code := do(t, h, "POST", hubapi.PathPoolClaim, h.PoolToken(), hubapi.PoolClaimRequest{}, nil); code != http.StatusUnauthorized {
		t.Fatalf("claim with pool token = %d", code)
	}

	a := place(t, h, h.PoolToken(), "a")
	place(t, h, h.PoolToken(), "b")
	do(t, h, "GET", hubapi.PathPoolPending, h.RunnerSecret(), nil, &n)
	if n.Pending != 2 {
		t.Fatalf("pending = %d", n.Pending)
	}
	c, code := claim(t, h, 0)
	if code != http.StatusOK || c.Placement.ID != a.ID || c.Placement.Status != hubapi.PoolClaimed || c.Placement.Runner != "pod-1" || c.Placement.ClaimedAt.IsZero() ||
		!strings.HasPrefix(c.RunnerToken, hubapi.RunnerTokenPrefix) || c.Request.Branch != "b-a" || c.Request.IdempotencyKey != "a" {
		t.Fatalf("claim = %d %+v", code, c)
	}
	do(t, h, "GET", hubapi.PathPoolPending, h.RunnerSecret(), nil, &n)
	if n.Pending != 1 {
		t.Fatalf("pending after claim = %d", n.Pending)
	}
}

func TestClaimWaitsForAPlacement(t *testing.T) {
	h := hubtest.New(t)
	done := make(chan int, 1)
	go func() {
		_, code := claim(t, h, 5)
		done <- code
	}()
	time.Sleep(100 * time.Millisecond)
	place(t, h, h.PoolToken(), "late")
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("waiting claim = %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the claim didn't wake for the placement")
	}
}

// runner dials the hub as a runner pod would, and serves a tiny API on the
// tunnel: /v1/runner answers what it was sent, and /v1/ws echoes a message.
func runner(t *testing.T, h *hubtest.Hub, token string) (*yamux.Session, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(h.URL)+hubapi.PathPoolRunnerConnect, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		return nil, resp, err
	}
	conn.SetReadLimit(-1)
	session, err := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		t.Fatal(err)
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
	t.Cleanup(func() { _ = srv.Close(); _ = session.Close() })
	return session, resp, nil
}

func waitStatus(t *testing.T, h *hubtest.Hub, id, want string) hubapi.PoolPlacement {
	t.Helper()
	var p hubapi.PoolPlacement
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		do(t, h, "GET", hubapi.PathPoolPlacements+"/"+id, h.PoolToken(), nil, &p)
		if p.Status == want {
			return p
		}
	}
	t.Fatalf("placement %s is %q, want %q", id, p.Status, want)
	return p
}

func TestRunnerTunnel(t *testing.T) {
	h := hubtest.New(t)
	p := place(t, h, h.PoolToken(), "a")
	api := hubapi.PoolRunnerAPI(p.ID)

	if code := do(t, h, "GET", api+"/v1/runner", h.PoolToken(), nil, nil); code != http.StatusServiceUnavailable {
		t.Fatalf("before connect = %d", code)
	}
	if _, resp, err := runner(t, h, hubapi.RunnerTokenPrefix+"nope"); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown runner token: %v %v", resp, err)
	}

	c, _ := claim(t, h, 0)
	session, _, err := runner(t, h, c.RunnerToken)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitStatus(t, h, p.ID, hubapi.PoolConnected); got.ConnectedAt.IsZero() {
		t.Fatalf("connected = %+v", got)
	}

	var seen map[string]string
	req, _ := http.NewRequest("POST", h.URL+api+"/v1/runner?x=1&y=a%20b", nil)
	req.Header.Set("Authorization", "Bearer "+h.PoolToken())
	req.Header.Set("Cookie", "s=1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&seen)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || seen["auth"] != "" || seen["cookie"] != "" || seen["query"] != "x=1&y=a%20b" || seen["method"] != "POST" {
		t.Fatalf("through the proxy = %d %v", resp.StatusCode, seen)
	}
	if code := do(t, h, "GET", api+"/v1/runner", hubapi.PoolTokenPrefix+"other", nil, nil); code != http.StatusNotFound {
		t.Fatalf("other token through the proxy = %d", code)
	}

	// A WebSocket passes through the proxy.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, hubapi.WebSocketURL(h.URL)+api+"/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + h.PoolToken()}}})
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
	var released hubapi.PoolPlacement
	if code := do(t, h, "DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.PoolToken(), nil, &released); code != http.StatusOK || released.Status != hubapi.PoolReleased || released.EndedAt.IsZero() {
		t.Fatalf("release = %d %+v", code, released)
	}
	select {
	case <-session.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("the runner's session stayed open")
	}
	if _, resp, err := runner(t, h, c.RunnerToken); err == nil || resp == nil || resp.StatusCode != http.StatusGone {
		t.Fatalf("redial after release: %v %v", resp, err)
	}
	if code := do(t, h, "GET", api+"/v1/runner", h.PoolToken(), nil, nil); code != http.StatusServiceUnavailable {
		t.Fatalf("after release = %d", code)
	}
}

func TestRunnerMayRedial(t *testing.T) {
	h := hubtest.New(t)
	p := place(t, h, h.PoolToken(), "a")
	c, _ := claim(t, h, 0)
	session, _, err := runner(t, h, c.RunnerToken)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, h, p.ID, hubapi.PoolConnected)
	_ = session.Close()
	waitStatus(t, h, p.ID, hubapi.PoolClaimed)
	if _, _, err := runner(t, h, c.RunnerToken); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, h, p.ID, hubapi.PoolConnected)
}
