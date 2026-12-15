package daemon

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/lan"
)

// runCallbackForward runs what the user's computer runs beside AgentBox's VM
// (lan.Forward) against d's socket, with listen opening the callback port.
func runCallbackForward(t *testing.T, d testDaemon, listen func(port int) (net.Listener, error)) {
	t.Helper()
	dial := func(ctx context.Context) (net.Conn, error) {
		var dl net.Dialer
		return dl.DialContext(ctx, "unix", d.paths.Socket())
	}
	f := lan.NewForward(dial, t.Logf)
	f.Listen = func(int) (net.Listener, error) { return nil, net.ErrClosed }
	f.ListenLocal = f.Listen
	f.ListenCallback = listen
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// TestLoginCallbackReachesTheVM is `agentbox auth codex` in AgentBox's VM:
// it holds Codex's callback port, the computer opens it on its loopback
// address, and what the browser sends there reaches the login listening in
// the VM, Host and query intact, until the command lets go.
func TestLoginCallbackReachesTheVM(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var got []string
	codex := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Host+" "+r.URL.RequestURI())
		mu.Unlock()
		_, _ = io.WriteString(w, "Signed in to Codex")
	}))
	defer codex.Close()
	port, _ := strconv.Atoi(codex.URL[strings.LastIndex(codex.URL, ":")+1:])
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{loginCallbackForwarded: true, loginCallbackPort: port})

	// Nothing waits for a callback yet: the daemon passes nothing on.
	unix := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dl net.Dialer
		return dl.DialContext(ctx, "unix", d.paths.Socket())
	}}}
	resp, err := unix.Get("http://agentbox" + api.LoginCallbackPath + "/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("a callback with no login waiting = %s", resp.Status)
	}

	var mu2 sync.Mutex
	var ln net.Listener
	runCallbackForward(t, d, func(p int) (net.Listener, error) {
		if p != api.CodexCallbackPort {
			t.Errorf("opened port %d", p)
		}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		mu2.Lock()
		ln = l
		mu2.Unlock()
		return l, err
	})
	report, release, err := d.client.HoldLoginCallback(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !report.Listening || report.Port != api.CodexCallbackPort {
		t.Fatalf("HoldLoginCallback() = %+v", report)
	}
	mu2.Lock()
	addr := ln.Addr().String()
	mu2.Unlock()
	resp, err = http.Get("http://" + addr + "/auth/callback?code=c&state=s")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	mu.Lock()
	if string(body) != "Signed in to Codex" || len(got) != 1 || got[0] != addr+" /auth/callback?code=c&state=s" {
		t.Errorf("Codex got %q, the browser %q", got, body)
	}
	mu.Unlock()

	release()
	waitFor(t, "the port to close", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
}

// A login that nothing on the computer answers for gives up, saying what
// to do, rather than offering a page whose callback can't arrive.
func TestLoginCallbackWaitGivesUp(t *testing.T) {
	t.Parallel()
	var c loginCallback
	release := c.hold()
	defer release()
	_, err := c.wait(context.Background(), 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "agentbox vm stop") {
		t.Errorf("wait() = %v", err)
	}
	// A report from before the port was wanted again is no answer.
	c.report(api.LoginCallbackHostReport{Port: 1455, Listening: true})
	release()
	again := c.hold()
	defer again()
	if _, err := c.wait(context.Background(), 50*time.Millisecond); err == nil {
		t.Error("a stale report was taken as the computer's answer")
	}
}
