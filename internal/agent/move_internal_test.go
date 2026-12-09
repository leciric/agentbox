package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeProjectDir(t *testing.T) {
	for dir, want := range map[string]string{
		"/workspace": "-workspace",
		"/home/dev/.local/share/agentbox/worktrees/hello-stack/agent-01": "-home-dev--local-share-agentbox-worktrees-hello-stack-agent-01",
		"/w/my_project.v2": "-w-my-project-v2",
	} {
		if got := ClaudeProjectDir(dir); got != want {
			t.Errorf("ClaudeProjectDir(%q) = %q, want %q", dir, got, want)
		}
	}
}

// A moved session's transcript names the new worktree wherever it named the
// old one, but not a longer name that starts like it.
func TestRewritePaths(t *testing.T) {
	in := `{"cwd":"/w/agent-1","tool":"Read /w/agent-1/main.go","x":"/w/agent-10/a","y":"cd /w/agent-1 && ls","z":"/w/agent-1"}` + "\n/w/agent-1"
	want := `{"cwd":"/workspace","tool":"Read /workspace/main.go","x":"/w/agent-10/a","y":"cd /workspace && ls","z":"/workspace"}` + "\n/workspace"
	if got := string(rewritePaths([]byte(in), "/w/agent-1/", "/workspace")); got != want {
		t.Errorf("rewritePaths =\n%s\nwant\n%s", got, want)
	}
}

func TestCopySessionDir(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "projects", "-workspace")
	if err := os.MkdirAll(filepath.Join(src, "abc", "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"abc.jsonl":                 `{"cwd":"/w/agent-1"}`,
		"abc/subagents/agent.jsonl": `{"file":"/w/agent-1/x.go"}`,
		"notes.txt":                 "/w/agent-1 stays",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := copySessionDir(src, dst, "/w/agent-1", "/workspace"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"abc.jsonl":                 `{"cwd":"/workspace"}`,
		"abc/subagents/agent.jsonl": `{"file":"/workspace/x.go"}`,
		"notes.txt":                 "/w/agent-1 stays",
	} {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "link")); !os.IsNotExist(err) {
		t.Errorf("a symlink was copied: %v", err)
	}
}
