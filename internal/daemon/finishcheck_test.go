package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

func TestFinishCheckOf(t *testing.T) {
	t.Parallel()
	with := t.TempDir()
	if err := os.MkdirAll(filepath.Join(with, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(with, "scripts", "check.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	without := t.TempDir()
	for _, c := range []struct {
		name string
		p    state.Project
		want string
	}{
		{"the repository's script by default", state.Project{Root: with}, api.DefaultFinishCheck},
		{"off by default without one", state.Project{Root: without}, ""},
		{"the project's own", state.Project{Root: without, FinishCheck: "make check", FinishCheckSet: true}, "make check"},
		{"turned off over the script", state.Project{Root: with, FinishCheckSet: true}, ""},
		{"no root", state.Project{}, ""},
	} {
		if got := finishCheckOf(c.p); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFinishCheckRequest(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		req     api.UpdateProjectRequest
		command string
		set     bool
		fails   bool
	}{
		{api.UpdateProjectRequest{FinishCheck: str("  make check ")}, "make check", true, false},
		{api.UpdateProjectRequest{FinishCheck: str("")}, "", true, false},
		{api.UpdateProjectRequest{FinishCheckDefault: &yes, FinishCheck: str("ignored")}, "", false, false},
		{api.UpdateProjectRequest{FinishCheckDefault: &no}, "", false, true},
		{api.UpdateProjectRequest{FinishCheck: str("a\nb")}, "", false, true},
		{api.UpdateProjectRequest{FinishCheck: str(strings.Repeat("x", maxFinishCheckLen+1))}, "", false, true},
	} {
		command, set, err := finishCheckRequest(c.req)
		if (err != nil) != c.fails || command != c.command || set != c.set {
			t.Errorf("%+v: %q %v %v", c.req, command, set, err)
		}
	}
}

func TestWithFinishCheck(t *testing.T) {
	t.Parallel()
	if got := withFinishCheck(nil, ""); got != nil {
		t.Errorf("no check made a goal: %+v", got)
	}
	got := withFinishCheck(nil, "scripts/check.sh")
	if got == nil || got.Objective != finishCheckObjective || got.Budget != api.DefaultGoalBudget ||
		len(got.Checks) != 1 || got.Checks[0] != (api.GoalCheck{Kind: api.GoalCheckCommand, Command: "scripts/check.sh"}) {
		t.Errorf("a goal of its own: %+v", got)
	}
	theirs := &api.GoalSpec{Objective: "the page works", Budget: 3, Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: "npm test"}}}
	got = withFinishCheck(theirs, "scripts/check.sh")
	if got.Objective != "the page works" || got.Budget != 3 || len(got.Checks) != 2 || got.Checks[1].Command != "scripts/check.sh" {
		t.Errorf("added to the agent's goal: %+v", got)
	}
	if len(theirs.Checks) != 1 {
		t.Errorf("the goal given was changed: %+v", theirs)
	}
	if again := withFinishCheck(got, "scripts/check.sh"); len(again.Checks) != 2 {
		t.Errorf("added twice: %+v", again)
	}
}

// A project's check before finishing, from Settings to its new agents: the
// repository's scripts/check.sh by default, one of its own, off, and back to
// the default; an agent made with a task is told it, one made without is
// sent nothing but has it kept; a goal set later keeps it.
func TestFinishCheckReachesNewAgents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _ := hooksDaemonWith(t, `[`+runningInstance("agent-02")+`,`+runningInstance("agent-03")+`,`+runningInstance("agent-04")+`]`)
	p, err := d.client.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if p.FinishCheck != "" || p.FinishCheckSet {
		t.Fatalf("a repository with no scripts/check.sh: %q set=%v", p.FinishCheck, p.FinishCheckSet)
	}
	if err := os.MkdirAll(filepath.Join(p.Root, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Root, "scripts", "check.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err = d.client.Project(ctx, "hello-stack"); err != nil || p.FinishCheck != api.DefaultFinishCheck || p.FinishCheckSet {
		t.Fatalf("with scripts/check.sh: %q set=%v (%v)", p.FinishCheck, p.FinishCheckSet, err)
	}

	createForHooks(t, d, "agent-02", "With a task", "Fix the login page")
	g := d.srv.goalOf(ctx, "hello-stack", "agent-02")
	if g == nil || g.Status != api.GoalActive || g.Source != api.GoalSourceAgentBox || len(g.Checks) != 1 || g.Checks[0].Command != api.DefaultFinishCheck {
		t.Fatalf("agent-02's goal = %+v", g)
	}
	task, ok, err := d.srv.store.AgentTaskOf(ctx, "hello-stack", "agent-02")
	if err != nil || !ok || !strings.Contains(task.Text, "Fix the login page") || !strings.Contains(task.Text, "`scripts/check.sh` exits 0 in your worktree") {
		t.Errorf("agent-02 was sent %q (%v %v)", task.Text, ok, err)
	}

	createForHooks(t, d, "agent-03", "No task", "")
	if g := d.srv.goalOf(ctx, "hello-stack", "agent-03"); g == nil || len(g.Checks) != 1 || g.Checks[0].Command != api.DefaultFinishCheck {
		t.Errorf("agent-03's goal = %+v", g)
	}
	if _, ok, _ := d.srv.store.AgentTaskOf(ctx, "hello-stack", "agent-03"); ok {
		t.Error("an agent made with no task was sent one")
	}

	own := "make check"
	if p, err = d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{FinishCheck: &own}); err != nil || p.FinishCheck != own || !p.FinishCheckSet {
		t.Fatalf("its own: %q set=%v (%v)", p.FinishCheck, p.FinishCheckSet, err)
	}
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := checkGoal(&api.GoalSpec{Objective: "the page works", Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: "npm test"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := withFinishCheck(spec, d.srv.projectFinishCheck(ctx, a.Project)); len(got.Checks) != 2 || got.Checks[1].Command != own {
		t.Errorf("a goal set later = %+v", got)
	}

	off := ""
	if p, err = d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{FinishCheck: &off}); err != nil || p.FinishCheck != "" || !p.FinishCheckSet {
		t.Fatalf("off: %q set=%v (%v)", p.FinishCheck, p.FinishCheckSet, err)
	}
	createForHooks(t, d, "agent-04", "Off", "Fix the signup page")
	if g := d.srv.goalOf(ctx, "hello-stack", "agent-04"); g != nil {
		t.Errorf("with the check off agent-04 has goal %+v", g)
	}

	back := true
	if p, err = d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{FinishCheckDefault: &back}); err != nil || p.FinishCheck != api.DefaultFinishCheck || p.FinishCheckSet {
		t.Fatalf("back to the default: %q set=%v (%v)", p.FinishCheck, p.FinishCheckSet, err)
	}
	bad := "a\nb"
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{FinishCheck: &bad}); err == nil {
		t.Error("a check of two lines was taken")
	}
}

// The check is a goal check like any other: while it fails the agent is sent
// back with its output, and once the budget is spent the lead hears the
// agent is blocked, with that output.
func TestAFailingFinishCheckBlocksWithItsOutput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"Done."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	check := failingGoalCheck // fails with "not there yet" under wakeIncus
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{FinishCheck: &check}); err != nil {
		t.Fatal(err)
	}
	lead := leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Fix it")
	spec := withFinishCheck(&api.GoalSpec{Objective: "it is fixed", Budget: 1}, d.srv.projectFinishCheck(ctx, a.Project))
	if err := d.srv.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: newGoal(*spec, a.CreatedAt)}); err != nil {
		t.Fatal(err)
	}
	d.srv.leadAsked(a)
	if _, err := d.client.SendChat(ctx, a.Ref(), "Fix it."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal to be blocked", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalBlocked
	})
	if n := tool.got("not there yet"); n != 1 {
		t.Errorf("sent back with the check's output %d times, want 1", n)
	}
	if notice := noticeTo(t, d, lead); !strings.Contains(notice, "blocked on its goal") || !strings.Contains(notice, "not there yet") {
		t.Errorf("the lead was told %q", notice)
	}
}

// runningInstance is a running hello-stack agent's machine, as Incus lists it.
func runningInstance(name string) string {
	return `{"name":"ab-hello-stack-` + name + `","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}`
}
