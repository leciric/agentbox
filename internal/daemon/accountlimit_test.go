package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// Moving a lead or an agent off a Claude Code account at its usage limit, by
// each of the ways AgentBox has to move it, takes the old account's limit off:
// the chat's (limited, its reset time) and, for an agent, the "paused on its
// usage limit" it shows. Resuming after a limit is off in these tests, so no
// turn starts by itself and nothing but the move can clear it.

// limitDaemon is a daemon with hello-stack, its lead and agent-01 on
// "default", the accounts "default" and "work", and chats that fail every
// turn on whichever account tool.setLimitOn names.
func limitDaemon(t *testing.T) (testDaemon, *resumingTool, state.Agent, state.Agent) {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), readyOneAgentIncus)
	ctx := context.Background()
	creds := credentials.Store{Dir: d.paths.Credentials()}
	for _, name := range []string{"default", "work"} {
		if err := creds.SaveClaudeToken(name, "sk-ant-oat01-"+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.srv.store.SetFlag(ctx, state.SettingResumeAfterLimit, false); err != nil {
		t.Fatal(err)
	}
	addProjectAllowingEvery(t, d, d.fixtureRepo(t, "hello-stack"))
	def := "default"
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{ClaudeAccount: &def}); err != nil {
		t.Fatal(err)
	}
	lead, err := d.srv.manager(nil).EnsureLead(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	a := state.Agent{
		Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "claude", ClaudeAccount: "default",
		Branch: "agentbox/agent-01", Worktree: "/worktrees/agent-01", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	tool := &resumingTool{}
	d.srv.chat.Launch, d.srv.chat.Prepare = tool.launch, nil
	return d, tool, lead, a
}

func chatSession(t *testing.T, d testDaemon, a state.Agent) api.ChatSession {
	t.Helper()
	s, err := d.srv.chat.Session(a)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func outcomeKind(d testDaemon, a state.Agent) string {
	return d.srv.outcomeOf(context.Background(), a.Project, a.Ref()).kind
}

// rowOf is the lead as the daemon has it now, on its new account: what a
// message sent to it carries.
func rowOf(t *testing.T, d testDaemon, lead state.Agent) state.Agent {
	t.Helper()
	got, err := d.srv.manager(nil).Lead(context.Background(), lead.Project)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClaudeAccount != "work" {
		t.Fatalf("the lead's row is on %q, want work", got.ClaudeAccount)
	}
	return got
}

// leaveWorkRunning runs a turn on a that leaves a task running in the
// background, as the reported lead's merge loop was.
func leaveWorkRunning(t *testing.T, d testDaemon, tool *resumingTool, a state.Agent) {
	t.Helper()
	tool.leaveRunning("gh pr merge loop")
	if _, err := d.srv.chat.Send(a, "merge them"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a.Name+"'s background work", func() bool {
		s := chatSession(t, d, a)
		return len(s.Background) == 1 && s.TurnStartedAt == nil
	})
}

// limitChat sends a turn that fails on account's limit and waits until the
// chat, and for an agent the daemon, say it is limited.
func limitChat(t *testing.T, d testDaemon, tool *resumingTool, a state.Agent, account string) {
	t.Helper()
	tool.setLimitOn(account)
	if _, err := d.srv.chat.Send(a, "go"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a.Name+" limited", func() bool {
		s := chatSession(t, d, a)
		return s.Limited && s.TurnStartedAt == nil && (a.IsLead() || outcomeKind(d, a) == api.AgentOutcomeLimited)
	})
	tool.setLimitOn("")
}

// checkUnlimited checks the move took the old account's limit off a, and
// that its chat restarted on account.
func checkUnlimited(t *testing.T, d testDaemon, tool *resumingTool, a state.Agent, launches string) {
	t.Helper()
	waitFor(t, a.Name+" restarted on "+launches, func() bool { return tool.launchedOn(a.Name) == launches })
	if s := chatSession(t, d, a); s.Limited || s.LimitedUntil != nil || s.ResumeAt != nil {
		t.Errorf("%s's chat keeps the old account's limit: limited %v until %v, resumes %v", a.Name, s.Limited, s.LimitedUntil, s.ResumeAt)
	}
	if !a.IsLead() {
		if k := outcomeKind(d, a); k == api.AgentOutcomeLimited {
			t.Errorf("%s still shows the old account's pause", a.Name)
		}
	}
}

// TestTheProjectsAccountTakesTheLimitOffItsLeadAndAgents is `agentbox
// claude-account <project> <account>`, with the agents moved too, and the
// lead as reported: limited, with work running in the background.
func TestTheProjectsAccountTakesTheLimitOffItsLeadAndAgents(t *testing.T) {
	t.Parallel()
	d, tool, lead, a := limitDaemon(t)
	leaveWorkRunning(t, d, tool, lead)
	limitChat(t, d, tool, lead, "default")
	limitChat(t, d, tool, a, "default")

	work := "work"
	if _, err := d.client.UpdateProject(context.Background(), "hello-stack", api.UpdateProjectRequest{ClaudeAccount: &work, MoveClaudeAgents: true}); err != nil {
		t.Fatal(err)
	}
	checkUnlimited(t, d, tool, a, "default,work")
	// The lead's background work keeps it on its old adapter until its next
	// turn, which restarts it on work.
	if s := chatSession(t, d, lead); s.Limited || s.LimitedUntil != nil {
		t.Errorf("the lead keeps the old account's limit: %v until %v", s.Limited, s.LimitedUntil)
	}
	lead = rowOf(t, d, lead)
	if _, err := d.srv.chat.Send(lead, "continue"); err != nil {
		t.Fatal(err)
	}
	checkUnlimited(t, d, tool, lead, "default,work")
}

// TestTheChatsAccountTakesTheLimitOffItsLead is the chat's own account
// picker (setChatRunner), on the reported lead: limited, with a loop of its
// own running in the background.
func TestTheChatsAccountTakesTheLimitOffItsLead(t *testing.T) {
	t.Parallel()
	d, tool, lead, _ := limitDaemon(t)
	leaveWorkRunning(t, d, tool, lead)
	limitChat(t, d, tool, lead, "default")
	if _, err := d.client.SetChatRunner(context.Background(), "hello-stack", api.LeadRunnerRequest{Tool: "claude", Account: "work"}); err != nil {
		t.Fatal(err)
	}
	if s := chatSession(t, d, lead); s.Limited || s.LimitedUntil != nil {
		t.Errorf("the lead keeps the old account's limit: %v until %v", s.Limited, s.LimitedUntil)
	}
	lead = rowOf(t, d, lead)
	if _, err := d.srv.chat.Send(lead, "continue"); err != nil {
		t.Fatal(err)
	}
	checkUnlimited(t, d, tool, lead, "default,work")
	if s := chatSession(t, d, lead); len(s.Background) != 0 {
		t.Errorf("the old adapter's background work is still listed: %q", s.Background)
	}
}

// TestAnAgentsAccountTakesItsLimitOff is `agentbox claude-account
// <project>/<agent> <account>` and the lead's switch_agent_account.
func TestAnAgentsAccountTakesItsLimitOff(t *testing.T) {
	t.Parallel()
	d, tool, _, a := limitDaemon(t)
	ctx := context.Background()
	limitChat(t, d, tool, a, "default")
	if _, err := d.client.UpdateAgent(ctx, a.Ref(), api.UpdateAgentRequest{ClaudeAccount: new("work")}); err != nil {
		t.Fatal(err)
	}
	checkUnlimited(t, d, tool, a, "default,work")

	a.ClaudeAccount = "work"
	limitChat(t, d, tool, a, "work")
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack"))
	if _, err := lead.SwitchAgentAccount(ctx, a.Name, api.AgentAccountRequest{Account: "default"}); err != nil {
		t.Fatal(err)
	}
	checkUnlimited(t, d, tool, a, "default,work,default")
}

// TestAnAgentWithNoTurnYetLosesItsPause: the pause known only from the
// events, as a daemon that has just started knows it, and a chat that has
// never run a turn since: the move still takes it off.
func TestAnAgentWithNoTurnYetLosesItsPause(t *testing.T) {
	t.Parallel()
	d, tool, _, a := limitDaemon(t)
	ctx := context.Background()
	d.srv.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Kind: api.AgentLimited,
		Outcome: api.AgentOutcomeLimited, Summary: "Paused: usage limit", At: time.Now(),
	})
	d.srv.mu.Lock()
	delete(d.srv.outcomesRead, a.Project) // not read yet, as after a restart
	delete(d.srv.outcomes, a.Ref())
	d.srv.mu.Unlock()

	if _, err := d.client.UpdateAgent(ctx, a.Ref(), api.UpdateAgentRequest{ClaudeAccount: new("work")}); err != nil {
		t.Fatal(err)
	}
	if k := outcomeKind(d, a); k == api.AgentOutcomeLimited {
		t.Error("the agent still shows the old account's pause")
	}
	if got := tool.launchedOn(a.Name); got != "" {
		t.Errorf("a chat that never ran was launched on %q", got)
	}
}
