//go:build linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
