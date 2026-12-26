package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// The base branch may move while an agent's machine is made, after its files
// were copied. What the newer base doesn't ignore, against info/exclude too,
// mustn't stay where the agent could commit it, and what it has itself is its.
func TestFilesGivenBeforeTheBaseMovedAreLookedAtAgain(t *testing.T) {
	inc, pushed := recordingIncus(t, oneRunningAgent)
	f := setup(t, inc)
	root := f.repo.Root
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(root, ".gitignore", ".env\n.env.*\n")
	testutil.Git(t, root, "add", ".gitignore")
	testutil.Git(t, root, "commit", "-qm", "ignore")
	remote := filepath.Join(t.TempDir(), "remote.git")
	testutil.Git(t, root, "clone", "--quiet", "--bare", root, remote)
	testutil.Git(t, root, "remote", "add", "origin", remote)
	testutil.Git(t, root, "fetch", "--quiet", "origin")
	testutil.Git(t, root, "branch", "--quiet", "--set-upstream-to=origin/main", "main")
	other := filepath.Join(t.TempDir(), "other")
	testutil.Git(t, root, "clone", "--quiet", remote, other)
	write(other, ".gitignore", ".env\n.env.*\n!.env.shown\n!.env.example\n")
	write(other, ".env.example", "theirs\n")
	write(other, ".env.theirs", "theirs\n")
	testutil.Git(t, other, "add", "-A")
	testutil.Git(t, other, "add", "-f", ".env.theirs")
	testutil.Git(t, other, "commit", "--quiet", "-m", "bring two back")
	testutil.Git(t, other, "push", "--quiet", "origin", "main")
	tip := testutil.Git(t, other, "rev-parse", "HEAD")
	for _, name := range []string{".env", ".env.shown", ".env.example", ".env.theirs"} {
		write(root, name, "SECRET="+name+"\n")
	}

	a, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", CopyEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.BaseCommit != tip {
		t.Fatalf("the agent started at %s, want the moved base %s", a.BaseCommit, tip)
	}
	if got, err := os.ReadFile(filepath.Join(a.Worktree, ".env")); err != nil || string(got) != "SECRET=.env\n" {
		t.Errorf(".env = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(a.Worktree, ".env.shown")); err == nil {
		t.Errorf("a file the new base doesn't ignore stayed: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(a.Worktree, ".env.example")); string(got) != "theirs\n" {
		t.Errorf(".env.example = %q, want the branch's own", got)
	}
	if dirty := testutil.Git(t, a.Worktree, "status", "--porcelain"); dirty != "" {
		t.Errorf("the worktree isn't clean:\n%s", dirty)
	}
	if given, _, err := f.st.AgentGivenFiles(context.Background(), a.Project, a.Name); err != nil || !slices.Equal(given, []string{".env"}) {
		t.Errorf("recorded as given: %v, %v", given, err)
	}
	// Its first brief says what it has of those, not what was copied before the
	// base moved.
	told := everythingIn(t, pushed, a.Instance)
	_, list, found := strings.Cut(told, "were copied from the main checkout")
	list, _, _ = strings.Cut(list, "\n## ")
	if !found || !strings.Contains(list, "`.env`") || strings.Contains(list, ".env.theirs") || strings.Contains(list, ".env.shown") {
		t.Errorf("its brief lists as copied:\n%s", list)
	}
}

// An agent for a stranger's pull request gets none of the project's ignored
// files, .env or listed in a .worktreeinclude (the fork's branch has one of
// its own here), and nor does a copy of it.
func TestAnUntrustedAgentGetsNoIgnoredFiles(t *testing.T) {
	ctx := context.Background()
	for _, untrusted := range []*api.UntrustedPull{nil, stranger} {
		f, files := untrustedProject(t)
		root := f.repo.Root
		write := func(name, content string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(".gitignore", ".env\n*.key\n")
		write(".worktreeinclude", "*.key\n")
		testutil.Git(t, root, "add", ".gitignore", ".worktreeinclude")
		testutil.Git(t, root, "commit", "-qm", "ask for keys")
		write("deploy.key", "KEY=deploy-secret\n")
		testutil.Git(t, root, "branch", "-f", "fork-with-keys", "main")

		a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", From: "fork-with-keys", CopyEnv: true, Untrusted: untrusted})
		if err != nil {
			t.Fatal(err)
		}
		check := func(what string, a state.Agent) {
			t.Helper()
			for _, name := range []string{".env", "deploy.key"} {
				_, err := os.Lstat(filepath.Join(a.Worktree, name))
				if (err == nil) != (untrusted == nil) {
					t.Errorf("untrusted %v, %s: %s in its folder: %v", untrusted != nil, what, name, err)
				}
			}
			given, known, err := f.st.AgentGivenFiles(ctx, a.Project, a.Name)
			if err != nil || !known || (len(given) > 0) != (untrusted == nil) {
				t.Errorf("untrusted %v, %s: recorded as given %v, %v", untrusted != nil, what, given, err)
			}
			stored, err := f.st.Agent(ctx, a.Project, a.Name)
			if err != nil || stored.NoFiles != (untrusted != nil) {
				t.Errorf("untrusted %v, %s: NoFiles = %v, %v", untrusted != nil, what, stored.NoFiles, err)
			}
			if untrusted != nil && strings.Contains(everythingIn(t, files, a.Instance), "deploy.key") {
				t.Errorf("%s: its machine is told of the files", what)
			}
		}
		check("made", a)
		copied, err := f.m.Fork(ctx, a, agent.ForkOptions{Name: "agent-02"})
		if err != nil {
			t.Fatal(err)
		}
		check("copied", copied)
	}
}
