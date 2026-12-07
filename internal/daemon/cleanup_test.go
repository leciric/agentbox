package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

func TestRemoveReason(t *testing.T) {
	t.Parallel()
	now := time.Now()
	created := now.Add(-72 * time.Hour)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	pr := func(state string, updated time.Duration) *api.PullRequest {
		return &api.PullRequest{Number: 7, State: state, UpdatedAt: ago(updated)}
	}
	for _, tc := range []struct {
		name   string
		facts  cleanupFacts
		remove bool
	}{
		{"merged pull request", cleanupFacts{Changed: true, PR: pr("merged", time.Hour)}, true},
		{"closed pull request", cleanupFacts{Changed: true, PR: pr("closed", time.Hour)}, true},
		{"open pull request", cleanupFacts{Changed: true, PR: pr("open", time.Hour)}, false},
		{"merged, but still working", cleanupFacts{Busy: true, PR: pr("merged", time.Hour)}, false},
		{"merged, but uncommitted work", cleanupFacts{Dirty: true, PR: pr("merged", time.Hour)}, false},
		{"merged, but unpushed commits", cleanupFacts{Unpushed: true, PR: pr("merged", time.Hour)}, false},
		{"merged, on its own command line", cleanupFacts{Attended: true, PR: pr("merged", time.Hour)}, false},
		{"merged, but idle ten minutes", cleanupFacts{PR: pr("merged", time.Hour), IdleSince: *ago(10 * time.Minute)}, false},
		{"merged, talked to since", cleanupFacts{PR: pr("merged", time.Hour), LastActive: ago(10 * time.Minute)}, false},
		{"merged, idle since when nobody knows", cleanupFacts{PR: pr("merged", time.Hour), IdleSince: time.Time{}}, false},
		{"a pull request from before the agent", cleanupFacts{PR: pr("merged", 100*time.Hour)}, false},
		{"branch merged with no pull request", cleanupFacts{Changed: true, Merged: true}, true},
		{"branch merged, but uncommitted work", cleanupFacts{Changed: true, Merged: true, Dirty: true}, false},
		{"branch merged, open pull request", cleanupFacts{Changed: true, Merged: true, PR: pr("open", time.Hour)}, true},
		{"finished with nothing, two days ago", cleanupFacts{FinishedAt: ago(48 * time.Hour)}, true},
		{"finished with nothing, half an hour ago", cleanupFacts{FinishedAt: ago(30 * time.Minute)}, false},
		{"finished two days ago, talked to since", cleanupFacts{FinishedAt: ago(48 * time.Hour), LastActive: ago(time.Minute)}, false},
		{"finished with changes and no pull request", cleanupFacts{Changed: true, FinishedAt: ago(48 * time.Hour)}, false},
		{"never finished", cleanupFacts{LastActive: ago(48 * time.Hour)}, false},
	} {
		tc.facts.CreatedAt = created
		if tc.facts.IdleSince.IsZero() && !strings.Contains(tc.name, "nobody knows") {
			tc.facts.IdleSince = *ago(2 * time.Hour)
		}
		if got := removeReason(tc.facts, now, time.Hour); (got != "") != tc.remove {
			t.Errorf("%s: removeReason() = %q, want removed %v", tc.name, got, tc.remove)
		}
	}
}

// One pass removes an agent that finished two days ago having changed
// nothing, branch and all, and keeps one that finished just as long ago with
// a commit that exists nowhere else.
func TestRemoveFinishedAgents(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), `case "$1" in
  list) echo '[]' ;;
esac`)
	ctx := context.Background()
	root := testutil.FixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root}); err != nil {
		t.Fatal(err)
	}
	repo, err := gitrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	add := func(name string, commit bool) state.Agent {
		worktree := filepath.Join(t.TempDir(), name)
		branch := "agentbox/" + name
		if err := repo.AddWorktree(worktree, branch, "HEAD", "test"); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := os.WriteFile(filepath.Join(worktree, "work.txt"), []byte("work"), 0o644); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, worktree, "add", "work.txt")
			testutil.Git(t, worktree, "commit", "--quiet", "-m", "work")
		}
		base, _ := repo.ResolveCommit("main")
		a := state.Agent{
			Project: "hello-stack", Name: name, Instance: "ab-hello-stack-" + name, AI: "none",
			Branch: branch, BaseRef: "main", BaseCommit: base, Worktree: worktree,
			Status: state.AgentReady, CreatedAt: now.Add(-72 * time.Hour),
		}
		if err := d.srv.store.AddAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		finished := now.Add(-48 * time.Hour)
		data, _ := json.Marshal(api.AgentEvent{Agent: name, Kind: api.AgentFinished, At: finished})
		if err := d.srv.store.AddAgentEvent(ctx, state.AgentEvent{ID: name + "-finished", Project: a.Project, Agent: name, CreatedAt: finished, Data: data}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	idle := add("agent-01", false)
	worked := add("agent-02", true)

	d.srv.removeFinishedAgents(ctx, now)

	if _, err := d.srv.store.Agent(ctx, idle.Project, idle.Name); err == nil {
		t.Error("the agent that finished with nothing is still there")
	}
	if repo.BranchExists(idle.Branch) {
		t.Error("its branch, merged by definition, is still there")
	}
	if _, err := d.srv.store.Agent(ctx, worked.Project, worked.Name); err != nil {
		t.Errorf("the agent with an unpushed commit was removed: %v", err)
	}
	if !repo.BranchExists(worked.Branch) {
		t.Error("the branch with an unpushed commit was deleted")
	}
}

// An agent whose pull request was merged is removed, the pull request found
// by the agent's commits rather than by its branch's name: the agent pushed
// its work to a branch of its own choosing, and its local commit is still in
// nothing but that pull request's head.
func TestRemoveFinishedAgentsByAMergedPullRequest(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newSlowGitHub(t, d, "[]", 0)
	_, agents := pullsProject(t, d, "agent-01")
	a := agents["agent-01"]
	tip := commitOn(t, a, "work.txt")
	updated := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	gh.setList(fmt.Sprintf(`[{"number":31,"title":"Work","state":"closed","merged_at":%q,"html_url":"https://github.com/acme/hello-stack/pull/31","draft":false,"updated_at":%q,"base":{"ref":"main"},"head":{"ref":"feat/work","sha":%q}}]`, updated, updated, tip))
	if out := pullsOf(t, d, "hello-stack"); len(out.PullRequests) != 1 {
		t.Fatalf("pull requests = %+v, want the merged one", out.PullRequests)
	}

	ctx := context.Background()
	d.srv.removeFinishedAgents(ctx, time.Now().Add(2*time.Hour)) // idle past cleanup's wait

	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); err == nil {
		t.Error("the agent whose pull request was merged is still there")
	}
}

// A branch merged into main by hand, with no pull request, is removed once
// idle past cleanup's wait, and its chat says so, which its timeline shows;
// with the setting off, nothing is.
func TestRemoveFinishedAgentsByAMergedBranch(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), `case "$1" in
  list) echo '[]' ;;
esac`)
	ctx := context.Background()
	root := testutil.FixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root}); err != nil {
		t.Fatal(err)
	}
	repo, _ := gitrepo.Open(root)
	worktree := filepath.Join(t.TempDir(), "agent-01")
	branch := "agentbox/agent-01"
	if err := repo.AddWorktree(worktree, branch, "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	base, _ := repo.ResolveCommit("main")
	if err := os.WriteFile(filepath.Join(worktree, "work.txt"), []byte("work"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, worktree, "add", "work.txt")
	testutil.Git(t, worktree, "commit", "--quiet", "-m", "work")
	testutil.Git(t, root, "merge", "--quiet", "--ff-only", branch)
	now := time.Now()
	a := state.Agent{
		Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: branch, BaseRef: "main", BaseCommit: base, Worktree: worktree,
		Status: state.AgentReady, CreatedAt: now.Add(-3 * time.Hour),
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}

	off := false
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{AutoCleanup: &off}); err != nil {
		t.Fatal(err)
	}
	d.srv.removeFinishedAgents(ctx, now)
	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); err != nil {
		t.Fatalf("removed with cleanup off: %v", err)
	}
	on, wait := true, 4*60*60
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{AutoCleanup: &on, AutoCleanupIdleSeconds: &wait}); err != nil {
		t.Fatal(err)
	}
	d.srv.removeFinishedAgents(ctx, now)
	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); err != nil {
		t.Fatalf("removed before its four hours' wait: %v", err)
	}
	d.srv.removeFinishedAgents(ctx, now.Add(2*time.Hour))
	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); err == nil {
		t.Fatal("the agent whose branch was merged is still there")
	}
	items, err := d.srv.store.ChatItems(ctx, a.Project, a.Name)
	if err != nil || len(items) != 1 {
		t.Fatalf("chat = %d items, %v; want the cleanup's notice", len(items), err)
	}
	var notice api.ChatItem
	_ = json.Unmarshal(items[0].Data, &notice)
	if notice.Lifecycle != api.ChatLifecycleRemoved || !strings.Contains(notice.Text, "its branch agentbox/agent-01 was merged into main") {
		t.Errorf("notice = %+v", notice)
	}
}
