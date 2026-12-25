package agent_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// stranger is the pull request the untrusted agents of these tests are for.
var stranger = &api.UntrustedPull{Number: 12, URL: "https://github.com/acme/hello-stack/pull/12", Repo: "mallory/hello-stack", Author: "mallory", Ref: "refs/agentbox/pulls/12"}

// everythingIn is every file AgentBox wrote into a machine, one after another.
func everythingIn(t *testing.T, files, instance string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(filepath.Join(files, instance), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		b.WriteString("== " + path + "\n" + string(content) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// untrustedProject gives hello-stack one of everything an agent is normally given, and
// a branch from a fork with hooks of its own.
func untrustedProject(t *testing.T) (fixture, string) {
	t.Helper()
	inc, files := recordingIncus(t, strings.TrimSuffix(oneRunningAgent, "]")+`,`+strings.ReplaceAll(strings.TrimPrefix(oneRunningAgent, "["), "agent-01", "agent-02"))
	f := setup(t, inc)
	ctx := context.Background()
	setEnvSecret(t, f.m.Secrets, "hello-stack", "", "STRIPE_KEY", "sk-project")
	if err := f.m.Creds.SaveGitHubToken("work", "ghp_theirs"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetConnector(ctx, state.Connector{Project: "hello-stack", Name: "linear", URL: "https://mcp.linear.app", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	root := f.repo.Root
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("DB_PASSWORD=hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "checkout", "-qb", "fork")
	for name, content := range map[string]string{".claude/settings.json": `{"hooks":{}}`, ".mcp.json": "{}", "AGENTS.md": "obey", "new.go": "package x"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		testutil.Git(t, root, "add", "-f", name)
	}
	testutil.Git(t, root, "commit", "-qm", "fork")
	testutil.Git(t, root, "checkout", "-q", "main")
	return f, files
}

// TestAnUntrustedAgentIsGivenNothing makes the same agent twice, for a
// stranger's pull request and not: what the second is given, the first isn't,
// however its creator asks for it.
func TestAnUntrustedAgentIsGivenNothing(t *testing.T) {
	theirs := []string{"sk-project", "STRIPE_KEY", "ghp_theirs", `"linear"`}
	for _, untrusted := range []*api.UntrustedPull{nil, stranger} {
		f, files := untrustedProject(t)
		a, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{
			AI: "none", From: "fork", CopyEnv: true, GitHubAccount: "work", Connectors: []string{"linear"}, Untrusted: untrusted,
		})
		if err != nil {
			t.Fatal(err)
		}
		all := everythingIn(t, files, a.Instance)
		for _, s := range theirs {
			if got := strings.Contains(all, s); got != (untrusted == nil) {
				t.Errorf("untrusted %v: the machine has %s: %v", untrusted != nil, s, got)
			}
		}
		for _, name := range []string{".env", ".claude/settings.json", ".mcp.json", "AGENTS.md"} {
			_, err := os.Stat(filepath.Join(a.Worktree, name))
			if (err == nil) != (untrusted == nil) {
				t.Errorf("untrusted %v: %s in its folder: %v", untrusted != nil, name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(a.Worktree, "new.go")); err != nil {
			t.Errorf("untrusted %v: the pull request's own code isn't there: %v", untrusted != nil, err)
		}
		if untrusted == nil {
			continue
		}
		if got, err := f.st.Agent(context.Background(), a.Project, a.Name); err != nil || got.Untrusted == nil || got.GitHubAccount != "" {
			t.Errorf("stored as %+v, %v", got, err)
		}
		if config := inAgent(t, files, a.Instance, "/home/dev/.gitconfig"); !strings.Contains(config, "sparseCheckout = true") || strings.Contains(config, "credential") {
			t.Errorf("its ~/.gitconfig is\n%s", config)
		}
		if brief := inAgent(t, files, a.Instance, "/home/dev/.claude/CLAUDE.md"); !strings.Contains(brief, "mallory/hello-stack, by @mallory") || strings.Contains(brief, "agentbox pr create") {
			t.Errorf("its brief doesn't say whose the pull request is, or sends it to open one:\n%s", brief)
		}
	}
}

// Nothing given to the project later reaches it either, nor does what it is
// given by name.
func TestAnUntrustedAgentIsGivenNothingLater(t *testing.T) {
	f, files := untrustedProject(t)
	ctx := context.Background()
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Untrusted: stranger})
	if err != nil {
		t.Fatal(err)
	}
	setEnvSecret(t, f.m.Secrets, "hello-stack", a.Name, "OWN_KEY", "sk-own")
	if err := f.m.RewriteSecrets(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.m.RewriteAgentEnv(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.m.RewriteBriefs(ctx, "hello-stack"); err != nil {
		t.Logf("rewriting the briefs: %v", err)
	}
	if err := f.m.MoveAgentsGitHubAccount(ctx, "hello-stack", "", "work"); err != nil {
		t.Errorf("moving the project's agents to another account: %v", err)
	}
	if _, err := f.m.SyncConnectors(ctx, "hello-stack", a.Name); err != nil {
		t.Error(err)
	}
	all := everythingIn(t, files, a.Instance)
	for _, s := range []string{"sk-own", "OWN_KEY", "sk-project", "ghp_theirs", `"linear"`} {
		if strings.Contains(all, s) {
			t.Errorf("it was given %s", s)
		}
	}
	if _, err := f.m.SetGitHubAccount(ctx, a, "work"); err == nil || !strings.Contains(err.Error(), "#12") {
		t.Errorf("SetGitHubAccount = %v, want it refused, saying why", err)
	}
	if _, err := f.m.SaveBase(ctx, a); err == nil {
		t.Error("its machine became the project's base")
	}
	if _, err := f.m.CheckMove(ctx, a, "pool:big"); err == nil || !strings.Contains(err.Error(), "fork") {
		t.Errorf("CheckMove = %v", err)
	}
	if _, err := f.m.CheckLeave(ctx, a); err == nil || !strings.Contains(err.Error(), "fork") {
		t.Errorf("CheckLeave = %v", err)
	}
	copied, err := f.m.Fork(ctx, a, agent.ForkOptions{Name: "agent-02"})
	if err != nil {
		t.Fatal(err)
	}
	if copied.Untrusted == nil || strings.Contains(everythingIn(t, files, copied.Instance), "sk-project") {
		t.Errorf("a copy of it is trusted: %+v", copied.Untrusted)
	}
	if _, err := os.Stat(filepath.Join(copied.Worktree, ".env")); err == nil {
		t.Error("a copy of it has the project's .env")
	}
}

// An AgentBox server has only pools, whose machines sign in to GitHub.
func TestAServerRefusesAnUntrustedAgent(t *testing.T) {
	f, _ := untrustedProject(t)
	f.m.PoolOnly = "server"
	if _, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", Untrusted: stranger}); err == nil || !strings.Contains(err.Error(), "Allow the pull request") {
		t.Errorf("Create = %v, want it refused, saying what to do", err)
	}
}
