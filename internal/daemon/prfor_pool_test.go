//go:build linux

package daemon

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// A pool agent's commits live in its runner pod and on GitHub: its branch in
// the project's repository stays at its base. prFor, which the goal's
// pr_open and ci_green checks read, must bring the pushed branch back before
// it looks for the pull request by the branch's commits, or a pool agent never
// has one.
func TestPrForFindsAPoolAgentsPullRequestFromItsPushedBranch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git")
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
	}})
	gh := newSlowGitHub(t, d, "[]", 0)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)

	// The agent, with no worktree here, at its base.
	base := testutil.Git(t, repo, "rev-parse", "HEAD")
	branch := "agentbox/pool-agent"
	testutil.Git(t, repo, "branch", branch, base)
	a := state.Agent{
		Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01",
		AI: "claude", Branch: branch, BaseRef: "main", BaseCommit: base,
		Placement: "pool:team", Status: state.AgentReady, CreatedAt: time.Now(),
		Interface: state.InterfaceChat,
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}

	// Its work, made in the pod and pushed to GitHub.
	pod := filepath.Join(dir, "pod")
	testutil.Git(t, dir, "clone", "-q", repo, pod)
	testutil.Git(t, pod, "checkout", "-q", "-b", branch, base)
	if err := os.WriteFile(filepath.Join(pod, "pool.txt"), []byte("pool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, pod, "add", "pool.txt")
	testutil.Git(t, pod, "-c", "user.name=Agent", "-c", "user.email=a@example.com", "commit", "-q", "-m", "pool work")
	pushed := strings.TrimSpace(testutil.Git(t, pod, "rev-parse", "HEAD"))
	testutil.Git(t, pod, "push", "-q", bare, "HEAD:refs/heads/"+branch)
	gh.setCommit(pushed, pullsPage(listedPR{722, branch, pushed}))

	pr := d.srv.prFor(ctx, a)
	if pr == nil || pr.Number != 722 {
		t.Fatalf("prFor = %+v; want #722, found by the commit the agent pushed", pr)
	}
}

// When the agent's commits can't find its pull request — its pushed branch
// never came back to this machine — prFor asks GitHub for one from its
// branch by name, the way agent-space's pool agents opened theirs. One that
// branch had before the agent was made, the name reused, isn't its.
func TestPrForFallsBackToTheAgentsBranchByName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git") // GitHub as this machine can fetch it: without the branch
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
	}})
	made := time.Now().Add(-time.Hour)
	var mu sync.Mutex
	byHead := map[string]string{}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls") && r.URL.Query().Get("head") != "":
			_, _ = w.Write([]byte(cmp.Or(byHead[r.URL.Query().Get("head")], "[]")))
		case strings.Contains(r.URL.Path, "/commits/"):
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"No commit found for SHA"}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(stub.Close)
	d.setGitHub(t, stub.URL)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	base := testutil.Git(t, repo, "rev-parse", "HEAD")
	branch := "agentbox/pool-agent"
	a := state.Agent{
		Project: "hello-stack", Name: "agent-58", Instance: "ab-hello-stack-agent-58",
		AI: "claude", Branch: branch, BaseRef: "main", BaseCommit: base,
		Placement: "pool:team", Status: state.AgentReady, CreatedAt: made,
		Interface: state.InterfaceChat,
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	pr := func(number int, state string, created time.Time) string {
		return fmt.Sprintf(`{"number":%d,"title":"Work","state":%q,"html_url":"https://github.com/acme/hello-stack/pull/%d","created_at":%q,"updated_at":%q,`+
			`"base":{"ref":"main","repo":{"full_name":"acme/hello-stack"}},"head":{"ref":%q,"sha":"abc%d","repo":{"full_name":"acme/hello-stack"}}}`,
			number, state, number, created.UTC().Format(time.RFC3339), created.UTC().Format(time.RFC3339), branch, number)
	}
	set := func(list ...string) {
		mu.Lock()
		defer mu.Unlock()
		byHead["acme:"+branch] = "[" + strings.Join(list, ",") + "]"
	}

	set(pr(12, "closed", made.Add(-30*24*time.Hour)))
	if got := d.srv.prFor(ctx, a); got != nil {
		t.Fatalf("prFor = %+v; want none: #12 is from the branch's name before the agent", got)
	}
	set(pr(750, "open", made.Add(20*time.Minute)), pr(12, "closed", made.Add(-30*24*time.Hour)))
	got := d.srv.prFor(ctx, a)
	if got == nil || got.Number != 750 || got.State != "open" {
		t.Fatalf("prFor = %+v; want #750, open, found by the agent's branch", got)
	}
	g := api.AgentGoal{Objective: "PR open", Checks: []api.GoalCheck{{Kind: api.GoalCheckPROpen}}}
	if missing := d.srv.runGoalChecks(ctx, a, &g); len(missing) != 0 {
		t.Errorf("pr_open still missing: %v", missing)
	}
}
