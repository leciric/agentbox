package state_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// template is every test's starting point: state.Open runs the whole
// migrations list, which this package's tests otherwise pay for hundreds of
// times over. Built once per test binary and copied into place, so open()
// only ever runs the PRAGMA user_version check that tells state.Open there is
// nothing left to migrate.
var template = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "agentbox-state-template")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "template.db")
	st, err := state.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = st.Close() }()
	// Folds the WAL back into the main file, so copying that file alone
	// (open, below) carries everything the template has.
	if _, err := st.DB().Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return "", err
	}
	return path, nil
})

func open(t *testing.T, path string) *state.Store {
	t.Helper()
	// A path that already exists is a reopen of a database a test built
	// itself (TestReopenKeepsData): only a brand new path gets the template,
	// since copying over it here would erase what the test put there.
	if _, err := os.Stat(path); os.IsNotExist(err) {
		tmpl, err := template()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestProjects(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))

	p := state.Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Unix(1700000000, 0)}
	if err := st.AddProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/other"}); !errors.Is(err, state.ErrExists) {
		t.Errorf("duplicate name: got %v, want ErrExists", err)
	}
	if err := st.AddProject(ctx, state.Project{Name: "other", Root: "/src/pawly"}); !errors.Is(err, state.ErrExists) {
		t.Errorf("duplicate root: got %v, want ErrExists", err)
	}

	got, err := st.Project(ctx, "pawly")
	if err != nil {
		t.Fatal(err)
	}
	p.Autonomy = state.AutonomyAsk                         // filled in by AddProject
	p.MediaRetentionDays = state.DefaultMediaRetentionDays // filled in by AddProject
	p.FinishNotices = state.FinishNoticesLead              // filled in by AddProject
	p.RolloverThreshold = state.DefaultRolloverThreshold   // filled in by AddProject
	p.ContextBudget = state.DefaultContextBudget           // filled in by AddProject
	p.Consolidation = state.DefaultConsolidation           // filled in by AddProject
	p.ConsolidationModel = state.DefaultConsolidationModel // filled in by AddProject
	p.BranchPrefix = state.DefaultBranchPrefix             // filled in by AddProject
	p.DisplayName = "pawly"                                // filled in by AddProject
	p.AccountProfile, p.AccountProfileName = 1, "Default"  // filled in by AddProject
	p.Places = state.Places{AllComputers: true, Default: state.PlaceLocal}
	if !reflect.DeepEqual(got, p) {
		t.Errorf("Project() = %+v, want %+v", got, p)
	}

	if err := st.RemoveProject(ctx, "pawly"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Project(ctx, "pawly"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("after remove: got %v, want ErrNotFound", err)
	}
	if err := st.RemoveProject(ctx, "pawly"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("remove missing: got %v, want ErrNotFound", err)
	}
}

func TestAgents(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	a := state.Agent{
		Project: "pawly", Name: "agent-01", Instance: "ab-pawly-agent-01",
		AI: "claude", Autonomous: true,
		Branch: "agentbox/agent-01", BaseRef: "main", BaseCommit: "abc123",
		Worktree: "/data/worktrees/pawly/agent-01",
		Status:   state.AgentCreating, CreatedAt: time.Unix(1700000000, 0),
		Source: "agentbox-base/ready", Interface: state.InterfaceChat,
	}
	if err := st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAgent(ctx, a); !errors.Is(err, state.ErrExists) {
		t.Errorf("duplicate agent: got %v, want ErrExists", err)
	}
	if err := st.SetAgentStatus(ctx, "pawly", "agent-01", state.AgentReady); err != nil {
		t.Fatal(err)
	}

	got, err := st.Agent(ctx, "pawly", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	want := a
	want.Status = state.AgentReady
	want.Role = state.RoleWorker // filled in by AddAgent
	want.ID = got.ID             // filled in by AddAgent, random
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Agent() = %+v, want %+v", got, want)
	}
	if got.ID == "" {
		t.Error("Agent().ID = \"\", want one filled in by AddAgent")
	}
	if got.Ref() != "pawly/agent-01" {
		t.Errorf("Ref() = %q", got.Ref())
	}

	for project, n := range map[string]int{"pawly": 1, "": 1, "other": 0} {
		if agents, err := st.Agents(ctx, project); err != nil || len(agents) != n {
			t.Errorf("Agents(%q) = %d agents, %v; want %d", project, len(agents), err, n)
		}
	}

	if err := st.RemoveProject(ctx, "pawly"); err == nil || !strings.Contains(err.Error(), "still has 1 agent") {
		t.Errorf("removing a project with agents: got %v", err)
	}
	if err := st.RemoveAgent(ctx, "pawly", "agent-01"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Agent(ctx, "pawly", "agent-01"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("after remove: got %v, want ErrNotFound", err)
	}
	if err := st.RemoveProject(ctx, "pawly"); err != nil {
		t.Errorf("removing a project without agents: %v", err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")

	st, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddProject(ctx, state.Project{Name: "a", Root: "/a", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	projects, err := open(t, path).Projects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].Name != "a" {
		t.Errorf("Projects() after reopen = %+v", projects)
	}
}

// A project's lead is an agent row with no machine, and the name is reserved.
func TestLeadAgent(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	lead := state.Agent{
		Project: "pawly", Name: state.LeadName, Instance: "ab-pawly-lead",
		AI: "claude", BaseRef: "main", BaseCommit: "abc123",
		Worktree: "/data/worktrees/pawly/lead", Status: state.AgentReady,
		CreatedAt: time.Unix(1700000000, 0), Interface: state.InterfaceChat,
		Role: state.RoleLead,
	}
	if err := st.AddAgent(ctx, lead); err != nil {
		t.Fatal(err)
	}
	got, err := st.Agent(ctx, "pawly", state.LeadName)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsLead() {
		t.Errorf("IsLead() = false for %+v", got)
	}
	if got.Branch != "" {
		t.Errorf("Branch = %q, want empty: the lead commits nothing", got.Branch)
	}
	// It moves as the branch it stands on moves; an ordinary agent never does.
	if err := st.SetAgentBaseCommit(ctx, "pawly", state.LeadName, "def456"); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.Agent(ctx, "pawly", state.LeadName); got.BaseCommit != "def456" {
		t.Errorf("BaseCommit = %q, want def456", got.BaseCommit)
	}
	// An ordinary agent of the same project is not a lead.
	worker := lead
	worker.Name, worker.Instance, worker.Role = "agent-01", "ab-pawly-agent-01", ""
	if err := st.AddAgent(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Agent(ctx, "pawly", "agent-01"); got.IsLead() {
		t.Errorf("IsLead() = true for an ordinary agent")
	}
}

// The context budget's column default and package memory's constant are the
// same number written twice — a migration is SQL and can't name a Go constant
// — so a project made before the column existed gets what a new one gets.
func TestContextBudgetDefaultMatchesMemory(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	// Straight to the column, past AddProject's own defaulting, which is what
	// an older project's row went through.
	if _, err := st.DB().ExecContext(ctx, `UPDATE projects SET context_budget = (SELECT dflt_value FROM pragma_table_info('projects') WHERE name = 'context_budget')`); err != nil {
		t.Fatal(err)
	}
	p, err := st.Project(ctx, "pawly")
	if err != nil {
		t.Fatal(err)
	}
	if p.ContextBudget != memory.DefaultBudgetTokens {
		t.Errorf("the context_budget column defaults to %d, but memory.DefaultBudgetTokens is %d",
			p.ContextBudget, memory.DefaultBudgetTokens)
	}
}

func TestSetProjectCommitIdentity(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectCommitIdentity(ctx, "pawly", "Dev W", "dev@work.example"); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Project(ctx, "pawly"); p.CommitName != "Dev W" || p.CommitEmail != "dev@work.example" {
		t.Errorf("Project: %q <%s>", p.CommitName, p.CommitEmail)
	}
	if ps, _ := st.Projects(ctx); len(ps) != 1 || ps[0].CommitEmail != "dev@work.example" {
		t.Errorf("Projects: %+v", ps)
	}
	if err := st.SetProjectCommitIdentity(ctx, "nope", "", ""); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("unknown project: got %v, want ErrNotFound", err)
	}
}

// A project's finish reviewer: its model, and how many times it sends work
// back, the default until set and never when set to -1.
func TestSetProjectReviewer(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Project(ctx, "pawly"); p.ReviewModel != "" || p.RoundsOfReview() != state.DefaultReviewRounds {
		t.Errorf("a new project: %q, %d rounds", p.ReviewModel, p.RoundsOfReview())
	}
	for _, tc := range []struct{ stored, rounds int }{{-1, 0}, {3, 3}, {9, state.MaxReviewRounds}, {0, state.DefaultReviewRounds}} {
		if err := st.SetProjectReviewer(ctx, "pawly", "opus", tc.stored); err != nil {
			t.Fatal(err)
		}
		if ps, _ := st.Projects(ctx); len(ps) != 1 || ps[0].ReviewModel != "opus" || ps[0].RoundsOfReview() != tc.rounds {
			t.Errorf("stored %d: %+v, want %d rounds", tc.stored, ps, tc.rounds)
		}
	}
	if err := st.SetProjectReviewer(ctx, "nope", "", 0); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("unknown project: got %v, want ErrNotFound", err)
	}
}

func TestSetProjectFinishCheck(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Project(ctx, "pawly"); p.FinishCheck != "" || p.FinishCheckSet {
		t.Errorf("a new project: %q set=%v, want the default", p.FinishCheck, p.FinishCheckSet)
	}
	if err := st.SetProjectFinishCheck(ctx, "pawly", "make check", true); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Project(ctx, "pawly"); p.FinishCheck != "make check" || !p.FinishCheckSet {
		t.Errorf("Project: %q set=%v", p.FinishCheck, p.FinishCheckSet)
	}
	if err := st.SetProjectFinishCheck(ctx, "pawly", "", true); err != nil {
		t.Fatal(err)
	}
	if ps, _ := st.Projects(ctx); len(ps) != 1 || ps[0].FinishCheck != "" || !ps[0].FinishCheckSet {
		t.Errorf("turned off: %+v", ps)
	}
	if err := st.SetProjectFinishCheck(ctx, "pawly", "ignored", false); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Project(ctx, "pawly"); p.FinishCheck != "" || p.FinishCheckSet {
		t.Errorf("back to the default: %q set=%v", p.FinishCheck, p.FinishCheckSet)
	}
	if err := st.SetProjectFinishCheck(ctx, "nope", "x", true); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("unknown project: got %v, want ErrNotFound", err)
	}
}

func TestSetProjectBranchPrefix(t *testing.T) {
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	if err := st.AddProject(ctx, state.Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"thiago/agentbox/", ""} {
		if err := st.SetProjectBranchPrefix(ctx, "pawly", prefix); err != nil {
			t.Fatalf("SetProjectBranchPrefix(%q): %v", prefix, err)
		}
		if p, _ := st.Project(ctx, "pawly"); p.BranchPrefix != prefix {
			t.Errorf("after SetProjectBranchPrefix(%q): BranchPrefix = %q", prefix, p.BranchPrefix)
		}
	}
	if err := st.SetProjectBranchPrefix(ctx, "pawly", "a..b/"); err == nil {
		t.Error("SetProjectBranchPrefix(a..b/) succeeded")
	}
	if err := st.SetProjectBranchPrefix(ctx, "nope", "x/"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("unknown project: got %v, want ErrNotFound", err)
	}
}
