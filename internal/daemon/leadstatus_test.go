package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// Every state an agent can be in is said, and ranked by whom it waits on.
func TestLeadAgentStands(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ago, soon := now.Add(-20*time.Minute), now.Add(90*time.Minute)
	for _, tc := range []struct {
		name  string
		a     api.Agent
		asked bool
		rank  leadRank
		want  string
	}{
		{"working", api.Agent{State: "running", Chat: api.ChatRunning, Outcome: "done"}, false, rankWorking, "working"},
		{"stalled", api.Agent{State: "running", Chat: api.ChatRunning, StalledSince: &ago}, false, rankNeedsUser, "stalled: its turn is running, but nothing has come of it since 20m ago"},
		{"permission", api.Agent{State: "running", Chat: api.ChatWaiting}, false, rankNeedsUser, "waiting on a permission request"},
		{"question", api.Agent{State: "running", Chat: api.ChatRunning}, true, rankNeedsUser, "waiting on a question"},
		{"asked in words", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "asking"}, false, rankNeedsUser, "ended its turn on a question"},
		{"asked, then stopped", api.Agent{State: "stopped", Outcome: "asking"}, false, rankNeedsUser, "ended its turn on a question, its machine stopped"},
		{"limited, resuming", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "limited", OutcomeUntil: &soon}, false, rankWorking, "usage limit; it resumes by itself in 1h30m"},
		{"limited for good", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "limited"}, false, rankNeedsUser, "it won't resume by itself"},
		{"failed", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "failed", OutcomeNote: "socket closed"}, false, rankNeedsUser, "stopped mid-work on an error: socket closed"},
		{"background", api.Agent{State: "running", Chat: api.ChatReady, Background: []string{"Watch CI"}, Outcome: "done"}, false, rankWorking, "background work it left running: Watch CI"},
		{"queued", api.Agent{State: state.AgentQueued, QueuePosition: 2}, false, rankWorking, "queued, not started: number 2 in the queue"},
		{"starting", api.Agent{State: "initializing"}, false, rankWorking, "starting"},
		{"finished", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "done"}, false, rankRest, "finished"},
		{"finished and stopped", api.Agent{State: "stopped", Outcome: "done"}, false, rankRest, "finished, its machine stopped"},
		{"stopped", api.Agent{State: "stopped"}, false, rankRest, "stopped"},
		{"idle", api.Agent{State: "running", Chat: api.ChatReady, Outcome: "idle"}, false, rankRest, "idle"},
		{"missing", api.Agent{State: "missing"}, false, rankNeedsUser, "its machine is missing"},
		{"a pool agent whose runner ended", api.Agent{State: "missing", Placement: "pool:team", Outcome: "done"}, false, rankRest, "finished"},
		{"in the terminal", api.Agent{State: "running", Interface: state.InterfaceCLI}, false, rankRest, "AgentBox can't tell"},
	} {
		var la leadAgent
		la.stand(tc.a, tc.asked, now)
		if la.rank != tc.rank || !strings.Contains(la.state, tc.want) || la.kind == "" {
			t.Errorf("%s: rank %d, %q (%q); want rank %d, %q", tc.name, la.rank, la.state, la.kind, tc.rank, tc.want)
		}
	}
}

// A lead's facts: its agents, the ones that need somebody first, with their
// question, diff and pull request; and what isn't known here said to be so.
// Nothing is asked of GitHub or of the other computer for it.
func TestLeadStatusFacts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), statefulIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	add := func(name, title string) state.Agent { return addAgent(t, d, repo, "hello-stack", name, title) }
	merged := add("agent-01", "Old landing page")
	ready := add("agent-02", "Reminders page")
	asking := add("agent-03", "Payment provider")
	gone := add("agent-04", "Dark mode")
	pooled := state.Agent{Project: "hello-stack", Name: "agent-05", Title: "Load test", Instance: "ab-pool", AI: "claude", Branch: "agentbox/load-test",
		BaseCommit: ready.BaseCommit, Worktree: filepath.Join(d.root, "nowhere"), Status: state.AgentReady, Interface: state.InterfaceChat, Placement: "pool:team", CreatedAt: time.Now()}
	must(d.srv.store.AddAgent(ctx, pooled))
	must(d.srv.store.AddAgent(ctx, state.Agent{Project: "hello-stack", Name: "lead", Instance: "ab-lead", AI: "claude", Role: state.RoleLead, Status: state.AgentReady, CreatedAt: time.Now()}))
	must(os.RemoveAll(gone.Worktree))

	must(os.WriteFile(filepath.Join(ready.Worktree, "new.txt"), []byte("one\ntwo\n"), 0o644))
	saidLast(t, d, ready, "The reminders page is built and tested.")
	for _, a := range []state.Agent{merged, ready, gone, pooled} {
		d.srv.setOutcome(a, api.AgentOutcomeDone, "")
	}
	must(d.srv.store.AddQuestion(ctx, state.Question{ID: "q1", Project: "hello-stack", Agent: asking.Name, Kind: state.QuestionDecision,
		Text: "Stripe or Adyen?", Status: state.QuestionEscalated, CreatedAt: time.Now().Add(-10 * time.Minute)}))
	must(d.srv.store.SavePRWatch(ctx, state.PRWatch{Project: "hello-stack", Number: 12, Agent: ready.Name, Checks: "failing", Review: "changes_requested", Conflict: true, UpdatedAt: time.Now().Add(-4 * time.Minute)}))
	testutil.Git(t, repo, "remote", "add", "origin", "https://github.com/acme/hello.git")
	// Merged through AgentBox: the watch, newer than the list, still has it.
	must(d.srv.store.SavePRWatch(ctx, state.PRWatch{Project: "hello-stack", Number: 5, Agent: merged.Name, Checks: "passing", UpdatedAt: time.Now()}))
	d.srv.pulls.mu.Lock()
	d.srv.pulls.byRepo["acme/hello"] = pullsEntry{at: time.Now().Add(-30 * time.Minute), prs: []api.PullRequest{
		{Number: 12, Title: "feat: reminders", State: "open", Checks: "passing", HeadBranch: ready.Branch},
		{Number: 5, Title: "feat: landing", State: "merged", HeadBranch: merged.Branch},
	}}
	d.srv.pulls.mu.Unlock()

	// Two on other computers: one that computer listed, one only heard of.
	must(d.srv.store.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "hello-stack", MachineID: connectOriginPrefix + "k3j2h1g0f9", MachineName: "Laptop", Agent: "agent-07",
		Title: "Phone app", Branch: "agentbox/phone", Status: state.RemoteWorking, Summary: "Building the list screen", UpdatedAt: time.Now().Add(-3 * time.Minute)}))
	must(d.srv.store.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "hello-stack", MachineID: connectOriginPrefix + "m2desktopp", MachineName: "Desktop", Agent: "agent-08",
		Title: "Docs", Branch: "agentbox/docs", Status: state.RemoteDone, PRURL: "https://github.com/acme/hello/pull/31", UpdatedAt: time.Now().Add(-2 * time.Hour)}))
	fleet, _ := json.Marshal(api.FleetAgent{Agent: api.Agent{Name: "agent-07@k3j2h1g0f9"}, Changes: api.AgentChanges{Files: 3, Insertions: 40}})
	d.srv.mounts.mu.Lock()
	d.srv.mounts.lists = map[string]*mountList{mountKey("k3j2h1g0f9", "hello-stack"): {
		at: time.Now().Add(-time.Minute), fleetAt: time.Now().Add(-2 * time.Minute), fleet: []json.RawMessage{fleet},
		agents: []api.Agent{{Ref: "hello-stack/agent-07@k3j2h1g0f9", Project: "hello-stack", Name: "agent-07@k3j2h1g0f9", Title: "Phone app", State: "running", Chat: api.ChatRunning, Computer: &api.OnComputer{ID: "k3j2h1g0f9"}}},
	}}
	d.srv.mounts.fetch = func(id, _ string) { t.Errorf("computer %s was asked", id) }
	d.srv.mounts.mu.Unlock()

	// The machines of this machine's agents run.
	var instances []string
	for _, a := range []state.Agent{merged, ready, asking, gone} {
		instances = append(instances, fmt.Sprintf(`{"name":%q,"status":"Running","config":{},"expanded_config":{}}`, a.Instance))
	}
	d.setInstances(t, "["+strings.Join(instances, ",")+"]")

	agents := d.srv.leadAgents(ctx, "hello-stack", time.Now(), measureForStatus)
	by := map[string]leadAgent{}
	var order []string
	for _, la := range agents {
		by[la.name] = la
		order = append(order, la.name)
	}
	if len(order) != 7 || order[0] != "agent-03" || order[1] != "agent-07@k3j2h1g0f9" || order[2] != "agent-02" {
		t.Fatalf("order = %v, want the one asking, the one working, the one with an open pull request, then the rest", order)
	}
	for name, want := range map[string][]string{
		"agent-02": {`"Reminders page" (agent-02): finished; last did something just now`, `#12 "feat: reminders": open, checks failing, review changes requested, conflicts with its base (as of 4m ago)`,
			"1 file, +2 -0, some of it uncommitted (read now)", "The reminders page is built and tested."},
		"agent-01":            {`#5 "feat: landing": merged (as of 30m ago)`, "Diff: no changes (read now)"},
		"agent-03":            {"waiting on a question", "Open question (10m ago, waiting for the user's answer): Stripe or Adyen?"},
		"agent-04":            {"Diff: not known: its worktree is missing"},
		"agent-05":            {"it runs in the pool team", "Diff: not known here: its worktree is in its pool"},
		"agent-07@k3j2h1g0f9": {"working; it runs on the computer Laptop, as it last said 1m ago", "3 files, +40 -0 (as that computer said 2m ago)", "Building the list screen"},
		"agent-08":            {"finished; it runs on the computer Desktop, as it last said 2h00m ago", "Diff: not known here", "https://github.com/acme/hello/pull/31, its state not known here"},
	} {
		got := by[name].full(time.Now())
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s lacks %q:\n%s", name, w, got)
			}
		}
		if name != "agent-01" && name != "agent-03" && strings.Contains(got, "no changes") {
			t.Errorf("%s is said to have no changes:\n%s", name, got)
		}
	}
	facts := d.srv.statusFacts(ctx, state.Agent{Project: "hello-stack", Name: "lead", Role: state.RoleLead})
	if !strings.HasPrefix(facts, "7 agents, read now: 1 need the user or the lead, 1 working or about to, 1 finished or idle with an open pull request, 4 others.") ||
		!strings.Contains(facts, `- "Old landing page" (agent-01): finished`) || !strings.Contains(facts, "(agent-01): finished; pull request #5 merged\n") || !strings.Contains(facts, "pull request https://github.com/acme/hello/pull/31, its state") {
		t.Errorf("facts =\n%s", facts)
	}
	if got := d.srv.statusFacts(ctx, state.Agent{Project: state.HomeProject, Name: "lead", Role: state.RoleLead}); got != "" {
		t.Errorf("the Home chat's facts = %q", got)
	}
}

// Many agents: each in full while there is room, then a line, then a count.
// None goes without being shown or counted, and the cap holds.
func TestLeadStatusFactsAreCapped(t *testing.T) {
	t.Parallel()
	now := time.Now()
	long := strings.Repeat("ünïcödé wörds ", 200)
	many := func(n int) []leadAgent {
		var out []leadAgent
		for i := range n {
			out = append(out, leadAgent{
				name: fmt.Sprintf("agent-%03d", i), title: long, state: "working on " + long[:100], kind: "working", rank: rankWorking,
				last: now, question: "Open question: " + long[:300], diff: "3 files", prs: []leadPR{{"Pull request #1: open", "#1"}, {"Pull request #2: open", "#2"}, {"Pull request #3: open", "#3"}},
				chat: chat.Glance{Doing: long, Step: long, Said: long, SaidAt: now},
			})
		}
		return out
	}
	for _, n := range []int{1, 10, 25, 400} {
		got := renderLeadAgents(many(n), now)
		if len(got) > chat.StatusLeadFacts {
			t.Errorf("%d agents take %d bytes, want at most %d", n, len(got), chat.StatusLeadFacts)
		}
		named := strings.Count(got, "(agent-")
		full := strings.Count(got, "  Diff: 3 files")
		counted := 0
		if _, after, ok := strings.Cut(got, "\nAnd "); ok {
			if _, err := fmt.Sscanf(after, "%d more, not listed here:", &counted); err != nil {
				t.Errorf("the count reads %q", after)
			}
		}
		if named+counted != n || full < min(n, 10) {
			t.Errorf("%d agents: %d named (%d in full), %d counted", n, named, full, counted)
		}
	}
}

// What another computer's agent said after its list was read wins over it.
func TestLeadRemoteNoticeNewerThanTheList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	const id = "k3j2h1g0f9"
	for name, status := range map[string]string{"agent-01": state.RemoteAsking, "agent-02": state.RemoteDone} {
		if err := d.srv.store.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "p", MachineID: connectOriginPrefix + id, MachineName: "Laptop", Agent: name, Status: status, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	d.srv.mounts.mu.Lock()
	l := &mountList{at: time.Now().Add(-time.Minute)}
	for _, name := range []string{"agent-01", "agent-02"} {
		l.agents = append(l.agents, api.Agent{Name: name + mountSep + id, State: "running", Chat: api.ChatRunning})
	}
	d.srv.mounts.lists = map[string]*mountList{mountKey(id, "p"): l}
	d.srv.mounts.mu.Unlock()
	got := d.srv.leadRemoteAgents(ctx, "p", leadPulls{}, time.Now())
	if len(got) != 2 || got[0].rank != rankNeedsUser || got[1].state != "finished" {
		t.Errorf("agents = %+v", got)
	}
}

// A create that failed on another computer left no agent there: only one that
// got as far as a branch is listed, as failed.
func TestLeadRemoteFailedCreateIsNoAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	for _, r := range []state.RemoteAgent{
		{Agent: "agent-01", Title: "Never made"},
		{Agent: "Lampwright third Oath"},
		{Agent: "agent-02", Title: "Stopped mid-work", Branch: "agentbox/stopped"},
	} {
		r.Project, r.MachineID, r.MachineName = "p", connectOriginPrefix+"k3j2h1g0f9", "Laptop"
		r.Status, r.UpdatedAt = state.RemoteFailed, time.Now()
		if err := d.srv.store.SaveRemoteAgent(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got := d.srv.leadRemoteAgents(ctx, "p", leadPulls{}, time.Now())
	if len(got) != 1 || got[0].name != "agent-02" || got[0].rank != rankNeedsUser {
		t.Errorf("agents = %+v, want only agent-02, needing the user", got)
	}
}

// An agent's open pull request goes before one just merged, whatever their
// numbers: it is the one an agent's single line names, and its diff's base.
func TestLeadPullsPutOpenOnesFirst(t *testing.T) {
	t.Parallel()
	now := time.Now()
	p := leadPulls{
		at:      now.Add(-time.Minute),
		watches: []state.PRWatch{{Number: 5, Agent: "agent-01", UpdatedAt: now}, {Number: 9, Agent: "agent-01", Checks: "passing", UpdatedAt: now}},
		prs:     []api.PullRequest{{Number: 5, State: "merged", BaseBranch: "old"}, {Number: 9, State: "open", BaseBranch: "main"}},
	}
	lines, open, onto := p.of(state.Agent{Name: "agent-01"}, now)
	if len(lines) != 2 || lines[0].short != "pull request #9 open, checks passing" || lines[1].short != "pull request #5 merged" || !open {
		t.Errorf("pull requests = %+v, open %v; want #9 first", lines, open)
	}
	if len(onto) != 1 || onto[0] != "main" {
		t.Errorf("onto = %q, want the open one's base", onto)
	}
}

// What was read of a pull request a while ago says when wherever the lead
// reads it, the one-line form too; a merge stands.
func TestLeadPullsReadLongAgoSayWhen(t *testing.T) {
	t.Parallel()
	now := time.Now()
	long := now.Add(-14 * time.Hour)
	prs := []api.PullRequest{{Number: 5, State: "merged", HeadBranch: "a"}, {Number: 9, State: "open", Checks: "passing", HeadBranch: "b"}}
	for _, tt := range []struct {
		name, branch, want string
		p                  leadPulls
	}{
		{"just read", "b", "pull request #9 open, checks passing", leadPulls{prs: prs, at: now}},
		{"read by an earlier daemon", "b", "pull request #9 open, checks passing (as of 14h00m ago)", leadPulls{prs: prs, at: long, old: true}},
		{"merged", "a", "pull request #5 merged", leadPulls{prs: prs, at: long, old: true}},
		{"the watch's last look, before a restart", "b", "pull request #9 open, checks failing (as of 14h00m ago)",
			leadPulls{prs: prs, at: now, watches: []state.PRWatch{{Number: 9, Agent: "agent-01", Checks: "failing", UpdatedAt: long}}}},
	} {
		lines, _, _ := tt.p.of(state.Agent{Name: "agent-01", Branch: tt.branch}, now)
		if len(lines) != 1 || lines[0].short != tt.want {
			t.Errorf("%s = %+v, want %q", tt.name, lines, tt.want)
		}
	}
}

// Another computer's pull requests are as old as its own read of GitHub, not
// as our read of its list.
func TestLeadRemotePullsAreAsOldAsTheirRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	const id = "k3j2h1g0f9"
	now := time.Now()
	read := now.Add(-14 * time.Hour)
	name := "agent-01" + mountSep + id
	if err := d.srv.store.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "p", MachineID: connectOriginPrefix + id, MachineName: "Laptop", Agent: "agent-01", Status: state.RemoteDone, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(api.Fleet{PullsFetchedAt: &read, PullsStale: true, Agents: []api.FleetAgent{{Agent: api.Agent{Name: name}, PR: &api.PullRequest{Number: 9, State: "open", Checks: "passing"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var fleet mountFleet
	if err := json.Unmarshal(data, &fleet); err != nil {
		t.Fatal(err)
	}
	l := mountList{at: now, agents: []api.Agent{{Name: name, State: "running"}}}
	l.took(fleet, fleet.Agents, now)
	d.srv.mounts.mu.Lock()
	d.srv.mounts.lists = map[string]*mountList{mountKey(id, "p"): &l}
	d.srv.mounts.mu.Unlock()
	got := d.srv.leadRemoteAgents(ctx, "p", leadPulls{}, now)
	if len(got) != 1 || len(got[0].prs) != 1 || got[0].prs[0].short != "pull request #9 open, checks passing (as of 14h00m ago)" {
		t.Errorf("agents = %+v, want its pull request as of 14 hours ago", got)
	}
}

// A second question that joined the first one's read still gets its diff when
// the first runs out of time waiting for a slot. Not parallel: it takes every
// slot there is.
func TestLeadDiffOutlivesTheFirstQuestion(t *testing.T) {
	for range leadDiffs {
		statusSlots <- struct{}{}
	}
	statuses := []agent.Status{{Agent: state.Agent{Name: "a", Worktree: t.TempDir(), BaseCommit: "c"}}}
	ask := func(wait time.Duration) string {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		out := make([]leadAgent, 1)
		readDiffs(ctx, statuses, make([][]string, 1), out, func(agent.Status, ...string) (api.AgentChanges, error) {
			return api.AgentChanges{Files: 2}, nil
		})
		return out[0].diff
	}
	first, second := make(chan string, 1), make(chan string, 1)
	go func() { first <- ask(200 * time.Millisecond) }()
	time.Sleep(50 * time.Millisecond) // the first one's read is waiting
	go func() { second <- ask(leadDiffWait) }()
	if got := <-first; got != "not known: it couldn't be read in time" {
		t.Errorf("the first question's diff = %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	for range leadDiffs {
		<-statusSlots
	}
	if got := <-second; got != "2 files, +0 -0 (read now)" {
		t.Errorf("the second question's diff = %q, want it read", got)
	}
}

// A worktree git is slow on, or can't read, costs its own diff and says so:
// the others' arrive, and the wait is short.
func TestLeadDiffsDontWait(t *testing.T) {
	t.Parallel()
	hang := make(chan struct{})
	defer close(hang)
	var statuses []agent.Status
	for _, name := range []string{"slow", "broken", "fine"} {
		statuses = append(statuses, agent.Status{Agent: state.Agent{Name: name, Worktree: t.TempDir(), BaseCommit: "c"}, State: "running"})
	}
	// Gone while it was read, which measuring takes for no changes.
	vanishing := agent.Status{Agent: state.Agent{Name: "vanishing", Worktree: t.TempDir(), BaseCommit: "c"}}
	statuses = append(statuses, vanishing,
		agent.Status{Agent: state.Agent{Name: "missing", Worktree: filepath.Join(t.TempDir(), "gone"), BaseCommit: "c"}},
		agent.Status{Agent: state.Agent{Name: "queued"}, State: state.AgentQueued})
	out := make([]leadAgent, len(statuses))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	readDiffs(ctx, statuses, make([][]string, len(statuses)), out, func(st agent.Status, _ ...string) (api.AgentChanges, error) {
		switch st.Name {
		case "slow":
			<-hang
		case "vanishing":
			return api.AgentChanges{}, os.RemoveAll(st.Worktree)
		case "broken":
			return api.AgentChanges{}, errors.New("not a git repository")
		}
		return api.AgentChanges{Files: 2, Insertions: 5}, nil
	})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("reading the diffs took %s", took)
	}
	for i, want := range []string{"not known: it couldn't be read in time", "not known: git couldn't read its worktree", "2 files, +5 -0 (read now)", "not known: its worktree is missing", "not known: its worktree is missing", "not known: it has no worktree yet"} {
		if out[i].diff != want {
			t.Errorf("%s: diff %q, want %q", statuses[i].Name, out[i].diff, want)
		}
	}
}
