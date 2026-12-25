package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// HiddenConfig is the git configuration that keeps the files HideFiles hid out
// of a worktree when git there changes branch, merges or resets: for the
// ~/.gitconfig of whoever works in it. A repository with no patterns of its
// own isn't affected by it.
const HiddenConfig = "[core]\n\tsparseCheckout = true\n\tsparseCheckoutCone = false\n"

// HideFiles keeps every file or directory with one of names, at any depth and
// in any case, out of worktree's folder, now and when it later checks out
// something else, as long as git there has HiddenConfig. Git goes on knowing
// them: they show in `git diff` and `git show`, aren't taken for deleted, and
// are committed as they are. It is git's own sparse checkout.
//
// It isn't a wall. Whoever can run commands in the worktree can write such a
// file themselves, and git writes one whose merge conflicts.
func HideFiles(worktree string, names []string) error {
	path, err := run(worktree, "rev-parse", "--path-format=absolute", "--git-path", "info/sparse-checkout")
	if err != nil {
		return err
	}
	if dir, err := run(worktree, "rev-parse", "--path-format=absolute", "--git-common-dir"); err != nil {
		return err
	} else if filepath.Dir(filepath.Dir(path)) == dir {
		return errors.New("files are only hidden in a worktree of an agent's, never in the project's own checkout")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by AgentBox.\n/*\n")
	for _, name := range names {
		if strings.Contains(name, "/") {
			name = "**/" + name // else git takes it from the top alone
		}
		b.WriteString("!" + anyCase(name) + "\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	if _, err := run(worktree, sparse(worktree, "sparse-checkout", "reapply")...); err != nil {
		return fmt.Errorf("hiding files: %w", err)
	}
	return nil
}

// anyCase is a pattern matching name in any mix of cases: a folder shared with
// a Mac finds .Claude/ when a tool asks for .claude/. A * stays one.
func anyCase(name string) string {
	var b strings.Builder
	for _, r := range name {
		if up, low := unicode.ToUpper(r), unicode.ToLower(r); up != low {
			fmt.Fprintf(&b, "[%c%c]", low, up)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sparse is args for a git that changes worktree's files, keeping out the ones
// HideFiles hid there: AgentBox's own git doesn't read the agent's
// ~/.gitconfig.
func sparse(worktree string, args ...string) []string {
	path, err := run(worktree, "rev-parse", "--path-format=absolute", "--git-path", "info/sparse-checkout")
	if err != nil {
		return args
	}
	if _, err := os.Stat(path); err != nil {
		return args
	}
	return append([]string{"-c", "core.sparseCheckout=true", "-c", "core.sparseCheckoutCone=false"}, args...)
}

// PullRef is where AgentBox keeps a pull request's head in the project's
// repository.
func PullRef(number int) string { return fmt.Sprintf("refs/agentbox/pulls/%d", number) }

// FetchPull brings a pull request's head from origin into PullRef, and answers
// the commit it is at. remoteRef is where the forge has it, like
// refs/pull/12/head. Nothing of it is checked out.
func (r Repo) FetchPull(ctx context.Context, remoteRef string, number int, githubToken string) (string, error) {
	if err := r.fetch(ctx, "origin", githubToken, "+"+remoteRef+":"+PullRef(number)); err != nil {
		return "", err
	}
	return r.ResolveCommit(PullRef(number))
}
