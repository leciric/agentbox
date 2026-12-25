package gitrepo_test

import (
	"os/exec"
	"testing"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// TestUnfinished leaves a worktree on each operation's conflict, as an agent
// that gave up would, and reads which from the files alone.
func TestUnfinished(t *testing.T) {
	testutil.GitEnv(t)
	for _, op := range []string{"rebase", "merge", "cherry-pick"} {
		t.Run(op, func(t *testing.T) {
			repo, wt := localRepo(t)
			commit(t, wt, "a.txt", "agent\n", "agent's work")
			commit(t, repo.Root, "a.txt", "user\n", "user's work")
			if got, _ := gitrepo.Unfinished(wt); got != "" {
				t.Fatalf("Unfinished() before = %q", got)
			}
			start := time.Now()
			if out, err := exec.Command("git", "-C", wt, op, "main").CombinedOutput(); err == nil {
				t.Fatalf("git %s didn't stop on the conflict: %s", op, out)
			}
			got, since := gitrepo.Unfinished(wt)
			if got != op || since.Before(start.Add(-time.Minute)) {
				t.Errorf("Unfinished() = %q since %v, want %q", got, since, op)
			}
			testutil.Git(t, wt, op, "--abort")
			if got, _ := gitrepo.Unfinished(wt); got != "" {
				t.Errorf("Unfinished() after --abort = %q", got)
			}
		})
	}
	repo, _ := localRepo(t)
	for _, dir := range []string{"", repo.Root, t.TempDir()} {
		if got, _ := gitrepo.Unfinished(dir); got != "" {
			t.Errorf("Unfinished(%q) = %q", dir, got)
		}
	}
}
