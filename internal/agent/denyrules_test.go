package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

func denyOf(t *testing.T, settings []byte) []string {
	t.Helper()
	var s struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		t.Fatalf("%v: %s", err, settings)
	}
	return s.Permissions.Deny
}

// The deny rules go into a settings.json AgentBox has already written to
// beside whatever else it has — the user's own deny and allow rules, the
// hooks, the model — and come out again, only them, when the project turns
// them off.
func TestWithDenyRules(t *testing.T) {
	t.Parallel()
	existing := []byte(`{
  "model": "opus",
  "permissions": {"allow": ["Bash(npm test)"], "deny": ["Bash(rm -rf /)", "Bash(git clean *)"], "defaultMode": "default"},
  "hooks": {"PreToolUse": []}
}`)
	on, err := withClaudeSettings(existing, withHeavyHooks, withDenyRules(true))
	if err != nil {
		t.Fatal(err)
	}
	deny := denyOf(t, on)
	if deny[0] != "Bash(rm -rf /)" {
		t.Errorf("the user's own rule moved: %v", deny)
	}
	for _, rule := range DenyRules {
		if n := slices.Index(deny, rule); n < 0 {
			t.Errorf("%s isn't denied: %v", rule, deny)
		}
	}
	if len(deny) != len(DenyRules)+1 {
		t.Errorf("a rule is there twice: %v", deny)
	}
	for _, want := range []string{`"model": "opus"`, `"Bash(npm test)"`, `"defaultMode": "default"`, HeavyHookCommand} {
		if !strings.Contains(string(on), want) {
			t.Errorf("lost %s:\n%s", want, on)
		}
	}
	if again, err := withDenyRules(true)(on); err != nil || again != nil {
		t.Errorf("merging the rules again changed the file: %v %s", err, again)
	}

	off, err := withDenyRules(false)(on)
	if err != nil {
		t.Fatal(err)
	}
	if deny := denyOf(t, off); !slices.Equal(deny, []string{"Bash(rm -rf /)"}) {
		t.Errorf("turned off, deny is %v", deny)
	}
	if !strings.Contains(string(off), "Bash(npm test)") || !strings.Contains(string(off), HeavyHookCommand) {
		t.Errorf("turning them off lost something else:\n%s", off)
	}

	// From nothing, and back to nothing.
	fresh, err := withDenyRules(true)(nil)
	if err != nil || len(denyOf(t, fresh)) != len(DenyRules) {
		t.Fatalf("from no file: %v %s", err, fresh)
	}
	if empty, err := withDenyRules(false)(fresh); err != nil || strings.Contains(string(empty), "permissions") {
		t.Errorf("an empty permissions was left behind: %v %s", err, empty)
	}
	if none, err := withDenyRules(false)([]byte(`{"model":"opus"}`)); err != nil || none != nil {
		t.Errorf("turning off rules that aren't there changed the file: %v %s", err, none)
	}

	for _, bad := range []string{`[]`, `{"permissions": []}`, `{"permissions": {"deny": "Bash(x)"}}`} {
		if _, err := withDenyRules(true)([]byte(bad)); err == nil {
			t.Errorf("%s was overwritten rather than refused", bad)
		}
	}
}

// The .env rules keep the files that hold secrets from an agent and leave the
// templates a project is set up from readable: what each pattern matches is
// up to Claude Code, so this only checks the list names the right files.
func TestDenyRulesNameSecretsNotTemplates(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"Bash(git reset --hard *)", "Bash(git clean *)", "Bash(git checkout -- *)", "Bash(git restore *)", "Bash(git stash drop *)", "Bash(gh pr merge *)", "Read(**/.env)", "Read(**/.env.local)", "Read(**/.envrc)", "Read(**/.env.production)"} {
		if !slices.Contains(DenyRules, want) {
			t.Errorf("%s isn't among the deny rules", want)
		}
	}
	for _, rule := range DenyRules {
		if strings.Contains(rule, "example") || strings.Contains(rule, "sample") || strings.Contains(rule, "template") || rule == "Read(**/.env.*)" {
			t.Errorf("%s would hide a template", rule)
		}
	}
}

// An autonomous Claude Code agent's terminal runs in auto mode, unless its
// chat's stored mode is full access, by value or by its project's kind.
func TestTerminalMode(t *testing.T) {
	t.Parallel()
	store, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	m := &Manager{Creds: credentials.Store{Dir: t.TempDir()}, Store: store}
	m.User.Name = "dev"
	ctx := context.Background()
	for _, c := range []struct {
		name       string
		autonomous bool
		stored     map[string]string
		want, not  string
	}{
		{name: "autonomous", autonomous: true, want: "claude --permission-mode auto", not: "--dangerously-skip-permissions"},
		{name: "asks", want: "claude", not: "--permission-mode"},
		{name: "bypass chosen", autonomous: true, stored: map[string]string{"mode": "bypassPermissions"}, want: "claude --dangerously-skip-permissions", not: "--permission-mode"},
		{name: "project full access", autonomous: true, stored: map[string]string{state.ChatOptionModeKind: "full_access"}, want: "claude --dangerously-skip-permissions", not: "--permission-mode"},
		{name: "auto chosen", autonomous: true, stored: map[string]string{"mode": "auto"}, want: "claude --permission-mode auto", not: "--dangerously-skip-permissions"},
	} {
		a := claudeAgent("")
		a.Name = "agent-" + strings.ReplaceAll(c.name, " ", "-")
		a.Autonomous = c.autonomous
		if c.stored != nil {
			if err := store.SaveChat(ctx, a.Project, a.Name, state.Chat{Options: c.stored}); err != nil {
				t.Fatal(err)
			}
		}
		window, err := m.toolWindowScript(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(window, c.want) || strings.Contains(window, c.not) {
			t.Errorf("%s: the terminal runs\n%s", c.name, window)
		}
	}
}

// A project's setting decides whether its agents get the rules, and a project
// that can't be read gets them.
func TestDenyRulesFollowTheProject(t *testing.T) {
	t.Parallel()
	store, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if err := store.AddProject(ctx, state.Project{Name: "sai", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Store: store}
	a := claudeAgent("")
	if !m.denyRulesOn(ctx, a) {
		t.Error("a new project's agents don't get the deny rules")
	}
	if err := store.SetProjectDenyRules(ctx, "sai", false); err != nil {
		t.Fatal(err)
	}
	if m.denyRulesOn(ctx, a) {
		t.Error("turned off, the project's agents still get them")
	}
	if p, _ := store.Project(ctx, "sai"); !p.DenyRulesOff {
		t.Error("the setting wasn't stored")
	}
	a.Project = "gone"
	if !m.denyRulesOn(ctx, a) {
		t.Error("an agent of a project that can't be read goes without them")
	}
}
