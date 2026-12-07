package gitrepo

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// What bringing a destroyed agent back reads from git (agent.FindRestorePoint).

// Remotes lists the repository's remotes, origin first and the rest by name.
func (r Repo) Remotes() ([]string, error) {
	out, err := run(r.Root, "remote")
	if err != nil {
		return nil, err
	}
	remotes := strings.Fields(out)
	slices.SortStableFunc(remotes, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "origin":
			return -1
		case b == "origin":
			return 1
		}
		return strings.Compare(a, b)
	})
	return remotes, nil
}

// RemoteURL is the URL remote fetches from, "" when it has none.
func (r Repo) RemoteURL(remote string) string {
	out, _ := run(r.Root, "remote", "get-url", "--", remote)
	return out
}

// AddWorktreeOn creates a worktree at path on branch, which exists already,
// locked with reason (see AddWorktree): the branch is checked out as it is,
// not made again.
func (r Repo) AddWorktreeOn(path, branch, reason string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	defer r.lockWorktrees()()
	_, err := run(r.Root, "worktree", "add", "--quiet", "--lock", "--reason", reason, path, branch)
	return err
}

// MoveBranch points branch at commit, only if it is still at from: a
// fast-forward the caller has checked, which a branch moved meanwhile refuses.
func (r Repo) MoveBranch(branch, commit, from string) error {
	_, err := run(r.Root, "update-ref", "refs/heads/"+branch, commit, from)
	return err
}

// SnapshotDir records the files of dir, a copy of a worktree git no longer
// knows (one moved to the worktree trash, whose entry git pruned), as a commit
// on parent with message: tracked and untracked files, ignored ones left out
// by dir's own .gitignore files, as SnapshotWorktree takes them. It never
// touches dir.
func (r Repo) SnapshotDir(dir, parent, message string) (string, error) {
	gitDir, err := run(r.Root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "agentbox-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + dir, "GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	if _, err := output(dir, env, "read-tree", parent); err != nil {
		return "", err
	}
	if _, err := output(dir, env, "add", "--all", "--", "."); err != nil {
		return "", err
	}
	tree, err := output(dir, env, "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := output(r.Root, snapshotIdentity, "commit-tree", strings.TrimSpace(tree), "-p", parent, "-m", message)
	return strings.TrimSpace(commit), err
}

// SameTree reports whether two commits hold the very same files.
func (r Repo) SameTree(a, b string) bool {
	ta, err1 := run(r.Root, "rev-parse", a+"^{tree}")
	tb, err2 := run(r.Root, "rev-parse", b+"^{tree}")
	return err1 == nil && err2 == nil && ta == tb
}

// CommitSubject is a commit's first line, "" when it can't be read.
func (r Repo) CommitSubject(commit string) string {
	out, _ := run(r.Root, "log", "-1", "--format=%s", commit)
	return out
}
