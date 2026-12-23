package chat

import (
	"context"
	"sync/atomic"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

var (
	safetyOptions = []map[string]string{
		{"optionId": "allow-once", "name": "Yes", "kind": "allow_once"},
		{"optionId": "reject", "name": "No", "kind": "reject_once"},
	}
	lastingOptions = []map[string]string{
		{"optionId": "allow-with-updates", "name": "Yes, and don't ask again", "kind": "allow_always"},
		{"optionId": "allow-once", "name": "Yes", "kind": "allow_once"},
		{"optionId": "reject", "name": "No", "kind": "reject_once"},
	}
	everything = AutoApproveScope{On: true, Agents: true, Leads: true}
)

const rmCall = `{"toolCallId":"t1","title":"Clear the scratch folder","kind":"execute","rawInput":{"command":"rm -rf /t/scratch/*"}}`

var bypassChoices = []api.ChatOptionChoice{{Value: "default", Kind: "standard"}, {Value: "bypassPermissions", Kind: "full_access"}, {Value: "plan", Kind: "plan"}}

// onMode is a conversation whose tool is on mode tool, with chosen picked in
// the app ("" for nothing).
func onMode(a state.Agent, tool, chosen string) *conversation {
	c := &conversation{m: &Manager{}, agent: a}
	c.session.Options = []api.ChatOption{{ID: "mode", Category: "mode", Type: "select", Value: tool, Choices: bypassChoices}}
	c.stored.Options = map[string]string{}
	if chosen != "" {
		c.stored.Options["mode"] = chosen
	}
	return c
}

func permissionOptions(options []map[string]string) []acp.PermissionOption {
	var out []acp.PermissionOption
	for _, o := range options {
		out = append(out, acp.PermissionOption{OptionID: o["optionId"], Name: o["name"], Kind: o["kind"]})
	}
	return out
}

// Each rule of what is answered, and what waits for the user.
func TestAutoApproveRules(t *testing.T) {
	t.Parallel()
	const bypass = "bypassPermissions"
	home := state.Agent{Project: state.HomeProject, Name: state.LeadName, Role: state.RoleLead, AI: "claude"}
	codex := testAgent
	codex.AI = "codex"
	agentsOnly := AutoApproveScope{On: true, Agents: true}
	for name, tc := range map[string]struct {
		agent   state.Agent
		scope   AutoApproveScope
		mode    string
		tool    string
		options []map[string]string
		want    string // "" when the user is asked
	}{
		"on bypass":                      {testAgent, agentsOnly, bypass, "Bash", safetyOptions, "allow-once"},
		"planning on bypass":             {testAgent, agentsOnly, "plan", "Bash", safetyOptions, "allow-once"},
		"never the lasting option":       {testAgent, agentsOnly, bypass, "Bash", lastingOptions, "allow-once"},
		"flag off":                       {testAgent, AutoApproveScope{Agents: true, Leads: true}, bypass, "Bash", safetyOptions, ""},
		"not on bypass":                  {testAgent, everything, "default", "Bash", safetyOptions, ""},
		"another AI tool":                {codex, everything, bypass, "Bash", safetyOptions, ""},
		"agents left out":                {testAgent, AutoApproveScope{On: true, Leads: true}, bypass, "Bash", safetyOptions, ""},
		"a lead, left out":               {testLead, agentsOnly, bypass, "Bash", safetyOptions, ""},
		"a lead, included":               {testLead, everything, bypass, "Bash", safetyOptions, "allow-once"},
		"the Home chat":                  {home, everything, bypass, "Bash", safetyOptions, ""},
		"project left out":               {testAgent, AutoApproveScope{On: true, Agents: true, Excluded: []string{"other", "hello"}}, bypass, "Bash", safetyOptions, ""},
		"another project left out":       {testAgent, AutoApproveScope{On: true, Agents: true, Excluded: []string{"other"}}, bypass, "Bash", safetyOptions, "allow-once"},
		"no allow_once":                  {testAgent, everything, bypass, "Bash", []map[string]string{lastingOptions[0], lastingOptions[2]}, ""},
		"a plan's approval":              {testAgent, everything, "plan", "", exitPlanOptions, ""},
		"a plan's approval, by its tool": {testAgent, everything, bypass, "ExitPlanMode", safetyOptions, ""},
		"a question to the user":         {testAgent, everything, bypass, "AskUserQuestion", safetyOptions, ""},
	} {
		chosen := tc.mode
		if chosen == "plan" {
			chosen = bypass
		}
		c := onMode(tc.agent, tc.mode, chosen)
		c.m.AutoApprove = tc.scope.Includes
		option, ok := c.autoApprove(tc.tool, permissionOptions(tc.options))
		if ok != (tc.want != "") || ok && option != tc.want {
			t.Errorf("%s: autoApprove() = %q, %v, want %q", name, option, ok, tc.want)
		}
	}
	if _, ok := onMode(testAgent, bypass, bypass).autoApprove("Bash", permissionOptions(safetyOptions)); ok {
		t.Error("a manager with no AutoApprove answered a request")
	}
}

// The request, the chat's own and a subagent's, stays in the chat settled,
// with its command, and never waits on the user or tells anybody.
func TestAutoApprovedStaysInTheChatAndNeverWaits(t *testing.T) {
	t.Parallel()
	answers := make(chan string, 2)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		answers <- askSafety(f, s)
		f.update(s, `{"sessionUpdate":"subagent_spawned","subagentSessionId":"task-1","name":"general-purpose","task":"clean up"}`)
		f.update("task-1", `{"sessionUpdate":"tool_call","toolCallId":"sub-1","title":"Clean up","kind":"execute","status":"pending","rawInput":{"command":"rm -rf *"}}`)
		answers <- f.askWith("task-1", `{"toolCallId":"sub-1"}`, safetyOptions)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, rec := newManager(t, openStore(t), f)
	m.AutoApprove = everything.Includes
	m.PermissionChanged = func(_ state.Agent, p api.ChatAgentPermission) { t.Errorf("a request was reported: %+v", p.Permission) }
	if _, err := m.Start(testAgent); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	if _, err := m.SetOption(context.Background(), testAgent, "mode", "bypassPermissions"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Send(testAgent, "Go"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
	for i, want := range []struct{ title, command string }{{"Clear the scratch folder", "rm -rf /t/scratch/*"}, {"Clean up", "rm -rf *"}} {
		if got := <-answers; got != "allow-once" {
			t.Errorf("request %d was answered %q", i, got)
		}
		if p := find(th, "permission", i).Permission; p == nil || !p.AutoApproved || p.Outcome != "allow-once" || p.Title != want.title || p.Detail != want.command {
			t.Errorf("request %d in the chat is %+v", i, p)
		}
	}
	for _, ev := range rec.all() {
		if ev.Session != nil && ev.Session.State == api.ChatWaiting {
			t.Error("the chat went to waiting on the user")
		}
		if ev.Item != nil && ev.Item.Permission != nil && ev.Item.Permission.Outcome == "" {
			t.Error("a request was published as waiting")
		}
	}
}

func askSafety(f *fakeTool, s string) string { return f.askWith(s, rmCall, safetyOptions) }

// AgentBox's own cards don't go through Request, so they wait for the user.
func TestAutoApproveLeavesAgentBoxsOwnCards(t *testing.T) {
	t.Parallel()
	approved := make(chan bool, 1)
	var m *Manager
	f := newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse {
		ok, _ := m.Approve(context.Background(), testLead, api.ChatPermission{Title: "Destroy agent-02", Approval: "agent"})
		approved <- ok
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ = newManager(t, openStore(t), f)
	m.AutoApprove = everything.Includes
	if _, err := m.Start(testLead); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testLead, "the session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	if _, err := m.SetOption(context.Background(), testLead, "mode", "bypassPermissions"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Send(testLead, "Destroy it"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testLead, "the card", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
	card := find(th, "permission", 0)
	if card.Permission.AutoApproved || card.Permission.Outcome != "" {
		t.Errorf("AgentBox's card is %+v", card.Permission)
	}
	if _, err := m.Answer(testLead, card.ID, api.RefuseOption); err != nil {
		t.Fatal(err)
	}
	if <-approved {
		t.Error("a refused card was approved")
	}
}

// The setting and the mode count as they are when a request arrives, with
// no restart between them.
func TestAutoApproveFollowsTheSettingAndTheMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	next, answers := make(chan struct{}), make(chan string)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		for range next {
			answers <- askSafety(f, s)
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	var on atomic.Bool
	m.AutoApprove = func(state.Agent) bool { return on.Load() }
	if _, err := m.Start(testAgent); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	mode := func(value string) {
		if _, err := m.SetOption(ctx, testAgent, "mode", value); err != nil {
			t.Fatal(err)
		}
	}
	asks := 0
	byUser := func(when string) {
		next <- struct{}{}
		th := waitThread(t, m, testAgent, "the request "+when, func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
		if _, err := m.Answer(testAgent, find(th, "permission", asks).ID, "reject"); err != nil {
			t.Fatal(err)
		}
		if got := <-answers; got != "reject" {
			t.Errorf("%s the request was answered %q", when, got)
		}
		asks++
	}
	mode("bypassPermissions")
	if _, err := m.Send(testAgent, "Go"); err != nil {
		t.Fatal(err)
	}
	byUser("with the setting off")
	on.Store(true)
	next <- struct{}{}
	if got := <-answers; got != "allow-once" {
		t.Errorf("once turned on the request was answered %q", got)
	}
	asks++
	mode("default")
	byUser("after leaving bypass")
	close(next)
}

// A mode counts once both the user and the tool are on it, so one on its way
// to the tool stops the answers already.
func TestOnBypass(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool, chosen string
		want         bool
	}{
		{"bypassPermissions", "bypassPermissions", true},
		{"bypassPermissions", "", true}, // the tool's own default
		{"bypassPermissions", "default", false},
		{"default", "bypassPermissions", false},
		{"plan", "bypassPermissions", true},
		{"plan", "default", false},
		{"plan", "", false},
		{"", "bypassPermissions", false},
	} {
		if got := onMode(testAgent, tc.tool, tc.chosen).onBypass(); got != tc.want {
			t.Errorf("the tool on %q with %q chosen: onBypass() = %v", tc.tool, tc.chosen, got)
		}
	}
}
