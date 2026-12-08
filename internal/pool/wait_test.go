package pool_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
)

// A hub that is down for a few seconds in the middle of the wait (a restart)
// doesn't fail it: it polls again with backoff, and goes on to see the
// placement end once the hub is back.
func TestWaitConnectedSurvivesAHubRestart(t *testing.T) {
	hub := hubtest.New(t)
	target, _ := url.Parse(hub.URL)

	// A front on a fixed address that can be stopped and started again.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	front := &http.Server{Handler: httputil.NewSingleHostReverseProxy(target)}
	go func() { _ = front.Serve(ln) }()
	t.Cleanup(func() { _ = front.Close() })

	c := &pool.Client{Pool: pool.Config{Name: "team", Hub: "http://" + addr, Token: hub.PoolToken()}}
	direct := &pool.Client{Pool: pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "wait-restart", Label: "a", Repo: "file:///x", Branch: "b", Ref: "r", Commit: "c"})
	if err != nil {
		t.Fatal(err)
	}

	res := make(chan error, 1)
	go func() {
		_, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil)
		res <- err
	}()

	time.Sleep(100 * time.Millisecond)
	_ = front.Close() // the hub goes down: connection refused
	select {
	case err := <-res:
		t.Fatalf("WaitConnected gave up while the hub was down: %v", err)
	case <-time.After(2 * time.Second):
	}
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	front2 := &http.Server{Handler: httputil.NewSingleHostReverseProxy(target)}
	go func() { _ = front2.Serve(ln2) }()
	t.Cleanup(func() { _ = front2.Close() })

	if _, err := direct.End(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		if err == nil || !strings.Contains(err.Error(), "ended before a runner connected") {
			t.Fatalf("WaitConnected = %v, want the placement's end, seen after the hub came back", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("WaitConnected didn't see the hub come back")
	}
}

// 5xx answers are tried again; 4xx refusals fail at once.
func TestWaitConnectedRetriesServerErrorsButNotRefusals(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 3 {
			http.Error(w, `{"error":"booting"}`, http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"id":"p1","status":"connected"}`))
	}))
	defer srv.Close()
	c := &pool.Client{Pool: pool.Config{Name: "team", Hub: srv.URL, Token: "t"}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if p, err := c.WaitConnected(ctx, "p1", 10*time.Millisecond, nil); err != nil || p.Status != hubapi.PoolConnected {
		t.Fatalf("WaitConnected = %+v, %v; want connected after the 502s", p, err)
	}
	if calls.Load() != 4 {
		t.Errorf("polls = %d, want 4", calls.Load())
	}

	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest} {
		var n atomic.Int32
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.Add(1)
			http.Error(w, `{"error":"no"}`, code)
		}))
		c := &pool.Client{Pool: pool.Config{Name: "team", Hub: bad.URL, Token: "t"}}
		if _, err := c.WaitConnected(ctx, "p1", 10*time.Millisecond, nil); err == nil {
			t.Errorf("%d: WaitConnected succeeded", code)
		}
		if n.Load() != 1 {
			t.Errorf("%d: polls = %d, want it to fail at once", code, n.Load())
		}
		bad.Close()
	}
}

// A hub that stays down until the deadline fails with the deadline, naming
// the last error.
func TestWaitConnectedGivesUpAtTheDeadline(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	c := &pool.Client{Pool: pool.Config{Name: "team", Hub: "http://" + addr, Token: "t"}}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	_, err := c.WaitConnected(ctx, "p1", 10*time.Millisecond, nil)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want the deadline and the last connection error", err)
	}
}
