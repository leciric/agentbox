package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// One project memory, reached from three places: the user's routes, the
// project chat's socket, and an agent's own socket inside its machine. What
// each of the three may do to it is the whole point of the test.
func TestProjectMemoryOnAllThreeSurfaces(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	project := a.Project

	user := d.client.ProjectMemory(project)
	lead := api.NewClient(d.srv.leadSocketPath(project)).LeadMemory()
	agent := api.NewClient(d.srv.agentSocketPath(a.Instance)).SelfMemory()

	// The agent records what it ran into. It never says which agent it is:
	// the socket does.
	event, err := agent.AppendEvent(ctx, api.AddMemoryEventRequest{
		Type:    "test_failed",
		Agent:   "agent-99", // ignored: an agent can't write in another's name
		Payload: json.RawMessage(`{"error":"connection refused on 127.0.0.1:7777"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if event.Agent != a.Name || event.Project != project {
		t.Errorf("the agent's event = %+v, want it attributed to %s/%s", event, project, a.Name)
	}

	// The lead reads it and writes down what it means. A memory is the lead's
	// to write, not the agent's.
	events, err := lead.Events(ctx, api.EventQuery{})
	if err != nil || len(events) != 1 || events[0].ID != event.ID {
		t.Fatalf("the lead saw %d events, %v", len(events), err)
	}
	mem, err := lead.AddMemory(ctx, api.AddMemoryRequest{
		Kind: api.MemoryKindProject, Importance: 5,
		Title: "The API listens on port 7777", Content: "internal/daemon/server.go binds :7777.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if mem.ID == "" || mem.Kind != api.MemoryKindProject {
		t.Fatalf("the memory = %+v", mem)
	}
	if mem.Author != api.MemoryAuthorLead {
		t.Errorf("the lead's memory is the %q's", mem.Author)
	}
	if _, err := agent.AddMemory(ctx, api.AddMemoryRequest{Title: "I know best"}); err == nil {
		t.Error("an agent wrote a project memory")
	}

	// The agent searches what the project knows, and finds both the memory
	// somebody wrote and the raw event it came from.
	found, err := agent.Search(ctx, "7777", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Memories) != 1 || found.Memories[0].ID != mem.ID {
		t.Errorf("the agent's search found %d memories", len(found.Memories))
	}
	if len(found.Events) != 1 {
		t.Errorf("the agent's search found %d events", len(found.Events))
	}

	// Working memory is the lead's and the user's to keep current; an agent
	// reads it and leaves it alone.
	task := "Move the API off 7777"
	working, err := lead.SetWorkingMemory(ctx, api.WorkingMemoryPatch{CurrentTask: &task})
	if err != nil {
		t.Fatal(err)
	}
	if working.CurrentTask != task || working.UpdatedAt.IsZero() {
		t.Fatalf("working memory = %+v", working)
	}
	goal := "Ship 0.12"
	if working, err = user.SetWorkingMemory(ctx, api.WorkingMemoryPatch{Goal: &goal}); err != nil {
		t.Fatal(err)
	}
	if working.Goal != goal || working.CurrentTask != task {
		t.Errorf("a one-field patch changed the rest: %+v", working)
	}
	if seen, err := agent.WorkingMemory(ctx); err != nil || seen.CurrentTask != task {
		t.Errorf("the agent read %+v, %v", seen, err)
	}
	if _, err := agent.SetWorkingMemory(ctx, api.WorkingMemoryPatch{Goal: &goal}); err == nil {
		t.Error("an agent set the project's working memory")
	}

	// It records what it produced as a reference, and files a report.
	artifact, err := agent.AddArtifact(ctx, api.AddArtifactRequest{
		Type: "file", Path: "internal/daemon/server.go", Metadata: json.RawMessage(`{"lines":393}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Agent != a.Name {
		t.Errorf("the artifact = %+v, want it attributed to the agent behind the socket", artifact)
	}
	report, err := agent.AddReport(ctx, api.AddReportRequest{
		Task: "Move the API off 7777", Status: api.ReportPartial,
		Summary:         "The port is a constant now, but nothing reads it from configuration yet.",
		Discoveries:     []string{"The preview proxy assumes 7777 too"},
		RemainingIssues: []string{"The preview proxy"},
		Artifacts:       []string{artifact.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Agent != a.Name || report.Status != api.ReportPartial {
		t.Fatalf("the report = %+v", report)
	}

	// The user sees all of it, and the lead sees the same rows.
	if reports, err := user.Reports(ctx, ""); err != nil || len(reports) != 1 {
		t.Errorf("the user saw %d reports, %v", len(reports), err)
	}
	if reports, err := lead.Reports(ctx, a.Name); err != nil || len(reports) != 1 {
		t.Errorf("the lead saw %d of the agent's reports, %v", len(reports), err)
	}
	if artifacts, err := user.Artifacts(ctx); err != nil || len(artifacts) != 1 {
		t.Errorf("the user saw %d artifacts, %v", len(artifacts), err)
	}
	memories, err := user.Memories(ctx, api.MemoryKindProject)
	if err != nil || len(memories) != 1 {
		t.Fatalf("the user saw %d memories of the kind asked for, %v", len(memories), err)
	}

	// A correction replaces the fact, and the replaced one stops coming back.
	if _, err := lead.AddMemory(ctx, api.AddMemoryRequest{
		Kind: api.MemoryKindProject, Title: "The API listens on port 8080",
		Content: "internal/daemon/server.go moved off 7777.", SupersedesID: mem.ID,
	}); err != nil {
		t.Fatal(err)
	}
	memories, err = user.Memories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(memories) != 1 || memories[0].ID == mem.ID {
		t.Errorf("after superseding, the project remembers %d memories including the old one", len(memories))
	}

	// A replacement that drops the path is written, the old one stays live,
	// and the reply says what would have been lost.
	cur := memories[0]
	held, err := lead.AddMemory(ctx, api.AddMemoryRequest{
		Kind: api.MemoryKindProject, Title: "The API listens on port 9090", Content: "Moved again.", SupersedesID: cur.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if held.Loss == nil || !held.Loss.Held || held.Loss.Old != cur.ID || len(held.Loss.Tokens) == 0 {
		t.Errorf("the reply's loss = %+v, want a held one naming %s", held.Loss, cur.ID)
	}
	if memories, err = user.Memories(ctx); err != nil || len(memories) != 2 {
		t.Errorf("%d memories after a held replacement, want the old and the new, %v", len(memories), err)
	}

	// A project that doesn't exist is a 404, not an empty answer: memory is
	// scoped to a project, and a typo shouldn't look like a project with
	// nothing in it.
	if _, err := d.client.ProjectMemory("nope").Memories(ctx); !api.IsNotFound(err) {
		t.Errorf("an unknown project's memory: %v, want not found", err)
	}

	// The user's own, from the app, is the user's; nothing the request
	// says decides that, the socket does.
	mine, err := user.AddMemory(ctx, api.AddMemoryRequest{Title: "Releases ship on Fridays"})
	if err != nil || mine.Author != api.MemoryAuthorUser {
		t.Errorf("the user's memory = %+v, %v; want it the user's", mine, err)
	}
}

// An agent's memory routes are its project's, and the ones it shouldn't have
// are not there at all rather than quietly ignored.
func TestInAgentMemoryIsScopedToItsProject(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	agent := api.NewClient(d.srv.agentSocketPath(a.Instance)).SelfMemory()

	if _, err := agent.AppendEvent(ctx, api.AddMemoryEventRequest{Type: "branch_pushed"}); err != nil {
		t.Fatal(err)
	}
	// The same event is the project's, read from outside.
	events, err := d.client.ProjectMemory(a.Project).Events(ctx, api.EventQuery{Agent: a.Name})
	if err != nil || len(events) != 1 {
		t.Fatalf("the project saw %d of the agent's events, %v", len(events), err)
	}
	if events[0].Type != "branch_pushed" {
		t.Errorf("event = %+v", events[0])
	}

	// An event with no type is refused, with something the agent can act on.
	if _, err := agent.AppendEvent(ctx, api.AddMemoryEventRequest{}); err == nil || !strings.Contains(err.Error(), "type") {
		t.Errorf("an event with no type: %v", err)
	}
}

// POST /context is the stable way to ask what a project knows, on all three
// surfaces: the app, a project's chat and an agent all get one slice built by
// one builder rather than three approximations of it (D75). An agent's is
// smaller by default, and the accounting says what each build cost.
func TestContextRouteOnAllThreeSurfaces(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	project := a.Project
	user := d.client.ProjectMemory(project)
	lead := api.NewClient(d.srv.leadSocketPath(project)).LeadMemory()
	agent := api.NewClient(d.srv.agentSocketPath(a.Instance)).SelfMemory()

	if _, err := lead.SetWorkingMemory(ctx, api.WorkingMemoryPatch{
		Goal: ptr("Ship the reminders page"), CurrentTask: ptr("Logging in with Google"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := lead.AddMemory(ctx, api.AddMemoryRequest{
		Kind: api.MemoryKindDiscovery, Importance: 5,
		Title:   "The OAuth callback needs the exact port",
		Content: "Google rejects a redirect URI whose port isn't registered.",
	}); err != nil {
		t.Fatal(err)
	}

	built, err := user.Context(ctx, api.ContextRequest{Query: "OAuth callback port"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(built.Text, "OAuth callback needs the exact port") {
		t.Errorf("the context doesn't answer the query:\n%s", built.Text)
	}
	if !strings.Contains(built.Text, "Ship the reminders page") {
		t.Errorf("the context leaves out what the project is doing:\n%s", built.Text)
	}
	if built.Stats.Budget == 0 || built.Stats.Tokens == 0 || built.Stats.CorpusTokens == 0 {
		t.Errorf("the build isn't accounted for: %+v", built.Stats)
	}
	if len(built.Sections) == 0 || built.Sections[0].Kind != "working" {
		t.Errorf("the sections are %+v", built.Sections)
	}

	// A project's chat gets the whole budget; an agent gets a share of it,
	// and is recorded as an agent without having to say so.
	fromLead, err := lead.Context(ctx, api.ContextRequest{Query: "OAuth"})
	if err != nil {
		t.Fatal(err)
	}
	fromAgent, err := agent.Context(ctx, api.ContextRequest{Query: "OAuth"})
	if err != nil {
		t.Fatal(err)
	}
	if fromAgent.Stats.Budget >= fromLead.Stats.Budget {
		t.Errorf("an agent's budget is %d of the project's %d", fromAgent.Stats.Budget, fromLead.Stats.Budget)
	}
	if fromAgent.Stats.For != api.ContextForAgent {
		t.Errorf("an agent's build was recorded as %q", fromAgent.Stats.For)
	}
	// A budget it asks for itself is honoured, so a tool that knows what it
	// can afford isn't held to the project's number.
	asked, err := agent.Context(ctx, api.ContextRequest{Query: "OAuth", Budget: 600})
	if err != nil {
		t.Fatal(err)
	}
	if asked.Stats.Budget != 600 {
		t.Errorf("a build asked for 600 tokens got a budget of %d", asked.Stats.Budget)
	}

	// And what the builds cost is there to be shown.
	account, err := user.ContextStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if account.Builds < 4 || account.Tokens == 0 {
		t.Errorf("the accounting after four builds is %+v", account)
	}
	if len(account.Recent) == 0 || account.Recent[0].Query != "OAuth" {
		t.Errorf("the accounting doesn't have the newest build first: %+v", account.Recent)
	}

	// The project budget is a setting, like the rollover threshold.
	p, err := d.client.SetContextBudget(ctx, project, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if p.ContextBudget != 1200 {
		t.Errorf("the project's context budget is %d", p.ContextBudget)
	}
	if _, err := d.client.SetContextBudget(ctx, project, 10); err == nil {
		t.Error("a budget below the minimum was accepted")
	}
	after, err := lead.Context(ctx, api.ContextRequest{Query: "OAuth"})
	if err != nil {
		t.Fatal(err)
	}
	if after.Stats.Budget != 1200 {
		t.Errorf("a build after the setting changed used a budget of %d", after.Stats.Budget)
	}
}

// AgentBox-wide memory: a project's chat writes it with remember's scope, the
// Home chat writes it as its own, every project searches it, and only the
// user deletes it.
func TestGlobalMemorySurfaces(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	lead := api.NewClient(d.srv.leadSocketPath("hello-stack")).LeadMemory()
	home := api.NewClient(d.srv.leadSocketPath(state.HomeProject)).GlobalMemory()
	user := d.client.GlobalMemory()

	if _, err := lead.AddMemory(ctx, api.AddMemoryRequest{Title: "x", Scope: "everywhere"}); err == nil {
		t.Error("remember took a scope that isn't one")
	}
	pref, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindDecision, Importance: 4,
		Title: "Agent preference: one agent at a time", Scope: api.MemoryScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if !pref.Global || pref.Origin != "hello-stack" || pref.Author != api.MemoryAuthorLead {
		t.Fatalf("the lead's memory for all projects = %+v", pref)
	}
	fromHome, err := home.AddMemory(ctx, api.AddMemoryRequest{Title: "Commit messages are conventional"})
	if err != nil {
		t.Fatal(err)
	}
	if !fromHome.Global || fromHome.Origin != state.HomeProject || fromHome.Author != api.MemoryAuthorLead {
		t.Fatalf("the Home chat's memory = %+v", fromHome)
	}
	if own, err := d.client.ProjectMemory("hello-stack").Memories(ctx); err != nil || len(own) != 0 {
		t.Errorf("hello-stack's own memories = %v, %v; want none", own, err)
	}

	found, err := lead.Search(ctx, "agent preference", 10)
	if err != nil || len(found.Memories) != 1 || !found.Memories[0].Global {
		t.Fatalf("the lead's search = %+v, %v", found.Memories, err)
	}
	if found, err := home.Search(ctx, "conventional", 10); err != nil || len(found.Memories) != 1 {
		t.Errorf("the Home chat's search = %+v, %v", found.Memories, err)
	}

	if closed, err := lead.ResolveMemory(ctx, pref.ID, "the user dropped it"); err != nil || closed.ResolvedAt.IsZero() {
		t.Errorf("the lead resolving a memory for all projects = %+v, %v", closed, err)
	}
	if err := home.DeleteMemory(ctx, fromHome.ID); err == nil {
		t.Error("the Home chat deleted a memory for good")
	}
	if err := user.DeleteMemory(ctx, fromHome.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := user.Memories(ctx); err != nil || len(list) != 0 {
		t.Errorf("after resolving one and deleting the other: %+v, %v", list, err)
	}
}

// Feedback is open to every reader of a memory, agents included, and the
// record of it says who gave it whatever the request claims.
func TestMemoryFeedbackOnAllThreeSurfaces(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	project := a.Project
	user := d.client.ProjectMemory(project)
	lead := api.NewClient(d.srv.leadSocketPath(project)).LeadMemory()
	agent := api.NewClient(d.srv.agentSocketPath(a.Instance)).SelfMemory()

	port, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindProject, Importance: 5,
		Title: "The API listens on port 7777"})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := lead.AddMemory(ctx, api.AddMemoryRequest{Kind: api.MemoryKindIssue, Title: "Flaky TestRetire"})
	if err != nil {
		t.Fatal(err)
	}

	out, err := agent.Feedback(ctx, api.MemoryFeedbackRequest{Memory: port.Title, Verdict: "wrong", Why: "it is 8080 now"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Was != 5 || out.Memory.Importance != 1 || out.Resolved {
		t.Errorf("wrong from an agent = %+v", out)
	}
	if out, err := lead.Feedback(ctx, api.MemoryFeedbackRequest{Memory: issue.ID, Verdict: "stale", Why: "fixed in #12"}); err != nil || !out.Resolved {
		t.Errorf("stale from the lead = %+v, %v", out, err)
	}
	if _, err := user.Feedback(ctx, api.MemoryFeedbackRequest{Memory: port.ID, Verdict: "helpful"}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Feedback(ctx, api.MemoryFeedbackRequest{Memory: port.ID, Verdict: "wrong"}); err == nil {
		t.Error("wrong with no reason was taken")
	}

	events, err := user.Events(ctx, api.EventQuery{Types: []string{"memory_feedback"}})
	if err != nil || len(events) != 3 {
		t.Fatalf("%d feedback events, %v", len(events), err)
	}
	var by []string
	for _, e := range events {
		var p struct{ By string }
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatal(err)
		}
		by = append(by, p.By)
	}
	if want := []string{"user", "lead", a.Name}; strings.Join(by, ",") != strings.Join(want, ",") {
		t.Errorf("feedback was by %v, want %v (newest first)", by, want)
	}
	if events[2].Agent != a.Name || events[1].Agent != "" {
		t.Errorf("only the agent's feedback is its event: %q, %q", events[2].Agent, events[1].Agent)
	}
}

// TestTheLeadPromotesAMemoryServedToManyAgents: once enough agents' briefs
// have carried a memory, the lead is offered it as a note, and promoting it
// writes the note and stops it being served. An agent can't do either.
func TestTheLeadPromotesAMemoryServedToManyAgents(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.serveAgentAPI(a.Instance); err != nil {
		t.Fatal(err)
	}
	project := a.Project
	leadClient := api.NewClient(d.srv.leadSocketPath(project))
	lead := leadClient.LeadMemory()
	agent := api.NewClient(d.srv.agentSocketPath(a.Instance)).SelfMemory()

	rule, err := lead.AddMemory(ctx, api.AddMemoryRequest{
		Kind: api.MemoryKindDecision, Importance: 5,
		Title: "Pets are soft-deleted", Content: "Set deleted_at; never DELETE a pet row.",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range memory.PromoteAfterAgents {
		if _, err := d.srv.memory().BuildContext(ctx, memory.ContextRequest{
			Project: project, Query: "pets", For: memory.ForAgent, Agent: fmt.Sprintf("agent-%02d", i+1),
		}); err != nil {
			t.Fatal(err)
		}
	}
	offered, err := lead.NoteSuggestions(ctx)
	if err != nil || len(offered) != 1 || offered[0].Memory.ID != rule.ID || offered[0].Agents != memory.PromoteAfterAgents {
		t.Fatalf("NoteSuggestions() = %+v, %v; want the rule, served to %d agents", offered, err, memory.PromoteAfterAgents)
	}
	if _, err := agent.PromoteMemory(ctx, rule.ID, ""); err == nil {
		t.Error("an agent promoted a memory to a note")
	}

	out, err := lead.PromoteMemory(ctx, rule.ID, "Pets are soft-deleted: set deleted_at, never DELETE a row.")
	if err != nil {
		t.Fatal(err)
	}
	if out.Memory.Promotion != "promoted" || !strings.Contains(out.Notes.Text, "never DELETE a row") {
		t.Errorf("PromoteMemory() = %q with notes %q", out.Memory.Promotion, out.Notes.Text)
	}
	notes, err := leadClient.ProjectNotes(ctx)
	if err != nil || !strings.Contains(notes.Text, "Pets are soft-deleted: set deleted_at") {
		t.Errorf("the project's notes are %q, %v", notes.Text, err)
	}
	if offered, err := lead.NoteSuggestions(ctx); err != nil || len(offered) != 0 {
		t.Errorf("NoteSuggestions() after promotion = %+v, %v", offered, err)
	}
	// A second answer to the same offer is refused, and writes nothing.
	if _, err := lead.PromoteMemory(ctx, rule.ID, "again"); err == nil {
		t.Error("PromoteMemory() twice succeeded")
	}
	if _, err := lead.DismissPromotion(ctx, rule.ID); err == nil {
		t.Error("DismissPromotion() of a note succeeded")
	}
	if again, _ := leadClient.ProjectNotes(ctx); strings.Contains(again.Text, "again") {
		t.Errorf("a refused promotion wrote a note: %q", again.Text)
	}
}
