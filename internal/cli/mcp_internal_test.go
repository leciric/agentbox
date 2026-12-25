package cli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/mcp"
)

// create_agent's "ai" decides which AI tool an agent runs. Left out, it stays
// empty for the daemon to give the agent the lead's own tool; OpenCode is offered only where an agent
// could really run it, so asking for it otherwise is refused here, with the
// two things that have to be set up rather than a login error from the daemon.
func TestLeadAI(t *testing.T) {
	for _, c := range []struct {
		ai        string
		ready     bool
		want      string
		wantErrIs string
	}{
		{ai: "", want: ""},
		{ai: "  ", want: ""},
		{ai: "claude", want: "claude"},
		{ai: "Claude ", want: "claude"},
		{ai: "opencode", ready: true, want: "opencode"},
		{ai: "OpenCode", ready: true, want: "opencode"},
		{ai: "opencode", ready: false, wantErrIs: "agentbox image build --opencode"},
		{ai: "cursor", ready: true, want: "cursor"},
		{ai: "Cursor", ready: true, want: "cursor"},
		{ai: "cursor", ready: false, wantErrIs: "agentbox auth cursor"},
		// Codex, as `agentbox create --ai codex` takes it: offered once agents
		// have a Codex login, and refused with the fix when they haven't.
		{ai: "codex", ready: true, want: "codex"},
		{ai: "Codex", ready: true, want: "codex"},
		{ai: "codex", ready: false, wantErrIs: "agentbox auth codex"},
		{ai: "gpt", wantErrIs: `ai is "gpt"`},
	} {
		got, err := leadAI(c.ai, readyTools{openCode: c.ready, cursor: c.ready, codex: c.ready})
		switch {
		case c.wantErrIs != "":
			if err == nil || !strings.Contains(err.Error(), c.wantErrIs) {
				t.Errorf("leadAI(%q, %v) error = %v, want it to mention %q", c.ai, c.ready, err, c.wantErrIs)
			}
		case err != nil || got != c.want:
			t.Errorf("leadAI(%q, %v) = %q, %v, want %q", c.ai, c.ready, got, err, c.want)
		}
	}
	// The refusal says both halves: an image without OpenCode and a missing
	// login are fixed differently, and the lead can do neither itself.
	_, err := leadAI("opencode", readyTools{})
	if err == nil || !strings.Contains(err.Error(), "agentbox auth opencode") {
		t.Errorf("the refusal doesn't mention the login: %v", err)
	}
}

// describeChoices confirms what was chosen back to the lead. The AI tool is
// named only when it isn't the one agents are made on by default.
func TestDescribeChoicesNamesTheTool(t *testing.T) {
	model := "anthropic/claude-sonnet-5"
	if got := describeChoices("opencode", &model, nil, true, "", ""); !strings.Contains(got, "on opencode") || !strings.Contains(got, model) {
		t.Errorf("describeChoices for an OpenCode agent = %q", got)
	}
	if got := describeChoices("claude", nil, nil, true, "", ""); got != "" {
		t.Errorf("describeChoices with nothing chosen = %q, want nothing said", got)
	}
	if got := describeChoices("claude", nil, nil, true, "off", ""); !strings.Contains(got, "notify off") {
		t.Errorf("describeChoices with notify off = %q, want it mentioned", got)
	}
	if got := describeChoices("claude", nil, nil, true, "", "work"); !strings.Contains(got, "work account") {
		t.Errorf("describeChoices with an account chosen = %q, want it mentioned", got)
	}
}

// The project chat's memory tools. These four are what makes memory the
// chat's to curate: it searches, writes down, keeps the current note, and
// reads where the project stands.
func TestProjectMemoryTools(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	calls := make(chan string, 16)
	serveFakeLeadAPI(t, socket, calls)
	tools := projectTools(context.Background(), api.NewClient(socket))

	byName := map[string]mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	for _, want := range []string{"search_memory", "remember", "memory_feedback", "project_state"} {
		tool, ok := byName[want]
		if !ok {
			t.Fatalf("the project chat has no %s tool", want)
		}
		if tool.Description == "" {
			t.Errorf("%s has no description: it is all a model reads", want)
		}
	}
	// There is no task list, to write or to read.
	for _, gone := range []string{"add_task", "link_tasks", "set_task_status"} {
		if _, ok := byName[gone]; ok {
			t.Errorf("the project chat has %s: there are no tasks", gone)
		}
	}
	if strings.Contains(byName["project_state"].Description, "task list") {
		t.Error("project_state still offers the user's task list")
	}
	// remember is not a note, and says so: the two are easy to confuse,
	// and the wrong one puts a paragraph in every agent's brief.
	if !strings.Contains(byName["remember"].Description, "a note, which is in every brief") {
		t.Error("remember doesn't tell the model how it differs from a note")
	}

	if _, err := byName["remember"].Run(json.RawMessage(`{"title":"The API listens on port 7777"}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-calls; got != "POST /v1/project/memory/memories" {
		t.Errorf("remember called %s", got)
	}
	// A memory with no title is refused before the round trip.
	if _, err := byName["remember"].Run(json.RawMessage(`{"title":"  "}`)); err == nil {
		t.Error("a memory with no title was accepted")
	}

	// project_state with a field keeps the working memory.
	out, err := byName["project_state"].Run(json.RawMessage(`{"current_task":"Move the API off 7777"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Move the API off 7777") {
		t.Errorf("project_state answered %q, want the note it wrote back", out)
	}
	if got := <-calls; got != "PATCH /v1/project/memory/working" {
		t.Errorf("project_state called %s", got)
	}
}

// describeSearch is what a model reads when it searches. A search that found
// nothing has to say so in a way that suggests what to do about it.
func TestDescribeSearch(t *testing.T) {
	empty := describeSearch("port 7777", api.MemorySearchResults{})
	if !strings.Contains(empty, "Nothing remembered") || !strings.Contains(empty, "remember it") {
		t.Errorf("an empty search = %q", empty)
	}
	got := describeSearch("port", api.MemorySearchResults{
		Memories: []api.Memory{{ID: "mem_1", Title: "The API listens on port 7777", Kind: "project", Importance: 5,
			Content: "internal/daemon/server.go\nbinds :7777."}},
		Reports: []api.AgentReport{{Agent: "agent-02", Status: "partial", Summary: "Nothing moved yet."}},
	})
	// The id is there, because following something up needs it, and the
	// content is one line, because a list of results shouldn't become a wall.
	if !strings.Contains(got, "mem_1") || !strings.Contains(got, "internal/daemon/server.go binds :7777.") {
		t.Errorf("describeSearch = %q", got)
	}
	if !strings.Contains(got, "agent-02 (partial)") {
		t.Errorf("describeSearch left out the report: %q", got)
	}
}

// The project chat's notes tools. Editing and removing are it carrying out an
// instruction from the conversation (D82), so what they change is named in the
// call and in the answer, and nothing they do to the user's own text is quiet.
func TestProjectNotesTools(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	calls := make(chan string, 16)
	serveFakeLeadAPI(t, socket, calls)

	byName := map[string]mcp.Tool{}
	for _, tool := range projectTools(context.Background(), api.NewClient(socket)) {
		byName[tool.Name] = tool
	}
	notes, ok := byName["notes"]
	if !ok {
		t.Fatal("the project chat has no notes tool")
	}
	// The schema is all a model reads: edit and remove are for carrying out
	// an instruction, and it says what a quote that can't name one entry does;
	// and it names the other store, and the cost that decides between them: a
	// note is in every brief, a memory is only searched.
	schema, _ := json.Marshal(notes.Schema)
	for _, want := range []string{"when the user asks you to", "matches no entry or several changes nothing", "remember", "search_memory", "every agent's brief"} {
		if !strings.Contains(notes.Description+string(schema), want) {
			t.Errorf("notes doesn't say %q:\n%s\n%s", want, notes.Description, schema)
		}
	}
	for _, action := range []string{"read", "append", "edit", "remove", "promote", "dismiss"} {
		if !strings.Contains(string(schema), `"`+action+`"`) {
			t.Errorf("notes has no %s action: %s", action, schema)
		}
	}
	// An action is required: a call without one does nothing.
	if _, err := notes.Run(json.RawMessage(`{"text":"x"}`)); err == nil || !strings.Contains(err.Error(), "read, append, edit") {
		t.Errorf("notes without an action answered %v", err)
	}

	out, err := notes.Run(json.RawMessage(`{"action":"edit","match":"Java 21","text":"the build needs Java 25"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := <-calls; got != "POST /v1/project/notes/edit" {
		t.Errorf("notes edit called %s", got)
	}
	for _, want := range []string{"was: - 2026-09-18: Java 21", "now: the build needs Java 25", "the user's own text"} {
		if !strings.Contains(out, want) {
			t.Errorf("notes edit answered %q, want it to say %q", out, want)
		}
	}

	if out, err = notes.Run(json.RawMessage(`{"action":"remove","match":"Java 21"}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-calls; got != "POST /v1/project/notes/remove" {
		t.Errorf("notes remove called %s", got)
	}
	if !strings.Contains(out, "was: - 2026-09-18: Java 21") || strings.Contains(out, "now:") {
		t.Errorf("notes remove answered %q, want what went and nothing in its place", out)
	}

	// A change nothing names is refused before the round trip: there is no
	// quote to match, so there is nothing to act on.
	for _, args := range []string{`{"action":"edit","match":"  ","text":"x"}`, `{"action":"edit","match":"x","text":"  "}`} {
		if _, err := notes.Run(json.RawMessage(args)); err == nil {
			t.Errorf("notes took %s", args)
		}
	}
	if _, err := notes.Run(json.RawMessage(`{"action":"remove","match":"  "}`)); err == nil {
		t.Error("notes remove took a quote of nothing")
	}
}

// serveFakeLeadAPI answers a lead socket's routes, so the tools can be
// exercised without a daemon.
func serveFakeLeadAPI(t *testing.T, socket string, calls chan<- string) {
	t.Helper()
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Only the memory and notes routes are recorded: projectTools reads
		// the project's settings as it starts, and that isn't under test.
		if strings.HasPrefix(r.URL.Path, "/v1/project/memory") || strings.HasPrefix(r.URL.Path, "/v1/project/notes") {
			calls <- r.Method + " " + r.URL.Path
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/project/memory/memories":
			_ = json.NewEncoder(w).Encode(api.Memory{ID: "mem_test"})
		case "/v1/project/notes/edit", "/v1/project/notes/remove":
			var req api.EditNoteRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			// The entry is the user's own, so the tools have something to
			// warn about: a change to their text is theirs to be told about.
			_ = json.NewEncoder(w).Encode(api.NoteChange{
				Notes:   api.Notes{Text: "the notes as they now are\n"},
				Was:     "- 2026-09-18: " + req.Match,
				Now:     req.Text,
				Section: "## House rules",
			})
		case "/v1/project/memory/working":
			var patch api.WorkingMemoryPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			out := api.WorkingMemory{}
			if patch.CurrentTask != nil {
				out.CurrentTask = *patch.CurrentTask
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			_, _ = w.Write([]byte("{}"))
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// TestAgentDiffIsClippedForTheChat (D87): a diff too long to read whole comes
// back as what it touches and its start, cut at a line, with how to read the
// rest — never the whole thing, which would stay in the chat's context.
func TestAgentDiffIsClippedForTheChat(t *testing.T) {
	big := strings.Repeat("+a line of an enormous change\n", 5000)
	out := clipDiff("agent-21", big, " server.mjs | 5000 ++++\n 1 file changed")
	if len(out) > maxChatDiff {
		t.Errorf("the clipped diff is %d bytes, over %d", len(out), maxChatDiff)
	}
	for _, want := range []string{"agent-21's change is 146 KiB", "server.mjs | 5000", `read_agent("agent-21", show diff, path)`} {
		if !strings.Contains(out, want) {
			t.Errorf("the clipped diff is missing %q", want)
		}
	}
	if !strings.Contains(out, "+a line of an enormous change\n\n[cut here") {
		t.Error("the diff wasn't cut at a line")
	}
}

// TestReadAgentLeavesSubagentsOut (D86, D87): a subagent is one line and its
// words aren't the agent's; a long entry is clipped.
func TestReadAgentLeavesSubagentsOut(t *testing.T) {
	thread := api.ChatThread{Items: []api.ChatItem{
		{ID: "u", Kind: "user", Text: strings.Repeat("do the thing ", 500)},
		{ID: "s", Kind: "subagent", Subagent: &api.ChatSubagent{Name: "Explore", Task: "find the parser", State: "completed"}},
		{ID: "st", Kind: "tool", Parent: "s", Tool: &api.ChatTool{Title: "grep parser", Status: "completed"}},
		{ID: "sa", Kind: "assistant", Parent: "s", Text: "the subagent's report"},
		{ID: "a", Kind: "assistant", Text: "Done: it is in parse.go."},
	}}
	out := describeThread("agent-01", thread, 20)
	if strings.Contains(out, "grep parser") || strings.Contains(out, "the subagent's report") {
		t.Errorf("a subagent's work reached the chat as the agent's:\n%s", out)
	}
	if !strings.Contains(out, "[it started a subagent] Explore: find the parser (completed)") || !strings.Contains(out, "[it said] Done: it is in parse.go.") {
		t.Errorf("read_agent = %s", out)
	}
	if !strings.Contains(out, " […]") || len(out) > 3000 {
		t.Errorf("a %d-character task wasn't clipped: %d characters out", 6500, len(out))
	}
}

// TestDescribeAccounts (D88): list_resources accounts never says a token, is silent
// about spreading agents when there is only one to spread across, and is
// honest about a window that reset since its reading.
func TestDescribeAccounts(t *testing.T) {
	if out := describeAccounts(nil); !strings.Contains(out, "only one Claude Code account") || !strings.Contains(out, "claude_account can be left out") {
		t.Errorf("describeAccounts(nil) = %q, want the single-account message", out)
	}
	if out := describeAccounts([]api.LeadAccount{{Name: "default", Default: true}}); !strings.Contains(out, "only one Claude Code account") {
		t.Errorf("describeAccounts(one) = %q, want the single-account message", out)
	}

	now := time.Now()
	accounts := []api.LeadAccount{
		{Name: "default", Default: true, Project: true, Agents: 2},
		{Name: "work", Agents: 1, Limit: &api.ClaudeLimit{
			Account: "work", Status: "allowed_warning", At: now,
			Windows: []api.ClaudeLimitWindow{
				{Name: "five_hour", Label: "5-hour", Utilization: 0.87, ResetsAt: now.Add(2 * time.Hour)},
				{Name: "seven_day", Label: "Weekly", Utilization: 0.3, ResetsAt: now.Add(-time.Hour)},
			},
		}},
		{Name: "spare"},
	}
	out := describeAccounts(accounts)
	for _, want := range []string{
		"default", "machine default", "this project's account", "2 running agent(s)",
		"work", "1 running agent(s)", "87% used", "allowed warning",
		"Weekly reset since the reading",
		"spare", "no usage reading yet",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("describeAccounts(...) is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sk-ant") || strings.Contains(out, "token") {
		t.Errorf("describeAccounts(...) said something about a token:\n%s", out)
	}
}

// run_in_agent tells the lead how a command ended and shows what it printed,
// saying so when that is only the end of it (D89).
func TestDescribeRun(t *testing.T) {
	for _, tc := range []struct {
		res  api.LeadRunResult
		want []string
	}{
		{api.LeadRunResult{Output: "ok\n", Bytes: 3}, []string{"Exit code 0.", "\n\nok"}},
		{api.LeadRunResult{ExitCode: 2}, []string{"Exit code 2.", "It printed nothing."}},
		{api.LeadRunResult{TimedOut: true, ExitCode: 124, Output: "tail\n", Bytes: 3 << 20}, []string{"ran out of time", "It printed 3.0 MiB; this is the end of it:", "tail"}},
	} {
		got := describeRun(tc.res)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("describeRun(%+v) = %q, want it to contain %q", tc.res, got, want)
			}
		}
	}
}

// TestCreateAgentNamesTheAgentDefaults: create_agent says what an agent left
// without a model or a window gets — the Agents section of Settings, never the
// Lead's, which is the model the lead reading it runs on and easy to assume.
func TestCreateAgentNamesTheAgentDefaults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings api.Settings
		project  api.Project
		want     []string
	}{
		{"nothing chosen", api.Settings{DefaultLeadModel: "claude-lead-only"}, api.Project{},
			[]string{"Leave this out for opus", "Leave this out for 500k", "any window from 100k up to 500k", "a longer one is refused"}},
		{"chosen in Settings", api.Settings{DefaultClaudeModel: "sonnet", DefaultAgentContextWindow: "1000000", DefaultLeadModel: "claude-lead-only"}, api.Project{},
			[]string{"Leave this out for sonnet", "Leave this out for 1m", "Any window from 100k up to the model's whole window"}},
		{"chosen for the project", api.Settings{DefaultClaudeModel: "sonnet"}, api.Project{AgentModel: "claude-fable-5-2"},
			[]string{"Leave this out for claude-fable-5-2, this project's choice"}},
		{"enforced", api.Settings{DefaultClaudeModel: "opus", DefaultAgentContextWindow: "1000000", EnforceAgentDefaults: true}, api.Project{},
			[]string{"enforces opus for every agent you create, so leave this out", "enforces 1m for every agent you create"}},
		{"a ceiling", api.Settings{DefaultClaudeModel: "opus"}, api.Project{},
			[]string{"also the most you may use", "haiku for a mechanical job", "a model above it is refused", "a longer one is refused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "lead.sock")
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/v1/project/settings", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(tc.settings) })
			mux.HandleFunc("/v1/project", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(tc.project) })
			srv := &http.Server{Handler: mux}
			go func() { _ = srv.Serve(ln) }()
			t.Cleanup(func() { _ = srv.Close() })

			var params string
			for _, tool := range projectTools(context.Background(), api.NewClient(socket)) {
				if tool.Name == "create_agent" {
					raw, _ := json.Marshal(tool.Schema)
					params = string(raw)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(params, want) {
					t.Errorf("create_agent doesn't say %q:\n%s", want, params)
				}
			}
			if strings.Contains(params, "claude-lead-only") {
				t.Error("create_agent names the lead's default model as the agents'")
			}
		})
	}
}

// list_resources connectors describes the project's connectors to its chat, and
// create_agent passes the ones an agent is limited to — none being a limit
// too, and leaving it out none at all.
func TestLeadConnectorTools(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	created := make(chan api.CreateAgentRequest, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/project/settings", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(api.Settings{}) })
	mux.HandleFunc("/v1/project", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(api.Project{}) })
	mux.HandleFunc("GET /v1/project/connectors", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.Connector{
			{Name: "notion", URL: "https://mcp.notion.com/mcp", Enabled: true, Status: api.ConnectorConnected, Agents: []string{"pawly/agent-01"}},
			{Name: "linear", URL: "https://mcp.linear.app/mcp", Enabled: true, Status: api.ConnectorError, Error: "connect it again", Agents: []string{}},
			{Name: "sentry", URL: "https://mcp.sentry.dev/mcp", Status: api.ConnectorConnected, Agents: []string{}},
		})
	})
	mux.HandleFunc("POST /v1/project/agents", func(w http.ResponseWriter, r *http.Request) {
		var req api.CreateAgentRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		created <- req
		_ = json.NewEncoder(w).Encode(api.Job{ID: "job-1"})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	byName := map[string]mcp.Tool{}
	for _, tool := range projectTools(context.Background(), api.NewClient(socket)) {
		byName[tool.Name] = tool
	}
	out, err := byName["list_resources"].Run(json.RawMessage(`{"kind":"connectors"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- notion — https://mcp.notion.com/mcp, connected; given to pawly/agent-01",
		"- linear — https://mcp.linear.app/mcp, error (connect it again); given to no agent",
		"- sentry — https://mcp.sentry.dev/mcp, turned off",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list_resources connectors doesn't say %q:\n%s", want, out)
		}
	}
	if schema, _ := json.Marshal(byName["create_agent"].Schema); !strings.Contains(string(schema), `"connectors"`) {
		t.Errorf("create_agent takes no connectors: %s", schema)
	}

	for _, tc := range []struct {
		args, says string
		want       *[]string
	}{
		{`"connectors":["notion"]`, "with the connectors notion", &[]string{"notion"}},
		{`"connectors":[]`, "with no connectors", &[]string{}},
		{`"branch":"x"`, "", nil},
	} {
		out, err := byName["create_agent"].Run(json.RawMessage(`{"title":"Spec","task":"read it",` + tc.args + `}`))
		if err != nil {
			t.Fatal(err)
		}
		got := <-created
		switch {
		case tc.want == nil && got.Connectors != nil, tc.want != nil && (got.Connectors == nil || strings.Join(*got.Connectors, ",") != strings.Join(*tc.want, ",")):
			t.Errorf("create_agent(%s) sent connectors %v", tc.args, got.Connectors)
		}
		if tc.says != "" && !strings.Contains(out, tc.says) || tc.says == "" && strings.Contains(out, "connectors") {
			t.Errorf("create_agent(%s) = %q", tc.args, out)
		}
	}
}

func TestDescribeConnectorsWithNone(t *testing.T) {
	if out := describeConnectors(nil); !strings.Contains(out, "no connectors") || !strings.Contains(out, "request_connector") {
		t.Errorf("describeConnectors(nil) = %q", out)
	}
}

// create_agent with no ai leaves the tool to the daemon, which gives the
// agent the lead's own; the reply names the tool it got, and says why when
// that is Claude Code instead of the lead's. The description says so too.
func TestCreateAgentFollowsTheLeadsTool(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan api.CreateAgentRequest, 4)
	reply := make(chan api.Job, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/agents") {
			var req api.CreateAgentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			sent <- req
			_ = json.NewEncoder(w).Encode(<-reply)
			return
		}
		_, _ = w.Write([]byte("{}"))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	var create mcp.Tool
	for _, tool := range projectTools(context.Background(), api.NewClient(socket)) {
		if tool.Name == "create_agent" {
			create = tool
		}
	}
	if !strings.Contains(create.Description, "Without ai it runs the tool you run") {
		t.Errorf("create_agent doesn't say an agent runs the lead's tool:\n%s", create.Description)
	}

	reply <- api.Job{ID: "job_1", AI: "cursor"}
	out, err := create.Run(json.RawMessage(`{"title":"Reminders page","task":"add it"}`))
	if err != nil {
		t.Fatal(err)
	}
	if req := <-sent; req.AI != "" {
		t.Errorf("create_agent sent ai %q, want it left to the daemon", req.AI)
	}
	if !strings.Contains(out, "on cursor") {
		t.Errorf("reply = %q, want it to name Cursor", out)
	}

	reply <- api.Job{ID: "job_2", AI: "claude", Notice: "This agent runs Claude Code, not Cursor like you: agents aren't signed in to Cursor."}
	if out, err = create.Run(json.RawMessage(`{"title":"Reminders page","task":"add it"}`)); err != nil {
		t.Fatal(err)
	}
	<-sent
	if !strings.Contains(out, "Job job_2.\nThis agent runs Claude Code, not Cursor like you") {
		t.Errorf("reply = %q, want the fallback said", out)
	}
}

// create_agent and fan_out take a placement, pass it to the daemon, and say in
// their schema what the project's default is and which places it may use.
func TestLeadPlacementParam(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	agents := make(chan api.CreateAgentRequest, 2)
	groups := make(chan api.FanOutRequest, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/project/pools", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.Pool{{Name: "aks", Hub: "https://hub", Projects: []string{"pawly", "web"}}, {Name: "gke", Hub: "https://hub"}})
	})
	mux.HandleFunc("GET /v1/project", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Project{Name: "pawly", AccountProfileName: "Work", Placement: "pool:aks", Places: api.ProjectPlaces{AllComputers: true, Allowed: []string{"pool:aks"}, Default: "pool:aks"}})
	})
	mux.HandleFunc("POST /v1/project/agents", func(w http.ResponseWriter, r *http.Request) {
		var req api.CreateAgentRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		agents <- req
		_ = json.NewEncoder(w).Encode(api.Job{ID: "job-1"})
	})
	mux.HandleFunc("POST /v1/project/groups", func(w http.ResponseWriter, r *http.Request) {
		var req api.FanOutRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		groups <- req
		_ = json.NewEncoder(w).Encode(api.FanOutResult{})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	byName := map[string]mcp.Tool{}
	for _, tool := range projectTools(context.Background(), api.NewClient(socket)) {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"create_agent", "fan_out"} {
		raw, _ := json.Marshal(byName[name].Schema)
		for _, want := range []string{`"placement"`, "the project's default place (pool:aks)", "It may use local, pool:aks; not pool:gke, which its profile Work doesn't allow"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s's schema doesn't say %q", name, want)
			}
		}
	}
	if _, err := byName["create_agent"].Run(json.RawMessage(`{"title":"T","task":"x","placement":"pool:aks"}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-agents; got.Placement != "pool:aks" {
		t.Errorf("create_agent sent placement %q", got.Placement)
	}
	if _, err := byName["fan_out"].Run(json.RawMessage(`{"title":"T","task":"x","placement":"local","variants":[{},{}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := <-groups; got.Placement != "local" {
		t.Errorf("fan_out sent placement %q", got.Placement)
	}
}

// A memory written beside a person's rather than over it says so, so the
// writer doesn't believe it replaced anything.
func TestDescribeRememberedSaysWhenASupersedeWasHeld(t *testing.T) {
	got := describeRemembered(api.Memory{ID: "mem_new", HeldSupersede: "mem_old"}, "mem_old")
	if !strings.Contains(got, "beside mem_old rather than replacing it") || strings.Contains(got, "no longer comes back") {
		t.Errorf("describeRemembered = %q", got)
	}
}

// An empty diff of a pool agent's is its pushed branch's: the chat isn't told
// it changed nothing, which commits it didn't push would make untrue.
func TestAgentDiffOfAPoolAgentSaysWhatItCannotSee(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	pool := false
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.LeadAgentDiff{Pool: pool})
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	c := api.NewClient(socket)

	out, err := agentDiff(context.Background(), c, "agent-01", false, "")
	if err != nil || out != "agent-01 has changed nothing." {
		t.Fatalf("a local agent's empty diff = %q, %v", out, err)
	}
	pool = true
	out, err = agentDiff(context.Background(), c, "agent-58", false, "server.mjs")
	if err != nil || strings.Contains(out, "changed nothing") || !strings.Contains(out, "agent-58 has pushed no change in server.mjs") {
		t.Fatalf("a pool agent's empty diff = %q, %v", out, err)
	}
}
