//go:build linux

package daemon

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/state"
)

type poolRunnerLog struct{ t *testing.T }

func (w poolRunnerLog) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// startPoolRunner runs a real runner against hub until the test ends.
func startPoolRunner(t *testing.T, hub *hubtest.Hub) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runner.Run(ctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Hostname: "runner-1", Version: "test",
			Workspace: filepath.Join(dir, "workspace"), SecretsDir: filepath.Join(dir, "secrets"),
			ClaimFor: 20 * time.Second, PushEvery: time.Hour, Log: poolRunnerLog{t},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	})
}

// A pool's machine has no address on this one, so the preview proxy reaches
// its servers through its runner, which dials them on the pod's own loopback
// address. Here that is this machine's: the "dev server" listens on it.
func TestPreviewReachesAPoolAgentThroughItsRunner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{previewAddr: "127.0.0.1:0"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	hub := hubtest.New(t)
	if err := pool.Save(d.srv.pools.PoolsFile, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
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
	if got, err := d.client.Agent(ctx, a.Ref()); err != nil || got.IP != "" || got.State != "running" {
		t.Fatalf("the agent = %+v, %v; want a running one with no address", got, err)
	}

	var gotHost, gotPath string
	devServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath = r.Host, r.URL.RequestURI()
		_, _ = io.WriteString(w, "hello from the pod")
	}))
	defer devServer.Close()
	port := mustURL(t, devServer.URL).Port()
	d.srv.mu.Lock()
	addr := d.srv.previewAddr
	d.srv.mu.Unlock()

	get := func(port string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/index?x=1", nil)
		req.Host = port + "." + a.Name + "." + a.Project + ".localhost"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	for i := range 3 { // a page's requests, which share the proxy's connections
		if code, body := get(port); code != http.StatusOK || body != "hello from the pod" {
			t.Fatalf("request %d through the preview: %d %q", i, code, body)
		}
	}
	if want := port + "." + a.Name + "." + a.Project + ".localhost"; gotHost != want || gotPath != "/index?x=1" {
		t.Errorf("the dev server got Host %q and %q, want %q and /index?x=1", gotHost, gotPath, want)
	}
	// A port nothing listens on is the dev server not running, not the proxy.
	devServer.Close()
	if code, body := get(port); code != http.StatusBadGateway || !strings.Contains(body, "nothing answers on port "+port) {
		t.Errorf("a port nothing listens on: %d %q", code, body)
	}

	// Once its machine is stopped, so is the preview.
	if _, err := c.End(ctx, placed.ID); err != nil {
		t.Fatal(err)
	}
	// The daemon keeps a running machine's status for a moment (pool's
	// placementOf): the first request finds the runner gone, which drops it.
	_, _ = get(port)
	d.srv.mu.Lock()
	delete(d.srv.previewIPs, a.Ref())
	d.srv.mu.Unlock()
	if code, body := get(port); code != http.StatusBadGateway || !strings.Contains(body, "is stopped") {
		t.Errorf("a stopped pool agent: %d %q", code, body)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
