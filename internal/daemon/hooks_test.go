package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/state"
)

// hooksDaemon is a daemon with hello-stack, a connector named notion (the
// fake Notion, AgentBox-wide, signed in with a token) and the lead's client.
func hooksDaemon(t *testing.T) (testDaemon, *api.Client) {
	return hooksDaemonWith(t, runningAgent01)
}

// hooksDaemonWith is hooksDaemon with those instances running.
func hooksDaemonWith(t *testing.T, instances string) (testDaemon, *api.Client) {
	t.Helper()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: instances})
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

// hook_vars are kept on the agent and read as {{vars.<name>}}; a hook's when
// skips it without a run, and a skipped before_create hook's before.<hook>
// is absent, so a fallback takes the variable instead.
func TestHooksVarsAndWhen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemonWith(t, `[`+
		`{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}},`+
		`{"name":"ab-hello-stack-agent-02","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.6"}]}}}}]`)

	add := func(req api.HookRequest) {
		t.Helper()
		if _, err := lead.LeadAddHook(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	add(api.HookRequest{
		Name: ptr("board-card"), Event: ptr(api.HookBeforeCreate), Connector: ptr("notion"), Tool: ptr("notion-search"),
		Arguments: ptr(`{"query": "card for {{title}}{{vars.board}}"}`), When: ptr("!vars.card"),
	})
	add(api.HookRequest{
		Name: ptr("close"), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"), Tool: ptr("notion-search"),
		Arguments: ptr(`{"query": "close {{before.board-card.result | vars.card}} ok={{before.board-card.ok}}"}`),
	})
	add(api.HookRequest{
		Name: ptr("comment"), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"), Tool: ptr("notion-search"),
		Arguments: ptr(`{"query": "comment on {{vars.card}}"}`), When: ptr("vars.card"),
	})
	if _, err := lead.LeadAddHook(ctx, api.HookRequest{
		Name: ptr("bad"), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"), Tool: ptr("notion-search"), When: ptr("card"),
	}); err == nil {
		t.Error("a when that isn't vars.<name> was taken")
	}
	if _, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", AI: "none", HookVars: map[string]string{"a.b": "x"}}); err == nil {
		t.Error("a hook variable a template can't name was taken")
	}

	create := func(name, title string, vars map[string]string) state.Agent {
		t.Helper()
		job, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: name, Title: title, AI: "none", HookVars: vars})
		if err != nil {
			t.Fatal(err)
		}
		var j api.Job
		waitFor(t, name+" to be created", func() bool {
			j, err = d.client.Job(ctx, job.ID)
			return err == nil && j.Done()
		})
		if j.Status != api.JobSucceeded {
			t.Fatalf("creating %s = %s: %s", name, j.Status, j.Error)
		}
		a, err := d.srv.store.Agent(ctx, "hello-stack", name)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	retire := func(a state.Agent) {
		t.Helper()
		if err := d.srv.retireOne(ctx, d.srv.manager(nil), a, api.RetireStop); err != nil {
			t.Fatal(err)
		}
		d.srv.hookRuns.Wait()
	}
	runs := func(agent, event string) map[string]state.HookRun {
		t.Helper()
		list, err := d.srv.store.AgentHookRuns(ctx, "hello-stack", agent, event)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]state.HookRun{}
		for _, r := range list {
			out[r.HookName] = r
		}
		return out
	}

	// No card: board-card makes one, close reads it, comment is skipped.
	a1 := create("agent-01", "Reminders", map[string]string{"board": " on board 7"})
	if r := runs("agent-01", state.HookBeforeCreate)["board-card"]; !r.OK || r.Arguments != `{"query":"card for Reminders on board 7"}` {
		t.Errorf("agent-01's board-card = %+v", r)
	}
	retire(a1)
	after := runs("agent-01", state.HookAfterRetire)
	if r := after["close"]; len(after) != 1 || r.Arguments != `{"query":"close found: card for Reminders on board 7 ok=true"}` {
		t.Errorf("agent-01's after_retire runs = %+v", after)
	}

	// A card given: board-card is skipped with no run, close falls back to
	// the variable, and comment runs.
	a2 := create("agent-02", "Login", map[string]string{"card": "632"})
	if a2.HookVars["card"] != "632" {
		t.Errorf("agent-02's hook vars = %v", a2.HookVars)
	}
	if before := runs("agent-02", state.HookBeforeCreate); len(before) != 0 {
		t.Errorf("a skipped hook ran: %+v", before)
	}
	retire(a2)
	after = runs("agent-02", state.HookAfterRetire)
	if r := after["close"]; r.Arguments != `{"query":"close 632 ok=false"}` {
		t.Errorf("agent-02's close = %+v", r)
	}
	if r := after["comment"]; !r.OK || r.Arguments != `{"query":"comment on 632"}` {
		t.Errorf("agent-02's comment = %+v", r)
	}

	// A test says a hook its when skips would be skipped; vars stand in.
	run, err := lead.LeadTestHook(ctx, "board-card", api.HookTestRequest{Vars: map[string]string{"card": "1"}})
	if err != nil || !run.Skipped {
		t.Errorf("test with a card = %+v, %v", run, err)
	}
	run, err = lead.LeadTestHook(ctx, "close", api.HookTestRequest{Agent: "agent-02"})
	if err != nil || run.Skipped || run.Arguments != `{"query":"close 632 ok=false"}` {
		t.Errorf("test for agent-02 = %+v, %v", run, err)
	}
	list, err := lead.LeadHooks(ctx)
	if err != nil || len(list) != 3 || list[0].When != "!vars.card" {
		t.Errorf("LeadHooks() = %+v, %v", list, err)
	}
}

// fan_out hands its hook_vars to every agent it makes, checked as
// create_agent's are.
func TestFanOutHookVars(t *testing.T) {
	t.Parallel()
	_, lead := hooksDaemon(t)
	_, err := lead.ProjectFanOut(context.Background(), api.FanOutRequest{
		Title: "Reminders page", Task: "Add it", Variants: []api.FanOutVariant{{AI: "none"}, {AI: "none"}},
		HookVars: map[string]string{"bad name": "x"},
	})
	if err == nil || !strings.Contains(err.Error(), "hook_vars") {
		t.Errorf("fan_out with a bad hook variable = %v", err)
	}
}

// before_create hooks run at the same time: three that each wait for the
// other two finish, which one after another they never would. Their runs are
// kept in the hooks' order all the same.
func TestHooksBeforeCreateRunTogether(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	var mu sync.Mutex
	arrived := 0
	all := make(chan struct{})
	d.srv.hookCall = func(ctx context.Context, _ state.Connector, tool string, args json.RawMessage) (connectors.ToolResult, error) {
		mu.Lock()
		if arrived++; arrived == 3 {
			close(all)
		}
		mu.Unlock()
		select {
		case <-all:
		case <-ctx.Done():
			return connectors.ToolResult{}, ctx.Err()
		}
		b, _ := json.Marshal(map[string]string{"type": "text", "text": tool + " done"})
		return connectors.ToolResult{Content: []json.RawMessage{b}}, nil
	}
	for _, name := range []string{"one", "two", "three"} {
		if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr(name), Event: ptr(api.HookBeforeCreate), Connector: ptr("notion"),
			Tool: ptr(name), Required: ptr(true), TimeoutSeconds: ptr(5)}); err != nil {
			t.Fatal(err)
		}
	}
	if j := createForHooks(t, d, "agent-01", "Together", ""); j.Status != api.JobSucceeded {
		t.Fatalf("creating agent-01 = %s: %s", j.Status, j.Error)
	}
	runs, _ := d.srv.store.AgentHookRuns(ctx, "hello-stack", "agent-01", state.HookBeforeCreate)
	if len(runs) != 3 {
		t.Fatalf("runs = %+v", runs)
	}
	for i, name := range []string{"one", "two", "three"} {
		if runs[i].HookName != name || !runs[i].OK || runs[i].Result != name+" done" {
			t.Errorf("run %d = %+v, want %s's", i, runs[i], name)
		}
	}
}

// A required before_create hook's failure refuses the create at once,
// cutting short the hooks still running, and leaves no agent.
func TestHooksRequiredFailureCutsTheOthersShort(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	fake := &fakeTools{}
	d.srv.hookCall = fake.call
	add := func(name, tool string, required bool, timeout int) {
		t.Helper()
		if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr(name), Event: ptr(api.HookBeforeCreate), Connector: ptr("notion"),
			Tool: ptr(tool), Required: ptr(required), TimeoutSeconds: ptr(timeout)}); err != nil {
			t.Fatal(err)
		}
	}
	add("slow", "hang", false, 300)
	add("open", "open", false, 5)
	add("must", "boom", true, 5)
	start := time.Now()
	j := createForHooks(t, d, "agent-01", "Refused", "")
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "required before_create hook must failed: the server is down") {
		t.Fatalf("creating agent-01 = %s: %s", j.Status, j.Error)
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("the create took %s: the hanging hook wasn't cut short", took)
	}
	if _, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("agent-01 = %v, want it never made", err)
	}
	last, _ := d.srv.store.LastHookRuns(ctx, "hello-stack")
	if r := last[hookID(t, lead, "slow")]; r.OK || !strings.Contains(r.Error, "cut short when the required hook must failed") {
		t.Errorf("slow's run = %+v", r)
	}
	if r := last[hookID(t, lead, "must")]; r.OK || r.Error != "the server is down" {
		t.Errorf("must's run = %+v", r)
	}
	// Not shown on an agent that was never made.
	if runs, _ := d.srv.store.AgentHookRuns(ctx, "hello-stack", "agent-01", state.HookBeforeCreate); len(runs) != 3 {
		t.Errorf("kept runs = %+v", runs)
	}
}

func hookID(t *testing.T, lead *api.Client, name string) string {
	t.Helper()
	list, err := lead.LeadHooks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range list {
		if h.Name == name {
			return h.ID
		}
	}
	t.Fatalf("no hook %s in %+v", name, list)
	return ""
}

// after_retire runs are claimed before they are made: a daemon that stops
// first leaves them pending, and the next one makes those whose call hadn't
// begun — for an agent that is gone by then — and not the one that had, all
// still at most once.
func TestHooksAfterRetireResumeAfterRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	fake := &fakeTools{}
	d.srv.hookCall = fake.call
	for _, name := range []string{"close", "notify", "archive"} {
		if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr(name), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"),
			Tool: ptr(name), Arguments: ptr(`{"what": "{{title}} {{vars.card}} ({{how}}, {{reason}})"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	// What agentRetired claims before its goroutine runs anything; this
	// daemon then "stops" in the middle of notify's call.
	gone := state.Agent{Project: "hello-stack", Name: "agent-09", Title: "Gone", Branch: "agentbox/gone", AI: "none", HookVars: map[string]string{"card": "C-1"}}
	claims := d.srv.claimAfterRetire(ctx, gone, api.RetireDestroy, "done")
	if len(claims) != 3 {
		t.Fatalf("claims = %+v", claims)
	}
	if err := d.srv.store.StartHookRun(ctx, claims[1].ID); err != nil {
		t.Fatal(err)
	}
	if again := d.srv.claimAfterRetire(ctx, gone, api.RetireStop, ""); len(again) != 0 {
		t.Errorf("claimed twice: %+v", again)
	}
	if list, _ := lead.LeadHooks(ctx); list[0].Runs != 0 || list[0].LastRun != nil {
		t.Errorf("a pending run shows as made: %+v", list[0])
	}

	// The next daemon.
	d.srv.resumeHookRuns(ctx)
	d.srv.hookRuns.Wait()
	want := `{"what":"Gone C-1 (destroy, done)"}`
	if got := fake.of("close"); len(got) != 1 || got[0] != want {
		t.Errorf("close was called with %v", got)
	}
	if got := fake.of("archive"); len(got) != 1 || got[0] != want {
		t.Errorf("archive was called with %v", got)
	}
	if got := fake.of("notify"); len(got) != 0 {
		t.Errorf("notify, whose call had begun, was made again: %v", got)
	}
	runs, _ := d.srv.store.AgentHookRuns(ctx, "hello-stack", "agent-09", state.HookAfterRetire)
	if len(runs) != 3 || !runs[0].OK || runs[1].OK || !strings.Contains(runs[1].Error, "stopped during the call") || !runs[2].OK {
		t.Errorf("runs = %+v", runs)
	}
	if pending, _ := d.srv.store.PendingHookRuns(ctx); len(pending) != 0 {
		t.Errorf("still pending: %+v", pending)
	}

	// Resuming again, or retiring it again, makes nothing more.
	d.srv.resumeHookRuns(ctx)
	d.srv.agentRetired(ctx, gone, api.RetireDestroy, "again")
	d.srv.hookRuns.Wait()
	if got := fake.of("close"); len(got) != 1 {
		t.Errorf("close was called %d times", len(got))
	}
}

// {{model}} is the model the agent starts on when its create named none:
// its project's or the installation's default; after it is retired, the
// model its chat was made with.
func TestHooksModelIsTheDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	fake := &fakeTools{}
	d.srv.hookCall = fake.call

	a := state.Agent{Project: "hello-stack", Name: "agent-05", AI: "claude"}
	if got := d.srv.startingModel(ctx, a, nil); got != state.DefaultClaudeModel {
		t.Errorf("claude's starting model = %q, want %q", got, state.DefaultClaudeModel)
	}
	if err := d.srv.store.SetSetting(ctx, state.SettingDefaultClaudeModel, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if got := d.srv.startingModel(ctx, a, nil); got != "sonnet" {
		t.Errorf("with the installation's default = %q", got)
	}
	if got := d.srv.startingModel(ctx, a, ptr("haiku")); got != "haiku" {
		t.Errorf("asked for haiku = %q", got)
	}
	if got := d.srv.startingModel(ctx, state.Agent{Project: "hello-stack", AI: "codex"}, nil); got != "" {
		t.Errorf("codex, which starts on its own = %q", got)
	}

	// Made before agent_created kept the default: its chat's model.
	if _, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr("close"), Event: ptr(api.HookAfterRetire), Connector: ptr("notion"),
		Tool: ptr("close"), Arguments: ptr(`{"model": "{{model}}"}`)}); err != nil {
		t.Fatal(err)
	}
	if j := createForHooks(t, d, "agent-01", "Modelled", ""); j.Status != api.JobSucceeded {
		t.Fatalf("creating agent-01 = %s: %s", j.Status, j.Error)
	}
	if err := d.srv.store.SaveChat(ctx, "hello-stack", "agent-01", state.Chat{Options: map[string]string{"model": "sonnet"}}); err != nil {
		t.Fatal(err)
	}
	made, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.retireOne(ctx, d.srv.manager(nil), made, api.RetireStop); err != nil {
		t.Fatal(err)
	}
	d.srv.hookRuns.Wait()
	if got := fake.of("close"); len(got) != 1 || got[0] != `{"model":"sonnet"}` {
		t.Errorf("close was called with %v", got)
	}
}

// A hook whose connector isn't signed in is saved, tested and listed with a
// warning saying so, rather than refused.
func TestHooksWarnAboutDisconnectedConnector(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, lead := hooksDaemon(t)
	now := time.Now()
	if err := d.srv.store.SetConnector(ctx, state.Connector{Project: "hello-stack", Name: "linear", URL: "https://mcp.linear.invalid/mcp",
		Auth: api.ConnectorOAuth, Enabled: true, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	h, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr("ticket"), Event: ptr(api.HookBeforeCreate), Connector: ptr("linear"), Tool: ptr("create_issue")})
	if err != nil {
		t.Fatalf("a hook on a disconnected connector was refused: %v", err)
	}
	if !strings.Contains(h.Warning, "the connector linear isn't connected") {
		t.Errorf("saved with warning %q", h.Warning)
	}
	if ok, err := lead.LeadAddHook(ctx, api.HookRequest{Name: ptr("search"), Event: ptr(api.HookBeforeCreate), Connector: ptr("notion"), Tool: ptr("notion-search")}); err != nil || ok.Warning != "" {
		t.Errorf("a signed-in connector's hook = %+v, %v", ok, err)
	}
	changed, err := lead.LeadUpdateHook(ctx, "ticket", api.HookRequest{TimeoutSeconds: ptr(10)})
	if err != nil || changed.Warning == "" {
		t.Errorf("changed = %+v, %v", changed, err)
	}
	run, err := lead.LeadTestHook(ctx, "ticket", api.HookTestRequest{})
	if err != nil || !run.DryRun || run.Warning == "" {
		t.Errorf("test = %+v, %v", run, err)
	}
	list, err := d.client.Hooks(ctx, "hello-stack")
	if err != nil || len(list) != 2 || list[0].Warning == "" || list[1].Warning != "" {
		t.Errorf("listed = %+v, %v", list, err)
	}
	// Signed in afterwards, the warning goes without touching the hook.
	c, _ := d.srv.store.Connector(ctx, "hello-stack", "", "linear")
	c.AccessToken = []byte("sealed")
	if err := d.srv.store.UpdateConnector(ctx, c); err != nil {
		t.Fatal(err)
	}
	if list, _ := d.client.Hooks(ctx, "hello-stack"); list[0].Warning != "" {
		t.Errorf("after signing in: %q", list[0].Warning)
	}
}
