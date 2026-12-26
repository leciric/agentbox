package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// heldRuns is a daemon whose project's lead does one scheduled run at a time
// that may end without a word, for as long as the test likes.
type heldRuns struct {
	d       testDaemon
	lead    *api.Client
	tool    *scheduleTool
	sc      api.Schedule
	release chan func() // what the lead does last
	ref     string
}

func newHeldRuns(t *testing.T) *heldRuns {
	t.Helper()
	d, lead := oneProject(t)
	h := &heldRuns{d: d, lead: lead, tool: &scheduleTool{}, release: make(chan func()), ref: "web/" + state.LeadName}
	h.tool.do = func(string) (string, *acp.Error) {
		if last := <-h.release; last != nil {
			last()
		}
		return "Nothing to report.", nil
	}
	d.srv.chat.Launch = h.tool.launch
	on := true
	sc, err := d.client.AddSchedule(context.Background(), "web", api.ScheduleRequest{Task: str("Watch CI."), Every: str("1h"), QuietIfNothing: &on})
	if err != nil {
		t.Fatal(err)
	}
	h.sc = sc
	return h
}

// during does something while the lead is in a run, has the lead say that
// there was nothing to report, and answers how the run went.
func (h *heldRuns) during(t *testing.T, do func()) api.ScheduleRun {
	t.Helper()
	if _, err := h.d.srv.runScheduleNow(context.Background(), h.schedule(t)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run to begin", func() bool { return h.d.srv.chat.RunHeld(h.ref) })
	do()
	h.release <- func() { _ = h.lead.LeadNothingToReport(context.Background()) }
	return waitRun(t, h.d.client, h.sc.ID)
}

func (h *heldRuns) schedule(t *testing.T) state.Schedule {
	t.Helper()
	sc, err := h.d.srv.store.Schedule(context.Background(), "web", h.sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

var pathValue = regexp.MustCompile(`\{[^}]+\}`)

// Every route a lead has shows the scheduled run it is used in, unless it only
// reads or is on quietRoutes: a route added tomorrow does without anybody
// thinking of it. The test makes each request in a run of its own, so it holds
// however the routes come to do it.
func TestEveryLeadRouteShowsItsRun(t *testing.T) {
	t.Parallel()
	h := newHeldRuns(t)
	mux, patterns := h.d.srv.leadMux("web", state.MigratedSession)
	if len(patterns) < 80 {
		t.Fatalf("leadMux() has %d routes: is it still every route of the lead's?", len(patterns))
	}
	seen := map[string]bool{}
	for _, pattern := range patterns {
		seen[pattern] = true
		method, path, ok := strings.Cut(pattern, " ")
		methods := []string{method}
		if !ok {
			path, methods = pattern, []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
		}
		for _, m := range methods {
			_, listed := quietRoutes[pattern]
			reads := m == http.MethodGet || m == http.MethodHead
			if reads && listed {
				t.Errorf("quietRoutes lists %s, which only reads: drop it", pattern)
			}
			if reads {
				continue
			}
			shown := false
			ran := h.during(t, func() {
				if strings.HasSuffix(pattern, "/nothing-to-report") {
					return // what during ends every run with
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				// A call of a tool, for a connector's route; no other takes it.
				body := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x"}}`)
				r := httptest.NewRequestWithContext(ctx, m, pathValue.ReplaceAllString(path, "x"), body)
				if _, took := mux.Handler(r); took != pattern {
					t.Errorf("%s %s went to %q", m, r.URL.Path, took)
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					mux.ServeHTTP(httptest.NewRecorder(), r)
				}()
				// Some wait for the user's answer: by then the run shows.
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
					if shown = !h.d.srv.chat.RunHeld(h.ref); shown {
						break
					}
					select {
					case <-done:
						shown = !h.d.srv.chat.RunHeld(h.ref)
						deadline = time.Time{}
					default:
					}
				}
				cancel()
				<-done
			})
			switch {
			case listed && (shown || ran.Outcome != state.ScheduleRunNothing):
				t.Errorf("%s is on quietRoutes, and shows the run (%s)", pattern, ran.Outcome)
			case !listed && (!shown || ran.Outcome != state.ScheduleRunSent):
				t.Errorf("%s %s may change something, and leaves a run that says it had nothing to report out of the chat (%s): register it in registerLead, which shows the run, or say in quietRoutes (quietruns.go) why it needn't", m, pattern, ran.Outcome)
			}
		}
	}
	for pattern, why := range quietRoutes {
		if !seen[pattern] {
			t.Errorf("quietRoutes lists %s, which registerLead doesn't register: drop it", pattern)
		}
		if why == "" {
			t.Errorf("quietRoutes doesn't say why %s is on it", pattern)
		}
	}
}

// A connector's tool shows the run unless the connector says that it only
// reads; what else MCP says to one doesn't.
func TestAConnectorsToolShowsItsRun(t *testing.T) {
	t.Parallel()
	h := newHeldRuns(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     json.RawMessage
			Method string
		}
		if json.NewDecoder(r.Body).Decode(&m) != nil || len(m.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"content": []any{}}
		switch m.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "x", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "find", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "create", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": false}},
				map[string]any{"name": "guess", "inputSchema": map[string]any{"type": "object"}},
			}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}))
	t.Cleanup(upstream.Close)
	h.d.srv.connectors.Upstream = upstream.Client()
	if _, err := h.d.client.SetConnector(context.Background(), "web", "tracker", api.SetConnectorRequest{URL: upstream.URL, Auth: api.ConnectorNone}); err != nil {
		t.Fatal(err)
	}
	mux, _ := h.d.srv.leadMux("web", state.MigratedSession)
	call := func(tool string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, tool)
	}
	for _, tc := range []struct {
		name, connector, body string
		shows                 bool
	}{
		{"its tools listed", "tracker", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, false},
		{"a notification", "tracker", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, false},
		{"a tool that only reads", "tracker", call("find"), false},
		{"one that says it changes something", "tracker", call("create"), true},
		{"one that says nothing", "tracker", call("guess"), true},
		{"one it doesn't have", "tracker", call("later"), true},
		{"a batch with one that changes something", "tracker", "[" + call("find") + "," + call("create") + "]", true},
		{"a method nobody knows", "tracker", `{"jsonrpc":"2.0","id":1,"method":"tools/run"}`, true},
		{"what isn't JSON-RPC", "tracker", `hello`, true},
		{"a connector that isn't there", "gone", call("find"), true},
	} {
		code := 0
		ran := h.during(t, func() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/self/connectors/"+tc.connector+"/mcp", strings.NewReader(tc.body)))
			code = rec.Code
		})
		if shows := ran.Outcome == state.ScheduleRunSent; shows != tc.shows {
			t.Errorf("%s: the run went %q, want it shown: %v", tc.name, ran.Outcome, tc.shows)
		}
		if tc.name == "a tool that only reads" && code != http.StatusOK {
			t.Errorf("%s: the relay answered %d", tc.name, code)
		}
	}
}

// The agentbox command in a lead's shell reaches the user's own socket, and
// says which lead it is.
func TestTheLeadsShellShowsItsRun(t *testing.T) {
	t.Setenv(api.LeadEnv, "") // set below, for this process is every client here
	h := newHeldRuns(t)
	ctx := context.Background()
	shell := func(method, path, lead string) func() {
		return func() {
			r, err := http.NewRequestWithContext(ctx, method, "http://agentbox"+path, strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set(api.LeadHeader, lead)
			resp, err := h.d.client.HTTPClient().Do(r)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
		}
	}
	for _, tc := range []struct {
		name  string
		do    func()
		shows bool
	}{
		{"a list", shell("GET", "/v1/projects/web/schedules", h.ref), false},
		{"a memory saved", shell("POST", "/v1/projects/web/memory/memories", h.ref), false},
		{"a memory searched", shell("POST", "/v1/projects/web/memory/search", h.ref), false},
		{"another lead's", shell("POST", "/v1/projects/web/todos", "web/lead.other"), false},
		{"the user's own", shell("POST", "/v1/projects/web/todos", ""), false},
		{"a todo added", shell("POST", "/v1/projects/web/todos", h.ref), true},
		{"an agent made", shell("POST", "/v1/agents", h.ref), true},
		{"by the client, from its environment", func() {
			t.Setenv(api.LeadEnv, h.ref)
			_, _ = h.d.client.AddSchedule(ctx, "web", api.ScheduleRequest{})
			t.Setenv(api.LeadEnv, "")
		}, true},
	} {
		ran := h.during(t, tc.do)
		if shows := ran.Outcome == state.ScheduleRunSent; shows != tc.shows {
			t.Errorf("%s: the run went %q, want it shown: %v", tc.name, ran.Outcome, tc.shows)
		}
	}

	// What a quiet run left behind in its shell does something after all.
	ran := h.during(t, func() {})
	if ran.Outcome != state.ScheduleRunNothing || ran.ChatItem != "" {
		t.Fatalf("the run went %+v", ran)
	}
	before := len(scheduleChips(t, h.d, "web"))
	shell("POST", "/v1/agents", h.ref)()
	waitFor(t, "the run to show", func() bool {
		runs, err := h.d.client.ScheduleRuns(ctx, "web", h.sc.ID)
		return err == nil && runs[0].ID == ran.ID && runs[0].Outcome == state.ScheduleRunSent && runs[0].ChatItem != ""
	})
	if chips := scheduleChips(t, h.d, "web"); len(chips) != before+1 {
		t.Errorf("%d chips, want %d", len(chips), before+1)
	}
}

// Starting a todo starts an agent: the run that does it is in the chat.
func TestAStartedTodoShowsItsRun(t *testing.T) {
	t.Parallel()
	h := newHeldRuns(t)
	ctx := context.Background()
	todo, err := h.d.client.AddTodo(ctx, "web", "Fix the flaky test")
	if err != nil {
		t.Fatal(err)
	}
	mux, _ := h.d.srv.leadMux("web", state.MigratedSession)
	ran := h.during(t, func() {
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/project/todos/"+todo.ID+"/start", strings.NewReader(`{}`)))
	})
	if ran.Outcome != state.ScheduleRunSent || ran.ChatItem == "" {
		t.Errorf("the run went %+v, want it in the chat", ran)
	}
}
