package gitrepo

import (
	"os"
	"path/filepath"
	"time"
)

// unfinished is what git keeps in a worktree's git directory while an
// operation waits to be carried on. A rebase comes first: one stopped on a
// conflict can have CHERRY_PICK_HEAD or MERGE_HEAD beside it, for the commit
// it is replaying.
var unfinished = []struct{ file, op string }{
	{"rebase-merge", "rebase"},
	{"rebase-apply", "rebase"},
	{"MERGE_HEAD", "merge"},
	{"CHERRY_PICK_HEAD", "cherry-pick"},
}

// Unfinished is the rebase, merge or cherry-pick a linked worktree is in the
// middle of, and since when git last wrote its state; "" when it is in none,
// or can't be read. It reads files alone, running no git, so a list of agents
// can ask on every poll.
func Unfinished(worktree string) (op string, since time.Time) {
	if worktree == "" {
		return "", time.Time{}
	}
	gitDir, err := worktreeGitDir(worktree)
	if err != nil || gitDir == "" {
		return "", time.Time{}
	}
	for _, u := range unfinished {
		if info, err := os.Stat(filepath.Join(gitDir, u.file)); err == nil {
			return u.op, info.ModTime()
		}
	}
	return "", time.Time{}
}
