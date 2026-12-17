package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// A pool agent's commits that only its runner's pod has are work, and a
// finish says so: not "changed nothing", which is what its branch here, as
// it pushed it, reads as. Once it pushes them they are its branch's.
func TestPoolFinishCountsWhatItHasNotPushed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := addAgent(t, d, repo, "hello-stack", "agent-58", "Settings page")
	// Its commit, made "in the pod": in the shared repository as an object,
	// its branch here back where it started.
	own := strings.TrimSpace(commitIn(t, a))
	testutil.Git(t, a.Worktree, "reset", "-q", "--hard", a.BaseCommit)
	a.Placement = "pool:team"
	var wip string
	d.srv.poolWIP = func(context.Context, state.Agent) (string, string, error) { return wip, own, nil }

	// Everything committed, nothing pushed.
	wip = own
	got := d.srv.finishChanges(ctx, a)
	if got.Files != 1 || !got.Unpushed || got.Dirty {
		t.Fatalf("unpushed commit: changes = %+v; want 1 file, unpushed, committed", got)
	}
	notice := finishNotice(finishedEvent(a, got, nil, "Done: the settings page.", time.Now()))
	if strings.Contains(notice, "changed nothing") || !strings.Contains(notice, "not all of it pushed yet") {
		t.Errorf("the notice for unpushed work says:\n%s", notice)
	}
	// Not yet work to review: the review reads the pushed branch.
	ev := finishedEvent(a, got, nil, "Done.", time.Now())
	ev.Outcome = api.AgentOutcomeDone
	if reviewable(ev) {
		t.Error("work only in the pod is listed for review")
	}
	if ev.PR = (&api.PullRequest{Number: 750, State: "open"}); !reviewable(ev) {
		t.Error("work with a pull request isn't listed for review")
	}

	// A file it didn't commit, on top.
	testutil.Git(t, a.Worktree, "reset", "-q", "--hard", own)
	if err := os.WriteFile(filepath.Join(a.Worktree, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, a.Worktree, "add", "later.txt")
	dirtyTree := strings.TrimSpace(testutil.Git(t, a.Worktree, "write-tree"))
	testutil.Git(t, a.Worktree, "reset", "-q", "--hard", a.BaseCommit)
	wip = strings.TrimSpace(testutil.Git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", dirtyTree, "-p", own, "-m", "wip"))
	got = d.srv.finishChanges(ctx, a)
	if got.Files != 2 || !got.Unpushed || !got.Dirty {
		t.Fatalf("uncommitted on top: changes = %+v; want 2 files, unpushed, dirty", got)
	}
	if n := finishNotice(finishedEvent(a, got, nil, "", time.Now())); !strings.Contains(n, "not all of it committed, and not yet pushed") {
		t.Errorf("the notice for uncommitted work says:\n%s", n)
	}

	// Pushed: its branch here has it, and the finish reads that.
	wip = own
	testutil.Git(t, repo, "update-ref", "refs/heads/"+a.Branch, own)
	got = d.srv.finishChanges(ctx, a)
	if got.Files != 1 || got.Unpushed {
		t.Fatalf("pushed: changes = %+v; want 1 file, nothing unpushed", got)
	}
	if n := finishNotice(finishedEvent(a, got, nil, "", time.Now())); strings.Contains(n, "push") {
		t.Errorf("the notice for pushed work says:\n%s", n)
	}

	// A runner that doesn't answer leaves the pushed branch to go by.
	d.srv.poolWIP = func(context.Context, state.Agent) (string, string, error) { return "", "", os.ErrDeadlineExceeded }
	if got := d.srv.finishChanges(ctx, a); got.Files != 1 || got.Unpushed {
		t.Fatalf("no runner: changes = %+v; want the pushed branch's", got)
	}
}

// An agent whose finish had nothing to review joins "Ready to review" once it
// has work after all — the PR watch found its pull request, or its goal was
// met — with a finish of its own that says why; and only once.
func TestLateFinishBringsWorkIntoReview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	idleFinish := func(a state.Agent) {
		t.Helper()
		ev := finishedEvent(a, api.AgentChanges{}, nil, "Committed the settings page.", now.Add(-time.Hour))
		ev.Outcome = api.AgentOutcomeIdle
		d.srv.record(ctx, ev)
	}

	late := addAgent(t, d, repo, "hello-stack", "agent-58", "Settings page")
	idleFinish(late)
	// Nothing to show yet: nothing recorded.
	if d.srv.lateFinish(ctx, late, latePR(750), true) {
		t.Fatal("a late finish with nothing to show was recorded")
	}
	if list := readyToReview(t, d, "hello-stack"); len(list) != 0 {
		t.Fatalf("idle finish listed: %+v", list)
	}

	commitIn(t, late)
	if !d.srv.lateFinish(ctx, late, latePR(750), true) {
		t.Fatal("no late finish for work done after a finish with nothing")
	}
	list := readyToReview(t, d, "hello-stack")
	if len(list) != 1 || list[0].Agent != "agent-58" || list[0].Changes == nil || list[0].Changes.Files != 1 {
		t.Fatalf("ready to review = %+v; want agent-58 with its one file", list)
	}
	last, ok := d.srv.latestEnd(ctx, late)
	if !ok || last.Kind != api.AgentFinished || last.Late != latePR(750) || last.Outcome != api.AgentOutcomeDone {
		t.Fatalf("its newest event = %+v; want a done finish, late for #750", last)
	}
	if n := finishNotice(last); !strings.HasPrefix(n, "agent-58 (Settings page) has work to review since its last finish: it opened pull request #750.") {
		t.Errorf("the late notice says:\n%s", n)
	}
	// Once: it is in the list now.
	if d.srv.lateFinish(ctx, late, latePR(750), true) || d.srv.lateFinish(ctx, late, lateGoalMet, false) {
		t.Error("a second late finish was recorded for work already listed")
	}

	// The PR watch only brings in an agent whose newest turn ended in a
	// finish with nothing: one that asked is the chat's to answer.
	asking := addAgent(t, d, repo, "hello-stack", "agent-59", "Asks")
	idleFinish(asking)
	commitIn(t, asking)
	d.srv.record(ctx, api.AgentEvent{Project: asking.Project, Agent: asking.Name, Ref: asking.Ref(), Kind: api.AgentAsking, Summary: "Which colour?", At: now})
	if d.srv.lateFinish(ctx, asking, latePR(751), true) {
		t.Error("the PR watch recorded a finish for an agent waiting on an answer")
	}
	// A goal met is the work done, whatever came before.
	if !d.srv.lateFinish(ctx, asking, lateGoalMet, false) {
		t.Error("a goal met didn't bring the agent's work into review")
	}

	// Never finished: still at work, as far as the PR watch knows.
	fresh := addAgent(t, d, repo, "hello-stack", "agent-60", "Fresh")
	commitIn(t, fresh)
	if d.srv.lateFinish(ctx, fresh, latePR(752), true) {
		t.Error("the PR watch recorded a finish for an agent that never finished")
	}
}

// The PR watch finding an open pull request of an agent whose finish had
// nothing to review brings it in, once.
func TestPRWatchBringsALatePullRequestIntoReview(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gh := newFakeGraphQL(t, d)
	recordPRWatch(d)
	_, agents := pullsProject(t, d, "agent-01")
	a := agents["agent-01"]
	ctx := context.Background()
	ev := finishedEvent(a, api.AgentChanges{}, nil, "Committed it.", time.Now().Add(-time.Hour))
	ev.Outcome = api.AgentOutcomeIdle
	d.srv.record(ctx, ev)

	head := commitOn(t, a, "reminders.txt")
	gh.set(9, head, "OPEN", "MERGEABLE", "SUCCESS", "")
	pollNow(d)
	d.srv.finishReviews.Wait()
	// What "Ready to review" counts (the list itself waits on the pull
	// request cache, which this GitHub doesn't answer).
	if _, ok := d.srv.finishOf(ctx, a); !ok {
		t.Fatal("agent-01's pull request didn't bring it into review")
	}
	last, _ := d.srv.latestEnd(ctx, a)
	if last.Late == "" {
		t.Fatalf("its newest event = %+v; want a late finish", last)
	}
	// Looked at again: no second finish.
	pollNow(d)
	d.srv.finishReviews.Wait()
	if again, _ := d.srv.latestEnd(ctx, a); again.ID != last.ID {
		t.Fatalf("a second look recorded %+v", again)
	}
}
