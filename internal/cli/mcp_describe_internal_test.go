package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

func has(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestDescribeIssues(t *testing.T) {
	has(t, describeIssues(api.ProjectIssues{NoOrigin: true}), "no origin remote")
	has(t, describeIssues(api.ProjectIssues{NonGitHubRemote: "gitlab.com/x"}), "(gitlab.com/x) isn't a GitHub repository")
	has(t, describeIssues(api.ProjectIssues{GitHubError: &api.GitHubError{Message: "rate limited"}}), "Couldn't read this project's GitHub issues: rate limited")

	got := describeIssues(api.ProjectIssues{GitHub: "o/r", PickUpIssues: true, Label: "agent", Issues: []api.Issue{
		{Number: 1, Title: "plain"},
		{Number: 2, Title: "busy", Labels: []api.Label{{Name: "bug"}, {Name: "ui"}}, Comments: 3,
			Handed: &api.IssueHandoff{Agent: "p/a1", Status: "running", PullRequest: &api.IssuePullRequest{Number: 9, State: "open"}}},
		{Number: 3, Title: "making", Handed: &api.IssueHandoff{Job: "j7"}},
		{Number: 4, Title: "old", Handed: &api.IssueHandoff{Agent: "p/a2", Retired: true}},
	}})
	has(t, got, "Open issues of o/r (4)", `open issues labelled "agent" get an agent by themselves`,
		"- #1 plain\n", "- #2 busy [bug, ui], 3 comment(s); with p/a1 (running), pull request #9 open",
		"its agent is being made (job j7)", "was handed to p/a2, since retired")
	has(t, describeIssues(api.ProjectIssues{GitHub: "o/r"}), "Picking up labelled issues is off")
}

func TestDescribeRememberedVariants(t *testing.T) {
	has(t, describeRemembered(api.Memory{ID: "m1"}, ""), "Remembered as m1. search_memory finds it, for you and for every agent of this project.")
	has(t, describeRemembered(api.Memory{ID: "m1", Global: true}, ""), "every project's chat and agents")
	has(t, describeRemembered(api.Memory{ID: "m1"}, "m0"), "replacing m0")
	has(t, describeRemembered(api.Memory{ID: "m1", HeldSupersede: "m0"}, "m0"), "beside m0 rather than replacing it", "recorded for the user to settle")
	has(t, describeRemembered(api.Memory{ID: "m1", Similar: []api.SimilarMemory{{ID: "m5", Title: "t"}}}, ""), "Similar memories already exist: m5 (t)", "pass supersedes")
	many := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	has(t, describeRemembered(api.Memory{ID: "m1", Loss: &api.MemoryLoss{Old: "m0", Tokens: many}}, ""), "Note: it leaves out a, b, c, d, e, f, g, h, and 2 more, which m0 said.")
	has(t, describeRemembered(api.Memory{ID: "m1", Loss: &api.MemoryLoss{Old: "m0", Tokens: []string{"x"}, Held: true}}, "m0"), "m0 was NOT superseded", "leaves out x")
	if confirmed(0) != "" || confirmed(1) != ", said 1 more time" || confirmed(3) != ", said 3 more times" {
		t.Error("confirmed")
	}
}

func TestDescribeToolAccounts(t *testing.T) {
	if describeToolAccounts(nil, api.Project{}) != "" {
		t.Error("none should say nothing")
	}
	accounts := []api.ToolAccount{
		{Tool: "codex", Name: "work", Default: true},
		{Tool: "codex", Name: "old", Expired: true},
		{Tool: "opencode", Provider: "openai", Name: "o1"},
		{Tool: "gemini", Name: "g1"},
		{Tool: "cursor", Name: "hidden"},
	}
	p := api.Project{CodexAccount: "old", AllowedAccounts: map[string][]string{"cursor": {"other"}}}
	got := describeToolAccounts(accounts, p)
	has(t, got, "- Codex: work (machine default)", "- Codex: old (this project's account, expired: can't be used)", "- OpenCode (openai): o1", "- Gemini CLI: g1")
	if strings.Contains(got, "hidden") {
		t.Errorf("a disallowed account was listed:\n%s", got)
	}
}

func TestDescribeSkillsAndWorkingAndThreads(t *testing.T) {
	has(t, describeSkills(nil), "There are no skills yet")
	on := true
	list := []api.Skill{{Name: "a", Description: "does  a\nthing", Enabled: true, Active: &on}, {Name: "b"}}
	has(t, describeSkills(list), "- a (on here, on AgentBox-wide): does a thing", "- b (off here, off AgentBox-wide)")
	has(t, describeSkill(api.SkillDetail{Skill: list[0], Files: []api.SkillFile{{Path: "SKILL.md", Content: "# body"}, {Path: "x.sh", Size: 2048}}}),
		"a (on here, on AgentBox-wide)", "# body", "Other files:", "- x.sh (")
	if got := describeSkill(api.SkillDetail{Skill: list[1]}); strings.Contains(got, "Other files") {
		t.Error(got)
	}

	has(t, describeWorking(api.WorkingMemory{}), "Nothing recorded")
	has(t, describeWorking(api.WorkingMemory{Goal: "g", CurrentTask: "t", Sessions: map[string]string{"b": "2", "a": "1"}, ActiveAgents: []string{"x", "y"}, Blockers: []string{"bl"}, Notes: "n"}),
		"Goal: g\nNow: t\nIn the a session: 1\nIn the b session: 2\nOn it: x, y\nBlocked: bl\nNotes: n")

	has(t, describeProjectThreads(nil), "No threads")
	got := describeProjectThreads([]api.ProjectThread{
		{ID: "t1", Project: "web", Kind: state.ThreadAlign, Topic: "api", Status: state.ThreadSettled, Messages: 1, Summary: "use REST"},
		{ID: "t2", Project: "web", Status: "open", Messages: 2, Last: &api.ProjectThreadMessage{From: "web", Text: "ping?", ExpectsReply: true}},
	})
	has(t, got, `alignment on "api", settled, 1 message`, "agreed: use REST", "t2 with web: message, open, 2 messages", "last, from web (waits on your reply): ping?")
}

func TestClipOneLineAndQueuedAgent(t *testing.T) {
	if clip("abc", 5) != "abc" || clip("héllo wörld", 5) != "héllo […]" {
		t.Error("clip")
	}
	if got := oneLine(strings.Repeat("é ", 300)); !strings.HasSuffix(got, "…") || len([]rune(got)) != 201 {
		t.Errorf("oneLine %d", len([]rune(got)))
	}
	raw, _ := json.Marshal(api.Agent{Ref: "p/a", State: state.AgentQueued})
	if a, ok := queuedAgent(api.Job{Kind: "queue", Result: raw}); !ok || a.Ref != "p/a" {
		t.Error("queued agent not found")
	}
	run, _ := json.Marshal(api.Agent{Ref: "p/a", State: "running"})
	for _, j := range []api.Job{{Kind: "create", Result: raw}, {Kind: "queue"}, {Kind: "queue", Result: run}, {Kind: "queue", Result: json.RawMessage("{")}} {
		if _, ok := queuedAgent(j); ok {
			t.Errorf("%+v taken for queued", j)
		}
	}
}

func TestProjectStateSurvivesMissingParts(t *testing.T) {
	// Every part fails: the state still names where the detail is.
	dir := t.TempDir()
	t.Setenv("AGENTBOX_SOCKET", dir+"/none.sock")
	got := projectState(context.Background(), api.NewClient(dir+"/none.sock"))
	has(t, got, "search_memory has the detail")
}
