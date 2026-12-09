//go:build linux

package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agentbox/internal/runnerapi"
)

func TestUnreadableOnly(t *testing.T) {
	for msg, want := range map[string]bool{
		"git add: exit status 1: error: open(\"core.1\"): Permission denied\nerror: unable to index file 'core.1'": true,
		"git add: exit status 128: fatal: not a git repository":                                                    false,
		"git add: exit status 1: error: open(\"a\"): Permission denied\nfatal: boom":                               false,
		"git add: exit status 1: ": false,
	} {
		if got := unreadableOnly(errors.New(msg)); got != want {
			t.Errorf("unreadableOnly(%q) = %v, want %v", msg, got, want)
		}
	}
}

// An unreadable stray file (a root-owned core dump) is left out of the work in
// progress rather than failing it.
func TestWipTreeSkipsUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	ws := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = ws
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(ws, "core.32")
	if err := os.WriteFile(core, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(core, 0); err != nil {
		t.Fatal(err)
	}
	r := &runner{cfg: Config{Workspace: ws}}
	tree, err := r.wipTree(context.Background(), runnerapi.Setup{})
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command("git", "ls-tree", "--name-only", tree)
	c.Dir = ws
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "a.txt\n" {
		t.Errorf("tree has %q, want only a.txt", out)
	}
}
