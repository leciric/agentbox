//go:build linux

package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// TestPreviewPoolLatency measures a preview page of a pool agent's through
// the daemon's preview proxy, with the hub a WAN round trip away
// ($AGENTBOX_POOL_RTT, 40ms by default) and other pool machines beside it.
// Only with $AGENTBOX_POOL_LATENCY: it measures, it checks nothing.
func TestPreviewPoolLatency(t *testing.T) {
	if os.Getenv("AGENTBOX_POOL_LATENCY") == "" {
		t.Skip("set AGENTBOX_POOL_LATENCY=1 to measure")
	}
	rtt := 40 * time.Millisecond
	if v := os.Getenv("AGENTBOX_POOL_RTT"); v != "" {
		rtt, _ = time.ParseDuration(v)
	}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{previewAddr: "127.0.0.1:0"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hub := hubtest.New(t)
	far := hubtest.WAN(t, mustURL(t, hub.URL).Host, rtt/2)
	if err := pool.Save(d.srv.pools.PoolsFile, pool.Config{Name: "team", Hub: far, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := d.srv.pools.Client("team")
	if err != nil {
		t.Fatal(err)
	}
	placed, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "k1", Label: "agentbox/agent-01", Repo: "https://github.com/acme/hello-stack.git", Branch: "agentbox/agent-01"})
	if err != nil {
		t.Fatal(err)
	}
	startPoolRunner(t, hub)
	if _, err := c.WaitConnected(ctx, placed.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")})
	if err != nil {
		t.Fatal(err)
	}
	a := state.Agent{
		Project: p.Name, Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none", Branch: "agentbox/agent-01",
		Worktree: "/workspace/app", Status: state.AgentReady, CreatedAt: time.Now(), Placement: "pool:team", PoolPlacement: placed.ID,
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	d.srv.pools.Add(a.Instance, pool.Machine{Pool: "team", Placement: placed.ID})
	// Other agents of the pool, each one more placement to ask the hub about.
	others := 5
	if v := os.Getenv("AGENTBOX_POOL_MACHINES"); v != "" {
		others, _ = strconv.Atoi(v)
		others--
	}
	for i := range others {
		d.srv.pools.Add("ab-other-"+strconv.Itoa(i), pool.Machine{Pool: "team", Placement: placed.ID})
	}

	asset := make([]byte, 20<<10)
	dev := newDevServer(t, asset)
	d.srv.mu.Lock()
	addr := d.srv.previewAddr
	d.srv.mu.Unlock()
	host := dev + "." + a.Name + "." + a.Project + ".localhost"

	cl := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 6}}
	get := func(path string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
		req.Host = host
		resp, err := cl.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	page := func() time.Duration {
		start := time.Now()
		get("/")
		work := make(chan int)
		var wg sync.WaitGroup
		for range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range work {
					get(fmt.Sprintf("/asset/%d", i))
				}
			}()
		}
		for i := range 40 {
			work <- i
		}
		close(work)
		wg.Wait()
		return time.Since(start)
	}
	forget := func() {
		d.srv.mu.Lock()
		delete(d.srv.previewIPs, a.Ref())
		d.srv.mu.Unlock()
	}
	forget()
	cold := page()
	warm := page()
	forget()
	expired := page()
	// The target looked up a few seconds ago, as on most of a session's pages.
	d.srv.mu.Lock()
	tg := d.srv.previewIPs[a.Ref()]
	tg.at = tg.at.Add(-10 * time.Second)
	d.srv.previewIPs[a.Ref()] = tg
	d.srv.mu.Unlock()
	stale := page()
	t.Logf("RTT %s, %d pool machines: page of 1+40 requests through the preview: cold %s, warm %s, target gone %s, target 10s old %s",
		rtt, others+1, cold.Round(time.Millisecond), warm.Round(time.Millisecond), expired.Round(time.Millisecond), stale.Round(time.Millisecond))
}

// newDevServer serves body at every path on 127.0.0.1, answering its port.
func newDevServer(t *testing.T, body []byte) string {
	t.Helper()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}
