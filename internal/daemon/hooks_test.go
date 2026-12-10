package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/state"
)

// hooksDaemon is a daemon with hello-stack, a connector named notion (the
// fake Notion, AgentBox-wide, signed in with a token) and the lead's client.
func hooksDaemon(t *testing.T) (testDaemon, *api.Client) {
	t.Helper()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	fake := connectorstest.New()
	t.Cleanup(fake.Close)
	fake.Accept("pat-1")
	if _, err := d.client.SetConnector(ctx, "", "notion", api.SetConnectorRequest{URL: fake.MCP(), Secret: "NOTION_TOKEN", SecretValue: "pat-1"}); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.serveLeadAPI("hello-stack"); err != nil {
		t.Fatal(err)
	}
	return d, api.NewClient(d.srv.leadSocketPath("hello-stack"))
}

func createForHooks(t *testing.T, d testDaemon, name, title, task string) api.Job {
	t.Helper()
	ctx := context.Background()
	job, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: name, Title: title, AI: "none", Task: task})
	if err != nil {
		t.Fatal(err)
	}
	var j api.Job
	waitFor(t, name+" to be created", func() bool {
		j, err = d.client.Job(ctx, job.ID)
		return err == nil && j.Done()
	})
	return j
}

func onlyRun(t *testing.T, d testDaemon, agent, event string) state.HookRun {
	t.Helper()
	runs, err := d.srv.store.AgentHookRuns(context.Background(), "hello-stack", agent, event)
	if err != nil || len(runs) != 1 {
		t.Fatalf("%s's %s runs = %+v, %v; want one", agent, event, runs, err)
	}
	return runs[0]
}

// A before_create hook's result reaches the same agent's after_retire hook,
// through the real connector: the fake Notion answers notion-search with
// "found: <query>".
func TestHooksPassBeforeResultToAfterRetire(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)

	if _, err := lead.LeadAddHook(ctx, api.HookRequest{
		Name: ptr("ticket"), Event: ptr(api.HookBeforeCreate), Connector: ptr("notion"), Tool: ptr("notion-search"),
		Arguments: ptr(`{"query": "{{title}} / {{agent}}"}`), Required: ptr(true),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := lead.LeadAddHook(ctx, api.HookRequest{
		Name: ptr("close"), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"), Tool: ptr("notion-search"),
		Arguments: ptr(`{"query": "closing {{before.ticket.result}} ({{how}})"}`),
	}); err != nil {
		t.Fatal(err)
	}

	if j := createForHooks(t, d, "agent-01", "Reminders page", "Build it"); j.Status != api.JobSucceeded {
		t.Fatalf("creating agent-01 = %s: %s", j.Status, j.Error)
	}
	before := onlyRun(t, d, "agent-01", state.HookBeforeCreate)
	if !before.OK || before.Result != "found: Reminders page / agent-01" || before.Arguments != `{"query":"Reminders page / agent-01"}` {
		t.Errorf("before_create run = %+v", before)
	}

	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.retireOne(ctx, d.srv.manager(nil), a, api.RetireStop); err != nil {
		t.Fatal(err)
	}
	d.srv.hookRuns.Wait()
	after := onlyRun(t, d, "agent-01", state.HookAfterRetire)
	if !after.OK || after.Result != "found: closing found: Reminders page / agent-01 (stop)" {
		t.Errorf("after_retire run = %+v", after)
	}
	// At most once an agent: destroying it after stopping it runs nothing
	// more.
	d.srv.agentRetired(ctx, a, api.RetireDestroy, "destroyed")
	d.srv.hookRuns.Wait()
	onlyRun(t, d, "agent-01", state.HookAfterRetire)

	list, err := d.client.Hooks(ctx, "hello-stack")
	if err != nil || len(list) != 2 {
		t.Fatalf("Hooks() = %+v, %v", list, err)
	}
	for _, h := range list {
		if h.Runs != 1 || h.Failed != 0 || h.LastRun == nil || !h.LastRun.OK || h.LastRun.Agent != "agent-01" || h.CreatedBy != "lead" {
			t.Errorf("%s = %+v, last run %+v", h.Name, h, h.LastRun)
		}
	}

	// A dry run renders, calls nothing and keeps nothing; a real test call
	// is kept as a test, never as an agent's.
	dry, err := lead.LeadTestHook(ctx, "close", api.HookTestRequest{Before: map[string]string{"ticket": "T-9"}})
	if err != nil || !dry.DryRun || !dry.OK || dry.Arguments != `{"query":"closing T-9 (destroy)"}` || dry.Result != "" {
		t.Errorf("dry run = %+v, %v", dry, err)
	}
	real, err := lead.LeadTestHook(ctx, "ticket", api.HookTestRequest{Title: "Try it", Call: true})
	if err != nil || real.DryRun || !real.OK || real.Result != "found: Try it / agent-sample" {
		t.Errorf("real test = %+v, %v", real, err)
	}
	// On a past agent, its own facts and before_create results.
	past, err := lead.LeadTestHook(ctx, "close", api.HookTestRequest{Agent: "agent-01"})
	if err != nil || past.Arguments != `{"query":"closing found: Reminders page / agent-01 (destroy)"}` {
		t.Errorf("test on agent-01 = %+v, %v", past, err)
	}
	onlyRun(t, d, "agent-01", state.HookBeforeCreate)
}

// fakeTools answers hooks' calls in place of a connector, by tool name.
type fakeTools struct {
	mu    sync.Mutex
	calls map[string][]string
}

func (f *fakeTools) call(ctx context.Context, _ state.Connector, tool string, args json.RawMessage) (connectors.ToolResult, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string][]string{}
	}
	f.calls[tool] = append(f.calls[tool], string(args))
	f.mu.Unlock()
	text := func(s string) []json.RawMessage {
		b, _ := json.Marshal(map[string]string{"type": "text", "text": s})
		return []json.RawMessage{b}
	}
	switch tool {
	case "open":
		return connectors.ToolResult{Content: text("opened LIN-7"), StructuredContent: json.RawMessage(`{"issue":{"id":"LIN-7"}}`)}, nil
	case "boom":
		return connectors.ToolResult{}, errors.New("the server is down")
	case "refuse":
		return connectors.ToolResult{Content: text("no such team"), IsError: true}, nil
	case "hang":
		<-ctx.Done()
		return connectors.ToolResult{}, ctx.Err()
	}
	return connectors.ToolResult{Content: text("ok")}, nil
}

func (f *fakeTools) of(tool string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls[tool]...)
}

// A failed hook doesn't stop anything unless it is a required
// before_create hook, which refuses the create with its error.
func TestHooksFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	fake := &fakeTools{}
	d.srv.hookCall = fake.call

	add := func(name, event, tool, args string) {
		t.Helper()
		if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr(name), Event: ptr(event), Connector: ptr("notion"), Tool: ptr(tool), Arguments: ptr(args)}); err != nil {
			t.Fatal(err)
		}
	}
	add("open", api.HookBeforeCreate, "open", `{"title": "{{title}}"}`)
	add("flaky", api.HookBeforeCreate, "boom", `{}`)
	add("close", api.HookAfterRetire, "close", `{"id": "{{before.open.json.issue.id}}", "pr": "{{pr.number}}", "flaky": "{{before.flaky.error}}"}`)
	add("refused", api.HookAfterRetire, "refuse", `{}`)

	if j := createForHooks(t, d, "agent-01", "Reminders page", "Build it"); j.Status != api.JobSucceeded {
		t.Fatalf("a hook that isn't required stopped the create: %s: %s", j.Status, j.Error)
	}
	runs, _ := d.srv.store.AgentHookRuns(ctx, "hello-stack", "agent-01", state.HookBeforeCreate)
	if len(runs) != 2 || !runs[0].OK || runs[0].ResultJSON != `{"issue":{"id":"LIN-7"}}` || runs[1].OK || runs[1].Error != "the server is down" {
		t.Errorf("before_create runs = %+v", runs)
	}
	waitFor(t, "the failure on agent-01", func() bool {
		events, _ := d.client.AgentEvents(ctx, "hello-stack")
		for _, ev := range events {
			if ev.Kind == api.AgentHookFailed && ev.Agent == "agent-01" && strings.Contains(ev.Summary, "flaky") && strings.Contains(ev.Summary, "the server is down") {
				return true
			}
		}
		return false
	})

	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.retireOne(ctx, d.srv.manager(nil), a, api.RetireStop); err != nil {
		t.Fatal(err)
	}
	d.srv.hookRuns.Wait()
	if got := fake.of("close"); len(got) != 1 || got[0] != `{"flaky":"the server is down","id":"LIN-7","pr":null}` {
		t.Errorf("close was called with %v", got)
	}
	after, _ := d.srv.store.AgentHookRuns(ctx, "hello-stack", "agent-01", state.HookAfterRetire)
	if len(after) != 2 || !after[0].OK || after[1].OK || after[1].Error != "no such team" {
		t.Errorf("after_retire runs = %+v", after)
	}

	// Required, its failure refuses the next create, and no agent is left.
	if _, err := lead.LeadUpdateHook(ctx, "flaky", api.HookRequest{Required: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	j := createForHooks(t, d, "agent-02", "Second", "")
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "required before_create hook flaky failed: the server is down") {
		t.Errorf("creating agent-02 = %s: %s", j.Status, j.Error)
	}
	if _, err := d.srv.store.Agent(ctx, "hello-stack", "agent-02"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("agent-02 = %v, want it never made", err)
	}

	// Each call has its timeout.
	if _, err := lead.LeadUpdateHook(ctx, "flaky", api.HookRequest{Tool: ptr("hang"), TimeoutSeconds: ptr(1)}); err != nil {
		t.Fatal(err)
	}
	j = createForHooks(t, d, "agent-03", "Third", "")
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "took longer than 1s") {
		t.Errorf("creating agent-03 = %s: %s", j.Status, j.Error)
	}
}

func TestHooksRefuseWhatCouldNeverWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, lead := hooksDaemon(t)
	for _, tt := range []struct {
		why  string
		req  api.HookRequest
		want string
	}{
		{"no tool", api.HookRequest{Name: ptr("my-hook"), Event: ptr("before_create"), Connector: ptr("notion"), Tool: ptr("")}, "tool"},
		{"unknown connector", api.HookRequest{Name: ptr("my-hook"), Event: ptr("before_create"), Connector: ptr("linear"), Tool: ptr("t")}, "no connector linear: it has notion"},
		{"unknown event", api.HookRequest{Name: ptr("my-hook"), Event: ptr("after_create"), Connector: ptr("notion"), Tool: ptr("t")}, "unknown event"},
		{"bad name", api.HookRequest{Name: ptr("A b"), Event: ptr("before_create"), Connector: ptr("notion"), Tool: ptr("t")}, "invalid hook name"},
		{"unknown variable", api.HookRequest{Name: ptr("my-hook"), Event: ptr("before_create"), Connector: ptr("notion"), Tool: ptr("t"), Arguments: ptr(`{"x":"{{titel}}"}`)}, "names no variable"},
		{"pr before create", api.HookRequest{Name: ptr("my-hook"), Event: ptr("before_create"), Connector: ptr("notion"), Tool: ptr("t"), Arguments: ptr(`{"x":"{{pr.url}}"}`)}, "after the agent is retired"},
		{"required after retire", api.HookRequest{Name: ptr("my-hook"), Event: ptr("after_retire"), Connector: ptr("notion"), Tool: ptr("t"), Required: ptr(true)}, "only a before_create hook"},
		{"timeout", api.HookRequest{Name: ptr("my-hook"), Event: ptr("after_retire"), Connector: ptr("notion"), Tool: ptr("t"), TimeoutSeconds: ptr(9999)}, "timeout"},
	} {
		if _, err := lead.LeadAddHook(ctx, tt.req); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.why, err, tt.want)
		}
	}
	if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr("my-hook"), Event: ptr("after_retire"), Connector: ptr("notion"), Tool: ptr("t")}); err != nil {
		t.Fatal(err)
	}
	if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr("my-hook"), Event: ptr("after_retire"), Connector: ptr("notion"), Tool: ptr("t")}); err == nil {
		t.Error("a second hook named my-hook was made")
	}
	if err := lead.LeadRemoveHook(ctx, "my-hook"); err != nil {
		t.Fatal(err)
	}
	if list, err := lead.LeadHooks(ctx); err != nil || len(list) != 0 {
		t.Errorf("after deleting: %+v, %v", list, err)
	}
}
