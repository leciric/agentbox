package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// restoreFixture makes agent-01 in a fresh project, with a commit and an
// uncommitted file in its worktree and a message in its chat, and returns
// the project's repository, the agent and its commit.
func restoreFixture(t *testing.T, d testDaemon) (gitrepo.Repo, state.Agent, string) {
	t.Helper()
	ctx := context.Background()
	root := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root}); err != nil {
		t.Fatal(err)
	}
	job, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-01", AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJobDone(t, d, job.ID); j.Status != api.JobSucceeded {
		t.Fatalf("creating agent-01 = %s: %s", j.Status, j.Error)
	}
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Worktree, "work.txt"), []byte("work"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, a.Worktree, "add", "work.txt")
	testutil.Git(t, a.Worktree, "commit", "--quiet", "-m", "work")
	if err := os.WriteFile(filepath.Join(a.Worktree, "wip.txt"), []byte("half done"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(api.ChatItem{ID: "u1", Turn: "u1", Kind: "user", Text: "build the thing"})
	if err := d.srv.store.SaveChatItems(ctx, a.Project, a.Name, []state.ChatItem{{ID: "u1", Position: 0, Data: data}}); err != nil {
		t.Fatal(err)
	}
	repo, _ := gitrepo.Open(root)
	tip, err := repo.BranchTip(a.Branch)
	if err != nil {
		t.Fatal(err)
	}
	return repo, a, tip
}

func restore(t *testing.T, d testDaemon, ref string) api.Job {
	t.Helper()
	job, err := d.client.RestoreArchived(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return waitJobDone(t, d, job.ID)
}

// An agent destroyed with its uncommitted work thrown away and its branch
// deleted comes back from the WIP ref its destroy kept: same name and ID,
// its branch at its commit, its uncommitted file uncommitted again, and its
// chat, with a notice of where the work came from.
func TestRestorePastAgentFromItsKeptWIPRef(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	repo, a, tip := restoreFixture(t, d)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, true, false); err != nil {
		t.Fatal(err)
	}
	if repo.BranchExists(a.Branch) {
		t.Fatal("the branch outlived a destroy that deleted it")
	}

	if j := restore(t, d, a.Ref()); j.Status != api.JobSucceeded {
		t.Fatalf("restore = %s: %s", j.Status, j.Error)
	}
	back, err := d.srv.store.Agent(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatalf("agent-01 isn't back: %v", err)
	}
	if back.ID != a.ID || back.Branch != a.Branch || back.BaseCommit != a.BaseCommit {
		t.Errorf("restored = %s on %s from %s, want %s on %s from %s", back.ID, back.Branch, back.BaseCommit, a.ID, a.Branch, a.BaseCommit)
	}
	if got, _ := repo.BranchTip(a.Branch); got != tip {
		t.Errorf("its branch is at %s, want its commit %s", got, tip)
	}
	if b, err := os.ReadFile(filepath.Join(back.Worktree, "wip.txt")); err != nil || string(b) != "half done" {
		t.Errorf("its uncommitted file = %q, %v", b, err)
	}
	if status := testutil.Git(t, back.Worktree, "status", "--porcelain"); !strings.Contains(status, "wip.txt") {
		t.Errorf("wip.txt isn't uncommitted: %q", status)
	}
	if _, err := d.srv.store.ArchivedAgentByName(ctx, a.Project, a.Name); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("it is still a past agent: %v", err)
	}
	if _, err := repo.ResolveCommit("refs/agentbox/archived/" + a.Name); err == nil {
		t.Error("the kept WIP ref outlived the restore")
	}
	items, err := d.srv.store.ChatItems(ctx, a.Project, a.Name)
	if err != nil || len(items) != 2 {
		t.Fatalf("chat = %d items, %v; want its message and the notice", len(items), err)
	}
	var notice api.ChatItem
	_ = json.Unmarshal(items[1].Data, &notice)
	if notice.Lifecycle != api.ChatLifecycleRestored || !strings.Contains(notice.Text, "uncommitted work") {
		t.Errorf("notice = %+v", notice)
	}
	chat, err := d.srv.store.Chat(ctx, a.Project, a.Name)
	if err != nil || !strings.Contains(chat.Handoff, "build the thing") {
		t.Errorf("handoff = %q, %v; want the conversation", chat.Handoff, err)
	}
}

// With nothing left here, the branch is found on a remote that isn't
// origin.
func TestRestorePastAgentFromAnotherRemote(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	repo, a, tip := restoreFixture(t, d)
	fork := t.TempDir()
	testutil.Git(t, fork, "init", "--quiet", "--bare")
	testutil.Git(t, repo.Root, "remote", "add", "fork", fork)
	testutil.Git(t, repo.Root, "push", "--quiet", "fork", a.Branch)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, true, false); err != nil {
		t.Fatal(err)
	}
	// As if this were the destroy of an older AgentBox, which kept nothing.
	_ = repo.DeleteRef("refs/agentbox/archived/" + a.Name)
	_ = repo.DeleteRef("refs/remotes/fork/" + a.Branch)

	if j := restore(t, d, a.Ref()); j.Status != api.JobSucceeded {
		t.Fatalf("restore = %s: %s", j.Status, j.Error)
	}
	if got, _ := repo.BranchTip(a.Branch); got != tip {
		t.Errorf("its branch is at %s, want %s from the fork", got, tip)
	}
	items, _ := d.srv.store.ChatItems(ctx, a.Project, a.Name)
	if n := len(items); n == 0 || !strings.Contains(string(items[n-1].Data), "on fork") {
		t.Errorf("the notice doesn't say it came from the fork: %s", items[len(items)-1].Data)
	}
}

// With nothing left anywhere, restore says so and leaves the past agent as
// it was.
func TestRestorePastAgentWithNothingLeft(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	repo, a, _ := restoreFixture(t, d)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, true, false); err != nil {
		t.Fatal(err)
	}
	_ = repo.DeleteRef("refs/agentbox/archived/" + a.Name)

	j := restore(t, d, a.Ref())
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "nothing of hello-stack/agent-01's work is left") {
		t.Fatalf("restore = %s: %s; want it to say nothing is left", j.Status, j.Error)
	}
	if _, err := d.srv.store.ArchivedAgentByName(ctx, a.Project, a.Name); err != nil {
		t.Errorf("the past agent went: %v", err)
	}
	if items, _ := d.srv.store.ChatItems(ctx, a.Project, a.Name); len(items) != 1 {
		t.Errorf("its chat = %d items, want its message", len(items))
	}
}

// A restore the daemon stopped in is finished or undone as it starts again.
func TestRecoverRestores(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	_, a, _ := restoreFixture(t, d)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.srv.store.HoldForRestore(ctx, a.Project, a.Name); err != nil {
		t.Fatal(err)
	}
	if past, _ := d.client.ArchivedAgents(ctx, api.ArchivedOptions{Project: a.Project}); len(past) != 0 {
		t.Errorf("past agents = %+v, want the one held aside left out", past)
	}
	d.srv.recoverRestores(ctx)
	if _, err := d.srv.store.ArchivedAgentByName(ctx, a.Project, a.Name); err != nil {
		t.Errorf("the past agent isn't back: %v", err)
	}
	if items, _ := d.srv.store.ChatItems(ctx, a.Project, a.Name); len(items) != 1 {
		t.Errorf("its chat = %d items, want its message", len(items))
	}
}
