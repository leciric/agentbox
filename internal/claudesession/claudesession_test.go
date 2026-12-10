package claudesession

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A moved session's transcript names the new worktree wherever it named the
// old one, but not a longer name that starts like it.
func TestRewritePaths(t *testing.T) {
	in := `{"cwd":"/w/agent-1","tool":"Read /w/agent-1/main.go","x":"/w/agent-10/a","y":"cd /w/agent-1 && ls","z":"/w/agent-1"}` + "\n/w/agent-1"
	want := `{"cwd":"/workspace","tool":"Read /workspace/main.go","x":"/w/agent-10/a","y":"cd /workspace && ls","z":"/workspace"}` + "\n/workspace"
	if got := string(RewritePaths([]byte(in), "/w/agent-1/", "/workspace")); got != want {
		t.Errorf("RewritePaths =\n%s\nwant\n%s", got, want)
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
	if err := CopyDir(src, dst, "/w/agent-1", "/workspace"); err != nil {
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

// A session packed on one machine unpacks on another under the directory for
// its working directory there, its transcripts naming that directory, and
// only the session's own files come along.
func TestPackUnpack(t *testing.T) {
	src := filepath.Join(t.TempDir(), ProjectDir("/w/one"))
	if err := os.MkdirAll(filepath.Join(src, "abc", "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"abc.jsonl":                 `{"cwd":"/w/one","file":"/w/one/a.go"}` + "\n",
		"abc/subagents/agent.jsonl": `{"file":"/w/one/x.go"}`,
		"abc/tool-results/1.txt":    "/w/one stays",
		"other.jsonl":               "another session",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := Pack(src, "abc", "/w/one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Pack(src, "missing", "/w/one"); !os.IsNotExist(err) {
		t.Errorf("packing a missing session = %v, want not exist", err)
	}
	if _, err := Pack(src, "../abc", "/w/one"); err == nil {
		t.Error("packed a session ID that is a path")
	}

	home := t.TempDir()
	dst := filepath.Join(home, ".claude", "projects", ProjectDir("/workspace"))
	var made []string
	if err := Unpack(data, "abc", dst, "/workspace", func(p string) { made = append(made, p) }); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"abc.jsonl":                 `{"cwd":"/workspace","file":"/workspace/a.go"}` + "\n",
		"abc/subagents/agent.jsonl": `{"file":"/workspace/x.go"}`,
		"abc/tool-results/1.txt":    "/w/one stays",
	} {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "other.jsonl")); !os.IsNotExist(err) {
		t.Errorf("another session came along: %v", err)
	}
	if got := strings.Join(made, " "); !strings.Contains(got, filepath.Join(home, ".claude")+" ") || !strings.Contains(got, filepath.Join(dst, "abc.jsonl")) {
		t.Errorf("owned = %s; want every directory and file it made", got)
	}
	if err := Unpack(data, "xyz", t.TempDir(), "/workspace", nil); err == nil {
		t.Error("unpacked one session's archive as another's")
	}
	if err := Unpack([]byte("not gzip"), "abc", t.TempDir(), "/workspace", nil); err == nil {
		t.Error("unpacked garbage")
	}
}
