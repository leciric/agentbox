package gitrepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/trace"
)

// git answers "no" with exit status 1: Diagnostics counted half of all
// merge-base runs as failed for it.
func TestGitSayingNoIsNoFailedSpan(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "--allow-empty", "-m", "one"}} {
		if _, err := run(root, args...); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	rec, err := trace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	trace.SetDefault(rec)
	defer trace.SetDefault(nil)
	r := Repo{Root: root}
	if r.BranchExists("nope") {
		t.Error("a branch that isn't there")
	}
	_, _ = run(root, "rev-list", "nope")
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "spans.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		failed := strings.Contains(line, `"error"`)
		if want := strings.Contains(line, "git rev-list"); failed != want {
			t.Errorf("failed = %v: %s", failed, line)
		}
	}
	if !strings.Contains(string(b), "git rev-parse") {
		t.Errorf("no span for the question: %s", b)
	}
}
