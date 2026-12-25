package cli

// Tests for the MCP tools' pure text-rendering helpers: what a model reads
// back from search_memory, project_state, fleet and the rest, which is worth
// getting right for exactly the reason the tools' own descriptions give — a
// model reads this and nothing else.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func TestDescribeFleet(t *testing.T) {
	if got := describeFleet(api.Fleet{}); !strings.Contains(got, "no agents yet. Create one with create_agent.") {
		t.Errorf("describeFleet(empty) = %q", got)
	}
	got := describeFleet(api.Fleet{
		Agents: []api.FleetAgent{{
			Agent:   api.Agent{Name: "agent-01", Title: "Fix login", Branch: "agentbox/agent-01", State: "running", AI: "claude", ClaudeAccount: "work"},
			Changes: api.AgentChanges{Files: 2},
			Media:   3,
			PR:      &api.PullRequest{Number: 5, State: "open"},
		}},
		Idle: 1,
	})
	for _, want := range []string{
		"agent-01", "Fix login", "branch: agentbox/agent-01, machine: running",
		"account: work", "changes:", "3 thing(s) shown", "pull request: #5 open",
		"1 agent(s) finished and are holding a machine. retire_agent frees one",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("describeFleet missing %q:\n%s", want, got)
		}
	}
}

func TestDescribeFleetContextAndStuck(t *testing.T) {
	at := time.Now().Add(-12 * time.Minute)
	got := describeFleet(api.Fleet{Agents: []api.FleetAgent{
		{Agent: api.Agent{Name: "agent-01", Context: &api.AgentContext{Percent: 83, At: &at},
			Stuck: &api.AgentStuck{Git: api.GitRebase, Since: time.Now().Add(-3 * time.Hour)}}},
		{Agent: api.Agent{Name: "agent-02"}},
	}})
	first, second, _ := strings.Cut(got, "- agent-02")
	for _, want := range []string{"context: 83% full, as of 12m ago", "stuck: idle in the middle of a rebase since 3h ago"} {
		if !strings.Contains(first, want) {
			t.Errorf("describeFleet missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(second, "context:") || strings.Contains(second, "stuck:") {
		t.Errorf("an agent without either says something:\n%s", got)
	}
}

func TestDescribeSecrets(t *testing.T) {
	if got := describeSecrets(nil); !strings.Contains(got, "have no secrets") {
		t.Errorf("describeSecrets(none) = %q", got)
	}
	got := describeSecrets([]api.Secret{
		{Name: "STRIPE_KEY", Scope: "project"},
		{Name: "AGENT_TOKEN", Scope: "agent", Agent: "agent-02"},
		{Name: "AZURE_TOKEN", Scope: "project", LeadManaged: true, SharedWith: []string{"web", "docs"}, Delivery: api.SecretDelivery{Host: "management.azure.com", Header: "Authorization"}},
		{Name: "MAPS_KEY", Scope: "shared", SharedFrom: "web", Delivery: api.SecretDelivery{Env: true}},
		{Name: "NPM_TOKEN", Scope: "global"},
		{Name: "STRIPE_KEY", Scope: "global", Overridden: true},
		{Name: "SENTRY_DSN", Scope: "global", OverriddenBy: []string{"pawly/agent-01"}},
	})
	if !strings.Contains(got, "$NPM_TOKEN — global: every agent of every project") ||
		!strings.Contains(got, "$STRIPE_KEY — global: every agent of every project, set in AgentBox's Settings; overridden: this project has its own") ||
		!strings.Contains(got, "$SENTRY_DSN — global: every agent of every project, set in AgentBox's Settings; overridden for pawly/agent-01") {
		t.Errorf("describeSecrets didn't mark the global ones: %q", got)
	}
	if !strings.Contains(got, "$STRIPE_KEY — every agent of this project; delivered to no agent\n") || !strings.Contains(got, "$AGENT_TOKEN — agent-02 only") ||
		!strings.Contains(got, "$AZURE_TOKEN — every agent of this project; delivered to management.azure.com as Authorization; shared with web, docs; managed by you") ||
		!strings.Contains(got, "$MAPS_KEY — every agent of this project, shared by project web, where alone it can be changed; delivered in the environment\n") {
		t.Errorf("describeSecrets = %q", got)
	}
}

// TestAgentsInOverriddenGlobal: a global secret a project or an agent
// overrides reaches none of that list's agents, so its IN column must not say
// "no agent yet", which promises it to the next one.
func TestAgentsInOverriddenGlobal(t *testing.T) {
	if got := agentsIn(api.Secret{Name: "NPM_TOKEN", Scope: "global", Overridden: true}); got != "-" {
		t.Errorf("agentsIn(overridden global) = %q; want -", got)
	}
	if got := agentsIn(api.Secret{Name: "NPM_TOKEN", Scope: "global"}); got != "no agent yet" {
		t.Errorf("agentsIn(global in no agent) = %q", got)
	}
}

func TestDescribeQuestions(t *testing.T) {
	if got := describeQuestions(nil, nil); got != "No agent is waiting on you." {
		t.Errorf("describeQuestions(none) = %q", got)
	}
	got := describeQuestions([]api.Question{
		{ID: "q1", Agent: "agent-01", Status: "escalated", Question: "Paginate?", Context: "building the list page"},
		{ID: "q2", Agent: "agent-02", Kind: api.CredentialSecret, SecretName: "API_KEY", Question: "needs a key"},
		{ID: "q3", Agent: "agent-03", Kind: api.CredentialSecret, SecretName: "AZURE_TOKEN", Question: "token expired"},
	}, leadManagedSecrets([]api.Secret{{Name: "AZURE_TOKEN", Scope: "project", LeadManaged: true}}))
	for _, want := range []string{
		"id q1, from agent-01 (escalated)", "Paginate?", "what it was doing: building the list page",
		"id q2, from agent-02: asking the user for the secret $API_KEY",
		"id q3, from agent-03: asking for the secret $AZURE_TOKEN, which is managed by you",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("describeQuestions missing %q:\n%s", want, got)
		}
	}
}

func TestDescribeFulfilled(t *testing.T) {
	asked := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	q := api.Question{Agent: "agent-03", SecretName: "AZURE_TOKEN", CreatedAt: asked}
	fresh := describeFulfilled(api.FulfilCredentialResponse{Question: q, ValueSetAt: asked.Add(time.Minute)})
	if !strings.Contains(fresh, "agent-03 has $AZURE_TOKEN now") || strings.Contains(fresh, "before the agent asked") {
		t.Errorf("describeFulfilled(fresh) = %q", fresh)
	}
	if stale := describeFulfilled(api.FulfilCredentialResponse{Question: q, ValueSetAt: asked.Add(-time.Hour)}); !strings.Contains(stale, "before the agent asked") {
		t.Errorf("describeFulfilled(stale) = %q, want it to say the value is older than the request", stale)
	}
}

func TestCredentialWanted(t *testing.T) {
	if got := credentialWanted(api.Question{Kind: api.CredentialSecret, SecretName: "STRIPE_KEY"}); got != "the secret $STRIPE_KEY" {
		t.Errorf("credentialWanted(secret) = %q", got)
	}
	if got := credentialWanted(api.Question{Kind: api.CredentialGitHub}); got != "a GitHub account" {
		t.Errorf("credentialWanted(github) = %q", got)
	}
}

func TestDescribeSearchAndWorkingMemory(t *testing.T) {
	if got := describeSearch("ports", api.MemorySearchResults{}); !strings.Contains(got, `Nothing remembered about "ports" yet`) {
		t.Errorf("describeSearch(nothing) = %q", got)
	}
	results := api.MemorySearchResults{
		Memories: []api.Memory{{ID: "m1", Title: "Postgres is on 5433", Kind: "fact", Importance: 3, Content: "not the default 5432"}},
		Reports:  []api.AgentReport{{Agent: "agent-01", Status: "done", Summary: "Shipped the login page"}},
	}
	got := describeSearch("postgres", results)
	for _, want := range []string{"[m1] Postgres is on 5433 (fact, importance 3)", "not the default 5432", "agent-01 (done): Shipped the login page"} {
		if !strings.Contains(got, want) {
			t.Errorf("describeSearch missing %q:\n%s", want, got)
		}
	}

	if got := describeWorking(api.WorkingMemory{}); !strings.Contains(got, "Nothing recorded") {
		t.Errorf("describeWorking(empty) = %q", got)
	}
	got = describeWorking(api.WorkingMemory{Goal: "Ship reminders", CurrentTask: "the list page", ActiveAgents: []string{"agent-01"}, Blockers: []string{"waiting on design"}, Notes: "check with the lead"})
	for _, want := range []string{"Goal: Ship reminders", "Now: the list page", "On it: agent-01", "Blocked: waiting on design", "Notes: check with the lead"} {
		if !strings.Contains(got, want) {
			t.Errorf("describeWorking missing %q:\n%s", want, got)
		}
	}
}

func TestDescribeRunAndSizeOf(t *testing.T) {
	if got := describeRun(api.LeadRunResult{TimedOut: true}); !strings.Contains(got, "ran out of time") {
		t.Errorf("describeRun(timed out) = %q", got)
	}
	if got := describeRun(api.LeadRunResult{ExitCode: 0, Output: ""}); !strings.Contains(got, "Exit code 0.") || !strings.Contains(got, "printed nothing") {
		t.Errorf("describeRun(clean, nothing printed) = %q", got)
	}
	if got := describeRun(api.LeadRunResult{ExitCode: 1, Output: "boom\n", Bytes: 4}); !strings.Contains(got, "Exit code 1.") || !strings.Contains(got, "boom") {
		t.Errorf("describeRun(failed) = %q", got)
	}
	if got := describeRun(api.LeadRunResult{ExitCode: 0, Output: "only the tail", Bytes: 1000}); !strings.Contains(got, "It printed") || !strings.Contains(got, "this is the end of it") {
		t.Errorf("describeRun(truncated) = %q", got)
	}

	for _, c := range []struct {
		n    int64
		want string
	}{
		{500, "500 bytes"},
		{2048, "2 KiB"},
		{5 << 20, "5.0 MiB"},
	} {
		if got := sizeOf(c.n); got != c.want {
			t.Errorf("sizeOf(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestDescribeNoteChange(t *testing.T) {
	got := describeNoteChange(api.NoteChange{Section: "Stack", Was: "pnpm monorepo", Now: "pnpm monorepo, Postgres on 5433", FromLead: true}, "Edited")
	for _, want := range []string{`Edited, under "Stack".`, "was: pnpm monorepo", "now: pnpm monorepo, Postgres on 5433"} {
		if !strings.Contains(got, want) {
			t.Errorf("describeNoteChange missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "the user's own text") {
		t.Errorf("describeNoteChange wrongly warns about the lead's own edit:\n%s", got)
	}

	got = describeNoteChange(api.NoteChange{Was: "old note"}, "Removed")
	if !strings.Contains(got, "the user's own text, not an entry of yours") {
		t.Errorf("describeNoteChange doesn't warn about a user's note:\n%s", got)
	}
}

func TestClip(t *testing.T) {
	if got := clip("short", 10); got != "short" {
		t.Errorf("clip(short) = %q", got)
	}
	if got := clip("this is a longer sentence", 7); got != "this is […]" {
		t.Errorf("clip(long) = %q", got)
	}
}

func TestOneLine(t *testing.T) {
	if got := oneLine("line one\nline   two"); got != "line one line two" {
		t.Errorf("oneLine(multiline) = %q", got)
	}
	if got := oneLine(strings.Repeat("a", 250)); got != strings.Repeat("a", 200)+"…" {
		t.Errorf("oneLine(long) doesn't cut at 200 runes")
	}
}

func TestMemoryHeldSaysWhatABootWaitsFor(t *testing.T) {
	for _, c := range []struct {
		h    *api.MemoryHold
		want string
	}{
		// Its turn, or the user's computer.
		{&api.MemoryHold{Machine: "waiting", Why: api.HoldWhyTurn}, "booting in turn, a few seconds after the machine before it"},
		{&api.MemoryHold{Machine: "waiting", Why: api.HoldWhyHost}, "waiting to boot until the user's computer, nearly out of memory, has more to spare"},
	} {
		if got := memoryHeld(c.h); !strings.HasPrefix(got, c.want) {
			t.Errorf("memoryHeld(%+v) = %q, want %q", *c.h, got, c.want)
		}
	}
	// Commands no longer wait: a daemon before 19 Nov 2026 saying so is nothing.
	if got := memoryHeld(&api.MemoryHold{Waiting: 2, Why: "host"}); got != "" {
		t.Errorf("waiting commands: %q", got)
	}
}

func TestMovedTodo(t *testing.T) {
	list := []api.Todo{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for _, tc := range []struct {
		id   string
		to   int
		want string
	}{{"c", 1, "c a b"}, {"a", 3, "b c a"}, {"a", 99, "b c a"}, {"b", 0, "b a c"}, {"b", 2, "a b c"}} {
		got, err := movedTodo(list, tc.id, tc.to)
		if err != nil || strings.Join(got, " ") != tc.want {
			t.Errorf("move %s to %d = %v, %v, want %s", tc.id, tc.to, got, err, tc.want)
		}
	}
	if _, err := movedTodo(list, "z", 1); err == nil {
		t.Error("moved one that isn't there")
	}
}

// The user's other computers' agents in a synced project are listed, each
// with what move_agent needs to continue it here.
func TestDescribeFleetElsewhere(t *testing.T) {
	got := describeFleet(api.Fleet{Elsewhere: []api.SyncedAgent{{ID: "agt_7f3a", Name: "agent-05", Title: "Sync fixtures", Status: "ready", Activity: "working",
		Branch: "agentbox/sync-fixtures", ComputerName: "Laptop", UpdatedAt: time.Now().Add(-3 * time.Minute)}}})
	for _, want := range []string{"other computers", `move_agent to "local"`, "agent-05 on Laptop — Sync fixtures", "id: agt_7f3a", "(working)", "copy from 3m ago"} {
		if !strings.Contains(got, want) {
			t.Errorf("describeFleet = %q; want %q in it", got, want)
		}
	}
}

func TestDescribePools(t *testing.T) {
	t.Parallel()
	if got := describePools(nil, api.Project{Name: "web"}); !strings.Contains(got, "No pool") {
		t.Errorf("no pools: %q", got)
	}
	pools := []api.Pool{
		{Name: "aks-kata", Hub: "https://a.example", HubPool: "kata", Projects: []string{"web"},
			Info: &api.HubPoolInfo{Name: "kata", Arch: "amd64", Isolation: "kata", Spot: true, NodeSize: "Standard_D16ds_v5", MaxRunners: 8, Running: 3, Queued: 1}},
		{Name: "aks-arm", Hub: "https://a.example", HubPool: "default", Info: &api.HubPoolInfo{Name: "default", Arch: "arm64", Isolation: "runc"}},
		{Name: "gke", Hub: "https://b.example", Projects: []string{"web"}, InfoError: "connection refused"},
	}
	got := describePools(pools, api.Project{Name: "web", AccountProfileName: "Work", Places: api.ProjectPlaces{Allowed: []string{"pool:aks-kata", "pool:gke"}, Default: "pool:gke"}})
	for _, want := range []string{
		"default place: pool:gke",
		"Hub https://a.example:\n- pool:aks-kata (hub pool kata): x86 (amd64), Kata (a VM per agent), Spot (may be interrupted), Standard_D16ds_v5, 3 running, 1 queued, at most 8\n",
		"- pool:aks-arm (hub pool default): arm64, runc, 0 running, 0 queued; not for this project: its profile Work doesn't allow it",
		"Hub https://b.example:\n- pool:gke: the hub didn't say what it is (connection refused)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("describePools lacks %q:\n%s", want, got)
		}
	}
}

func TestDescribeFleetSumsUpComputersThatAreOff(t *testing.T) {
	var away []api.RemoteAgent
	for i := range 8 {
		away = append(away, api.RemoteAgent{Name: fmt.Sprintf("agent-%02d", i+1), Machine: "ab-desktop", Title: "A title", Synced: i == 0})
	}
	got := strings.TrimSpace(describeFleet(api.Fleet{Away: away}))
	if strings.Contains(got, "\n") || !strings.Contains(got, "8 agent(s) on computers that are off") || !strings.Contains(got, "agent-06@ab-desktop, 2 more") || !strings.Contains(got, `move_agent to "local"`) {
		t.Errorf("describeFleet = %q", got)
	}
}
