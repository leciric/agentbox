package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/forge"
	"agentbox/internal/state"
)

// fakeSource is a source of reads a test sets the answer of.
type fakeSource struct {
	answer  atomic.Value // string
	err     atomic.Value // error, boxed
	reads   atomic.Int32
	changes chan struct{}
}

type boxed struct{ error }

func newFakeSource(answer string) *fakeSource {
	f := &fakeSource{changes: make(chan struct{}, 10)}
	f.answer.Store(answer)
	f.err.Store(boxed{})
	return f
}

func (f *fakeSource) ask(owner string) lastAsk[string] {
	return lastAsk[string]{
		kind: lastIssues, owner: owner, key: "k", ttl: func(string) time.Duration { return time.Minute },
		read: func(context.Context) (string, error) {
			f.reads.Add(1)
			return f.answer.Load().(string), f.err.Load().(boxed).error
		},
		changed: func() { f.changes <- struct{}{} },
	}
}

func (f *fakeSource) settle(t *testing.T) {
	t.Helper()
	select {
	case <-f.changes:
	case <-time.After(5 * time.Second):
		t.Fatal("the read behind the answer was never announced")
	}
}

// lastReadsAt is last reads on st as a daemon that just started has them,
// their clock at *now (Unix seconds).
func lastReadsAt(t *testing.T, st *state.Store, now *atomic.Int64) *lastReads {
	l := newLastReads(st, t.Context, t.Logf)
	l.now = func() time.Time { return time.Unix(now.Load(), 0) }
	return l
}

func lastReadsStore(t *testing.T) *state.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// What is read is only kept of a project there is.
	for _, name := range []string{"a", "0", "1", "2", "3", "4", "5"} {
		if err := st.AddProject(t.Context(), state.Project{Name: name, Root: "/src/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func mustRead(t *testing.T, l *lastReads, a lastAsk[string]) lastRead[string] {
	t.Helper()
	got, err := readLast(t.Context(), l, a)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// What was read is answered after a restart with no network, dated and stale,
// without waiting for the source; and once the source is back, by what it says.
func TestLastReadSurvivesARestartOffline(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var now atomic.Int64
	now.Store(1_700_000_000)
	src := newFakeSource("one")
	if got := mustRead(t, lastReadsAt(t, st, &now), src.ask("project/a")); got.Value != "one" || got.Stale {
		t.Fatalf("first read = %+v", got)
	}

	l := lastReadsAt(t, st, &now)
	now.Add(3600)
	held := make(chan struct{})
	a := src.ask("project/a")
	a.read = func(ctx context.Context) (string, error) { <-held; return "", errors.New("no route to host") }
	got := mustRead(t, l, a) // answers though the source hangs
	if got.Value != "one" || !got.Stale || got.At.Unix() != 1_700_000_000 {
		t.Fatalf("restarted offline = %+v, want one, stale, read an hour ago", got)
	}
	close(held)
	src.settle(t)
	got = mustRead(t, l, src.ask("project/a"))
	if !got.Stale || got.Err == nil || src.reads.Load() != 1 {
		t.Errorf("just after a failure = %+v with %d reads, want the copy, why, and the source left alone", got, src.reads.Load())
	}

	src.answer.Store("two")
	now.Add(int64(lastRetry / time.Second))
	if got = mustRead(t, l, src.ask("project/a")); got.Value != "one" || !got.Stale {
		t.Errorf("while it is read again = %+v", got)
	}
	src.settle(t)
	if got = mustRead(t, l, src.ask("project/a")); got.Value != "two" || got.Stale || got.Err != nil || got.At.Unix() != now.Load() {
		t.Errorf("once the source is back = %+v", got)
	}
}

// With no copy, a source that hangs is an error soon, and what it says later
// is there for the next ask.
func TestLastReadWithNoCopyFailsSoon(t *testing.T) {
	t.Parallel()
	var now atomic.Int64
	l := lastReadsAt(t, lastReadsStore(t), &now)
	l.cold = 5 * time.Millisecond
	src := newFakeSource("late")
	held := make(chan struct{})
	a := src.ask("project/a")
	read := a.read
	a.read = func(ctx context.Context) (string, error) { <-held; return read(ctx) }
	if _, err := readLast(t.Context(), l, a); err == nil || !strings.Contains(err.Error(), "online") {
		t.Errorf("with no copy and no answer: %v", err)
	}
	close(held)
	src.settle(t)
	if got := mustRead(t, l, a); got.Value != "late" || got.Stale {
		t.Errorf("after it answered = %+v", got)
	}
}

// A source that says this account may not read it takes the copy away, from
// disk too; one that only fails doesn't.
func TestLastReadGoesWhenAccessIsRevoked(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  error
		gone bool
	}{
		"401 from a forge":  {fmt.Errorf("x: %w", forge.ErrBadToken), true},
		"404 from a forge":  {fmt.Errorf("x: %w", forge.ErrNoAccess), true},
		"computer unlinked": {connect.ErrUnlinked, true},
		"403 from Connect":  {&connect.Error{Status: 403}, true},
		"401 from an owner": {remoteRefusal{remoteStatus{code: 401}}, true},
		"500 from Connect":  {&connect.Error{Status: 500}, false},
		"404 from a tunnel": {remoteStatus{code: 404}, false},
		"rate limit":        {forge.ErrRateLimited, false},
		"no network":        {errors.New("dial tcp: no route to host"), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := lastReadsStore(t)
			var now atomic.Int64
			src := newFakeSource("one")
			l := lastReadsAt(t, st, &now)
			mustRead(t, l, src.ask("project/a"))
			src.err.Store(boxed{c.err})
			now.Add(3600)
			mustRead(t, l, src.ask("project/a"))
			src.settle(t)
			_, err := readLast(t.Context(), lastReadsAt(t, st, &now), src.ask("project/a"))
			if gone := err != nil; gone != c.gone {
				t.Errorf("after %v, a restarted daemon has the copy: %v", c.err, !gone)
			}
		})
	}
}

// A sign-out while a read is on its way: what it finds is not kept.
func TestLastReadForgottenWhileReadingIsNotKept(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var now atomic.Int64
	l := lastReadsAt(t, st, &now)
	src := newFakeSource("secret")
	reading, held := make(chan struct{}), make(chan struct{})
	a := src.ask("project/a")
	a.read = func(context.Context) (string, error) { close(reading); <-held; return "secret", nil }
	done := make(chan error)
	go func() { _, err := readLast(context.Background(), l, a); done <- err }()
	<-reading
	token := l.token(lastPulls, "project/a", "k", l.since())
	l.forget(state.LastReadProjects)
	close(held)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	l.put(lastPulls, "project/a", "k", token, "secret", time.Now())
	for _, kind := range []lastKind{lastIssues, lastPulls} {
		if data, _, err := st.LastRead(t.Context(), state.LastReadKey{Kind: kind.name, Owner: "project/a", Key: "k"}); !errors.Is(err, state.ErrNotFound) {
			t.Errorf("%s kept %q, %v, after everything was forgotten", kind.name, data, err)
		}
	}
}

// An account changed after a read looked its own up and before it began: what
// the old one could see answers that ask alone, and isn't kept.
func TestLastReadWithAnAccountChangedSinceIsNotKept(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var now atomic.Int64
	l := lastReadsAt(t, st, &now)
	a := newFakeSource("old account's").ask("project/a")
	a.since = l.since()
	l.forget(state.LastReadProjects) // the account is changed
	if got := mustRead(t, l, a); got.Value != "old account's" {
		t.Errorf("answered %q", got.Value)
	}
	l.put(lastPulls, "project/a", "k", l.token(lastPulls, "project/a", "k", a.since), "old account's", time.Now())
	for _, kind := range []lastKind{lastIssues, lastPulls} {
		if data, _, err := st.LastRead(t.Context(), state.LastReadKey{Kind: kind.name, Owner: "project/a", Key: "k"}); !errors.Is(err, state.ErrNotFound) {
			t.Errorf("%s kept %q, %v", kind.name, data, err)
		}
	}
	b := newFakeSource("new account's").ask("project/a")
	b.since = l.since()
	if got := mustRead(t, l, b); got.Value != "new account's" {
		t.Errorf("the new account is shown %q", got.Value)
	}
}

// A copy being dropped, out of memory and not yet off the disk, isn't put
// back in memory by who asks meanwhile.
func TestLastReadIsNotRestoredAsItIsDropped(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var now atomic.Int64
	l := lastReadsAt(t, st, &now)
	mustRead(t, l, newFakeSource("revoked").ask("project/a"))
	dropping, held, dropped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(dropped)
		l.drop(func(state.LastReadKey) bool { return true }, func(ctx context.Context) error {
			close(dropping)
			<-held
			return st.ForgetLastReads(ctx, "project/a")
		})
	}()
	<-dropping
	time.AfterFunc(50*time.Millisecond, func() { close(held) })
	a := newFakeSource("").ask("project/a")
	a.read = func(context.Context) (string, error) { return "", errors.New("offline") }
	if got, err := readLast(t.Context(), l, a); err == nil {
		t.Errorf("answered %q, which was being dropped", got.Value)
	}
	<-dropped
}

// Nor is one dropped between being loaded and being answered with.
func TestLastReadLoadedThenDroppedIsNotAnswered(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var now atomic.Int64
	mustRead(t, lastReadsAt(t, st, &now), newFakeSource("revoked").ask("project/a"))
	l := lastReadsAt(t, st, &now)
	a := newFakeSource("").ask("project/a")
	a.read = func(context.Context) (string, error) { return "", errors.New("offline") }
	k := state.LastReadKey{Kind: a.kind.name, Owner: a.owner, Key: a.key}
	done := make(chan error, 1)
	e := l.entry(k, a.kind.held)
	l.disk.Lock() // held until e is gone, as a drop holds it
	go func() { _, err := readLast(t.Context(), l, a); done <- err }()
	time.Sleep(50 * time.Millisecond)
	l.mu.Lock()
	if l.entries[k] == e {
		delete(l.entries, k)
	}
	l.mu.Unlock()
	l.disk.Unlock() // the row is still there: loaded, for an entry that isn't
	if err := <-done; err == nil {
		t.Error("answered with what was dropped")
	}
}

// A project loaded, then given another account: the read with the one it had
// isn't kept.
func TestPullsReadWithAProjectsOldAccountAreNotKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), `echo '[]'`)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	newOfflineGitHub(t, d)
	p, err := d.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SetProjectGitHubAccount(ctx, p.Name, "default"); err != nil {
		t.Fatal(err)
	}
	d.srv.forgetForgeReads()
	if _, _, _, _, err := d.srv.projectPulls(p, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the read to end", func() bool {
		e, reading := d.srv.pulls.state("acme/hello-stack")
		return !reading && len(e.prs) == 1
	})
	d.srv.last.behind.Wait()
	k := state.LastReadKey{Kind: "pulls", Owner: state.LastReadProject("hello-stack"), Key: "acme/hello-stack"}
	if _, _, err := d.srv.store.LastRead(ctx, k); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("kept what the old account read: %v", err)
	}
}

// A copy known to be of something else since is waited past, when asked to.
func TestLastReadMovedIsWaitedFor(t *testing.T) {
	t.Parallel()
	var now atomic.Int64
	l := lastReadsAt(t, lastReadsStore(t), &now)
	mustRead(t, l, newFakeSource("old head").ask("project/a"))
	a := newFakeSource("new head").ask("project/a")
	a.moved = func(v string, _ time.Time) bool { return v == "old head" }
	a.movedWait = patience
	if got := mustRead(t, l, a); got.Value != "new head" || got.Stale {
		t.Errorf("answered %+v, want the new head's", got)
	}
}

// The look at start that GitHub refuses takes what was kept with it.
func TestReconcilingForgetsWhatIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	github := newOfflineGitHub(t, d)
	pullsProject(t, d, "agent-01")
	pullsOf(t, d, "hello-stack")
	k := state.LastReadKey{Kind: "pulls", Owner: state.LastReadProject("hello-stack"), Key: "acme/hello-stack"}
	if _, _, err := d.srv.store.LastRead(ctx, k); err != nil {
		t.Fatalf("nothing was kept: %v", err)
	}
	github.status.Store(http.StatusBadGateway)
	d.srv.reconcilePullRequests(ctx)
	if _, _, err := d.srv.store.LastRead(ctx, k); err != nil {
		t.Errorf("GitHub down took what was kept: %v", err)
	}
	github.status.Store(http.StatusNotFound)
	d.srv.reconcilePullRequests(ctx)
	if _, _, err := d.srv.store.LastRead(ctx, k); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("still kept after GitHub refused it: %v", err)
	}
}

// An owner that stops sharing between its projects' list and its agents', as
// another request finds or as the agents' answer says: neither is shown or
// kept. One that only doesn't share its agents still shows its projects.
func TestRemoteListsOvertakenByUnpairing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		code     int
		drop     string // the request it is dropped during
		projects int
	}{
		"during its projects": {code: http.StatusOK, drop: "/projects"},
		"during its agents":   {code: http.StatusOK, drop: "/agents"},
		"told so":             {code: http.StatusUnauthorized},
		"no agents":           {code: http.StatusForbidden, projects: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := lastReadsStore(t)
			s := &Server{store: st, peering: newPeeringState(), events: newBroker()}
			s.last = newLastReads(st, t.Context, t.Logf)
			c := &remoteConn{token: "tok", agents: []json.RawMessage{json.RawMessage(`{"name":"agent-01"}`)}}
			owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.drop != "" && strings.HasSuffix(r.URL.Path, tc.drop) {
					c.mu.Lock()
					s.dropRemoteLists(c)
					c.mu.Unlock()
				}
				if strings.HasSuffix(r.URL.Path, "/projects") {
					_, _ = w.Write([]byte(`[{"name":"web"}]`))
					return
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(`[]`))
			}))
			t.Cleanup(owner.Close)
			c.r = state.ShareRemote{ID: "r1", Name: "Alice", URL: owner.URL, Token: []byte("x"), Created: time.Now()}
			if err := st.AddShareRemote(t.Context(), c.r); err != nil {
				t.Fatal(err)
			}
			projects, agents := s.remoteLists(t.Context(), c)
			if len(projects) != tc.projects || len(agents) != 0 {
				t.Errorf("shows %s, %s", projects, agents)
			}
			var kept keptRemote
			if _, ok := s.last.load(t.Context(), state.LastReadKey{Kind: "remote", Owner: "remote/r1"}, &kept); ok != (tc.projects > 0) {
				t.Errorf("kept = %v, %+v", ok, kept)
			}
		})
	}
}

// Memory holds so many of a kind; the rest are read from disk again.
func TestLastReadMemoryIsBounded(t *testing.T) {
	t.Parallel()
	var now atomic.Int64
	l := lastReadsAt(t, lastReadsStore(t), &now)
	src := newFakeSource("x")
	for i := range 6 {
		now.Add(1)
		a := src.ask(fmt.Sprintf("project/%d", i))
		a.kind.held = 3
		mustRead(t, l, a)
	}
	l.mu.Lock()
	n := len(l.entries)
	l.mu.Unlock()
	if n != 3 {
		t.Errorf("%d entries in memory, want 3", n)
	}
}

// offlineGitHub is a GitHub with a pull request and an issue, whose answers a
// test turns into a status of its own: 502 is one that can't be reached.
type offlineGitHub struct {
	status  atomic.Int32
	pushed  atomic.Bool  // the pull request's own page shows a head the list doesn't
	details atomic.Int32 // reads of that page
}

func newOfflineGitHub(t *testing.T, d testDaemon) *offlineGitHub {
	t.Helper()
	g := &offlineGitHub{}
	pr := `{"number":10,"title":"Reminders","state":"open","html_url":"https://github.com/acme/hello-stack/pull/10","body":"Adds them.","changed_files":1,"head":{"ref":"feat/reminders","sha":"abc"},"base":{"ref":"main"},"updated_at":"2026-10-01T10:00:00Z"}`
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := g.status.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		switch path := strings.TrimPrefix(r.URL.Path, "/repos/acme/hello-stack"); {
		case path == "/pulls" && r.URL.Query().Get("state") == "open":
			_, _ = w.Write([]byte("[" + pr + "]"))
		case path == "/pulls":
			_, _ = w.Write([]byte("[]"))
		case path == "/pulls/10":
			g.details.Add(1)
			if g.pushed.Load() {
				_, _ = w.Write([]byte(strings.Replace(pr, `"abc"`, `"def"`, 1)))
				return
			}
			_, _ = w.Write([]byte(pr))
		case path == "/pulls/10/files":
			_, _ = w.Write([]byte(`[{"filename":"a.go","status":"modified","additions":1,"patch":"@@ -1 +1 @@\n+new"}]`))
		case path == "/issues":
			_, _ = w.Write([]byte(`[{"number":7,"title":"Crash","state":"open","html_url":"https://github.com/acme/hello-stack/issues/7","body":"It crashes."}]`))
		case strings.HasSuffix(path, "/check-runs"):
			_, _ = w.Write([]byte(`{"total_count":0}`))
		case strings.HasPrefix(path, "/commits/"):
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{"default_branch":"main","allow_merge_commit":true,"permissions":{"push":true}}`))
		}
	}))
	t.Cleanup(stub.Close)
	d.setGitHub(t, stub.URL)
	return g
}

// restarted forgets what the daemon has in memory of what it read, as a
// restart does.
func (d testDaemon) restarted() {
	d.srv.last.mu.Lock()
	clear(d.srv.last.entries)
	d.srv.last.mu.Unlock()
	d.srv.pulls.reset()
}

// Restarted with GitHub out of reach, a project's pull requests, one's detail,
// files and diff, and its issues are what was last read, and say so. Nothing
// that acts sees them. An account that is refused, or signed out, loses them.
func TestGitHubReadsAfterARestartOffline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), `echo '[]'`)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	github := newOfflineGitHub(t, d)
	base := "/v1/projects/hello-stack"
	readAll := func() {
		t.Helper()
		if out := pullsOf(t, d, "hello-stack"); len(out.PullRequests) != 1 || out.Stale {
			t.Fatalf("pull requests online = %+v", out)
		}
		for _, path := range []string{"/pulls/10", "/pulls/10/files", "/issues"} {
			if code, body := socketGet(t, d, base+path); code != http.StatusOK || strings.Contains(body, `"stale"`) || !strings.Contains(body, `"fetchedAt"`) {
				t.Fatalf("%s online = %d %s", path, code, body)
			}
		}
	}
	readAll()

	github.status.Store(http.StatusBadGateway)
	d.restarted()
	list, err := d.client.ProjectPullRequests(ctx, "hello-stack") // the first ask, not waited for
	if err != nil || len(list.PullRequests) != 1 || !list.Stale || list.FetchedAt == nil {
		t.Errorf("pull requests offline = %+v, %v", list, err)
	}
	p, err := d.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if _, acts, _, _, _ := d.srv.projectPulls(p, nil); len(acts.prs) != 0 {
		t.Errorf("what acts on pull requests was given the last daemon's: %+v", acts.prs)
	}
	if _, _, err := d.srv.knownPulls(p, nil); !errors.Is(err, errPullsUnread) {
		t.Errorf("the cleanup pass reads them as known: %v", err)
	}
	for path, want := range map[string]string{
		"/pulls/10": `"Adds them."`, "/pulls/10/files": `"a.go"`, "/pulls/10/diff?path=a.go": "+new", "/issues": `"Crash"`,
	} {
		if code, body := socketGet(t, d, base+path); code != http.StatusOK || !strings.Contains(body, want) || !strings.Contains(body, `"stale":true`) {
			t.Errorf("%s offline = %d %s", path, code, body)
		}
	}
	if out := pullsOf(t, d, "hello-stack"); len(out.PullRequests) != 1 || !out.Stale || out.GitHubError == nil || !out.FetchedAt.Equal(*list.FetchedAt) {
		t.Errorf("after the read failed = %+v, want the same, as old, and why", out)
	}

	// Back: fresh again.
	github.status.Store(0)
	d.srv.pulls.invalidate("acme/hello-stack")
	waitFor(t, "the list to be read again", func() bool { out := pullsOf(t, d, "hello-stack"); return !out.Stale })

	// The account can't see the repository any more.
	github.status.Store(http.StatusNotFound)
	d.srv.pulls.invalidate("acme/hello-stack")
	waitFor(t, "the pull requests to go", func() bool { return len(pullsOf(t, d, "hello-stack").PullRequests) == 0 })
	d.restarted()
	if out := pullsOf(t, d, "hello-stack"); len(out.PullRequests) != 0 || out.GitHubError == nil {
		t.Errorf("refused and restarted = %+v", out)
	}
	if code, body := socketGet(t, d, base+"/pulls/10"); code == http.StatusOK {
		t.Errorf("a refused pull request is still shown: %s", body)
	}

	// Signed out: nothing is left on disk.
	github.status.Store(0)
	d.srv.forgetForgeReads()
	readAll()
	rec := httptest.NewRecorder()
	d.srv.socketHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/auth/github/default", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("removing the account = %d %s", rec.Code, rec.Body)
	}
	for _, k := range []state.LastReadKey{{Kind: "pulls", Key: "acme/hello-stack"}, {Kind: "issues", Key: "acme/hello-stack"}, {Kind: "pull", Key: "acme/hello-stack#10"}, {Kind: "pull-files", Key: "acme/hello-stack#10"}} {
		k.Owner = state.LastReadProject("hello-stack")
		if _, _, err := d.srv.store.LastRead(ctx, k); !errors.Is(err, state.ErrNotFound) {
			t.Errorf("%s is still kept after the sign-out: %v", k.Kind, err)
		}
	}
}

// A removed project's pull requests go from disk, and stay gone when another
// project on the same repository reads them again, or was as it was removed.
func TestARemovedProjectsPullsStayGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), `echo '[]'`)
	names := []string{"hello-stack", "hello-again"}
	for _, name := range names {
		repo := d.fixtureRepo(t, "hello-stack")
		if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo, Name: name}); err != nil {
			t.Fatal(err)
		}
		githubRepoStub(t, d, repo)
	}
	newOfflineGitHub(t, d)
	const key = "acme/hello-stack"
	kept := func(project string) bool {
		t.Helper()
		_, _, err := d.srv.store.LastRead(ctx, state.LastReadKey{Kind: "pulls", Owner: state.LastReadProject(project), Key: key})
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	for _, name := range names {
		pullsOf(t, d, name)
	}
	d.srv.pulls.invalidate(key)
	pullsOf(t, d, "hello-again")
	if !kept("hello-stack") || !kept("hello-again") {
		t.Fatal("a read isn't kept for both projects of the repository")
	}

	entry, _ := d.srv.pulls.state(key)
	reading := d.srv.keepPulls(key, d.srv.last.since()) // a read under way as it is removed
	if err := d.client.RemoveProject(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	reading(entry)
	if kept("hello-stack") {
		t.Error("the read under way put the removed project's pull requests back")
	}
	d.srv.keepPulls(key, d.srv.last.since())(entry) // the next one, for the project left
	if kept("hello-stack") {
		t.Error("the other project's read put the removed project's pull requests back")
	}
	// A request begun before the removal says once more whose repository it is.
	d.srv.pulls.readFor(key, "hello-stack")
	d.srv.keepPulls(key, d.srv.last.since())(entry)
	d.srv.pulls.forget("hello-stack")
	if kept("hello-stack") {
		t.Error("a request late to the removal put the project's pull requests back")
	}
	if !kept("hello-again") {
		t.Error("the project left lost its own")
	}
	if got := d.srv.pulls.projectsOf(key); !slices.Equal(got, []string{"hello-again"}) {
		t.Errorf("the repository's projects = %v", got)
	}
}

// Two asks right after a restart, the fleet's and the list's: the second waits
// for what the first is loading rather than answering, or refreshing, without
// it. What is forgotten as it loads isn't put back.
func TestRestoringPullsIsWaitedFor(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	loading, held := make(chan struct{}), make(chan struct{})
	load := func() (pullsEntry, bool) {
		close(loading)
		<-held
		return pullsEntry{prs: []api.PullRequest{{Number: 1}}, listedAt: time.Now()}, true
	}
	first := make(chan struct{})
	go func() { c.restore("p", "r", load); close(first) }()
	<-loading
	second := make(chan int)
	go func() {
		c.restore("p", "r", func() (pullsEntry, bool) { t.Error("loaded twice"); return pullsEntry{}, false })
		e, _ := c.state("r")
		second <- len(e.prs)
	}()
	select {
	case n := <-second:
		t.Errorf("the second ask went on with %d pull requests while the copy was loading", n)
	case <-time.After(20 * time.Millisecond):
		close(held)
		if n := <-second; n != 1 {
			t.Errorf("the second ask has %d pull requests, want the restored one", n)
		}
	}
	<-first

	c = newPullsCache()
	c.restore("p", "r", func() (pullsEntry, bool) {
		c.reset()
		return pullsEntry{prs: []api.PullRequest{{Number: 1}}}, true
	})
	if e, _ := c.state("r"); len(e.prs) != 0 {
		t.Errorf("signed out as it loaded, the cache has %+v", e.prs)
	}
}

// A pull request pushed to since the list was read: its view is newer than the
// list's row, which must not have it read again on every ask, as the app asks
// again each time it hears of a read.
func TestAPullRequestNewerThanTheListIsNotReadOverAndOver(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), `echo '[]'`)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(context.Background(), api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	github := newOfflineGitHub(t, d)
	pullsOf(t, d, "hello-stack")
	github.pushed.Store(true)
	ask := func() string {
		t.Helper()
		code, body := socketGet(t, d, "/v1/projects/hello-stack/pulls/10")
		if code != http.StatusOK {
			t.Fatalf("the pull request = %d %s", code, body)
		}
		d.srv.last.behind.Wait() // any read it started behind the answer
		return body
	}
	for range 4 {
		if body := ask(); !strings.Contains(body, `"def"`) || strings.Contains(body, `"stale"`) {
			t.Errorf("the pull request = %s, want its new head, fresh", body)
		}
	}
	if n := github.details.Load(); n != 1 {
		t.Errorf("GitHub was asked for the pull request %d times, want once", n)
	}

	// The other way round, a list read since that shows a move has it read once.
	github.pushed.Store(false)
	d.srv.pulls.invalidate("acme/hello-stack")
	pullsOf(t, d, "hello-stack")
	if body := ask(); !strings.Contains(body, `"stale":true`) {
		t.Errorf("behind the list = %s, want it stale", body)
	}
	for range 3 {
		if body := ask(); !strings.Contains(body, `"abc"`) || strings.Contains(body, `"stale"`) {
			t.Errorf("read again = %s, want the list's head, fresh", body)
		}
	}
	if n := github.details.Load(); n != 2 {
		t.Errorf("GitHub was asked for the pull request %d times, want once more", n)
	}
}

// A merge right after a restart asks GitHub where the pull request was from:
// what an earlier daemon read may have been retargeted since.
func TestRestoredPullsAreOldAndUnknown(t *testing.T) {
	t.Parallel()
	now := time.Now()
	e := pullsEntry{prs: []api.PullRequest{{Number: 1}}, restored: true, stale: true, listedAt: now}
	if !e.old(now) || len(e.known().prs) != 0 || e.answered(agentHead{tip: "x"}) {
		t.Errorf("a restored entry counts as read: %+v", e)
	}
	if e := (pullsEntry{prs: e.prs, at: now}); e.old(now) || !e.old(now.Add(lastOld)) || len(e.known().prs) != 1 {
		t.Errorf("a fresh entry is old, or unknown: %+v", e)
	}
}

// With the account's budget low, the list is read again less often: as old as
// that lets it get, it isn't stale, or merging would be off with GitHub fine.
func TestSlowedPullsAreNotStale(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	now := time.Now()
	c.now = func() time.Time { return now }
	gen, _ := c.claimSlowed("r", nil, 8)
	c.finish("r", gen, pullsEntry{prs: []api.PullRequest{{Number: 1}}})
	old := func(age time.Duration, slowdown float64) bool {
		now = now.Add(age)
		defer func() { now = now.Add(-age) }()
		c.claimSlowed("r", nil, slowdown)
		delete(c.fetching, "r") // answered while it is read again
		e, _ := c.state("r")
		return e.old(now)
	}
	for _, tt := range []struct {
		age      time.Duration
		slowdown float64
		want     bool
	}{
		{lastOld, 1, true}, {lastOld, 8, false}, {8 * pullsTTL, 8, false}, {8*pullsTTL + lastOld, 8, true},
	} {
		if got := old(tt.age, tt.slowdown); got != tt.want {
			t.Errorf("read %s ago, slowed %gx: old = %v", tt.age, tt.slowdown, got)
		}
	}
	// Read again, it keeps the pace it is read at.
	now = now.Add(8 * pullsTTL)
	if gen, ok := c.claimSlowed("r", nil, 8); ok {
		c.finish("r", gen, pullsEntry{})
	}
	if e, _ := c.state("r"); e.every != 8*pullsTTL {
		t.Errorf("after a read, every = %s", e.every)
	}
}

// What an owner shared shows after a restart without it, at once and dated;
// and goes when it unpairs this AgentBox.
func TestRemoteListsAfterARestartOffline(t *testing.T) {
	t.Parallel()
	st := lastReadsStore(t)
	var status atomic.Int32
	held := make(chan struct{})
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch code := status.Load(); {
		case code == 1: // hangs
			select {
			case <-held:
			case <-r.Context().Done():
			}
		case code != 0:
			w.WriteHeader(int(code))
		case strings.HasSuffix(r.URL.Path, "/projects"):
			_, _ = w.Write([]byte(`[{"name":"web","displayName":"Web","iconVersion":0}]`))
		default:
			_, _ = w.Write([]byte(`[{"project":"web","name":"agent-01"}]`))
		}
	}))
	t.Cleanup(owner.Close)
	t.Cleanup(func() { close(held) })
	r := state.ShareRemote{ID: "r1", Name: "Alice", URL: owner.URL, Token: []byte("x"), Created: time.Now()}
	if err := st.AddShareRemote(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, peering: newPeeringState(), events: newBroker()}
	s.last = newLastReads(st, t.Context, t.Logf)
	projects, agents := s.remoteListsShown(t.Context(), &remoteConn{r: r, token: "tok"})
	if len(projects) != 1 || len(agents) != 1 || strings.Contains(string(projects[0]), `"stale"`) || !strings.Contains(string(projects[0]), `"fetchedAt"`) {
		t.Fatalf("online = %s, %s", projects, agents)
	}

	status.Store(1)
	var kept keptRemote
	at, ok := s.last.load(t.Context(), state.LastReadKey{Kind: "remote", Owner: "remote/r1"}, &kept)
	if !ok {
		t.Fatal("nothing kept")
	}
	c := &remoteConn{r: r, token: "tok", projects: kept.Projects, agents: kept.Agents, readAt: at, stale: true}
	projects, agents = s.remoteListsShown(t.Context(), c) // though the owner hangs
	if len(projects) != 1 || len(agents) != 1 || !strings.Contains(string(projects[0]), `"stale":true`) {
		t.Errorf("offline = %s, %s", projects, agents)
	}

	status.Store(http.StatusUnauthorized)
	c = &remoteConn{r: r, token: "tok", projects: kept.Projects, agents: kept.Agents, readAt: at, stale: true}
	if projects, _ := s.remoteLists(t.Context(), c); len(projects) != 0 {
		t.Errorf("unpaired, it still shows %s", projects)
	}
	if _, ok := s.last.load(t.Context(), state.LastReadKey{Kind: "remote", Owner: "remote/r1"}, &kept); ok {
		t.Error("unpaired, its projects are still on disk")
	}
}
