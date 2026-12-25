package gitrepo

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/gitsafe"
)

// Helpers for reclaiming disk space from worktrees nobody owns any more and
// from refs kept past their use (package agent's worktreereclaim.go). None of them
// runs `git worktree prune`: the repository's .git is shared with every
// agent's machine, where a worktree's path means something else.

// ErrUnreadable is a worktree whose files git can't read: its .git pointer
// names an entry that is gone, say. What it holds can't be told from git.
var ErrUnreadable = errors.New("git can't read this worktree")

// WorktreeSaved reports whether nothing in worktree would be lost by deleting
// it: its tracked and untracked files (ignored ones aside, as every snapshot
// leaves them) are its HEAD commit's, or are exactly the snapshot commit kept
// ("" for none) on HEAD. Its commits are on its branch, which deleting the
// directory leaves alone.
func WorktreeSaved(worktree, kept string) (bool, error) {
	tree, err := worktreeTreeWith(worktree, lowOutput)
	if err != nil {
		return false, ErrUnreadable
	}
	head, err := run(worktree, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return false, ErrUnreadable
	}
	if tree == head {
		return true, nil
	}
	if kept == "" {
		return false, nil
	}
	keptTree, err := run(worktree, "rev-parse", "--verify", "--quiet", kept+"^{tree}")
	if err != nil || keptTree != tree {
		return false, nil
	}
	keptParent, err := run(worktree, "rev-parse", "--verify", "--quiet", kept+"^")
	headCommit, herr := run(worktree, "rev-parse", "HEAD")
	return err == nil && herr == nil && keptParent == headCommit, nil
}

// WorktreeEntries are the directories under the repository's
// .git/worktrees whose gitdir file names path's .git: git's record of a
// worktree at path. Usually one; none once git forgot it.
func (r Repo) WorktreeEntries(path string) []string {
	want := filepath.Join(filepath.Clean(path), ".git")
	admin := filepath.Join(r.GitDir, "worktrees")
	entries, _ := os.ReadDir(admin)
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(admin, e.Name(), "gitdir"))
		if err != nil {
			continue
		}
		if filepath.Clean(strings.TrimSpace(string(b))) == want {
			out = append(out, filepath.Join(admin, e.Name()))
		}
	}
	return out
}

// ForgetWorktree deletes git's record of the worktree at path, and only that
// one, after the directory itself has gone: what `git worktree prune` would
// do for it, without pruning anybody else's. It says how many it deleted.
func (r Repo) ForgetWorktree(path string) (int, error) {
	n := 0
	var first error
	for _, dir := range r.WorktreeEntries(path) {
		if err := os.RemoveAll(dir); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		n++
	}
	return n, first
}

// DatedRef is a ref with its commit's committer date.
type DatedRef struct {
	Name string
	At   time.Time
}

// DatedRefs lists the refs under prefix with their commits' dates.
func (r Repo) DatedRefs(prefix string) ([]DatedRef, error) {
	out, err := run(r.Root, "for-each-ref", "--format=%(committerdate:unix) %(refname)", prefix)
	if err != nil || out == "" {
		return nil, err
	}
	var refs []DatedRef
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		secs, name, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		n, _ := strconv.ParseInt(secs, 10, 64)
		refs = append(refs, DatedRef{Name: name, At: time.Unix(n, 0)})
	}
	return refs, nil
}

// GCAuto lets git repack and drop unreachable objects if it thinks it's
// worth it (`git gc --auto`, cheap when it isn't), at the lowest priority.
// It never prunes worktrees: gc would otherwise run `git worktree prune` on
// the shared .git. It is the one clean-up AgentBox's git commands start
// (gitsafe), and the user's gc.auto=0 turns it off too.
func (r Repo) GCAuto(ctx context.Context) error {
	// gc runs gc.recentObjectsHook, and -c adds to those rather than taking
	// them back: a repository that names one itself is left alone.
	hooks, _ := run(r.Root, "config", "--show-scope", "--get-all", "gc.recentObjectsHook") // exit 1: none
	for line := range strings.SplitSeq(hooks, "\n") {
		if scope, _, _ := strings.Cut(line, "\t"); scope == "local" || scope == "worktree" {
			return errors.New("its config sets gc.recentObjectsHook, a command git gc would run")
		}
	}
	_, err := outputAt(ctx, true, r.Root, nil, "-c", "gc.worktreePruneExpire=never", "-c", "gc.autoDetach=false", "gc", "--auto", "--quiet")
	return err
}

// IgnoredDirs are the directories of worktree git ignores, slash-separated
// and relative to it, outermost only, as `git ls-files --others --ignored
// --directory` finds them and `git check-ignore` confirms each: nothing in
// them is tracked, or would be committed.
func IgnoredDirs(worktree string) ([]string, error) {
	out, err := lowOutput(worktree, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var listed []string
	for _, p := range strings.Split(out, "\x00") {
		if d, ok := strings.CutSuffix(p, "/"); ok && d != "" {
			listed = append(listed, d)
		}
	}
	if len(listed) == 0 {
		return nil, nil
	}
	// ls-files also lists untracked directories that only hold ignored
	// ones; check-ignore keeps those a pattern really ignores.
	cmd := gitsafe.Command(context.Background(), worktree, "check-ignore", "-z", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(listed, "\x00") + "\x00")
	b, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) { // 1: none ignored
		return nil, err
	}
	var dirs []string
	for _, p := range strings.Split(string(b), "\x00") {
		if p != "" {
			dirs = append(dirs, strings.TrimSuffix(p, "/"))
		}
	}
	return dirs, nil
}
