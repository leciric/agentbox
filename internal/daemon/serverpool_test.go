package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/incus"
	"agentbox/internal/paths"
	"agentbox/internal/pool"
	"agentbox/internal/poolkey"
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
	// Served on the listener it was given, and on its own socket too, which
	// its leads' agentbox reaches (AGENTBOX_SOCKET).
	if v, err := d.hub.Version(ctx); err != nil || v.Server == nil {
		t.Errorf("Version() on the listener = %+v, %v", v, err)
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
	// What the pool's agents use is read from their pods; the server's own
	// storage pool, which it hasn't, isn't an error.
	if _, err := d.client.Usage(ctx, 10*time.Millisecond); err != nil {
		t.Errorf("Usage() = %v", err)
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
	// A good one is saved only once the daemon holds its lock, so a second
	// daemon on the same directory can't change the running one's pool.
	if _, err := New(Config{Paths: paths.In(root), PoolOnly: "team", PoolHub: "http://hub.example.com", PoolToken: "abx_k_x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pool.File(paths.In(root).Config)); err == nil {
		t.Error("New saved the pool before taking the lock")
	}
}

// A server's pool goes from encrypted to not, and back, as its configuration
// says across restarts: only when it says so outright, since a key that went
// missing is an error, which says both ways out.
func TestServerPoolEncryptionTurnedOff(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runner, err := poolkey.New()
	if err != nil {
		t.Fatal(err)
	}
	connect, err := runner.ConnectKey("server")
	if err != nil {
		t.Fatal(err)
	}
	file := pool.File(paths.In(root).Config)
	restart := func(key string) error {
		s, err := New(Config{Paths: paths.In(root), PoolOnly: "team", PoolHub: "http://hub.example.com", PoolToken: "abx_k_x", PoolKey: key})
		if err != nil {
			return err
		}
		return s.saveServerPool()
	}
	for _, step := range []struct {
		key       string
		encrypted bool
		wrong     string
	}{
		{"", false, ""},
		{connect.String(), true, ""},
		{"", true, PoolKeyNone},
		{PoolKeyNone, false, ""},
		{PoolKeyNone, false, ""},
		{connect.String(), true, ""},
	} {
		err := restart(step.key)
		if (err == nil) != (step.wrong == "") || (err != nil && !strings.Contains(err.Error(), step.wrong)) {
			t.Fatalf("starting with key %.10q = %v, want %q", step.key, err, step.wrong)
		}
		if p, err := pool.Find(file, "team"); err != nil || p.Encrypted() != step.encrypted {
			t.Fatalf("after key %.10q the pool is encrypted = %t (%v), want %t", step.key, p.Encrypted(), err, step.encrypted)
		}
	}
}

// A server whose listener its embedder closes stops, though an agent's job
// still waits for a runner: the job is cancelled, not waited out.
func TestServerStopsWhenItsListenerCloses(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t) // no runner: the agent waits in the queue
	bare := filepath.Join(t.TempDir(), "origin.git")
	fixture := ""
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
		s.cloneHook = func(ctx context.Context, repo, dest string) error { return cloneFrom(fixture)(ctx, repo, dest) }
	})
	ctx := context.Background()
	fixture = githubFixture(t, d, "hello-stack")
	testutil.Git(t, d.root, "init", "-q", "--bare", bare)
	testutil.Git(t, fixture, "push", "-q", bare, "HEAD:refs/heads/main")
	j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err != nil {
		t.Fatal(err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job = %+v", j)
	}
	if j, err = d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-01", AI: "none"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to wait for a runner", func() bool {
		log, err := d.client.JobLog(ctx, j.ID)
		return err == nil && strings.Contains(log, "Asked the pool team for a machine")
	})
	if err := d.listener.Close(); err != nil {
		t.Fatal(err)
	}
	// Nothing else stops it: the test's cleanup would cancel its context.
	select {
	case <-d.served:
	case <-time.After(20 * time.Second):
		t.Fatal("Serve still runs 20s after its listener closed")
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
	for _, call := range []struct{ method, path, body, feature string }{
		{"GET", "/v1/agents/hello-stack/agent-01/snapshots", "", api.ServerFeatureSnapshots},
		{"POST", "/v1/agents/hello-stack/agent-01/snapshots", `{}`, api.ServerFeatureSnapshots},
		{"POST", "/v1/agents/hello-stack/agent-01/restore", `{}`, api.ServerFeatureSnapshots},
		{"POST", "/v1/agents/hello-stack/agent-01/fork", `{}`, api.ServerFeatureFork},
		{"GET", "/v1/agents/hello-stack/agent-01/android", "", api.ServerFeatureAndroid},
		{"POST", "/v1/agents/hello-stack/agent-01/android/start", `{}`, api.ServerFeatureAndroid},
		{"GET", "/v1/projects/hello-stack/base", "", api.ServerFeatureProjectBase},
		{"POST", "/v1/projects/hello-stack/base", `{}`, api.ServerFeatureProjectBase},
		{"GET", "/v1/image", "", api.ServerFeatureBaseImage},
		{"POST", "/v1/image/build", `{}`, api.ServerFeatureBaseImage},
		{"GET", "/v1/stopped-machines", "", api.ServerFeatureStoppedMachines},
		{"POST", "/v1/projects", `{"path": "/tmp"}`, api.ServerFeatureAddFolder},
		{"PATCH", "/v1/projects/hello-stack", `{"nesting": true}`, api.ServerFeatureNesting},
		{"PATCH", "/v1/projects/hello-stack", `{"placement": "local"}`, api.ServerFeaturePlacement},
		{"PATCH", "/v1/projects/hello-stack", `{"placement": "pool:other"}`, api.ServerFeaturePlacement},
		{"POST", "/v1/agents", `{"project": "hello-stack", "ai": "none", "placement": "local"}`, api.ServerFeaturePlacement},
		{"POST", "/v1/projects/clone", `{"url": "https://github.com/acme/other", "path": "/home/me/other"}`, api.ServerFeatureCloneFolder},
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
		if resp.StatusCode != http.StatusNotImplemented || body.Code != api.ErrorNotOnServer || body.Feature != call.feature || !strings.Contains(body.Error, "AgentBox server") {
			t.Errorf("%s %s = %d %+v; want %d, %s, %s", call.method, call.path, resp.StatusCode, body, http.StatusNotImplemented, api.ErrorNotOnServer, call.feature)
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
	if want := filepath.Join(d.paths.Data, "checkouts", "second"); p.Root != want {
		t.Errorf("cloned into %s; want %s", p.Root, want)
	}
	if ok, _ := d.srv.store.PoolAllows(ctx, "team", p.Name); p.Placement != "pool:team" || !ok {
		t.Fatalf("the cloned project's placement = %q (allowed %v); want pool:team", p.Placement, ok)
	}

	// Removed, its checkout is left behind; adding its link again clones
	// into the same folder, which only the server could clear.
	if err := d.client.RemoveProject(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Root); err != nil {
		t.Fatalf("the removed project's checkout: %v", err)
	}
	j, err = d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack", AddProjectRequest: api.AddProjectRequest{Name: "second"}})
	if err != nil {
		t.Fatalf("adding it again: %v", err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job, again = %+v", j)
	}
	noIncusAsked(t, d)
}

// A second request for a link whose clone is underway is refused: it
// mustn't clear the first's checkout as a removed project's.
func TestServerKeepsACloneUnderway(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	fixture := ""
	cloning, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.cloneHook = func(ctx context.Context, repo, dest string) error {
			if err := cloneFrom(fixture)(ctx, repo, dest); err != nil {
				return err
			}
			first := false
			once.Do(func() { first = true; close(cloning) })
			if first {
				<-release // only the first clone waits: another fails fast
			}
			return nil
		}
	})
	ctx := context.Background()
	fixture = githubFixture(t, d, "hello-stack")
	first, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err != nil {
		t.Fatal(err)
	}
	<-cloning
	dest := filepath.Join(d.paths.Data, "checkouts", "hello-stack")
	_, err = d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err == nil || !strings.Contains(err.Error(), "being cloned into already") {
		t.Errorf("a second clone into %s = %v; want it refused", dest, err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		t.Fatalf("the first clone's checkout after the second request: %v", err)
	}
	close(release)
	if j := waitJobDone(t, d, first.ID); j.Status != api.JobSucceeded {
		t.Fatalf("the first clone = %+v", j)
	}
	if p, err := d.srv.store.Project(ctx, "hello-stack"); err != nil || p.Root != dest {
		t.Fatalf("the first clone's project = %+v, %v; want it in %s", p, err, dest)
	}
}

// A server that can't save its pool once it holds the lock closes the
// database New opened, rather than leaving it open.
func TestServerClosesItsStoreWhenItsPoolCantBeSaved(t *testing.T) {
	t.Parallel()
	p := paths.In(t.TempDir())
	if err := os.MkdirAll(p.Config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pool.File(p.Config), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{Paths: p, PoolOnly: "team", PoolHub: "http://hub.example.com", PoolToken: "abx_k_x", PreviewAddr: "off"})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(context.Background(), ln); err == nil || !strings.Contains(err.Error(), "pool team") {
		t.Fatalf("Serve = %v; want the pool's save to fail", err)
	}
	if _, err := srv.store.Projects(context.Background()); err == nil {
		t.Error("the store is still open")
	}
}

// An AgentBox server's doctor checks what applies to it: its pool and
// whether the hub answers, its disk, git, GitHub, and the logins and tools.
// No Incus, user mapping, storage pool or image, and no host setup to run.
func TestServerDoctorChecksOnlyWhatApplies(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	down := errors.New("dial tcp: connection refused")
	var hubDown atomic.Bool
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.probe = func(_ context.Context, u string) error {
			if hubDown.Load() && u == hub.URL {
				return down
			}
			return nil
		}
	})
	ctx := context.Background()
	report, err := d.client.Doctor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range report.Checks {
		ids = append(ids, c.ID)
		if strings.Contains(c.Fix, "host setup") || strings.Contains(c.Message, "Incus") {
			t.Errorf("%s speaks of the host's Incus on a server: %+v", c.ID, c)
		}
	}
	if got, want := strings.Join(ids, " "), "daemon pool disk git network-github ai-login ai-tool gh github"; got != want {
		t.Errorf("checks = %s\nwant      %s", got, want)
	}
	if c := doctorCheck(t, report, "pool"); c.Status != api.DoctorOK || !strings.Contains(c.Message, "answers") {
		t.Errorf("pool = %+v; want ok, its hub answering", c)
	}
	if c := doctorCheck(t, report, "git"); c.Status != api.DoctorOK {
		t.Errorf("git = %+v", c)
	}

	hubDown.Store(true)
	if report, err = d.client.Doctor(ctx); err != nil {
		t.Fatal(err)
	}
	if c := doctorCheck(t, report, "pool"); c.Status != api.DoctorFail || !strings.Contains(c.Message, "connection refused") || c.Fix == "" {
		t.Errorf("pool, its hub down = %+v; want a failure saying why, with a fix", c)
	}
	// --fix has nothing of Incus's or the image's to start.
	if res, err := d.client.DoctorFix(ctx, api.DoctorFixRequest{}); err != nil || len(res.Fixes) != 0 {
		t.Errorf("DoctorFix = %+v, %v; want nothing started", res.Fixes, err)
	}
	noIncusAsked(t, d)
}

// hungUp is the answer to an asker that went away (an ingress that timed
// out): nothing written to it arrives.
type hungUp struct{ h http.Header }

func (w *hungUp) Header() http.Header       { return w.h }
func (w *hungUp) WriteHeader(int)           {}
func (w *hungUp) Write([]byte) (int, error) { return 0, errors.New("write: broken pipe") }

// A clone whose asker hung up before its answer goes on holding its folder:
// the same link asked for again is refused, rather than finding a folder
// with no project and clearing the first clone's checkout out from under it.
func TestServerCloneOutlivesItsAsker(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	fixture := ""
	cloning, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.cloneHook = func(ctx context.Context, repo, dest string) error {
			if err := cloneFrom(fixture)(ctx, repo, dest); err != nil {
				return err
			}
			first := false
			once.Do(func() { first = true; close(cloning) })
			if first {
				<-release
			}
			return nil
		}
	})
	var releaseOnce sync.Once
	letGo := func() { releaseOnce.Do(func() { close(release) }) }
	defer letGo() // a failure below mustn't leave the clone, and the daemon's shutdown, waiting
	ctx := context.Background()
	fixture = githubFixture(t, d, "hello-stack")
	req := httptest.NewRequest("POST", "/v1/projects/clone", strings.NewReader(`{"url":"https://github.com/acme/hello-stack"}`))
	if err := d.srv.cloneProject(&hungUp{h: http.Header{}}, req); err == nil {
		t.Fatal("answering an asker that hung up succeeded")
	}
	<-cloning
	dest := filepath.Join(d.paths.Data, "checkouts", "hello-stack")
	if _, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"}); err == nil || !strings.Contains(err.Error(), "being cloned into already") {
		t.Errorf("asking again while the first clone runs = %v; want it refused", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		t.Fatalf("the first clone's checkout after asking again: %v", err)
	}
	letGo()
	jobs, err := d.client.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, j := range jobs {
		if j.Kind == "clone" {
			id = j.ID
		}
	}
	if j := waitJobDone(t, d, id); j.Status != api.JobSucceeded {
		t.Fatalf("the first clone = %+v", j)
	}
	if p, err := d.srv.store.Project(ctx, "hello-stack"); err != nil || p.Root != dest {
		t.Fatalf("the project = %+v, %v; want it in %s", p, err, dest)
	}
}

// Many clones of one link at once: one clones, the others are refused, and
// none takes another's folder away.
func TestServerClonesOfOneLinkAtOnce(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	fixture := ""
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.cloneHook = func(ctx context.Context, repo, dest string) error {
			time.Sleep(50 * time.Millisecond) // long enough for the others to arrive
			return cloneFrom(fixture)(ctx, repo, dest)
		}
	})
	ctx := context.Background()
	fixture = githubFixture(t, d, "hello-stack")
	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	var started []string
	for range n {
		wg.Go(func() {
			j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
			if err != nil {
				if !strings.Contains(err.Error(), "already") {
					t.Errorf("a refused clone = %v", err)
				}
				return
			}
			mu.Lock()
			started = append(started, j.ID)
			mu.Unlock()
		})
	}
	wg.Wait()
	// One that asked just before the first was added may have gone into a
	// folder of its own (hello-stack-2), to fail on the name and take only
	// that away: one clone succeeds, whatever the timing.
	succeeded := 0
	for _, id := range started {
		if j := waitJobDone(t, d, id); j.Status == api.JobSucceeded {
			succeeded++
		}
	}
	if len(started) == 0 || succeeded != 1 {
		t.Fatalf("%d clones started, %d succeeded; want 1 to", len(started), succeeded)
	}
	dest := filepath.Join(d.paths.Data, "checkouts", "hello-stack")
	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		t.Fatalf("the checkout after the others: %v", err)
	}
	if p, err := d.srv.store.Project(ctx, "hello-stack"); err != nil || p.Root != dest {
		t.Fatalf("the project = %+v, %v", p, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(dest)); len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("checkouts = %v; want only hello-stack", names)
	}
}
