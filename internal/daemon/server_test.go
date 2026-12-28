package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/bridgecheck"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/credentials"
	"agentbox/internal/github"
	"agentbox/internal/image"
	"agentbox/internal/inagent"
	"agentbox/internal/incus"
	"agentbox/internal/paths"
	"agentbox/internal/pressure"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// fakeIncus stands in for incus: the base image is ready, instances have no
// devices, `copy` can be slowed down or made to fail, and deletions are logged.
const fakeIncus = `case "$1" in
  list) echo '[]' ;;
  query)
    case "$2" in
      */agentbox-base/snapshots) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
      */snapshots) echo '[]' ;;
      *) echo '{"config": {}, "devices": {}}' ;;
    esac ;;
  copy)
    touch "$INCUS_LOG.copying"
    sleep "${COPY_DELAY:-0}"
    if [ -n "$COPY_FAILS" ]; then echo "Error: simulated copy failure" >&2; exit 1; fi ;;
  delete) echo "$*" >> "$INCUS_LOG" ;;
esac
exit 0
`

type testDaemon struct {
	srv    *Server
	client *api.Client
	paths  paths.Paths
	root   string
	// instances is the file the fake incus scripts answer `list` from.
	instances string
	// gitHub is where the daemon's GitHub API root forwards to; setGitHub
	// points it at a test's stub.
	gitHub *atomic.Pointer[url.URL]
	// listener is the listener a testConfig.listen daemon was given, and
	// served is closed once its Serve has returned, whatever stopped it.
	listener net.Listener
	served   <-chan struct{}
	// hub is a client of that listener: what its hub reaches.
	hub *api.Client
	// stop stops the daemon as its cleanup would, for a test that starts
	// another on the same root; the cleanup then does nothing more.
	stop func()
}

// testConfig is what a test sets about its daemon and its fake incus. None of
// it goes through the environment, which is the whole process's, so tests
// that start daemons can run in parallel.
type testConfig struct {
	// log gets the daemon's log; discarded when nil.
	log io.Writer
	// env is exported to the fake incus script, which reads it as it runs:
	// COPY_DELAY, COPY_FAILS, INCUS_FILES.
	env map[string]string
	// instances is what `incus list` answers in the scripts that read
	// $INCUS_INSTANCES; setInstances changes it later.
	instances string
	// previewAddr is Config.PreviewAddr; empty turns the proxy off.
	previewAddr string
	// updateURL is Config.UpdateURL; empty is a port nothing listens on.
	updateURL string
	// setup, when set, is given the daemon before it runs, so its loops
	// never see the real hooks.
	setup func(*Server)
	// dockerPruneTimeout, when set, is the daemon's own (dockerprune.go).
	dockerPruneTimeout time.Duration
	// releasesURL is Config.ReleasesURL; empty is a port nothing listens on.
	releasesURL string
	// updateInterval is Config.UpdateInterval; zero is update.Interval.
	updateInterval time.Duration
	// npmRegistry is Config.NPMRegistry; empty is a port nothing listens on.
	npmRegistry string
	// loginCallbackUnreachable is the daemon's: a browser that can't reach
	// its localhost, as in the VM a Linux host runs AgentBox in.
	loginCallbackUnreachable bool
	// poolOnly, poolHub and poolToken are Config's: an AgentBox server's
	// daemon (serverpool.go).
	poolOnly, poolHub, poolToken string
	// phoneURL is Config.PhoneURL: phones come through a hub.
	phoneURL string
	// listen serves the API on a listener the test makes, with Serve, as a
	// program embedding the daemon does, rather than on Paths.Socket.
	listen bool

	// loginCallbackForwarded is a daemon in AgentBox's VM, whose computer
	// passes a Codex login's callback port on; loginCallbackPort is where
	// the test's stand-in for that callback listens.
	loginCallbackForwarded bool
	loginCallbackPort      int
}

// TestMain sets what every test's daemon needs the same way, once, before any
// test runs, so no test has to set the environment while another runs.
func TestMain(m *testing.M) {
	connectorstest.MaybeStdio()
	maybeSteer()
	firewall = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("no firewall in tests")
	}
	checkBridge = func(context.Context, incus.Client) (bridgecheck.Result, error) {
		return bridgecheck.Result{}, nil
	}
	// The tests' daemons listen on their own paths.Paths, never on a socket
	// the developer's shell points at.
	_ = os.Unsetenv("AGENTBOX_SOCKET")
	// Token checks must not leave the machine: a port nothing listens on
	// stands in for Anthropic, and a check against it answers "not checked".
	_ = os.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	// Nor do image builds: they build here, rather than download the
	// published image.
	_ = os.Setenv("AGENTBOX_IMAGES_URL", "off")
	// The tests may run on an agent, where a daemon sends nothing, ever
	// (update.InAgent): they look at no marker, socket or hostname that is
	// there, and the tests of that rule set what they want to see.
	noAgent := filepath.Join(os.TempDir(), fmt.Sprintf("agentbox-no-agent-%d", os.Getpid()))
	_ = os.Setenv(inagent.MarkerEnv, noAgent+".marker")
	_ = os.Setenv(inagent.SocketEnv, noAgent+".sock")
	_ = os.Setenv(inagent.HostnameEnv, "front-end-host")
	// The daemon runs git itself, so git's isolation from the developer's
	// configuration has to be the whole process's too.
	// Nor on what an earlier release's shared budget left on this host,
	// which the daemon resets at start: a developer's cgroup may well be
	// writable.
	agent.OldBudgetDir = filepath.Join(os.TempDir(), fmt.Sprintf("agentbox-no-budget-%d", os.Getpid()))
	cleanup, err := testutil.IsolateGit()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	if hubBinaryDir != "" {
		_ = os.RemoveAll(hubBinaryDir)
	}
	os.Exit(code)
}

// testDataDir is the data directory of a test's daemon: root/data, or a short
// directory that root/data links to when the test's name, which t.TempDir puts
// in root, would leave no room for the agents' sockets. t.TempDir ends in a
// random number of up to 10 digits, so a name near the limit failed only
// sometimes.
func testDataDir(t *testing.T, root string) string {
	t.Helper()
	data := filepath.Join(root, "data")
	// A daemon started again on the same root.
	if short, err := os.Readlink(data); err == nil {
		return short
	}
	if len(filepath.Join(paths.Paths{Data: data}.AgentSockets(), "0123456789ab.sock")) <= maxSocketPath-10 {
		return data
	}
	short, err := os.MkdirTemp("/tmp", "ab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	// What the test put there before starting the daemon, copied: the test's
	// own directory may be on another file system.
	if _, err := os.Stat(data); err == nil {
		if err := os.CopyFS(short, os.DirFS(data)); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(short, data); err != nil {
		t.Fatal(err)
	}
	return short
}

func startTestDaemon(t *testing.T, root, script string, config ...testConfig) testDaemon {
	t.Helper()
	var tc testConfig
	if len(config) > 0 {
		tc = config[0]
	}
	p := paths.Paths{Config: filepath.Join(root, "config"), Data: testDataDir(t, root)}
	instances := filepath.Join(root, "instances.json")
	if err := os.WriteFile(instances, []byte(cmp.Or(tc.instances, "[]")), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"INCUS_LOG": filepath.Join(root, "incus.log"), "INCUS_INSTANCES_FILE": instances}
	for k, v := range tc.env {
		env[k] = v
	}
	var exports strings.Builder
	for k, v := range env {
		fmt.Fprintf(&exports, "export %s='%s'\n", k, strings.ReplaceAll(v, "'", `'\''`))
	}
	bin := filepath.Join(root, "incus")
	// In place at once, not written over: a daemon started again on the same
	// root may find the last one's still being run ("text file busy").
	if err := os.WriteFile(bin+".new", []byte("#!/bin/sh\n"+exports.String()+script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bin+".new", bin); err != nil {
		t.Fatal(err)
	}
	// GitHub is a stub of this daemon's own, forwarding to wherever the test
	// points it, and failing every request until it does: nothing reaches the real one.
	gitHub := new(atomic.Pointer[url.URL])
	gh := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		if u := gitHub.Load(); u != nil {
			r.SetURL(u)
		}
	}, ErrorLog: log.New(io.Discard, "", 0)})
	t.Cleanup(gh.Close)
	// The update check must not leave the machine either. Tests run as a
	// "dev" build, which never checks; the ones about the check change the
	// version and give the daemon a fake server.
	srv, err := New(Config{
		Paths:            p,
		Incus:            incus.Client{Bin: bin},
		User:             image.User{Name: "dev", UID: 1000, GID: 1000},
		UpdateURL:        cmp.Or(tc.updateURL, "http://127.0.0.1:1"),
		ReleasesURL:      cmp.Or(tc.releasesURL, "http://127.0.0.1:1"),
		NPMRegistry:      cmp.Or(tc.npmRegistry, "http://127.0.0.1:1"),
		UpdateStartDelay: -1,
		UpdateInterval:   tc.updateInterval,
		PreviewAddr:      cmp.Or(tc.previewAddr, "off"),
		GitHubAPI:        gh.URL,
		// Every fake connector server listens on loopback.
		ConnectorsLoopback: true,
		PoolOnly:           tc.poolOnly,
		PoolHub:            tc.poolHub,
		PoolToken:          tc.poolToken,
		PhoneURL:           tc.phoneURL,
		Log:                tc.log,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing in a test may start a real AI tool. askLead already can't — a
	// lead with no adapter answers "no session" — but a distillation's aside
	// session (D78) would launch Claude Code on the host, so it is stubbed
	// here and overridden by the tests that are about it.
	srv.prWatch.every = 0 // tests drive the pull request watch themselves
	srv.incus.every = 0   // and the one on Incus (incuswatch.go)
	srv.disk.every = 0    // and the disk guard (diskguard.go)
	// Asking Codex for its catalog would install it: tests that want a
	// catalog set their own.
	srv.codexModelsFor = func(context.Context) ([]api.ChatOptionChoice, error) { return nil, nil }
	srv.askAside = func(context.Context, state.Agent, string, string) (string, string, error) {
		return "", "", errors.New("this test starts no AI tool")
	}
	// And a finish's review would too: off unless the test is about it.
	srv.askReview = nil
	srv.askHeadline = nil // and so would a review's title
	// Memory (pressure.go) reads this machine's pressure and writes cgroups:
	// a test does neither, and steps the pressure loop itself.
	srv.pressureEvery = 0
	srv.readPressure = func() (pressure.Sample, error) { return pressure.Sample{}, nil }
	srv.readCPUPressure = func() (pressure.PSI, error) { return pressure.PSI{}, nil }
	srv.runCgroups = &fakeRunCgroups{}
	srv.machineCgroups = &fakeMachineCgroups{}
	srv.setMemoryLimit = func(string, int64) error { return nil }
	srv.setIOWeight = func(string, int) error { return nil }
	srv.vmSwap = func() int64 { return 0 }
	srv.setCaps = func(string, agent.Caps) error { return nil }
	srv.thrash = func(string) (agent.ThrashSample, bool) { return agent.ThrashSample{}, false }
	srv.killLargest = func(string, int64) (agent.ThrashKill, error) { return agent.ThrashKill{}, nil }
	srv.memoryEvents = func(string) (agent.MemoryCounts, bool) { return agent.MemoryCounts{}, false }
	srv.oomVictim = func(string) (agent.OOMVictim, bool) { return agent.OOMVictim{}, false }
	srv.shared.on = func() bool { return false }
	if tc.setup != nil {
		tc.setup(srv)
	}
	srv.loginCallbackUnreachable = tc.loginCallbackUnreachable
	srv.loginCallbackForwarded = tc.loginCallbackForwarded
	srv.loginCallbackPort = tc.loginCallbackPort
	if tc.dockerPruneTimeout > 0 {
		srv.dockerPruneTimeout = tc.dockerPruneTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	socket := p.Socket()
	var ln net.Listener
	var hubClient *api.Client
	served := make(chan struct{})
	if tc.listen {
		embedded := filepath.Join(root, "embedded.sock")
		hubClient = api.NewClient(embedded)
		var err error
		if ln, err = net.Listen("unix", embedded); err != nil {
			t.Fatal(err)
		}
		go func() {
			err := srv.Serve(ctx, ln)
			close(served)
			done <- err
		}()
	} else {
		go func() { done <- srv.Run(ctx) }()
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run() = %v", err)
			}
			// A lead's chat still launching writes on after Run has returned.
			srv.chat.Wait()
		})
	}
	t.Cleanup(stop)
	c := api.NewClient(socket)
	waitFor(t, "the daemon to answer", func() bool { return c.Ping(context.Background()) == nil })
	// The sweeps' first passes are over nothing yet, and have to stay that
	// way: one that ran late would find what the test had just made.
	srv.firstSweeps.Wait()
	return testDaemon{srv: srv, client: c, paths: p, root: root, instances: instances, gitHub: gitHub, listener: ln, served: served, hub: hubClient, stop: stop}
}

// fixtureRepo is testutil.FixtureRepo under the daemon's root rather than a
// t.TempDir of its own. A TempDir made after the daemon started is removed
// before it stops — cleanups run last first — and the daemon writes into a
// project's repository: a lead's worktree is registered in its .git.
func (d testDaemon) fixtureRepo(t *testing.T, name string) string {
	t.Helper()
	repos := filepath.Join(d.root, "repos")
	if err := os.MkdirAll(repos, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(repos, "")
	if err != nil {
		t.Fatal(err)
	}
	return testutil.FixtureRepoIn(t, dir, name)
}

// setGitHub points the daemon's GitHub at a test's stub.
func (d testDaemon) setGitHub(t *testing.T, stubURL string) {
	t.Helper()
	u, err := url.Parse(stubURL)
	if err != nil {
		t.Fatal(err)
	}
	// A stub's address is a closed one's reused: it starts on a budget of
	// its own, not on a rate limit an earlier test's stub ran out, and
	// leaves none behind.
	github.ForgetUsage(stubURL)
	t.Cleanup(func() { github.ForgetUsage(stubURL) })
	d.gitHub.Store(u)
}

// setInstances changes what the fake incus answers `list` with.
func (d testDaemon) setInstances(t *testing.T, instances string) {
	t.Helper()
	if err := os.WriteFile(d.instances, []byte(instances), 0o644); err != nil {
		t.Fatal(err)
	}
	// Incus' listing is cached for a second, and the daemon has usually
	// listed since it started: drop it so the next listing sees these.
	if _, err := d.srv.cfg.Incus.ProbeInstances(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// patience is how long a test waits for something that must happen before it
// says it didn't. Only a failing test waits it out, so it is far more than a
// machine shared with other agents' work takes: 10 seconds weren't enough
// for one to create an agent.
const patience = time.Minute

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestProjectsAPI(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")

	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "hello-stack" || p.Branch != "main" || p.Root != repo {
		t.Errorf("AddProject() = %+v", p)
	}
	_, err = d.client.AddProject(ctx, api.AddProjectRequest{Path: repo})
	var se *api.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusConflict {
		t.Errorf("adding a project twice: got %v, want 409", err)
	}
	if projects, err := d.client.Projects(ctx); err != nil || len(projects) != 1 {
		t.Errorf("Projects() = %+v, %v", projects, err)
	}
	// An ignored .env is found by the single-project GET, not the list: finding it walks the whole tree.
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("X=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if projects, err := d.client.Projects(ctx); err != nil || len(projects) != 1 || len(projects[0].EnvFiles) != 0 || projects[0].Branch != "main" {
		t.Errorf("Projects() lists env files or lost the branch: %+v, %v", projects, err)
	}
	if one, err := d.client.Project(ctx, "hello-stack"); err != nil || len(one.EnvFiles) != 1 {
		t.Errorf("Project().EnvFiles = %+v, %v; want the ignored .env", one.EnvFiles, err)
	}
	if brief, err := d.client.Brief(ctx, "hello-stack", "agent-07"); err != nil || !strings.Contains(brief, "`agentbox/agent-07`") {
		t.Errorf("Brief() = %q, %v", brief, err)
	}
	if _, ok, err := d.client.Base(ctx, "hello-stack"); ok || err != nil {
		t.Errorf("Base() = %v, %v; want no base", ok, err)
	}
	if err := d.client.RemoveProject(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if err := d.client.RemoveProject(ctx, "hello-stack"); !api.IsNotFound(err) {
		t.Errorf("removing a missing project: got %v, want 404", err)
	}
}

// A project starts with its agents not pushing; turning agent PRs on is kept,
// reported back, and reaches the brief its agents are given.
func TestUpdateProjectAgentPRs(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	root := d.fixtureRepo(t, "hello-stack")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if p.AgentPRs {
		t.Error("a new project's agents push their own pull requests")
	}
	// With no remote there's nowhere to push at all, which the brief says.
	if brief, _ := d.client.Brief(ctx, "hello-stack", "agent-07"); !strings.Contains(brief, "**This project has no remote**") {
		t.Errorf("no remote: the brief doesn't say so:\n%s", brief)
	}
	testutil.Git(t, root, "remote", "add", "origin", "https://github.com/acme/hello-stack.git")
	if brief, _ := d.client.Brief(ctx, "hello-stack", "agent-07"); !strings.Contains(brief, "Don't push.") {
		t.Errorf("off: the brief doesn't tell the agent not to push:\n%s", brief)
	}
	if p, err = d.client.SetAgentPRs(ctx, "hello-stack", true); err != nil || !p.AgentPRs {
		t.Fatalf("SetAgentPRs(on) = %+v, %v", p, err)
	}
	if p, err := d.client.Project(ctx, "hello-stack"); err != nil || !p.AgentPRs {
		t.Errorf("Project() after SetAgentPRs(on) = %+v, %v", p, err)
	}
	if brief, _ := d.client.Brief(ctx, "hello-stack", "agent-07"); !strings.Contains(brief, "open a pull request") || strings.Contains(brief, "Don't push.") {
		t.Errorf("on: the brief doesn't tell the agent to open its pull request:\n%s", brief)
	}
}

func TestClaudeAccountsAPI(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}

	auth, err := d.client.Auth(ctx)
	if err != nil || auth.Claude || len(auth.ClaudeAccounts) != 0 {
		t.Fatalf("Auth() with no login = %+v, %v", auth, err)
	}
	for _, account := range []string{"personal", "work"} {
		if err := d.client.SaveClaudeToken(ctx, api.ClaudeTokenRequest{Account: account, Token: "sk-ant-oat01-" + account}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.client.SetDefaultClaudeAccount(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	auth, err = d.client.Auth(ctx)
	if err != nil || !auth.Claude || len(auth.ClaudeAccounts) != 2 {
		t.Fatalf("Auth() = %+v, %v", auth, err)
	}
	if auth.ClaudeAccounts[1].Name != "work" || !auth.ClaudeAccounts[1].Default {
		t.Errorf("accounts = %+v", auth.ClaudeAccounts)
	}

	// A project picks an account, and only one that exists.
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{ClaudeAccount: ptr("nope")}); err == nil {
		t.Error("a project accepted an account that isn't stored")
	}
	p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{ClaudeAccount: ptr("personal")})
	if err != nil || p.ClaudeAccount != "personal" {
		t.Fatalf("UpdateProject() = %+v, %v", p, err)
	}
	if p, err := d.client.Project(ctx, "hello-stack"); err != nil || p.ClaudeAccount != "personal" {
		t.Errorf("Project() = %+v, %v", p, err)
	}
	if p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{ClaudeAccount: ptr("")}); err != nil || p.ClaudeAccount != "" {
		t.Errorf("clearing the project's account = %+v, %v", p, err)
	}

	// Removing an account leaves the other one as the default.
	if err := d.client.RemoveClaudeAccount(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	if auth, err = d.client.Auth(ctx); err != nil || len(auth.ClaudeAccounts) != 1 || !auth.ClaudeAccounts[0].Default {
		t.Errorf("Auth() after the removal = %+v, %v", auth, err)
	}
	if err := d.client.RemoveClaudeAccount(ctx, "work"); err == nil {
		t.Error("removing an unknown account succeeded")
	}
}

// TestGitHubAccountsAPI mirrors TestClaudeAccountsAPI. Accounts are seeded by
// writing tokens directly, since SaveGitHubToken checks them against GitHub
// over the network before storing them, which this test doesn't want to need.
func TestGitHubAccountsAPI(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}

	auth, err := d.client.Auth(ctx)
	if err != nil || auth.GitHub || len(auth.GitHubAccounts) != 0 {
		t.Fatalf("Auth() with no accounts = %+v, %v", auth, err)
	}
	creds := credentials.Store{Dir: d.paths.Credentials()}
	for _, account := range []string{"personal", "work"} {
		if err := creds.SaveGitHubToken(account, "gho_"+account); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.client.SetDefaultGitHubAccount(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	auth, err = d.client.Auth(ctx)
	if err != nil || !auth.GitHub || len(auth.GitHubAccounts) != 2 {
		t.Fatalf("Auth() = %+v, %v", auth, err)
	}
	if auth.GitHubAccounts[1].Name != "work" || !auth.GitHubAccounts[1].Default {
		t.Errorf("accounts = %+v", auth.GitHubAccounts)
	}

	// A project picks an account, and only one that exists.
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: ptr("nope")}); err == nil {
		t.Error("a project accepted an account that isn't stored")
	}
	p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: ptr("personal")})
	if err != nil || p.GitHubAccount != "personal" {
		t.Fatalf("UpdateProject() = %+v, %v", p, err)
	}
	if p, err := d.client.Project(ctx, "hello-stack"); err != nil || p.GitHubAccount != "personal" {
		t.Errorf("Project() = %+v, %v", p, err)
	}
	if p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: ptr("")}); err != nil || p.GitHubAccount != "" {
		t.Errorf("clearing the project's account = %+v, %v", p, err)
	}

	// Removing an account leaves the other one as the default.
	if err := d.client.RemoveGitHubAccount(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	if auth, err = d.client.Auth(ctx); err != nil || len(auth.GitHubAccounts) != 1 || !auth.GitHubAccounts[0].Default {
		t.Errorf("Auth() after the removal = %+v, %v", auth, err)
	}
	if err := d.client.RemoveGitHubAccount(ctx, "work"); err == nil {
		t.Error("removing an unknown account succeeded")
	}
}

// TestUpdateProjectMovesAgentsGitHubAccountOnlyWhenAsked is
// TestUpdateProjectMovesAgentsOnlyWhenAsked for MoveGitHubAgents.
func TestUpdateProjectMovesAgentsGitHubAccountOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), readyOneAgentIncus)
	ctx := context.Background()
	creds := credentials.Store{Dir: d.paths.Credentials()}
	for _, name := range []string{"default", "work"} {
		if err := creds.SaveGitHubToken(name, "gho_"+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := creds.SaveClaudeToken("default", "sk-ant-oat01-default"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	def := "default"
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: &def}); err != nil {
		t.Fatal(err)
	}
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	job, err := lead.CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Reminders page", Task: "add it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
		t.Fatal(err)
	}
	agents, err := d.client.Agents(ctx, "hello-stack")
	if err != nil || len(agents) != 1 || agents[0].GitHubAccount != "default" {
		t.Fatalf("Agents() before the move = %+v, %v, want one agent on default", agents, err)
	}

	work := "work"
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: &work, MoveGitHubAgents: true}); err != nil {
		t.Fatal(err)
	}
	if agents, err = d.client.Agents(ctx, "hello-stack"); err != nil || agents[0].GitHubAccount != "work" {
		t.Fatalf("Agents() after MoveGitHubAgents = %+v, %v, want the agent moved to work", agents, err)
	}

	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{GitHubAccount: &def}); err != nil {
		t.Fatal(err)
	}
	if agents, err = d.client.Agents(ctx, "hello-stack"); err != nil || agents[0].GitHubAccount != "work" {
		t.Fatalf("Agents() after the plain change = %+v, %v, want the agent to stay on work", agents, err)
	}
}

// A project's accounts can be chosen as it is added, rather than picked
// afterwards on its page: the same names, checked the same way, so a typo is
// refused before the project exists rather than leaving it on the wrong
// account.
func TestAddProjectPicksItsAccounts(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	creds := credentials.Store{Dir: d.paths.Credentials()}
	if err := creds.SaveClaudeToken("work", "sk-work"); err != nil {
		t.Fatal(err)
	}
	if err := creds.SaveGitHubToken("work", "gho_work"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		req  api.AddProjectRequest
		want string
	}{
		{req: api.AddProjectRequest{ClaudeAccount: "nope"}, want: `no Claude Code account named "nope"`},
		{req: api.AddProjectRequest{GitHubAccount: "nope"}, want: `no GitHub account named "nope"`},
	} {
		req := tc.req
		req.Path = d.fixtureRepo(t, "hello-stack")
		req.Name = "refused"
		_, err := d.client.AddProject(ctx, req)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("AddProject(%+v) = %v, want %s", tc.req, err, tc.want)
		}
		if _, err := d.client.Project(ctx, "refused"); err == nil {
			t.Error("the project was added anyway")
		}
	}

	p, err := d.client.AddProject(ctx, api.AddProjectRequest{
		Path: d.fixtureRepo(t, "hello-stack"), Name: "pawly", ClaudeAccount: "work", GitHubAccount: "work",
	})
	if err != nil || p.ClaudeAccount != "work" || p.GitHubAccount != "work" {
		t.Fatalf("AddProject() = %+v, %v", p, err)
	}
	// It is stored, not only echoed back.
	if stored, err := d.client.Project(ctx, "pawly"); err != nil || stored.ClaudeAccount != "work" || stored.GitHubAccount != "work" {
		t.Errorf("Project() = %+v, %v", stored, err)
	}
	// Nothing chosen still means the machine's default account.
	plain, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack"), Name: "plain"})
	if err != nil || plain.ClaudeAccount != "" || plain.GitHubAccount != "" {
		t.Errorf("AddProject() with no accounts = %+v, %v", plain, err)
	}
}

func TestFailedCreateJobRollsBack(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{env: map[string]string{"COPY_FAILS": "1"}})
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}

	events := make(chan api.Event, 256)
	eventsCtx, stopEvents := context.WithCancel(ctx)
	defer stopEvents()
	go func() {
		_ = d.client.Events(eventsCtx, func(ev api.Event) error {
			events <- ev
			return nil
		})
	}()
	waitFor(t, "an event subscriber", func() bool { return d.srv.events.subscribers() > 0 })

	j, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != api.JobRunning || j.Kind != "create" {
		t.Errorf("CreateAgent() = %+v", j)
	}
	var log bytes.Buffer
	if err := d.client.FollowJobLog(ctx, j.ID, &log); err != nil {
		t.Fatal(err)
	}
	if j, err = d.client.Job(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "simulated copy failure") {
		t.Errorf("job after following it = %+v", j)
	}
	if !strings.Contains(log.String(), "copying the base failed; rolling back") {
		t.Errorf("job log:\n%s", log.String())
	}
	if agents, err := d.client.Agents(ctx, ""); err != nil || len(agents) != 0 {
		t.Errorf("agents after the rollback: %+v, %v", agents, err)
	}
	record, err := d.srv.store.Job(ctx, j.ID)
	if err != nil || record.Status != api.JobFailed || !strings.Contains(record.Log, "rolling back") {
		t.Errorf("stored job = %+v, %v", record, err)
	}

	var statuses []string
	for len(statuses) < 2 {
		select {
		case ev := <-events:
			var info api.Job
			if ev.Type == api.EventJob && json.Unmarshal(ev.Data, &info) == nil && info.ID == j.ID {
				statuses = append(statuses, info.Status)
			}
		case <-time.After(patience):
			t.Fatalf("job events so far: %v", statuses)
		}
	}
	if statuses[0] != api.JobRunning || statuses[1] != api.JobFailed {
		t.Errorf("job events = %v, want [running failed]", statuses)
	}
}

func TestCancelJobRollsBack(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	d := startTestDaemon(t, root, fakeIncus, testConfig{env: map[string]string{"COPY_DELAY": "1"}})
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}

	j, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", AI: "none", Name: "slow"})
	if err != nil {
		t.Fatal(err)
	}
	// The log line comes before the copy step checks for a cancellation, so
	// wait for incus itself to be copying, or the cancel may land before there
	// is an instance to roll back.
	waitFor(t, "the copy to start", func() bool {
		_, err := os.Stat(filepath.Join(root, "incus.log.copying"))
		return err == nil
	})
	j, err = d.client.CancelJob(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != api.JobCancelled {
		t.Errorf("CancelJob() = %+v, want cancelled", j)
	}
	if deleted, _ := os.ReadFile(filepath.Join(root, "incus.log")); !strings.Contains(string(deleted), "delete --force ab-hello-stack-slow") {
		t.Errorf("the rollback didn't delete the instance; incus deletions:\n%s", deleted)
	}
	if agents, _ := d.client.Agents(ctx, ""); len(agents) != 0 {
		t.Errorf("agents after cancelling: %+v", agents)
	}
}

// oneAgentIncus reports a single running instance, ab-hello-stack-agent-01.
const oneAgentIncus = `case "$1" in
  list) echo '[{"name": "ab-hello-stack-agent-01", "status": "Running", "state": {"network": {"eth0": {"addresses": [{"family": "inet", "address": "10.1.2.3"}]}}}}]' ;;
  query) echo '[]' ;;
esac`

// addTestAgent records hello-stack/agent-01 without creating anything.
func addTestAgent(t *testing.T, d testDaemon) state.Agent {
	t.Helper()
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	a := state.Agent{
		Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/agent-01", Worktree: "/worktrees/agent-01", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	return a
}

// busyBinaryIncus is fakeIncus for agents whose agentbox binary is running:
// like the real `incus file push`, which opens its target for writing, a push
// straight onto /usr/local/bin/agentbox fails with "text file busy".
const busyBinaryIncus = `case "$1" in
  list) echo '[{"name": "ab-hello-stack-agent-01", "status": "Running"}, {"name": "ab-hello-stack-agent-02", "status": "Running"}, {"name": "ab-hello-stack-agent-03", "status": "Running"}]' ;;
  query) echo '{"config": {}, "devices": {"agentbox": {}}}' ;;
  file)
    case "$4" in
      */usr/local/bin/agentbox) echo "Error: open /usr/local/bin/agentbox: text file busy" >&2; exit 1 ;;
    esac
    echo "$*" >> "$INCUS_LOG" ;;
  exec) echo "$*" >> "$INCUS_LOG" ;;
esac
exit 0
`

// A daemon started on a new build must hand that build to every running
// agent, even though each one is running the old binary as its MCP servers.
func TestReconcileUpdatesEveryReadyAgentsBinary(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	log := &syncBuffer{}
	d := startTestDaemon(t, root, busyBinaryIncus, testConfig{log: log, setup: func(s *Server) { s.cfg.Binary = filepath.Join(root, "agentbox") }})
	ctx := context.Background()
	addTestAgent(t, d)
	for _, a := range []state.Agent{
		{Name: "agent-02", Status: state.AgentReady},
		{Name: "agent-03", Status: state.AgentCreating},
	} {
		a.Project, a.AI, a.Instance, a.Branch, a.CreatedAt = "hello-stack", "none", "ab-hello-stack-"+a.Name, "agentbox/"+a.Name, time.Now()
		if err := d.srv.store.AddAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(filepath.Join(root, "incus.log"))

	d.srv.reconcile(ctx)      // what the daemon does when it starts
	d.srv.settleMachines(ctx) // and once Incus answers

	if strings.Contains(log.String(), "in-agent API") {
		t.Errorf("reconcile logged a failure:\n%s", log.String())
	}
	got, _ := os.ReadFile(filepath.Join(root, "incus.log"))
	for _, inst := range []string{"ab-hello-stack-agent-01", "ab-hello-stack-agent-02"} {
		for _, want := range []string{
			"file push " + d.srv.cfg.Binary + " " + inst + "/usr/local/bin/agentbox.new --mode 0755",
			"exec " + inst + " -- mv -f /usr/local/bin/agentbox.new /usr/local/bin/agentbox",
		} {
			if !strings.Contains(string(got), want) {
				t.Errorf("incus calls lack %q:\n%s", want, got)
			}
		}
	}
	if strings.Contains(string(got), "agent-03") {
		t.Errorf("reconcile touched an agent still being created:\n%s", got)
	}
}

func TestNewSubscriberGetsEachAgentOnce(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	addTestAgent(t, d)

	events := make(chan api.Event, 64)
	eventsCtx, stopEvents := context.WithCancel(ctx)
	defer stopEvents()
	go func() {
		_ = d.client.Events(eventsCtx, func(ev api.Event) error {
			events <- ev
			return nil
		})
	}()
	waitFor(t, "an event subscriber", func() bool { return d.srv.events.subscribers() > 0 })
	d.srv.refreshAgents(ctx) // what the watcher does every two seconds

	var changes []api.AgentChange
	for timeout := time.After(500 * time.Millisecond); ; {
		select {
		case ev := <-events:
			var change api.AgentChange
			if ev.Type == api.EventAgent && json.Unmarshal(ev.Data, &change) == nil {
				changes = append(changes, change)
			}
			continue
		case <-timeout:
		}
		break
	}
	if len(changes) != 1 || changes[0].Ref != "hello-stack/agent-01" || changes[0].State != "running" {
		t.Errorf("agent events for a new subscriber = %+v, want hello-stack/agent-01 running once", changes)
	}
}

func TestInAgentAPIOnlyDescribesItsAgent(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}

	socket := d.srv.agentSocketPath(a.Instance)
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("in-agent socket %s: %v, %v", socket, info, err)
	}
	inAgent := api.NewClient(socket)
	self, err := inAgent.Self(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if self.Ref != "hello-stack/agent-01" || self.IP != "10.1.2.3" || self.State != "running" {
		t.Errorf("Self() = %+v", self)
	}
	if _, err := inAgent.Projects(ctx); err == nil || !strings.Contains(err.Error(), "not available inside an agent") {
		t.Errorf("listing projects from inside an agent: got %v", err)
	}
	if _, err := inAgent.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack"}); err == nil {
		t.Error("creating an agent from inside an agent succeeded")
	}
}

func TestPreviewProxyReachesAnAgentsPort(t *testing.T) {
	t.Parallel()
	var sawHost string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawHost = r.Host
		_, _ = fmt.Fprint(w, "hello from the agent")
	}))
	defer app.Close()
	_, appPort, _ := net.SplitHostPort(app.Listener.Addr().String())

	d := startTestDaemon(t, t.TempDir(), strings.ReplaceAll(oneAgentIncus, "10.1.2.3", "127.0.0.1"), testConfig{previewAddr: "127.0.0.1:0"})
	addTestAgent(t, d)
	info, err := d.client.Preview(context.Background())
	if err != nil || info.Addr == "" {
		t.Fatalf("Preview() = %+v, %v", info, err)
	}
	_, previewPort, _ := net.SplitHostPort(info.Addr)

	get := func(host string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, "http://"+info.Addr+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	host := appPort + ".agent-01.hello-stack.localhost:" + previewPort
	if code, body := get(host); code != http.StatusOK || body != "hello from the agent" || sawHost != host {
		t.Errorf("preview of %s = %d %q, and the agent's server saw Host %q", host, code, body, sawHost)
	}
	if code, body := get(appPort + ".agent-09.hello-stack.localhost"); code != http.StatusBadGateway {
		t.Errorf("preview of a missing agent = %d %q, want 502", code, body)
	}
	if code, _ := get("localhost:" + previewPort); code != http.StatusNotFound {
		t.Errorf("preview without an agent in the host name = %d, want 404", code)
	}
}

func TestRefusesSocketPathsTooLongForUnixSockets(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	p := paths.Paths{Config: filepath.Join(root, "config"), Data: filepath.Join(root, "data")}
	srv, err := New(Config{Paths: p, Incus: incus.Client{Bin: "false"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "longer than unix sockets allow") {
		t.Errorf("Run() with a %d-byte socket path = %v", len(p.Socket()), err)
	}
}

func TestRestartFailsInterruptedJobs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	p := paths.Paths{Config: filepath.Join(root, "config"), Data: filepath.Join(root, "data")}
	st, err := state.Open(p.StateDB())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddJob(context.Background(), state.Job{ID: "deadbeef", Kind: "create", Target: "hello-stack", Status: api.JobRunning, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	d := startTestDaemon(t, root, fakeIncus)
	j, err := d.client.Job(context.Background(), "deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "daemon stopped") {
		t.Errorf("interrupted job after a restart = %+v", j)
	}

	if err := d.client.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the daemon to stop", func() bool { return d.client.Ping(context.Background()) != nil })
}

// A stored token Anthropic no longer takes is worth as much as no token at
// all: every agent on it fails with a 401 that explains nothing. The Setup
// page says so where the login is set up, and the account carries it to the
// app, which badges it.
func TestSetupReportsARejectedClaudeToken(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if err := d.client.SaveClaudeToken(ctx, api.ClaudeTokenRequest{Token: "sk-ant-oat01-example"}); err != nil {
		t.Fatal(err)
	}
	if c := setupCheck(t, d, "claude"); c.Status != api.SetupOK {
		t.Fatalf("a login nothing has refused is %+v", c)
	}
	creds := credentials.Store{Dir: d.paths.Credentials()}
	// Let the check the page just asked for settle, so the rejection below is
	// the last word rather than a race with it.
	if _, err := creds.CheckClaudeAccount(ctx, ""); err != nil {
		t.Fatal(err)
	}

	// What an agent's chat reports when its own turn is refused.
	if err := creds.RejectClaudeAccount("", "OAuth access token is invalid."); err != nil {
		t.Fatal(err)
	}
	c := setupCheck(t, d, "claude")
	// A rejection is a warning, not a reason to hold up the wizard: a stored
	// token still counts as a login, and the wizard's own skippable() check
	// never blocks on the claude step, only on Required checks.
	if c.Status != api.SetupWarn || !strings.Contains(c.Detail, "rejected") || c.Fix != "agentbox auth claude" {
		t.Errorf("a rejected login is %+v", c)
	}
	auth, err := d.client.Auth(ctx)
	if err != nil || len(auth.ClaudeAccounts) != 1 || auth.ClaudeAccounts[0].Valid != "rejected" {
		t.Fatalf("Auth() = %+v, %v", auth, err)
	}

	// Storing a new token is a fresh start: nothing has refused this one.
	if err := d.client.SaveClaudeToken(ctx, api.ClaudeTokenRequest{Token: "sk-ant-oat01-new"}); err != nil {
		t.Fatal(err)
	}
	if c := setupCheck(t, d, "claude"); c.Status != api.SetupOK {
		t.Errorf("after logging in again, the check is %+v", c)
	}
	if auth, err := d.client.Auth(ctx); err != nil || auth.ClaudeAccounts[0].Valid != "" {
		t.Errorf("Auth() after logging in again = %+v, %v", auth, err)
	}
	if auth.ClaudeAccounts[0].SavedAt.IsZero() {
		t.Error("the new token has no saved date")
	}
}

// A project can start from a repository AgentBox makes: a new folder on main
// with an initial commit, so there's something to branch agents from. A
// folder with files in it is only committed when asked, and a refusal leaves
// nothing behind.
func TestAddProjectCreatesARepository(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	parent := t.TempDir()

	fresh := filepath.Join(parent, "My App")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: fresh, Create: true})
	if err != nil || p.Name != "my-app" || p.DisplayName != "My App" || p.Root != fresh || p.Branch != "main" {
		t.Fatalf("AddProject(create) = %+v, %v", p, err)
	}
	if got := testutil.Git(t, fresh, "log", "--format=%s"); got != "Initial commit" {
		t.Errorf("log = %q", got)
	}

	// Taken names are refused before the folder is made.
	taken := filepath.Join(parent, "taken")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: taken, Name: "my-app", Create: true}); err == nil || !strings.Contains(err.Error(), "already a project called My App") {
		t.Errorf("AddProject(taken name) = %v", err)
	}
	if _, err := os.Stat(taken); err == nil {
		t.Error("the refused project's folder was made anyway")
	}

	// A folder with files in it says so, and is committed only when asked.
	notes := filepath.Join(parent, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notes, "todo.md"), []byte("- ship\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = d.client.AddProject(ctx, api.AddProjectRequest{Path: notes, Create: true})
	if !api.HasReason(err, api.ErrorFolderNotEmpty) {
		t.Fatalf("AddProject(non-empty) = %v, want %s", err, api.ErrorFolderNotEmpty)
	}
	if p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: notes, Create: true, CommitFiles: true}); err != nil || p.Name != "notes" {
		t.Fatalf("AddProject(commit files) = %+v, %v", p, err)
	}
	if got := testutil.Git(t, notes, "ls-tree", "--name-only", "HEAD"); got != "todo.md" {
		t.Errorf("committed %q", got)
	}

	// A repository that already has commits is added as it is.
	existing := d.fixtureRepo(t, "hello-stack")
	if p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: existing, Name: "existing", Create: true}); err != nil || p.Root != existing {
		t.Errorf("AddProject(existing repository) = %+v, %v", p, err)
	}
	// A folder inside one isn't made.
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: filepath.Join(existing, "sub"), Name: "nested", Create: true}); err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Errorf("AddProject(nested) = %v", err)
	}
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: "relative/path", Create: true}); err == nil || !strings.Contains(err.Error(), "isn't a full path") {
		t.Errorf("AddProject(relative) = %v", err)
	}
}
