package agent_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/secrets"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
	"agentbox/internal/trace"
)

// quick is the scale of timedIncus's delays in the tests that check an order
// rather than a time.
const quick = 0.05

// timedSetup is a project whose agents get everything a create can give one,
// with a secret mapped to a host when mapped is set, on a timedIncus.
func timedSetup(t *testing.T, scale float64, mapped bool) (fixture, *timedIncus) {
	t.Helper()
	inc := newTimedIncus(scale)
	f := setup(t, fakeIncus(t, "exit 1"))
	f.m.Runtime = inc
	dir := t.TempDir()
	f.m.Binary = filepath.Join(dir, "agentbox")
	if err := os.WriteFile(f.m.Binary, []byte("agentbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	socket := func(kind string) func(string) string {
		return func(instance string) string { return filepath.Join(dir, kind, instance+".sock") }
	}
	f.m.AgentSocket = socket("api")
	f.m.SecretProxySocket = socket("secrets")
	f.m.SecretProxyCA = []byte("ca")
	f.m.BrowserSocket = func(instance, service string) string { return filepath.Join(dir, "browser", instance, service) }
	f.m.ImageCacheSocket = func(context.Context) string { return filepath.Join(dir, "image-cache.sock") }
	f.m.PackageCacheDir = func(context.Context) string { return dir }
	f.m.SetReadingMemory(func() { time.Sleep(time.Duration(float64(tookMemory) * scale)) })
	if mapped {
		ctx := context.Background()
		if _, err := f.m.Secrets.Set(ctx, "hello-stack", "", "TOKEN", "a-long-enough-value"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.m.Secrets.SetDelivery(ctx, "hello-stack", "", "TOKEN", secrets.Delivery{Host: "api.example.com", Header: "Authorization"}); err != nil {
			t.Fatal(err)
		}
	}
	return f, inc
}

// later has f's creates leave what Create leaves for later until run is
// called, which returns once it is done.
func later(f fixture) (run func()) {
	var rest []func(context.Context, *agent.Manager)
	f.m.Later = func(fn func(context.Context, *agent.Manager)) { rest = append(rest, fn) }
	return func() {
		for _, fn := range rest {
			fn(context.Background(), f.m)
		}
		rest = nil
	}
}

// What a create does before its machine starts is one change; the proxies are
// plugged in once it runs, since each would keep the start from ending for a
// second; and what else there is to do goes on while the first one is.
func TestCreateGoesOnWhileIncusAddsAProxy(t *testing.T) {
	f, inc := timedSetup(t, quick, true)
	run := later(f)
	// The in-agent API's device isn't in until these have been done.
	inc.fail = func(call string) error {
		if call != "edit +agentbox" {
			return nil
		}
		for _, meanwhile := range []string{"push /usr/local/bin/agentbox.new", "write /home/dev/.gitconfig", "run git -C"} {
			for tries := 0; len(inc.did(meanwhile)) == 0; tries++ {
				if tries == 3000 {
					return fmt.Errorf("%q waited for the device", meanwhile)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		return nil
	}
	a, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", Task: "Fix the login"})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Since(inc.began)

	start := inc.one(t, "start")
	var before []string
	for _, c := range inc.did("edit") {
		if c.start < start.start {
			before = append(before, c.what)
		}
	}
	if len(before) != 1 || !strings.Contains(before[0], "+worktree +gitdir") || !strings.Contains(before[0], "+pkgcache") {
		t.Errorf("changes before the start = %q, want one with the mounts and the package caches", before)
	}
	secret := inc.one(t, "edit +agentbox-secrets")
	api := inc.did("edit +agentbox")[0]
	session := inc.did("run tmux")
	if len(session) == 0 || session[0].start < api.end || session[0].start < secret.end {
		t.Errorf("the session started before the devices its AI tool needs were there: %+v", inc.did(""))
	}

	// What the first turn doesn't need comes after.
	for _, what := range []string{"snapshot", "browser", "exec docker on demand", "edit +imagecache"} {
		if got := inc.did(what); len(got) != 0 {
			t.Errorf("%q ran before the agent began", what)
		}
	}
	if a.Status != state.AgentReady {
		t.Errorf("status = %q", a.Status)
	}
	run()
	order := []timedCall{inc.one(t, "snapshot"), inc.one(t, "edit +imagecache"), inc.one(t, "exec docker on demand"), inc.one(t, "browser start")}
	for i, c := range order {
		if c.start < began || i > 0 && c.start < order[i-1].end {
			t.Errorf("what is left ran in another order: %+v", order)
		}
	}
}

// Without anything to do it later, a create does all of it before it returns.
func TestCreateWithoutLaterFinishesItself(t *testing.T) {
	f, inc := timedSetup(t, quick, false)
	if _, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none"}); err != nil {
		t.Fatal(err)
	}
	inc.one(t, "snapshot")
	inc.one(t, "browser start")
	if got := inc.did("edit +agentbox-secrets"); len(got) != 0 {
		t.Error("an agent with no secret mapped to a host got the secret proxy")
	}
}

// Whichever step fails, alone or beside others, the create leaves nothing: no
// machine, worktree, branch, snapshot or row, and nothing still running.
func TestCreateUndoesEverythingWhicheverStepFails(t *testing.T) {
	for _, tc := range []struct{ call, step string }{
		{"copy", "copying the base"},
		{"edit +worktree", "devices"},
		{"start", "starting the machine"},
		{"boot", "waiting for the machine"},
		{"run git -C", "worktree mount"},
		{"exec chown", "worktree mount"},
		{"push ", "in-agent API"},
		{"exec mv", "in-agent API"},
		{"edit +agentbox", "in-agent API"},
		{"write /home/dev/.gitconfig", "configure"},
		{"write /home/dev/.tmux.conf", "configure"},
		{"run tmux", "session"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			f, inc := timedSetup(t, quick, true)
			ran := false
			f.m.Later = func(func(context.Context, *agent.Manager)) { ran = true }
			withRemote(t, f)
			inc.fail = func(call string) error {
				if strings.HasPrefix(call, tc.call) {
					return errors.New("no luck")
				}
				return nil
			}
			_, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", Branch: "gone", Task: "t"})
			var failed *agent.CreateError
			if !errors.As(err, &failed) || failed.Step != tc.step || !strings.Contains(err.Error(), "no luck") {
				t.Errorf("Create() = %v, want it failed at %q", err, tc.step)
			}
			if ran {
				t.Error("a create that failed left something for later")
			}
			nothingLeft(t, f, inc)
		})
	}
}

// A create cancelled at any moment leaves nothing either.
func TestCreateCancelledLeavesNothing(t *testing.T) {
	for _, call := range []string{"copy", "edit +worktree", "boot", "edit +agentbox", "push ", "write /home/dev/.tmux.conf"} {
		t.Run(call, func(t *testing.T) {
			f, inc := timedSetup(t, quick, true)
			f.m.Later = func(func(context.Context, *agent.Manager)) { t.Error("a cancelled create left something for later") }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			inc.fail = func(c string) error {
				if strings.HasPrefix(c, call) {
					cancel()
				}
				return nil
			}
			if _, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Branch: "gone"}); !errors.Is(err, context.Canceled) {
				t.Errorf("Create() = %v, want it cancelled", err)
			}
			nothingLeft(t, f, inc)
		})
	}
}

func nothingLeft(t *testing.T, f fixture, inc *timedIncus) {
	t.Helper()
	ctx := context.Background()
	if agents, err := f.st.Agents(ctx, "hello-stack"); err != nil || len(agents) != 0 {
		t.Errorf("agents left: %+v, %v", agents, err)
	}
	inc.mu.Lock()
	for name, m := range inc.machines {
		if name != "ab-hello-stack-base" {
			t.Errorf("the machine %s is left (%s)", name, m.status)
		}
	}
	calls := len(inc.calls)
	for _, m := range inc.mistakes {
		t.Error(m)
	}
	inc.mu.Unlock()
	if out := testutil.Git(t, f.repo.Root, "worktree", "list"); strings.Contains(out, "agent-01") {
		t.Errorf("a worktree is left:\n%s", out)
	}
	if out := testutil.Git(t, f.repo.Root, "for-each-ref", "refs/heads/agentbox", "refs/agentbox"); out != "" {
		t.Errorf("refs are left:\n%s", out)
	}
	time.Sleep(20 * time.Millisecond)
	inc.mu.Lock()
	defer inc.mu.Unlock()
	if len(inc.calls) != calls {
		t.Errorf("still at work after Create returned: %+v", inc.calls[calls:])
	}
}

// An agent destroyed while what is left of making it goes on: that stops
// first, and nothing works on a machine that is gone.
func TestDestroyStopsWhatIsLeftOfACreate(t *testing.T) {
	f, inc := timedSetup(t, quick, false)
	ctx := context.Background()
	done := make(chan struct{})
	f.m.Later = func(rest func(context.Context, *agent.Manager)) {
		go func() { defer close(done); rest(ctx, f.m) }()
	}
	docker := make(chan struct{})
	var once sync.Once
	inc.fail = func(call string) error {
		if call == "exec docker on demand" {
			once.Do(func() { close(docker) })
		}
		return nil
	}
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	<-docker
	if err := f.m.Destroy(ctx, a, agent.DestroyOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Error("Destroy() returned while the rest of the create went on")
	}
	if len(inc.did("browser start")) != 0 {
		t.Error("the browser was started for an agent being destroyed")
	}
	if len(inc.mistakes) > 0 {
		t.Error(inc.mistakes)
	}
}

// Stopping an agent waits for what is left of making it instead: a start
// doesn't make up for all of it.
func TestStopWaitsForWhatIsLeftOfACreate(t *testing.T) {
	f, inc := timedSetup(t, quick, false)
	ctx := context.Background()
	f.m.Later = func(rest func(context.Context, *agent.Manager)) { go rest(ctx, f.m) }
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	f.m.Finished(ctx, a)
	inc.one(t, "browser start")
}

// slowRemote gives f's project a remote over HTTP that takes answers() to
// answer, and answers its tip after the project last fetched it.
func slowRemote(t *testing.T, f fixture, answers func() time.Duration) (newTip string) {
	t.Helper()
	newTip = withRemote(t, f)
	dir := testutil.Git(t, f.repo.Root, "config", "remote.origin.url")
	backend, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			time.Sleep(answers())
		}
		(&cgi.Handler{
			Path: backend, Args: []string{"http-backend"},
			Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(dir), "GIT_HTTP_EXPORT_ALL=1"},
		}).ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	testutil.Git(t, f.repo.Root, "remote", "set-url", "origin", srv.URL+"/"+filepath.Base(dir))
	return newTip
}

// A base synced a moment ago isn't waited for when the remote is slow, and an
// agent that did start from an old one is told.
func TestCreateTellsAnAgentThatStartedFromAnOldBase(t *testing.T) {
	f, _ := timedSetup(t, quick, false)
	ctx := context.Background()
	answers := make(chan struct{})
	newTip := slowRemote(t, f, func() time.Duration { <-answers; return 0 })
	stale, _ := f.repo.ResolveCommit("main")
	if _, err := f.repo.SyncMoved(ctx, "", time.Now(), nil); err != nil { // as if just synced
		t.Fatal(err)
	}
	var note string
	f.m.BaseMoved = func(_ context.Context, a state.Agent, n string) { note = a.Name + ": " + n }
	run := later(f)

	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Task: "Fix the login"})
	if err != nil {
		t.Fatal(err)
	}
	close(answers) // had Create waited for it, it would have given up on the remote only after 30 s
	if a.BaseCommit != stale || time.Since(a.CreatedAt) > gitrepo.FetchTimeout {
		t.Errorf("the agent started at %s, want at once and from the main it had, %s", a.BaseCommit, stale)
	}
	run()
	if !strings.Contains(note, "agent-01: main moved") || !strings.Contains(note, newTip[:7]) {
		t.Errorf("the agent was told %q, want that main is at %s", note, newTip[:7])
	}
	if got := testutil.Git(t, a.Worktree, "rev-parse", "HEAD"); got != stale {
		t.Errorf("the worktree moved to %s under an agent at work", got)
	}
}

// A base nobody synced lately is waited for, however slow the remote is, and
// so is any base when no first turn waits.
func TestCreateWaitsForABaseThatMayBeOld(t *testing.T) {
	for _, tc := range []struct {
		name   string
		synced bool
		task   string
	}{{"not synced lately", false, "Fix the login"}, {"no task yet", true, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := timedSetup(t, quick, false)
			var slow atomic.Int64
			newTip := slowRemote(t, f, func() time.Duration { return time.Duration(slow.Load()) })
			if tc.synced {
				if _, err := f.repo.SyncMoved(context.Background(), "", time.Now(), nil); err != nil {
					t.Fatal(err)
				}
			}
			slow.Store(int64(700 * time.Millisecond))
			a, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", Task: tc.task})
			if err != nil {
				t.Fatal(err)
			}
			if at := testutil.Git(t, a.Worktree, "rev-parse", "HEAD"); at != newTip || a.BaseCommit != newTip {
				t.Errorf("the agent started at %s with base %s, want %s", at, a.BaseCommit, newTip)
			}
		})
	}
}

// TestCreateTimeline makes agents with the delays of a real PC and logs where
// the time went, as `agentbox trace creates` does. It runs at full length only
// with AGENTBOX_CREATE_TIMELINE set, and leaves the span files in the directory
// it names, if it names one; without it, it checks that a create's
// steps account for its time.
func TestCreateTimeline(t *testing.T) {
	scale := quick
	if os.Getenv("AGENTBOX_CREATE_TIMELINE") != "" {
		scale = 1
	}
	for _, tc := range []struct {
		name           string
		recent, mapped bool
	}{
		{"base synced lately, a secret mapped", true, true},
		{"base synced lately", true, false},
		{"base not synced lately, a secret mapped", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := timedSetup(t, scale, tc.mapped)
			var slow atomic.Int64
			slowRemote(t, f, func() time.Duration { return time.Duration(slow.Load()) })
			if err := f.m.Creds.SaveClaudeToken("personal", "sk-ant-oat01-personal"); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, f.repo.Root, "pull", "--quiet", "--ff-only")
			if tc.recent {
				if _, err := f.repo.SyncBase(context.Background(), ""); err != nil {
					t.Fatal(err)
				}
			}
			slow.Store(int64(float64(tookRemote) * scale))

			dir := t.TempDir()
			if keep := os.Getenv("AGENTBOX_CREATE_TIMELINE"); filepath.IsAbs(keep) {
				dir = filepath.Join(keep, filepath.Base(t.Name()))
			}
			rec, err := trace.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			trace.SetDefault(rec)
			defer trace.SetDefault(nil)
			var rest sync.WaitGroup
			f.m.Later = func(fn func(context.Context, *agent.Manager)) {
				rest.Go(func() { fn(context.Background(), f.m) })
			}
			ctx, job := trace.Start(context.Background(), "job create", "target", "hello-stack")
			_, err = f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "claude", ClaudeAccount: "personal", Task: "Fix the login"})
			job.End(err)
			if err != nil {
				t.Fatal(err)
			}
			rest.Wait()
			trace.SetDefault(nil)
			if err := rec.Close(); err != nil {
				t.Fatal(err)
			}
			spans, err := trace.Read(dir, trace.SpansFile, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			creates := trace.Creates(spans)
			if len(creates) != 1 || creates[0].Agent != "hello-stack/agent-01" {
				t.Fatalf("Creates() = %+v", creates)
			}
			c := creates[0]
			var b strings.Builder
			for _, s := range c.Steps {
				after := ""
				if s.After {
					after = "  (after the agent began)"
				}
				_, _ = fmt.Fprintf(&b, "%7.2f  %6.2f s  %s%s\n", s.StartMS/1000, s.DurationMS/1000, s.Name, after)
			}
			t.Logf("the agent began after %.2f s, %.0f ms of it in no step\n%s", c.DurationMS/1000, c.UntracedMS, b.String())
			if c.UntracedMS > 50 {
				t.Errorf("%.0f ms of %.0f ms are in no step", c.UntracedMS, c.DurationMS)
			}
			if i := slices.IndexFunc(c.Steps, func(s api.CreateStep) bool { return s.Name == "browser" }); i < 0 || !c.Steps[i].After {
				t.Error("the browser isn't among what came after")
			}
		})
	}
}

var _ agentrt.Devices = (*timedIncus)(nil)
var _ agentrt.Snapshots = (*timedIncus)(nil)
