package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// slowGitHub is a stub GitHub that answers for the pull request list when the
// test lets it (hold), and counts what was asked of it. Holding the
// answer back is the whole point: what the daemon does while GitHub hasn't
// answered is what this file is about.
type slowGitHub struct {
	mu    sync.Mutex
	calls map[string]int
	list  string        // the body of the pull request list
	held  chan struct{} // the list waits for it to close; nil, it is answered at once
	// byCommit is the body GitHub answers for the pull requests of a commit;
	// a commit missing from it was never pushed.
	byCommit map[string]string
	down     bool // every request fails, as when the network is
}

func newSlowGitHub(t *testing.T, d testDaemon, list string) *slowGitHub {
	t.Helper()
	g := &slowGitHub{calls: map[string]int{}, list: list, byCommit: map[string]string{}}
	stub := httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(stub.Close)
	d.setGitHub(t, stub.URL)
	return g
}

// hold keeps the pull request list unanswered until answer is called: however
// slow the machine, what the test does before that comes first.
func (g *slowGitHub) hold(t *testing.T) (answer func()) {
	held := make(chan struct{})
	g.mu.Lock()
	g.held = held
	g.mu.Unlock()
	answer = sync.OnceFunc(func() { close(held) })
	t.Cleanup(answer) // or the stub would never close
	return answer
}

func (g *slowGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	what, held, list := r.URL.Path, g.held, g.list
	// A list read is the open query; the closed one rides along with it.
	if what != "/repos/acme/hello-stack/pulls" || r.URL.Query().Get("state") == "open" {
		g.calls[what]++
	}
	commit, isCommit := strings.CutPrefix(r.URL.Path, "/repos/acme/hello-stack/commits/")
	commit, _ = strings.CutSuffix(commit, "/pulls")
	byCommit, known := g.byCommit[commit]
	down := g.down
	g.mu.Unlock()

	switch {
	case down:
		w.WriteHeader(http.StatusBadGateway)
	case isCommit && known:
		_, _ = w.Write([]byte(byCommit))
	case isCommit:
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = fmt.Fprintf(w, `{"message":"No commit found for SHA: %s"}`, commit)
	case strings.HasSuffix(r.URL.Path, "/check-runs"):
		_, _ = w.Write([]byte(`{"total_count":0}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/merge"):
		_, _ = w.Write([]byte(`{"merged":true}`))
	case strings.Contains(r.URL.Path, "/pulls/"):
		_, _ = w.Write([]byte(`{"state":"open","draft":false,"additions":1,"deletions":0,"comments":0}`))
	case strings.HasSuffix(r.URL.Path, "/pulls"):
		if held != nil {
			<-held
		}
		_, _ = w.Write([]byte(listForState(list, r)))
	default:
		_, _ = w.Write([]byte(`{"default_branch":"main","allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":true,"permissions":{"push":true}}`))
	}
}

func (g *slowGitHub) count(what string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls[what]
}

func (g *slowGitHub) setList(list string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.list = list
}

func (g *slowGitHub) setDown(down bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.down = down
}

func (g *slowGitHub) setCommit(commit, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.byCommit[commit] = body
}

// listForState is the part of a stub list page a request's state asks for:
// the open pull requests, or the closed and merged ones.
func listForState(list string, r *http.Request) string {
	var items []map[string]any
	if err := json.Unmarshal([]byte(list), &items); err != nil {
		return list
	}
	want := r.URL.Query().Get("state")
	out := []map[string]any{}
	for _, it := range items {
		if (it["state"] == "open") == (want == "open") {
			out = append(out, it)
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// pullsList is a list page with one pull request per branch given, whose
// heads are commits no agent made.
func pullsList(branches ...string) string {
	var heads []listedPR
	for i, branch := range branches {
		heads = append(heads, listedPR{10 + i, branch, fmt.Sprintf("sha-%d", i)})
	}
	return pullsPage(heads...)
}

// listedPR is a pull request on a stub list page: its number, the branch it
// was pushed to, and the commit that branch is at.
type listedPR struct {
	number      int
	branch, sha string
}

// pullsPage is a list page of these pull requests, most recently updated
// first.
func pullsPage(prs ...listedPR) string {
	var items []string
	for i, pr := range prs {
		items = append(items, fmt.Sprintf(
			`{"number":%d,"title":"Work on %s","state":"open","html_url":"https://github.com/acme/hello-stack/pull/%d","draft":false,"updated_at":"2026-09-%02dT10:00:00Z","base":{"ref":"main"},"head":{"ref":%q,"sha":%q}}`,
			pr.number, pr.branch, pr.number, 28-i, pr.branch, pr.sha))
	}
	return "[" + strings.Join(items, ",") + "]"
}

// commitOn commits a change on an agent's branch, the way the agent would,
// and returns the commit.
func commitOn(t *testing.T, a state.Agent, file string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.Worktree, file), []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, a.Worktree, "add", file)
	testutil.Git(t, a.Worktree, "commit", "--quiet", "-m", "add "+file)
	return testutil.Git(t, a.Worktree, "rev-parse", "HEAD")
}

// testClock makes the pull request cache's idea of now movable, so a test can
// age an entry past its TTL instead of waiting half a minute for it.
func testClock(d testDaemon) *atomic.Int64 {
	var offset atomic.Int64
	d.srv.pulls.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	return &offset
}

// pullsProject sets up a project with a GitHub remote, a token, and agents.
func pullsProject(t *testing.T, d testDaemon, names ...string) (string, map[string]state.Agent) {
	t.Helper()
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	agents := map[string]state.Agent{}
	for _, name := range names {
		agents[name] = addAgent(t, d, repo, "hello-stack", name, "")
	}
	return repo, agents
}

// The tab and the fleet are answered from the cache, and GitHub is re-read
// behind the answer. The first request for a repository has nothing to show
// and says so; every one after it shows the last answer at once, however old.
func TestPullRequestsAreServedStaleWhileGitHubIsReRead(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	offset := testClock(d)
	gh := newSlowGitHub(t, d, pullsList("agentbox/agent-01"))
	pullsProject(t, d, "agent-01")
	answer := gh.hold(t)
	// One that waited for GitHub, which answers only after it, would time out.
	atOnce := func(what string) api.ProjectPullRequests {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		out, err := d.client.ProjectPullRequests(ctx, "hello-stack")
		if err != nil {
			t.Fatalf("%s, with GitHub not answering: %v; it should answer at once", what, err)
		}
		return out
	}

	// The first request doesn't wait for GitHub: it says it has nothing yet,
	// and that it is reading.
	first := atOnce("the first request")
	if !first.Refreshing || first.FetchedAt != nil || len(first.PullRequests) != 0 {
		t.Errorf("first request = %+v, want an empty answer that says it's refreshing", first)
	}
	if first.GitHub != "acme/hello-stack" {
		t.Errorf("GitHub = %q, want the repository named even before GitHub answers", first.GitHub)
	}

	// Once GitHub has answered, the list is there, with when it was read.
	answer()
	out := pullsOf(t, d, "hello-stack")
	if len(out.PullRequests) != 1 || out.PullRequests[0].Number != 10 {
		t.Fatalf("after the first read = %+v", out.PullRequests)
	}
	if out.FetchedAt == nil || out.Refreshing {
		t.Errorf("FetchedAt/Refreshing = %v/%v, want a read that has settled", out.FetchedAt, out.Refreshing)
	}

	// GitHub moves on, and the entry goes stale. The next request still
	// answers at once — with what it had.
	gh.setList(pullsList("agentbox/agent-01", "agentbox/agent-02"))
	answer = gh.hold(t)
	offset.Store(int64(2 * pullsTTL))
	stale := atOnce("a stale request")
	if len(stale.PullRequests) != 1 || !stale.Refreshing || stale.FetchedAt == nil {
		t.Errorf("stale request = %+v, want the old list, refreshing, with its age", stale)
	}

	// And the new list arrives behind it.
	answer()
	waitFor(t, "the refreshed list", func() bool {
		out, err := d.client.ProjectPullRequests(context.Background(), "hello-stack")
		return err == nil && len(out.PullRequests) == 2
	})
}

// Merging from the app refetches the list at once. It must answer with the
// list it had, the merged pull request marked, and re-read GitHub behind it —
// not with nothing, which the app showed as an empty tab.
func TestMergingKeepsThePullRequestsListed(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newSlowGitHub(t, d, pullsList("agentbox/agent-01", "agentbox/agent-02"))
	pullsProject(t, d)
	if out := pullsOf(t, d, "hello-stack"); len(out.PullRequests) != 2 {
		t.Fatalf("before the merge = %+v", out.PullRequests)
	}

	answer := gh.hold(t)
	gh.setList(pullsPage(listedPR{11, "agentbox/agent-02", "sha-1"}))
	ctx := context.Background()
	if _, err := d.client.MergePullRequest(ctx, "hello-stack", 10, "merge"); err != nil {
		t.Fatal(err)
	}
	after, err := d.client.ProjectPullRequests(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if len(after.PullRequests) != 2 || after.FetchedAt == nil || !after.Refreshing {
		t.Fatalf("right after the merge = %+v, want the old list, with its age, being re-read", after)
	}
	for _, pr := range after.PullRequests {
		if want := map[int]string{10: "merged", 11: "open"}[pr.Number]; pr.State != want {
			t.Errorf("#%d is %q right after the merge, want %q", pr.Number, pr.State, want)
		}
	}
	if fleet, err := d.client.Fleet(ctx, "hello-stack"); err != nil || fleet.PullsFetchedAt == nil {
		t.Errorf("the fleet right after the merge = %+v, %v; want the answer it had", fleet, err)
	}

	answer()
	waitFor(t, "the list read after the merge", func() bool {
		out, err := d.client.ProjectPullRequests(ctx, "hello-stack")
		return err == nil && !out.Refreshing && len(out.PullRequests) == 1
	})
}

// A merge that overtakes a read already in flight drops what it read, and
// reads again on its own: nothing else would until the app next polls.
func TestAReadAMergeOvertookIsReadAgain(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	offset := testClock(d)
	gh := newSlowGitHub(t, d, pullsList("agentbox/agent-01", "agentbox/agent-02"))
	pullsProject(t, d)
	pullsOf(t, d, "hello-stack")

	answer := gh.hold(t)
	offset.Store(int64(2 * pullsTTL))
	ctx := context.Background()
	if out, err := d.client.ProjectPullRequests(ctx, "hello-stack"); err != nil || !out.Refreshing {
		t.Fatalf("aged answer = %+v, %v; want a read started", out, err)
	}
	if _, err := d.client.MergePullRequest(ctx, "hello-stack", 10, "merge"); err != nil {
		t.Fatal(err)
	}
	answer()
	waitFor(t, "a read after the overtaken one", func() bool {
		entry, refreshing := d.srv.pulls.state("acme/hello-stack")
		return !refreshing && !entry.stale && gh.count("/repos/acme/hello-stack/pulls") == 3
	})
}

// Requests pile up on a tab that polls every few seconds; they must not pile
// GitHub calls up behind them.
func TestPullRequestRefreshIsSingleFlight(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newSlowGitHub(t, d, pullsList("agentbox/agent-01"))
	pullsProject(t, d, "agent-01")
	answer := gh.hold(t)

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := d.client.ProjectPullRequests(context.Background(), "hello-stack"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	answer()
	pullsOf(t, d, "hello-stack")
	if n := gh.count("/repos/acme/hello-stack/pulls"); n != 1 {
		t.Errorf("20 requests made %d list calls, want 1", n)
	}
}

// The fleet used to ask GitHub once per agent branch. It now matches the
// agents against the one list the cache already holds, and only looks up an
// agent the list page has nothing for — once, not on every poll. The match is
// by the pull request's head branch being the agent's, or its head being the
// agent's tip (pushed as feat/…, fix/…): a commit somewhere in the agent's
// history, such as one taken in from main, doesn't make a pull request its.
func TestFleetMatchesAgentsAgainstOneList(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newSlowGitHub(t, d, "[]")
	_, agents := pullsProject(t, d, "agent-01", "agent-02", "agent-03", "agent-04")

	one := commitOn(t, agents["agent-01"], "one.txt")
	pushed := commitOn(t, agents["agent-02"], "two.txt")
	three := commitOn(t, agents["agent-03"], "three.txt")
	// agent-04 hasn't committed anything.
	gh.setList(pullsPage(
		listedPR{12, "feat/one-account-per-project", one},
		listedPR{13, "fix/windows-setup-flicker", pushed},
		// agent-04's own branch, whatever its head is.
		listedPR{3, agents["agent-04"].Branch, "0123456789abcdef0123456789abcdef01234567"},
	))

	pullsOf(t, d, "hello-stack") // wait out the first read
	fleet, err := d.client.Fleet(context.Background(), "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*api.PullRequest{}
	for _, a := range fleet.Agents {
		byName[a.Name] = a.PR
	}
	if byName["agent-01"] == nil || byName["agent-01"].Number != 12 {
		t.Errorf("agent-01's pull request = %+v, want #12, pushed to feat/one-account-per-project", byName["agent-01"])
	}
	if byName["agent-02"] == nil || byName["agent-02"].Number != 13 {
		t.Errorf("agent-02's pull request = %+v, want #13, whose head is its tip", byName["agent-02"])
	}
	if byName["agent-03"] != nil {
		t.Errorf("agent-03 has no pull request, got %+v from a branch of the same name", byName["agent-03"])
	}
	if byName["agent-04"] == nil || byName["agent-04"].Number != 3 {
		t.Errorf("agent-04's pull request = %+v, want #3, from its own branch", byName["agent-04"])
	}
	if n := gh.count("/repos/acme/hello-stack/pulls"); n != 1 {
		t.Errorf("the list was read %d times for four agents, want 1", n)
	}
	// Only the agent the list had nothing for was looked up, by its commit;
	// the one without commits has nothing to look up.
	for _, commit := range []string{one, pushed} {
		if n := gh.count("/repos/acme/hello-stack/commits/" + commit + "/pulls"); n != 0 {
			t.Errorf("%s is in the list, but was looked up %d times", commit, n)
		}
	}
	asked := "/repos/acme/hello-stack/commits/" + three + "/pulls"
	if n := gh.count(asked); n != 1 {
		t.Errorf("agent-03's commit was looked up %d times, want 1", n)
	}

	// Polling again doesn't ask again: "this agent has no pull request" is
	// remembered, and one opened later arrives in the list itself.
	for range 3 {
		if _, err := d.client.Fleet(context.Background(), "hello-stack"); err != nil {
			t.Fatal(err)
		}
	}
	if n := gh.count(asked); n != 1 {
		t.Errorf("three more polls looked agent-03's commit up %d times in total, want 1", n)
	}

	// A new commit is a new question.
	four := commitOn(t, agents["agent-03"], "four.txt")
	_, _ = d.client.Fleet(context.Background(), "hello-stack")
	waitFor(t, "a lookup of the new commit", func() bool {
		return gh.count("/repos/acme/hello-stack/commits/"+four+"/pulls") == 1
	})
}

// A pull request the list page doesn't carry — older than the whole page, or
// one whose branch has moved past the agent's commits because somebody pushed
// a fix to it from elsewhere — is still found, by asking GitHub which pull
// requests carry the agent's commits.
func TestFleetLooksUpAPullRequestByTheAgentsCommits(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newSlowGitHub(t, d, "[]")
	_, agents := pullsProject(t, d, "agent-01", "agent-02")

	old := commitOn(t, agents["agent-01"], "old.txt")
	gh.setCommit(old, `[{"number":4,"title":"Old work","state":"closed","merged_at":"2026-09-02T10:00:00Z","html_url":"https://github.com/acme/hello-stack/pull/4","updated_at":"2026-09-02T10:00:00Z","head":{"ref":"feat/old","sha":"`+old+`"}}]`)
	// agent-02's newest commit was never pushed, and the branch it went to
	// has a commit on top that isn't the agent's at all: neither its branch
	// nor its tip, so the pull request is not attributed to it.
	fixed := commitOn(t, agents["agent-02"], "fixed.txt")
	commitOn(t, agents["agent-02"], "unpushed.txt")
	gh.setCommit(fixed, `[{"number":8,"title":"Fixed","state":"open","html_url":"https://github.com/acme/hello-stack/pull/8","updated_at":"2026-09-20T10:00:00Z","head":{"ref":"fix/conflicts","sha":"fedcba9876543210fedcba9876543210fedcba98"}}]`)

	pullsOf(t, d, "hello-stack")
	var byName map[string]*api.PullRequest
	waitFor(t, "agent-01's pull request", func() bool {
		fleet, err := d.client.Fleet(context.Background(), "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		byName = map[string]*api.PullRequest{}
		for _, a := range fleet.Agents {
			byName[a.Name] = a.PR
		}
		return byName["agent-01"] != nil
	})
	if pr := byName["agent-01"]; pr.Number != 4 || pr.State != "merged" {
		t.Errorf("agent-01's pull request = %+v, want #4, merged", pr)
	}
	if pr := byName["agent-02"]; pr != nil {
		t.Errorf("agent-02 was given %+v, whose head is neither its branch nor its tip", pr)
	}
}

// An agent whose work was merged into its base branch with a merge commit
// has no commits of its own any more, as far as the base branch goes — but
// the pull request whose head is exactly where its branch is, is still its.
// One that merely carries that commit, because the agent only caught up with
// main, is not.
func TestAgentHeadsAfterAMerge(t *testing.T) {
	t.Parallel()
	testutil.GitEnv(t)
	repo := testutil.FixtureRepo(t, "hello-stack")
	base := testutil.Git(t, repo, "rev-parse", "HEAD")
	testutil.Git(t, repo, "branch", "agentbox/merged", base)
	testutil.Git(t, repo, "branch", "agentbox/caught-up", base)

	worktree := filepath.Join(t.TempDir(), "merged")
	testutil.Git(t, repo, "worktree", "add", "--quiet", worktree, "agentbox/merged")
	merged := commitOn(t, state.Agent{Worktree: worktree}, "merged.txt")
	testutil.Git(t, repo, "merge", "--quiet", "--no-ff", "-m", "Merge #5", "agentbox/merged")
	testutil.Git(t, repo, "branch", "-f", "agentbox/caught-up", "main")

	heads := agentHeads(repo, []state.Agent{
		{Name: "merged", Branch: "agentbox/merged", BaseRef: "main", BaseCommit: base},
		{Name: "caught-up", Branch: "agentbox/caught-up", BaseRef: "main", BaseCommit: base},
		{Name: "lead", Role: state.RoleLead, Branch: "main"},
	})
	if len(heads) != 2 {
		t.Fatalf("agentHeads() = %+v, want the two workers", heads)
	}
	if h := heads[0]; h.tip != merged || len(h.own) != 0 {
		t.Errorf("merged agent's head = %+v, want tip %s and nothing of its own", h, merged)
	}
	pr5 := api.PullRequest{Number: 5, HeadSHA: merged}
	if !heads[0].claims(pr5) {
		t.Error("the merged agent's own pull request wasn't accepted")
	}
	caughtUp := heads[1]
	if caughtUp.tip == merged || caughtUp.owns(merged) {
		t.Errorf("caught-up agent's head = %+v: it doesn't own what it caught up with", caughtUp)
	}
	if caughtUp.claims(pr5) {
		t.Error("an agent that only caught up with main was given a pull request merged into it")
	}
}

// An agent made from a main that was behind origin/main, which then caught up
// with origin/main, owns none of what it caught up with: not the pull request
// merged last, whose squash commit is now its branch's tip, nor any before it.
// Its own commits on top still are its.
func TestAgentHeadsFromAStaleMain(t *testing.T) {
	t.Parallel()
	testutil.GitEnv(t)
	repo := testutil.FixtureRepo(t, "hello-stack")
	stale := testutil.Git(t, repo, "rev-parse", "HEAD")
	testutil.Git(t, repo, "branch", "agentbox/stale", stale)

	// origin/main, as last fetched, is two merged pull requests ahead of main.
	testutil.Git(t, repo, "checkout", "--quiet", "-b", "upstream")
	var merged []string
	for _, pr := range []string{"85", "86"} {
		testutil.Git(t, repo, "commit", "--quiet", "--allow-empty", "-m", "Merged (#"+pr+")")
		merged = append(merged, testutil.Git(t, repo, "rev-parse", "HEAD"))
	}
	testutil.Git(t, repo, "checkout", "--quiet", "main")
	testutil.Git(t, repo, "update-ref", "refs/remotes/origin/main", "upstream")
	testutil.Git(t, repo, "branch", "--quiet", "-D", "upstream")
	testutil.Git(t, repo, "branch", "-f", "agentbox/stale", "refs/remotes/origin/main")

	a := state.Agent{Name: "stale", Branch: "agentbox/stale", BaseRef: "main", BaseCommit: stale}
	h := agentHeads(repo, []state.Agent{a})[0]
	for _, sha := range merged {
		if h.owns(sha) {
			t.Errorf("the agent owns %s, which was merged into origin/main before it caught up", sha)
		}
	}
	pr86 := api.PullRequest{Number: 86, HeadSHA: "release-please-head"}
	if h.claims(pr86) {
		t.Error("the agent was given #86, found by the squash commit it caught up with")
	}

	worktree := filepath.Join(t.TempDir(), "stale")
	testutil.Git(t, repo, "worktree", "add", "--quiet", worktree, "agentbox/stale")
	mine := commitOn(t, state.Agent{Worktree: worktree}, "mine.txt")
	h = agentHeads(repo, []state.Agent{a})[0]
	if h.tip != mine || len(h.own) != 1 || !h.owns(mine) {
		t.Errorf("head after a commit of its own = %+v, want just %s", h, mine)
	}
}

// A refresh that finds something new says so on the event stream, so the app
// redraws then rather than at its next poll. One that finds nothing new says
// that it ended, and only that: the app stops showing "refreshing", without
// redrawing the fleet for nothing.
func TestPullRequestRefreshAnnouncesWhatMoved(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	offset := testClock(d)
	gh := newSlowGitHub(t, d, pullsList("agentbox/agent-01"))
	pullsProject(t, d, "agent-01")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, reviews := make(chan api.PullsChange, 32), make(chan struct{}, 32)
	go func() {
		_ = d.client.Events(ctx, func(ev api.Event) error {
			var change api.PullsChange
			if ev.Type == api.EventReview {
				reviews <- struct{}{}
			}
			if ev.Type == api.EventPulls && json.Unmarshal(ev.Data, &change) == nil {
				events <- change
			}
			return nil
		})
	}()
	// The stream has to be there before the first request, or the event it
	// causes has nobody to reach.
	waitFor(t, "the event stream", func() bool { return d.srv.events.subscribers() > 0 })

	if _, err := d.client.ProjectPullRequests(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-events:
		if change.Project != "hello-stack" || change.GitHub != "acme/hello-stack" || change.FetchedAt.IsZero() || change.Unchanged {
			t.Errorf("first event = %+v", change)
		}
	case <-time.After(patience):
		t.Fatal("the first read never announced itself")
	}

	// A refresh that finds the same list again says only that it ended.
	offset.Store(int64(2 * pullsTTL))
	if _, err := d.client.ProjectPullRequests(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-events:
		if !change.Unchanged {
			t.Errorf("nothing moved, but the event says something did: %+v", change)
		}
	case <-time.After(patience):
		t.Fatal("a refresh that found nothing new never said it ended")
	}

	// A refresh that finds a new pull request is.
	gh.setList(pullsList("agentbox/agent-01", "agentbox/agent-02"))
	offset.Store(int64(4 * pullsTTL))
	if _, err := d.client.ProjectPullRequests(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-events:
		if change.Unchanged {
			t.Errorf("a new pull request was announced as nothing new: %+v", change)
		}
	case <-time.After(patience):
		t.Fatal("a new pull request never announced itself")
	}

	// Nothing moved, but after so long the review had ranked the checks as
	// unknown: it is read again.
	if len(reviews) != 0 {
		t.Error("the review was read again after an ordinary refresh")
	}
	offset.Store(int64(4*pullsTTL + 2*lastOld))
	if _, err := d.client.ProjectPullRequests(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reviews:
	case <-time.After(10 * time.Second):
		t.Fatal("the review never heard its checks are known again")
	}
}

// One refresh at a time per repository, and a stale entry starts one.
func TestPullsCacheClaimsOneRefreshAtATime(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	var now atomic.Int64
	c.now = func() time.Time { return time.Unix(now.Load(), 0) }

	gen, ok := c.claim("acme/x", nil)
	if !ok {
		t.Fatal("an empty cache refused to refresh")
	}
	if _, ok := c.claim("acme/x", nil); ok {
		t.Error("a second refresh was claimed while the first was still running")
	}
	if _, _, changed := c.finish("acme/x", gen, pullsEntry{prs: []api.PullRequest{{Number: 1}}}); !changed {
		t.Error("the first answer wasn't news")
	}
	if _, ok := c.claim("acme/x", nil); ok {
		t.Error("a fresh entry was refreshed anyway")
	}

	now.Add(int64(c.ttl/time.Second) + 1)
	gen, ok = c.claim("acme/x", nil)
	if !ok {
		t.Fatal("a stale entry wasn't refreshed")
	}
	if _, _, changed := c.finish("acme/x", gen, pullsEntry{prs: []api.PullRequest{{Number: 1}}}); changed {
		t.Error("the same answer was reported as a change")
	}
	if entry, refreshing := c.state("acme/x"); refreshing || len(entry.prs) != 1 {
		t.Errorf("state() = %+v / %v after the refresh settled", entry.prs, refreshing)
	}
}

// A merge overtakes the repository's answer. A refresh that was already in
// flight must not put the pre-merge list back over it.
func TestPullsCacheDropsARefreshAMergeOvertook(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	gen, _ := c.claim("acme/x", nil)
	c.merged("acme/x", 1)
	if _, _, changed := c.finish("acme/x", gen, pullsEntry{prs: []api.PullRequest{{Number: 1, State: "open"}}}); changed {
		t.Error("a refresh that a merge overtook was stored anyway")
	}
	if entry, _ := c.state("acme/x"); len(entry.prs) != 0 {
		t.Errorf("the pre-merge list came back: %+v", entry.prs)
	}
	if _, ok := c.claim("acme/x", nil); !ok {
		t.Error("the repository was left unable to refresh")
	}
}

// A merge keeps what the cache holds, with the merged pull request marked so,
// and has the next request re-read GitHub however fresh the answer was: an
// empty answer after a merge emptied the app's list until GitHub was read.
func TestPullsCacheKeepsItsAnswerOverAMerge(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	gen, _ := c.claim("acme/x", nil)
	read, _, _ := c.finish("acme/x", gen, pullsEntry{prs: []api.PullRequest{{Number: 1, State: "open"}, {Number: 2, State: "open"}}})

	c.merged("acme/x", 1)
	entry, _ := c.state("acme/x")
	if len(entry.prs) != 2 || entry.prs[0].State != "merged" || entry.prs[1].State != "open" || entry.at.IsZero() {
		t.Errorf("after the merge the cache holds %+v, read at %v; want both, #1 merged", entry.prs, entry.at)
	}
	if read.prs[0].State != "open" {
		t.Error("the merge was marked on the answer readers already hold, not on a copy")
	}

	gen, ok := c.claim("acme/x", nil)
	if !ok {
		t.Fatal("a fresh answer a merge overtook wasn't re-read")
	}
	// GitHub agreeing with the mark is still news: the app was told the
	// list was being read, and has to hear that it has been.
	if _, _, changed := c.finish("acme/x", gen, pullsEntry{prs: entry.prs}); !changed {
		t.Error("the read after a merge wasn't announced")
	}
	if _, ok := c.claim("acme/x", nil); ok {
		t.Error("the answer read after the merge was re-read again")
	}
}

// A new agent shouldn't wait out the TTL to find out it has a pull request:
// a branch the cached answer says nothing about is reason enough to re-read.
func TestPullsCacheRefreshesForAnAgentItDoesntKnow(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	one := agentHead{agent: "agent-01", tip: "b1", own: []string{"b1", "a1"}}
	two := agentHead{agent: "agent-02", tip: "b2", own: []string{"b2"}}
	idle := agentHead{agent: "agent-03"} // no commits: nothing to find
	gen, _ := c.claim("acme/x", []agentHead{one})
	c.finish("acme/x", gen, pullsEntry{
		prs:     []api.PullRequest{{Number: 1, HeadBranch: "feat/anything", HeadSHA: "b1"}},
		lookups: map[string]lookedUp{},
	})
	if _, ok := c.claim("acme/x", []agentHead{one, idle}); ok {
		t.Error("an agent the list carries was treated as unknown")
	}
	if _, ok := c.claim("acme/x", []agentHead{one, two}); !ok {
		t.Error("an agent nothing has been read about didn't start a refresh")
	}
}

// A GitHub that refuses the list must not turn into a call per request: an
// unknown branch is only worth re-reading for when the last read worked.
func TestPullsCacheDoesNotRetryAFailedListPerRequest(t *testing.T) {
	t.Parallel()
	c := newPullsCache()
	one := []agentHead{{agent: "agent-01", tip: "b1", own: []string{"b1"}}}
	gen, _ := c.claim("acme/x", one)
	c.finish("acme/x", gen, pullsEntry{listErr: newPullsErr(errors.New("GitHub 502"))})
	if _, ok := c.claim("acme/x", one); ok {
		t.Error("a failed read was retried straight away, once per request")
	}
}

// Fifteen agents are fifteen git diffs, on a tab that polls. They run at the
// same time rather than one after another: see the benchmark below.
func TestAgentChangesMeasuresEveryAgent(t *testing.T) {
	t.Parallel()
	agents := make([]state.Agent, 15)
	for i := range agents {
		agents[i] = state.Agent{Name: fmt.Sprintf("agent-%02d", i)}
	}
	var running, peak atomic.Int64
	out := agentChanges(agents, nil, func(a state.Agent, _ ...string) api.AgentChanges {
		n := running.Add(1)
		for {
			was := peak.Load()
			if n <= was || peak.CompareAndSwap(was, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		var files int
		_, _ = fmt.Sscanf(a.Name, "agent-%d", &files)
		return api.AgentChanges{Files: files}
	})
	for i, changes := range out {
		if changes.Files != i {
			t.Fatalf("agent %d got %d files: the answers came back in the wrong order", i, changes.Files)
		}
	}
	if peak.Load() < 2 {
		t.Errorf("the diffs ran one at a time (peak %d at once)", peak.Load())
	}
	if peak.Load() > changesConcurrency {
		t.Errorf("%d diffs ran at once, more than the bound of %d", peak.Load(), changesConcurrency)
	}
}

// BenchmarkAgentChanges is the fleet's diffstat for fifteen agents, against a
// fake git that takes as long as a real one on a warm worktree (~20 ms), one
// after another and as the fleet now runs it.
func BenchmarkAgentChanges(b *testing.B) {
	agents := make([]state.Agent, 15)
	for i := range agents {
		agents[i] = state.Agent{Name: fmt.Sprintf("agent-%02d", i)}
	}
	measure := func(state.Agent, ...string) api.AgentChanges {
		time.Sleep(20 * time.Millisecond)
		return api.AgentChanges{Files: 1}
	}
	b.Run("one at a time", func(b *testing.B) {
		for b.Loop() {
			for _, a := range agents {
				measure(a)
			}
		}
	})
	b.Run("concurrently", func(b *testing.B) {
		for b.Loop() {
			agentChanges(agents, nil, measure)
		}
	})
}

// A pull request is an agent's by its head branch or a head at the agent's
// tip, not because its head is somewhere in the agent's history: an agent that
// merged a newer main carries the heads of the pull requests merged into it.
func TestClaimsOnlyByBranchOrTip(t *testing.T) {
	t.Parallel()
	h := agentHead{agent: "a", branch: "agentbox/a", tip: "tip", own: []string{"tip", "taken-in"}}
	for _, tc := range []struct {
		name string
		pr   api.PullRequest
		want bool
	}{
		{"head branch", api.PullRequest{HeadBranch: "agentbox/a", HeadSHA: "other"}, true},
		{"head at the tip", api.PullRequest{HeadBranch: "feat/x", HeadSHA: "tip"}, true},
		{"head in its history", api.PullRequest{HeadBranch: "feat/y", HeadSHA: "taken-in"}, false},
		{"nothing", api.PullRequest{}, false},
	} {
		if got := h.claims(tc.pr); got != tc.want {
			t.Errorf("%s: claims = %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := agentOfPR([]agentHead{h}, "feat/y", "taken-in"); got != "" {
		t.Errorf("agentOfPR for a commit in its history = %q, want none", got)
	}
	if got := agentOfPR([]agentHead{h}, "agentbox/a", ""); got != "a" {
		t.Errorf("agentOfPR by branch = %q, want a", got)
	}
}

// After an agent takes in a newer main, its changes are what it did, not what
// main gained.
func TestChangesOfIgnoresMainsOwnChanges(t *testing.T) {
	t.Parallel()
	testutil.GitEnv(t)
	repo := testutil.FixtureRepo(t, "hello-stack")
	base := testutil.Git(t, repo, "rev-parse", "HEAD")
	testutil.Git(t, repo, "branch", "agentbox/w", base)
	worktree := filepath.Join(t.TempDir(), "w")
	testutil.Git(t, repo, "worktree", "add", "--quiet", worktree, "agentbox/w")
	a := state.Agent{Worktree: worktree, Branch: "agentbox/w", BaseRef: "main", BaseCommit: base}
	commitOn(t, a, "mine.txt")
	for _, f := range []string{"m1.txt", "m2.txt", "m3.txt"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Git(t, repo, "add", ".")
	testutil.Git(t, repo, "commit", "--quiet", "-m", "main moves")
	testutil.Git(t, worktree, "merge", "--quiet", "-m", "take in main", "main")
	if err := os.WriteFile(filepath.Join(worktree, "dirty.txt"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := changesOf(a); got.Files != 2 {
		t.Errorf("changesOf = %+v, want 2 files (its commit and the uncommitted one)", got)
	}
}
