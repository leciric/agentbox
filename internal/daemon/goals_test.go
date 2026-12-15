package daemon

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

func TestCheckGoal(t *testing.T) {
	t.Parallel()
	if g, err := checkGoal(nil); g != nil || err != nil {
		t.Errorf("no goal = %v, %v", g, err)
	}
	for _, bad := range []api.GoalSpec{
		{Objective: "  "},
		{Objective: "x", Budget: -1},
		{Objective: "x", Budget: api.MaxGoalBudget + 1},
		{Objective: "x", Checks: []api.GoalCheck{{Kind: "tests_pass"}}},
		{Objective: "x", Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand}}},
	} {
		if _, err := checkGoal(&bad); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	g, err := checkGoal(&api.GoalSpec{Objective: " Ship ", Checks: []api.GoalCheck{{Kind: " command", Command: " go test ./x "}}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Objective != "Ship" || g.Budget != api.DefaultGoalBudget || g.Checks[0].Kind != "command" || g.Checks[0].Command != "go test ./x" {
		t.Errorf("goal = %+v", g)
	}
	// The pull request and CI checks were removed, and asking for one says so.
	for _, kind := range []string{"pr_open", " ci_green "} {
		_, err := checkGoal(&api.GoalSpec{Objective: "x", Checks: []api.GoalCheck{{Kind: kind}, {Kind: "command", Command: "true"}}})
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(kind)+" was removed") {
			t.Errorf("%q: %v, want it refused as removed", kind, err)
		}
	}
}

func TestGoalBlockedLine(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"I tried.\n\nGOAL BLOCKED: I need the staging password": "I need the staging password",
		"**GOAL BLOCKED:** no access":                           "** no access",
		"goal blocked: lower case too":                          "lower case too",
	} {
		m := goalBlockedLine.FindStringSubmatch(text)
		if m == nil || m[1] != want {
			t.Errorf("%q: %q, want %q", text, m, want)
		}
	}
	if goalBlockedLine.MatchString("The goal isn't blocked: GOAL BLOCKED would mean so.") {
		t.Error("matched mid-line")
	}
}

// An agent with a goal the daemon drives is sent back while a check fails,
// told what is missing, and blocked — asking, the lead told — once its budget
// is spent; no finish is reported meanwhile.
func TestAGoalSendsTheAgentBackUntilItsBudgetIsSpent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"Pushed my work."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	lead := leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Open the PR")
	g := api.AgentGoal{Objective: "a PR is open", Source: api.GoalSourceAgentBox, Status: api.GoalActive, Budget: 2,
		Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: failingGoalCheck}}}
	if err := d.srv.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		t.Fatal(err)
	}
	d.srv.leadAsked(a)
	if _, err := d.client.SendChat(ctx, a.Ref(), "Open the PR."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal to be blocked", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalBlocked
	})
	if n := tool.got("your goal isn't met yet"); n != 2 {
		t.Errorf("sent back %d times, want 2", n)
	}
	if n := tool.got("`" + failingGoalCheck + "` exits 0 in your worktree: failed"); n != 2 {
		t.Errorf("told what is missing %d times, want 2", n)
	}
	got := d.srv.goalOf(ctx, a.Project, a.Name)
	if got.Continuations != 2 || got.Checked != 3 || got.Checks[0].Met == nil || *got.Checks[0].Met {
		t.Errorf("goal = %+v", got)
	}
	if o := d.srv.outcomeOf(ctx, a.Project, a.Ref()); o.kind != api.AgentOutcomeAsking || !strings.Contains(o.note, "Goal blocked") {
		t.Errorf("outcome = %+v, want asking on the goal", o)
	}
	if notice := noticeTo(t, d, lead); !strings.Contains(notice, "blocked on its goal") {
		t.Errorf("the lead was told %q", notice)
	}
	for _, k := range eventKinds(t, d, a.Project) {
		if k == api.AgentFinished {
			t.Error("a finish was reported for a goal not met")
		}
	}
	if info, err := d.client.Agent(ctx, a.Ref()); err != nil || info.Goal == nil || info.Goal.Status != api.GoalBlocked {
		t.Errorf("the API's agent has goal %+v (%v)", info.Goal, err)
	}
}

// An agent that says it is blocked is, at once; one whose goal has no checks
// meets it by ending its turn, and finishes as ever.
func TestAGoalBlockedByTheAgentOrMet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"I can't reach the database.\n\nGOAL BLOCKED: I need DATABASE_URL", "Done: the page works."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Build the page")
	set := func() {
		t.Helper()
		g := api.AgentGoal{Objective: "the page works", Source: api.GoalSourceAgentBox, Status: api.GoalActive, Budget: 5}
		if err := d.srv.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
			t.Fatal(err)
		}
	}
	set()
	if _, err := d.client.SendChat(ctx, a.Ref(), "Build the page."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal to be blocked", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalBlocked
	})
	if got := d.srv.goalOf(ctx, a.Project, a.Name); got.LastUnmet != "The agent says: I need DATABASE_URL" || got.Continuations != 0 {
		t.Errorf("goal = %+v", got)
	}
	set()
	if _, err := d.client.SendChat(ctx, a.Ref(), "Here it is."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal to be met", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalMet
	})
	waitFor(t, "the finish", func() bool {
		for _, k := range eventKinds(t, d, a.Project) {
			if k == api.AgentFinished {
				return true
			}
		}
		return false
	})
}

// A goal set on an agent that already exists, by the user's API and by the
// lead's: an idle agent starts a turn on it and is held to it like one
// create_agent gave; a new goal starts afresh; a clear stops it.
func TestAGoalSetOnARunningAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"Working on it."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Open the PR")

	if _, err := d.client.SetGoal(ctx, a.Ref(), api.GoalSpec{Objective: "  "}); err == nil {
		t.Error("a goal with no objective was taken")
	}
	if _, err := d.client.ClearGoal(ctx, a.Ref()); err == nil {
		t.Error("an agent with no goal had one cleared")
	}

	res, err := d.client.SetGoal(ctx, a.Ref(), api.GoalSpec{Objective: "a PR is open", Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: failingGoalCheck}}, Budget: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Told != "turn" || res.Goal.Status != api.GoalActive || res.Goal.Budget != 1 || res.Goal.Source != api.GoalSourceAgentBox {
		t.Errorf("result = %+v", res)
	}
	waitFor(t, "the goal to be blocked", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalBlocked
	})
	if n := tool.got("you have a goal: a PR is open"); n != 1 {
		t.Errorf("told the goal %d times, want 1", n)
	}
	if n := tool.got("your goal isn't met yet"); n != 1 {
		t.Errorf("sent back %d times, want 1", n)
	}

	// The lead gives it another, with no checks: met when its turn ends,
	// and the lead hears it finish.
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	res, err = lead.SetAgentGoal(ctx, a.Name, api.GoalSpec{Objective: "the page works"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Goal.Continuations != 0 || res.Goal.Budget != api.DefaultGoalBudget || res.Goal.BudgetLeft() != api.DefaultGoalBudget {
		t.Errorf("a new goal didn't start afresh: %+v", res.Goal)
	}
	waitFor(t, "the new goal to be met", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Objective == "the page works" && got.Status == api.GoalMet
	})
	if o := d.srv.outcomeOf(ctx, a.Project, a.Ref()); o.kind == api.AgentOutcomeAsking {
		t.Errorf("still asking after a new goal was met: %+v", o)
	}

	res, err = lead.ClearAgentGoal(ctx, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if res.Goal.Status != api.GoalCleared {
		t.Errorf("cleared goal = %+v", res.Goal)
	}
	if info, err := d.client.Agent(ctx, a.Ref()); err != nil || info.Goal == nil || info.Goal.Status != api.GoalCleared {
		t.Errorf("the API's agent has goal %+v (%v)", info.Goal, err)
	}
	if _, err := lead.ClearAgentGoal(ctx, a.Name); err == nil {
		t.Error("a cleared goal was cleared again")
	}
	var rows []string
	th, err := d.client.Chat(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range th.Items {
		if it.Kind == "goal" {
			rows = append(rows, it.Goal.Status)
		}
	}
	if got := strings.Join(rows, ","); !strings.HasPrefix(got, "active,") || !strings.HasSuffix(got, ",met,cleared") {
		t.Errorf("goal rows = %s", got)
	}
}

// A tool's own active /goal is the tool's to clear.
func TestAToolsOwnGoalIsntClearedByAgentBox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := restartDaemon(t, t.TempDir(), "Running", (&sayTool{replies: []string{"ok"}}).launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "x")
	g := api.AgentGoal{Objective: "ship", Source: api.GoalSourceTool, Status: api.GoalActive}
	if err := d.srv.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.ClearGoal(ctx, a.Ref()); err == nil || !strings.Contains(err.Error(), "/goal clear") {
		t.Errorf("clearing a tool's goal: %v", err)
	}
}

// execIncus runs a goal's command check here, in a shell, as if in the
// agent's machine.
const execIncus = `case "$1" in
  exec) for last; do :; done; exec sh -c "$last" ;;
esac
` + statefulIncus

// A turn that ends with background work still running — a CI watch, a dev
// server, a background subagent — isn't a finish, but its goal is still
// checked: before, the daemon only checked goals on turns that finished, so
// an agent that always left something running kept a goal stuck at 0 of its
// budget, never met, never blocked. It isn't sent back (the work wakes it),
// a monitor's wakes don't check it again, and met or blocked shows.
func TestAGoalIsCheckedWhenATurnEndsOnBackgroundWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), execIncus, testConfig{instances: `[{"name":"ab-hello-stack-agent-01","status":"Running","config":{},"expanded_config":{},` +
		`"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.8.8.2"}]}}}}]`})
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	lead := leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Open the PR")
	set := func(checks ...api.GoalCheck) {
		t.Helper()
		g := api.AgentGoal{Objective: "a PR is open", Source: api.GoalSourceAgentBox, Status: api.GoalActive, Budget: 15, Checks: checks}
		if err := d.srv.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func(said string, woken bool) {
		t.Helper()
		d.srv.agentFinished(a, chat.TurnEnd{
			ChatTurnResult: api.ChatTurnResult{State: "completed", StopReason: "end_turn", Background: []string{"npm run dev"}},
			LastMessage:    said, Woken: woken,
		})
	}
	goal := func() *api.AgentGoal {
		t.Helper()
		info, err := d.client.Agent(ctx, a.Ref())
		if err != nil || info.Goal == nil {
			t.Fatalf("the API's agent has goal %v (%v)", info.Goal, err)
		}
		return info.Goal
	}

	set(api.GoalCheck{Kind: api.GoalCheckCommand, Command: failingGoalCheck})
	d.srv.leadAsked(a)
	waiting("Started the dev server; the PR comes next.", false)
	g := goal()
	if g.Status != api.GoalActive || g.Checked != 1 || len(g.Checks) != 1 || g.Checks[0].Met == nil || *g.Checks[0].Met || g.Continuations != 0 {
		t.Fatalf("after a turn that ended waiting, goal = %+v: want checked once, not met, not sent back", g)
	}
	// A monitor's line wakes the session; that turn ends waiting too, and
	// isn't checked again.
	waiting("Still building.", true)
	if g := goal(); g.Checked != 1 {
		t.Errorf("a woken turn checked the goal again: checked %d", g.Checked)
	}
	// The user writes to it, and that turn is checked.
	waiting("Looked again.", false)
	if g := goal(); g.Checked != 2 {
		t.Errorf("a turn the agent was sent into wasn't checked: checked %d", g.Checked)
	}

	// Its checks pass while the dev server still runs: met.
	set(api.GoalCheck{Kind: api.GoalCheckCommand, Command: "true"})
	waiting("Done; the dev server is still up.", false)
	if g := goal(); g.Status != api.GoalMet {
		t.Errorf("a goal whose checks pass is %q: %+v", g.Status, g.Checks)
	}

	// It says it is blocked with work still running: blocked, and the user hears.
	set(api.GoalCheck{Kind: api.GoalCheckCommand, Command: failingGoalCheck})
	waiting("I can't push.\n\nGOAL BLOCKED: I need a GitHub token", false)
	if g := goal(); g.Status != api.GoalBlocked || g.LastUnmet != "The agent says: I need a GitHub token" {
		t.Errorf("goal = %+v, want blocked on what it said", g)
	}
	if notice := noticeTo(t, d, lead); !strings.Contains(notice, "blocked on its goal") {
		t.Errorf("the lead was told %q", notice)
	}
}

// A goal blocked leaves its agent asking the user; clearing that goal ends
// the asking — in the API, and in the events a later daemon reads it back
// from — rather than leaving it "needs you" until its machine stops.
func TestClearingABlockedGoalEndsItsAsking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"Pushed and opened the PR."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-58", "Open the PR")
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	if _, err := lead.SetAgentGoal(ctx, a.Name, api.GoalSpec{Objective: "a PR is open", Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: failingGoalCheck}}, Budget: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the goal to be blocked", func() bool {
		got := d.srv.goalOf(ctx, a.Project, a.Name)
		return got != nil && got.Status == api.GoalBlocked
	})
	waitFor(t, "the agent to ask", func() bool {
		info, err := d.client.Agent(ctx, a.Ref())
		return err == nil && info.Outcome == api.AgentOutcomeAsking && !d.srv.chat.Busy(a)
	})

	if _, err := lead.ClearAgentGoal(ctx, a.Name); err != nil {
		t.Fatal(err)
	}
	info, err := d.client.Agent(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if info.Outcome == api.AgentOutcomeAsking || info.Outcome == "" {
		t.Errorf("after the goal was cleared the agent's outcome is %q (%q)", info.Outcome, info.OutcomeNote)
	}
	if o := d.srv.outcomesFromEvents(ctx, a.Project)[a.Ref()]; o.kind == api.AgentOutcomeAsking {
		t.Errorf("a daemon started now would read it asking again: %+v", o)
	}
}

// Goals kept from before pr_open and ci_green were removed lose them as the
// daemon starts. One blocked with nothing else to check is cleared, and its
// agent stops asking the user, now and in the events; one with a command
// check keeps it and stays active.
func TestRemovedGoalChecksAreDropped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tool := &sayTool{replies: []string{"Pushed and opened the PR."}}
	d := restartDaemon(t, t.TempDir(), "Running", tool.launch)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "hello-stack")
	a := addAgent(t, d, repo, "hello-stack", "agent-58", "Open the PR")
	b := addAgent(t, d, repo, "hello-stack", "agent-59", "Fix the tests")
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	if _, err := lead.SetAgentGoal(ctx, a.Name, api.GoalSpec{Objective: "a PR is open", Checks: []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: failingGoalCheck}}, Budget: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to ask", func() bool {
		info, err := d.client.Agent(ctx, a.Ref())
		return err == nil && info.Goal != nil && info.Goal.Status == api.GoalBlocked && info.Outcome == api.AgentOutcomeAsking && !d.srv.chat.Busy(a)
	})
	// As an earlier release kept them: a's blocked on pr_open alone, b's
	// active on ci_green and a command.
	legacy := func(ag state.Agent, status string, checks ...api.GoalCheck) {
		t.Helper()
		g, _, err := d.srv.store.AgentGoalOf(ctx, ag.Project, ag.Name)
		if err != nil {
			t.Fatal(err)
		}
		g.Project, g.Agent, g.Source, g.Status, g.Checks = ag.Project, ag.Name, api.GoalSourceAgentBox, status, checks
		if g.Objective == "" {
			g.Objective, g.Budget = "tests pass", 5
		}
		if err := d.srv.store.SetAgentGoal(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	no := false
	legacy(a, api.GoalBlocked, api.GoalCheck{Kind: "pr_open", Met: &no, Detail: "no pull request from your branch yet"})
	legacy(b, api.GoalActive, api.GoalCheck{Kind: "ci_green"}, api.GoalCheck{Kind: api.GoalCheckCommand, Command: "go test ./..."})

	d.srv.dropRemovedGoalChecks(ctx)

	info, err := d.client.Agent(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if info.Goal == nil || info.Goal.Status != api.GoalCleared || len(info.Goal.Checks) != 0 {
		t.Errorf("a's goal = %+v, want cleared with no checks", info.Goal)
	}
	if info.Outcome == api.AgentOutcomeAsking || info.Outcome == "" {
		t.Errorf("a's outcome is %q (%q), want it no longer asking", info.Outcome, info.OutcomeNote)
	}
	if o := d.srv.outcomesFromEvents(ctx, a.Project)[a.Ref()]; o.kind == api.AgentOutcomeAsking {
		t.Errorf("a daemon started now would read it asking again: %+v", o)
	}
	gb := d.srv.goalOf(ctx, b.Project, b.Name)
	if gb == nil || gb.Status != api.GoalActive || len(gb.Checks) != 1 || gb.Checks[0].Command != "go test ./..." {
		t.Errorf("b's goal = %+v, want active with its command check alone", gb)
	}
}

// Clearing a goal leaves an agent asking about something else asking.
func TestGoalNoLongerAsksLeavesOtherQuestions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{})
	a := state.Agent{Project: "p", Name: "agent-01"}
	d.srv.setOutcome(a, api.AgentOutcomeAsking, "Which database should I use?")
	d.srv.goalNoLongerAsks(ctx, a, "Its goal was cleared")
	if o := d.srv.outcomeOf(ctx, a.Project, a.Ref()); o.kind != api.AgentOutcomeAsking {
		t.Errorf("outcome = %+v; the agent's own question was dropped", o)
	}
}
