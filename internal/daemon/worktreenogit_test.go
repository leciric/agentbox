package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"agentbox/internal/state"
)

// A worktree that lost its .git has changes nobody can tell: an error, never
// "none", which the sweeps would take for an agent with nothing to lose. No
// git runs to find that out, as every poll asks again.
func TestAWorktreeWithoutGitIsAnErrorAndRunsNoGit(t *testing.T) {
	worktree := t.TempDir()
	if err := os.WriteFile(filepath.Join(worktree, "work.txt"), []byte("unsaved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(t.TempDir(), "ran")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"$@\" >> \"$GIT_RAN\"\nexit 128\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_RAN", ran)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a := state.Agent{Project: "p", Name: "agent-01", Worktree: worktree, BaseRef: "main", BaseCommit: "0123456789abcdef0123456789abcdef01234567"}
	if out, err := measureChanges(a); err == nil {
		t.Errorf("measureChanges = %+v, want an error", out)
	}
	if out, err := measureIdleChanges(a, "main"); err == nil {
		t.Errorf("measureIdleChanges = %+v, want an error", out)
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("git ran:\n%s", b)
	}
}
