package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/image"
	"agentbox/internal/incus"
	"agentbox/internal/paths"
	"agentbox/internal/pool"
	"agentbox/internal/testutil"
)

// recordIncus is an incus that only writes down that it was asked, to
// INCUS_LOG: on an AgentBox server, nothing may ask it.
const recordIncus = `echo "$*" >> "$INCUS_LOG"
exit 1
`

// startServer starts the daemon of an AgentBox server on the pool "team" of
// hub, served on a listener of the test's own (Serve), as the hub serves it.
func startServer(t *testing.T, root string, hub *hubtest.Hub, setup ...func(*Server)) testDaemon {
	t.Helper()
	tc := testConfig{poolOnly: "team", poolHub: hub.URL, poolToken: hub.PoolToken(), listen: true}
	tc.setup = func(s *Server) {
		s.cfg.Log = &serverLog{}
		for _, f := range setup {
			f(s)
		}
	}
	return startTestDaemon(t, root, recordIncus, tc)
}

// serverLog is a server's log, kept for noIncusAsked.
type serverLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// noIncusAsked fails t if anything asked the daemon's incus, or tried to:
// the attempt fails at once (incus.ErrAbsent), and is logged by whatever
// went on without it.
func noIncusAsked(t *testing.T, d testDaemon) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(d.root, "incus.log")); err == nil {
		t.Errorf("Incus was asked, on a server:\n%s", b)
	}
	l := d.srv.cfg.Log.(*serverLog)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range strings.Split(l.b.String(), "\n") {
		if strings.Contains(line, incus.ErrAbsent.Error()) {
			t.Errorf("the server tried Incus: %s", line)
		}
	}
}

// githubFixture is a fixture repository whose origin is on GitHub, as a
// server's projects have to be.
func githubFixture(t *testing.T, d testDaemon, name string) string {
	t.Helper()
	root := d.fixtureRepo(t, name)
	testutil.Git(t, root, "remote", "add", "origin", "https://github.com/acme/"+name+".git")
	return root
}

// cloneFrom has the daemon's clones copy fixture, wherever they say they
// clone from, and keep the link as origin.
func cloneFrom(fixture string) func(context.Context, string, string) error {
	return func(_ context.Context, repo, dest string) error {
		if out, err := exec.Command("git", "clone", "--quiet", fixture, dest).CombinedOutput(); err != nil {
			return fmt.Errorf("git clone: %w: %s", err, out)
		}
		if out, err := exec.Command("git", "-C", dest, "remote", "set-url", "origin", repo).CombinedOutput(); err != nil {
			return fmt.Errorf("git remote: %w: %s", err, out)
		}
		return nil
	}
}

// An AgentBox server's daemon starts with no Incus, served on the caller's
// listener, saves the pool it was given, and says what it is: the app hides
// what it can't do from that.
func TestServerStartsWithoutIncus(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	d := startServer(t, t.TempDir(), hub)
	ctx := context.Background()

	v, err := d.client.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.Server == nil || v.Server.Pool != "team" || v.Server.Hub != hub.URL {
		t.Fatalf("Version().Server = %+v; want the pool team on %s", v.Server, hub.URL)
	}
	if v.Incus != nil {
		t.Errorf("Version().Incus = %v; a server has none to restart for", *v.Incus)
	}
	if c, err := pool.Find(pool.File(d.paths.Config), "team"); err != nil || c.Hub != hub.URL || c.Token != hub.PoolToken() {
		t.Fatalf("the saved pool = %+v, %v", c, err)
	}
	// Served on the listener it was given, not on a socket of its own.
	if _, err := os.Stat(d.paths.Socket()); err == nil {
		t.Errorf("the daemon listened on %s too", d.paths.Socket())
	}
	// Setup asks for its pool, not for Incus, a user mapping or an image.
	setup, err := d.client.Setup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range setup.Checks {
		ids = append(ids, c.ID)
		if c.ID == "pool" && c.Status != api.SetupOK {
			t.Errorf("the pool's check = %+v", c)
		}
	}
	if got := strings.Join(ids, " "); !strings.HasPrefix(got, "pool claude ") || strings.Contains(got, "incus") || strings.Contains(got, "android") {
		t.Errorf("Setup's checks = %s; want the pool's and the logins'", got)
	}
	if _, err := d.client.Projects(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.Agents(ctx, ""); err != nil {
		t.Fatal(err)
	}
	l := d.srv.cfg.Log.(*serverLog)
	l.mu.Lock()
	started := strings.Contains(l.b.String(), "embedded.sock as an AgentBox server")
	l.mu.Unlock()
	if !started {
		t.Error("the log doesn't say the server listens on the listener it was given")
	}
	noIncusAsked(t, d)
}

// A server can't be started on a pool it can't reach.
func TestServerNeedsItsPool(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_, err := New(Config{Paths: paths.In(root), PoolOnly: "team"})
	if err == nil || !strings.Contains(err.Error(), `no pool "team"`) {
		t.Fatalf("New with an unconnected pool = %v", err)
	}
	_, err = New(Config{Paths: paths.In(root), PoolOnly: "team", PoolHub: "http://hub.example.com", PoolToken: "not-a-token"})
	if err == nil || !strings.Contains(err.Error(), "pool token") {
		t.Fatalf("New with a bad token = %v", err)
	}
}

// What needs Incus is refused, with a code the app can tell, before anything
// looks for the agent or the project.
func TestServerRefusesWhatNeedsIncus(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	fixture := ""
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.cloneHook = func(ctx context.Context, repo, dest string) error { return cloneFrom(fixture)(ctx, repo, dest) }
	})
	ctx := context.Background()
	fixture = githubFixture(t, d, "hello-stack")
	j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err != nil {
		t.Fatal(err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job = %+v", j)
	}

	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dl net.Dialer
		return dl.DialContext(ctx, "unix", filepath.Join(d.root, "embedded.sock"))
	}}}
	for _, call := range []struct{ method, path, body string }{
		{"GET", "/v1/agents/hello-stack/agent-01/snapshots", ""},
		{"POST", "/v1/agents/hello-stack/agent-01/snapshots", `{}`},
		{"POST", "/v1/agents/hello-stack/agent-01/restore", `{}`},
		{"POST", "/v1/agents/hello-stack/agent-01/fork", `{}`},
		{"GET", "/v1/agents/hello-stack/agent-01/android", ""},
		{"POST", "/v1/agents/hello-stack/agent-01/android/start", `{}`},
		{"GET", "/v1/projects/hello-stack/base", ""},
		{"POST", "/v1/projects/hello-stack/base", `{}`},
		{"GET", "/v1/image", ""},
		{"POST", "/v1/image/build", `{}`},
		{"GET", "/v1/stopped-machines", ""},
		{"GET", "/v1/usage", ""},
		{"POST", "/v1/projects", `{"path": "/tmp"}`},
		{"PATCH", "/v1/projects/hello-stack", `{"nesting": true}`},
		{"PATCH", "/v1/projects/hello-stack", `{"placement": "local"}`},
		{"POST", "/v1/agents", `{"project": "hello-stack", "ai": "none", "placement": "local"}`},
		{"POST", "/v1/projects/clone", `{"url": "https://github.com/acme/other", "path": "/home/me/other"}`},
	} {
		req, err := http.NewRequestWithContext(ctx, call.method, "http://agentbox"+call.path, strings.NewReader(call.body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body api.Error
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotImplemented || body.Code != api.ErrorNotOnServer || !strings.Contains(body.Error, "AgentBox server") {
			t.Errorf("%s %s = %d %+v; want %d, %s", call.method, call.path, resp.StatusCode, body, http.StatusNotImplemented, api.ErrorNotOnServer)
		}
	}
	// The pool itself is fine to name.
	team := "pool:team"
	if p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{Placement: &team}); err != nil || p.Placement != team {
		t.Fatalf("placing it on its own pool = %+v, %v", p.Placement, err)
	}
	noIncusAsked(t, d)
}

// A server adds projects from GitHub, cloned under its data directory and
// placed on its pool; one an earlier daemon placed here is moved there as
// the server starts.
func TestServerPlacesProjectsOnItsPool(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hub := hubtest.New(t)
	ctx := context.Background()

	// A project added by a daemon that wasn't a server, on this machine.
	before := startTestDaemon(t, root, fakeIncus)
	fixture := githubFixture(t, before, "hello-stack")
	if _, err := before.client.AddProject(ctx, api.AddProjectRequest{Path: fixture}); err != nil {
		t.Fatal(err)
	}
	before.stop()

	d := startServer(t, root, hub, func(s *Server) { s.cloneHook = cloneFrom(fixture) })
	p, err := d.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := d.srv.store.PoolAllows(ctx, "team", p.Name); p.Placement != "pool:team" || !ok {
		t.Fatalf("the earlier project's placement = %q (allowed %v); want pool:team", p.Placement, ok)
	}

	// Not from anywhere but GitHub.
	if _, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://gitlab.com/acme/other"}); err == nil || !strings.Contains(err.Error(), "GitHub") {
		t.Fatalf("cloning from GitLab = %v", err)
	}
	j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack", AddProjectRequest: api.AddProjectRequest{Name: "second"}})
	if err != nil {
		t.Fatal(err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job = %+v", j)
	}
	p, err = d.srv.store.Project(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(d.paths.Data, "projects", "second"); p.Root != want {
		t.Errorf("cloned into %s; want %s", p.Root, want)
	}
	if ok, _ := d.srv.store.PoolAllows(ctx, "team", p.Name); p.Placement != "pool:team" || !ok {
		t.Fatalf("the cloned project's placement = %q (allowed %v); want pool:team", p.Placement, ok)
	}
	noIncusAsked(t, d)
}

// End to end against a hub: a server's agent, asked for with no placement,
// is made on its pool, by a real runner.
func TestServerMakesAgentsOnItsPool(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	dir := t.TempDir()
	t.Setenv("TMUX_TMPDIR", filepath.Join(dir, "tmux"))
	t.Setenv("TMUX", "")
	for _, sub := range []string{"tmux", "home"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		sock := filepath.Join(dir, "tmux", "tmux-"+strconv.Itoa(os.Getuid()), "default")
		_ = exec.Command("tmux", "-S", sock, "kill-server").Run()
	})
	// GitHub, as far as the server and the runner know.
	bare := filepath.Join(dir, "origin.git")
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	hub := hubtest.New(t)
	fixture := ""
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
		s.cfg.User = image.User{Name: rel, UID: 4093518, GID: 4093518}
		s.cloneHook = func(ctx context.Context, repo, dest string) error { return cloneFrom(fixture)(ctx, repo, dest) }
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture = githubFixture(t, d, "hello-stack")
	testutil.Git(t, fixture, "push", "-q", bare, "HEAD:refs/heads/main")
	j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err != nil {
		t.Fatal(err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job = %+v", j)
	}

	runner := startReviewRunner(t, hub, filepath.Join(dir, "r1"))
	j, err = d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-01", AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	for j.Status == api.JobRunning {
		select {
		case <-ctx.Done():
			t.Fatalf("the agent's job never finished: %+v", j)
		case <-time.After(50 * time.Millisecond):
		}
		if j, err = d.client.Job(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	if j.Status != api.JobSucceeded {
		log, _ := d.client.JobLog(ctx, j.ID)
		t.Fatalf("create job = %+v\n%s", j, log)
	}
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if a.Placement != "pool:team" || a.PoolPlacement == "" {
		t.Fatalf("the agent's placement = %q (%q); want pool:team", a.Placement, a.PoolPlacement)
	}
	if inst, err := d.srv.runtime().Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
		t.Fatalf("its machine = %+v, %v; want it running on the pool", inst, err)
	}
	if b, err := os.ReadFile(filepath.Join(a.Worktree, "README.md")); err != nil || !bytes.Contains(b, []byte("hello")) {
		t.Errorf("its workspace's README = %q, %v", b, err)
	}
	if err := d.srv.manager(nil).Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitRunner(t, runner)
	noIncusAsked(t, d)
}
