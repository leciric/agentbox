//go:build linux

package runner

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/runnerapi"
)

// A hub replica going away asks the runner for a new tunnel: it dials one at
// once, and the old one goes on serving until the hub closes it, so what it
// carries finishes. The agent's runner never stops.
func TestRunnerRedialsWhenTheHubAsks(t *testing.T) {
	sessions := make(chan *yamux.Session, 4)
	mux := http.NewServeMux()
	mux.HandleFunc(hubapi.PathPoolRunnerConnect, func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn.SetReadLimit(-1)
		s, err := yamux.Client(websocket.NetConn(r.Context(), conn, websocket.MessageBinary), hubapi.TunnelConfig())
		if err != nil {
			return
		}
		sessions <- s
		<-s.CloseChan()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg := testConfig(t, srv.URL)
	cfg.defaults()
	r := &runner{cfg: cfg, claim: hubapi.PoolClaim{RunnerToken: hubapi.RunnerTokenPrefix + "t"}, released: make(chan struct{}), listens: map[string]func(){}, usage: newUsageSampler(cfg.Workspace)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.tunnel(ctx) }()

	next := func() *yamux.Session {
		t.Helper()
		select {
		case s := <-sessions:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("no tunnel")
			return nil
		}
	}
	over := func(s *yamux.Session) *http.Client {
		return &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return s.Open() }}}
	}
	info := func(s *yamux.Session) int {
		t.Helper()
		resp, err := over(s).Get("http://runner" + runnerapi.PathInfo)
		if err != nil {
			t.Fatalf("over the tunnel: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	first := next()
	if code := info(first); code != http.StatusOK {
		t.Fatalf("info = %d", code)
	}
	resp, err := over(first).Post("http://runner"+hubapi.PathTunnelRedial, "", nil)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("asking for a new tunnel = %v %v", resp, err)
	}
	_ = resp.Body.Close()
	second := next()
	// Both serve: the old one until the hub closes it.
	if info(first) != http.StatusOK || info(second) != http.StatusOK {
		t.Fatal("a tunnel stopped serving")
	}
	_ = first.Close()
	if code := info(second); code != http.StatusOK {
		t.Fatalf("info on the new tunnel after the old one closed = %d", code)
	}
	select {
	case s := <-sessions:
		t.Fatalf("a third tunnel, %v, when the old one closed after a redial", s)
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the tunnel loop didn't stop with its context")
	}
}
