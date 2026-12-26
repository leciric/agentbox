package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

func TestFlagged(t *testing.T) {
	got := flagged([]gitrepo.ChangedFile{
		{Path: "main.go"},
		{Path: ".claude/settings.json", Added: true},
		{Path: ".github/workflows/ci.yml"},
	})
	if len(got) != 2 || got[0].Path != ".claude/settings.json" || !got[0].Added || got[0].Kind != "ai-tool" || got[1].Kind != "ci" || got[1].Added {
		t.Fatalf("flagged = %+v", got)
	}
	notice := finishNotice(api.AgentEvent{Agent: "a-1", Flagged: got})
	for _, want := range []string{"AI Hulud", ".claude/settings.json (added)", ".github/workflows/ci.yml (changed)", "justifies"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%s", want, notice)
		}
	}
	if n := finishNotice(api.AgentEvent{Agent: "a-1"}); strings.Contains(n, "AI Hulud") {
		t.Errorf("a finish with nothing flagged warns: %s", n)
	}
}

// The base moved on with workflow changes and the agent merged it into its
// branch: only the agent's own file is flagged, with or without a pull
// request, and never what the start commit would have shown.
func TestFlaggedFilesIgnoreWhatTheBaseMergedIn(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("README.md")
	git("add", "-A")
	git("commit", "-qm", "start")
	start := git("rev-parse", "HEAD")
	git("checkout", "-qb", "agent")
	write("connect/a.go")
	git("add", "-A")
	git("commit", "-qm", "work")
	git("checkout", "-q", "main")
	write(".github/workflows/ci.yml")
	write(".github/workflows/release.yml")
	git("add", "-A")
	git("commit", "-qm", "main moves on")
	git("checkout", "-q", "agent")
	git("merge", "-q", "--no-edit", "main")

	a := state.Agent{Worktree: dir, BaseRef: "main", BaseCommit: start}
	if got, _ := flaggedFilesOf(a, nil); len(got) != 0 {
		t.Errorf("no PR: flagged %+v, want none", got)
	}
	if got, _ := flaggedFilesOf(a, &api.PullRequest{BaseBranch: "main"}); len(got) != 0 {
		t.Errorf("PR on main: flagged %+v, want none", got)
	}
	// The agent's own workflow change is still flagged.
	write(".github/workflows/own.yml")
	git("add", "-A")
	git("commit", "-qm", "own workflow")
	got, _ := flaggedFilesOf(a, &api.PullRequest{BaseBranch: "main"})
	if len(got) != 1 || got[0].Path != ".github/workflows/own.yml" || !got[0].Added {
		t.Errorf("flagged %+v, want only .github/workflows/own.yml", got)
	}
}
