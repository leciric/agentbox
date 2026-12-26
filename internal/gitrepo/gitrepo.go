// Package gitrepo wraps the git commands AgentBox needs.
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/gitsafe"
	"agentbox/internal/trace"
)

// Repo is the main checkout of a git repository.
type Repo struct {
	Root   string // main checkout directory
	GitDir string // the shared .git directory
}

// ErrNotARepo is Open's answer for a folder that isn't in a git repository.
// Create makes one of it.
var ErrNotARepo = errors.New("not a git repository")

// Open finds the repository containing path. Inside a linked worktree it
// resolves the main checkout.
func Open(path string) (Repo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Repo{}, err
	}
	common, err := run(abs, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		if _, statErr := os.Stat(abs); statErr != nil {
			return Repo{}, fmt.Errorf("%s: %w", abs, statErr)
		}
		// Git failing isn't the same as there being no repository: one it
		// can't read (dubious ownership, a format this git doesn't know, a
		// broken .git file) is still somebody's history, and ErrNotARepo
		// invites making a repository there. Only no .git at all says so.
		if dotGit := DotGitAbove(abs); dotGit != "" {
			return Repo{}, fmt.Errorf("%s is in a git repository that git can't open (%s): %w", abs, dotGit, err)
		}
		return Repo{}, fmt.Errorf("%s is not inside a git repository: %w", abs, ErrNotARepo)
	}
	if filepath.Base(common) != ".git" {
		return Repo{}, fmt.Errorf("%s: bare repositories and submodules are not supported", abs)
	}
	return Repo{Root: filepath.Dir(common), GitDir: common}, nil
}

// DotGitAbove is the first .git, a folder or a file, at dir or any folder
// above it, or "" when there is none.
func DotGitAbove(dir string) string {
	for {
		p := filepath.Join(dir, ".git")
		if _, err := os.Lstat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Clone copies src into dest, a folder that mustn't exist yet, and opens the
// copy: in WSL, how a repository on a Windows drive gets onto the distro's own
// disk (D91). It's a clone of a local path, so no network, and it copies only
// what's committed. src becomes the copy's `windows` remote, to fetch from, and
// src's own origin, if it has one, is the copy's origin, so pushing from the
// copy goes where pushing from src did.
func Clone(src Repo, dest string) (Repo, error) {
	if _, err := os.Lstat(dest); err == nil {
		return Repo{}, fmt.Errorf("%s already exists: move it away, or add it as it is", dest)
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Repo{}, err
	}
	if _, err := run(parent, "clone", "--quiet", "--origin", "windows", "--", src.Root, dest); err != nil {
		return Repo{}, err
	}
	if origin, err := run(src.Root, "remote", "get-url", "origin"); err == nil && origin != "" {
		if _, err := run(dest, "remote", "add", "origin", origin); err != nil {
			return Repo{}, err
		}
	}
	return Open(dest)
}

// HasRemote reports whether the repository has any remote at all. One that
// has none, such as one made from a plain folder, has nowhere to push.
func (r Repo) HasRemote() (bool, error) {
	out, err := run(r.Root, "remote")
	return out != "", err
}

// NoRemote reports whether root is a repository known to have no remote at
// all; git failing to say counts as having one, which hides nothing.
func NoRemote(root string) bool {
	repo, err := Open(root)
	if err != nil {
		return false
	}
	has, err := repo.HasRemote()
	return err == nil && !has
}

// HasCommits reports whether HEAD points to a commit.
func (r Repo) HasCommits() bool {
	_, err := run(r.Root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	return err == nil
}

// CurrentBranch returns the branch checked out in the main checkout, or
// "HEAD" when it is detached.
func (r Repo) CurrentBranch() string {
	branch, _ := r.Branch()
	return branch
}

// Branch is CurrentBranch, and the error of git failing to say, which a
// detached HEAD isn't.
func (r Repo) Branch() (string, error) {
	branch, err := run(r.Root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err == nil {
		return branch, nil
	}
	if NotFound(err) {
		err = nil
	}
	return "HEAD", err
}

// ResolveCommit returns the commit a branch, tag or revision points to.
func (r Repo) ResolveCommit(rev string) (string, error) {
	commit, err := run(r.Root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%q is not a commit in %s", rev, r.Root)
	}
	return commit, nil
}

// BranchTip is the commit a local branch is at, "" when there is no such
// branch. An error is git failing to say, never the branch missing.
func (r Repo) BranchTip(branch string) (string, error) {
	tip, err := run(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if NotFound(err) {
		return "", nil
	}
	return tip, err
}

func (r Repo) BranchExists(branch string) bool {
	_, err := run(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// Branches lists local branches in a namespace, like "agentbox" for agentbox/*.
func (r Repo) Branches(namespace string) ([]string, error) {
	out, err := run(r.Root, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+namespace+"/")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// BranchesStartingWith lists the branches whose name is prefix followed by one
// more path component, like agentbox/agent-01 for "agentbox/": the local ones,
// and every remote's as last fetched, with the remote's name taken off. A
// branch that exists in several of them is listed once.
//
// The remotes' count because a branch pushed by someone else sharing the
// repository is theirs even if it was never checked out here.
func (r Repo) BranchesStartingWith(prefix string) ([]string, error) {
	// A ref can't hold '*', so the prefix is never read as a pattern; and '*'
	// doesn't match '/' in for-each-ref, which keeps this to one component.
	patterns := []string{"refs/heads/" + prefix + "*"}
	remotes, err := run(r.Root, "remote")
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, remote := range strings.Fields(remotes) {
		root := "refs/remotes/" + remote + "/"
		roots = append(roots, root)
		patterns = append(patterns, root+prefix+"*")
	}
	out, err := run(r.Root, append([]string{"for-each-ref", "--format=%(refname)"}, patterns...)...)
	if err != nil || out == "" {
		return nil, err
	}
	seen := map[string]bool{}
	var branches []string
	for _, ref := range strings.Split(out, "\n") {
		name, ok := strings.CutPrefix(ref, "refs/heads/")
		for _, root := range roots {
			if ok {
				break
			}
			name, ok = strings.CutPrefix(ref, root)
		}
		// refs/remotes/<remote>/HEAD points at a branch, and isn't one.
		if !ok || name == "HEAD" || seen[name] {
			continue
		}
		seen[name] = true
		branches = append(branches, name)
	}
	return branches, nil
}

// CheckBranchPrefix reports whether prefix can start a branch name: whether
// prefix+"agent-01" passes git check-ref-format --branch. An empty prefix is
// allowed, and so is one of several components, like "thiago/agentbox/".
func CheckBranchPrefix(prefix string) error {
	name := prefix + "agent-01"
	bad := func(why string) error {
		return fmt.Errorf("%q can't start a branch name: %s", prefix, why)
	}
	switch {
	case strings.HasPrefix(name, "-"):
		return bad("a branch can't start with '-'")
	case strings.HasPrefix(name, "/"):
		return bad("it can't start with '/'")
	case strings.Contains(name, "//"):
		return bad("it can't have '//'")
	case strings.Contains(name, ".."):
		return bad("it can't have '..'")
	case strings.Contains(name, "@{"):
		return bad("it can't have '@{'")
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f || strings.ContainsRune(" ~^:?*[\\", c) {
			return bad(fmt.Sprintf("it can't have %q", c))
		}
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasPrefix(component, ".") {
			return bad("no part of it can start with '.'")
		}
		if strings.HasSuffix(component, ".lock") {
			return bad("no part of it can end with '.lock'")
		}
	}
	return nil
}

// BranchInTheWay returns a local branch that stops any branch starting with
// prefix from being made, or "" if none does: git keeps branches as paths, so
// with a branch thiago there can be no thiago/agent-01.
func (r Repo) BranchInTheWay(prefix string) string {
	for i, c := range prefix {
		if c == '/' && r.BranchExists(prefix[:i]) {
			return prefix[:i]
		}
	}
	return ""
}

// worktreeLocks holds one mutex per repository (by its .git directory) for
// the commands that change .git/worktrees. git doesn't make them safe to run
// at once: `git worktree add` reads every other worktree's entry to check its
// branch isn't checked out there, and meets one another add has made but not
// yet written ("failed to read .git/worktrees/agent-05/commondir: Success"),
// which failed agents a project's lead created together.
var worktreeLocks sync.Map

// lockWorktrees takes r's worktree lock, and returns what releases it.
func (r Repo) lockWorktrees() func() {
	key := r.GitDir
	if key == "" {
		key = filepath.Join(r.Root, ".git")
	}
	mu, _ := worktreeLocks.LoadOrStore(filepath.Clean(key), &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

// AddWorktree creates a worktree at path on a new branch starting at commit,
// locked with reason so a `git worktree prune` run elsewhere — inside the
// worktree's own machine, where every other worktree's path doesn't exist —
// leaves its entry under .git/worktrees alone instead of deleting it.
func (r Repo) AddWorktree(path, branch, commit, reason string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	defer r.lockWorktrees()()
	_, err := run(r.Root, "worktree", "add", "--quiet", "--lock", "--reason", reason, "-b", branch, path, commit)
	return err
}

// AddWorktreeDetached creates a worktree at path with a detached HEAD at
// commit, locked with reason (see AddWorktree). Nothing is committed there
// and no branch is created, so several worktrees can stand on the same
// commit as a branch the main checkout holds.
func (r Repo) AddWorktreeDetached(path, commit, reason string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	defer r.lockWorktrees()()
	_, err := run(r.Root, "worktree", "add", "--quiet", "--lock", "--reason", reason, "--detach", path, commit)
	return err
}

// LockWorktree locks the worktree at path, with reason recorded for
// `git worktree list` to show. Locking one that's already locked is not an
// error, so relocking every worktree when the daemon starts is idempotent.
func (r Repo) LockWorktree(path, reason string) error {
	_, err := run(r.Root, "worktree", "lock", "--reason", reason, path)
	if err != nil && strings.Contains(err.Error(), "already locked") {
		return nil
	}
	return err
}

// UnlockWorktree undoes LockWorktree. AgentBox calls it right before removing
// or moving a worktree itself: `git worktree remove` and `worktree move`
// refuse a locked one.
func (r Repo) UnlockWorktree(path string) error {
	_, err := run(r.Root, "worktree", "unlock", path)
	return err
}

// Fetch moves a detached worktree to commit, discarding anything left in it.
func MoveWorktree(worktree, commit string) error {
	_, err := run(worktree, "checkout", "--quiet", "--force", "--detach", commit)
	return err
}

// RemoveWorktree removes the worktree at path, discarding uncommitted changes.
// A worktree git no longer knows, because its entry under .git/worktrees was
// pruned, is only a directory now, and is removed as one. So is one whose
// files are already gone, whose entry prune then drops: unlocked first, since
// prune keeps a locked one.
func (r Repo) RemoveWorktree(path string) error {
	unlock := r.lockWorktrees()
	defer unlock()
	_ = r.UnlockWorktree(path)
	if _, err := os.Stat(path); err == nil {
		if !r.HasWorktree(path) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		} else if _, err := run(r.Root, "worktree", "remove", "--force", path); err != nil {
			return err
		}
	}
	_, err := run(r.Root, "worktree", "prune")
	return err
}

// HasWorktree reports whether git knows path as a worktree of this repository.
// A `git worktree prune` run where path doesn't exist, like inside an agent's
// machine, unregisters it: its files and .git pointer stay, but every git
// command there fails with "not a git repository".
func (r Repo) HasWorktree(path string) bool {
	common, err := run(path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return err == nil && common == r.GitDir
}

func (r Repo) DeleteBranch(branch string) error {
	_, err := run(r.Root, "branch", "--quiet", "-D", branch)
	return err
}

// IsAncestor reports whether commit is reachable from rev: everything commit
// has, rev has too. A rev that doesn't resolve contains nothing.
func (r Repo) IsAncestor(commit, rev string) bool {
	_, err := run(r.Root, "merge-base", "--is-ancestor", commit, rev)
	return err == nil
}

// MergedInto reports whether branch's commit is in one of targets, taken
// both as the local branch and as every remote's copy of it as last fetched:
// a pull request merged on GitHub is in origin/main before anyone pulls it.
func (r Repo) MergedInto(branch string, targets ...string) bool {
	tip, err := r.ResolveCommit("refs/heads/" + branch)
	if err != nil {
		return false
	}
	for _, target := range targets {
		if target == "" || target == "HEAD" || target == branch {
			continue
		}
		refs, _ := run(r.Root, "for-each-ref", "--format=%(refname)", "refs/heads/"+target, "refs/remotes/*/"+target)
		for _, ref := range strings.Fields(refs) {
			if r.IsAncestor(tip, ref) {
				return true
			}
		}
	}
	return false
}

// OnRemote reports whether some remote has branch, as last fetched, at the
// very commit the local branch is at: deleting the local one loses nothing.
func (r Repo) OnRemote(branch string) bool {
	tip, err := r.ResolveCommit("refs/heads/" + branch)
	if err != nil {
		return false
	}
	out, _ := run(r.Root, "for-each-ref", "--format=%(objectname)", "refs/remotes/*/"+branch)
	return slices.Contains(strings.Fields(out), tip)
}

// Pushed reports whether commit is in some remote's branch as last fetched,
// so that nothing up to it lives only in this repository.
func (r Repo) Pushed(commit string) bool {
	out, err := run(r.Root, "for-each-ref", "--count=1", "--format=%(refname)", "--contains", commit, "refs/remotes")
	return err == nil && out != ""
}

// OnABranch reports whether commit is in some branch, here or on a remote:
// what a removed worktree's detached HEAD would otherwise take with it.
func (r Repo) OnABranch(commit string) bool {
	out, err := run(r.Root, "for-each-ref", "--count=1", "--format=%(refname)", "--contains", commit, "refs/heads", "refs/remotes")
	return err == nil && out != ""
}

// Head is the commit worktree's HEAD is at.
func Head(worktree string) (string, error) {
	return run(worktree, "rev-parse", "HEAD")
}

// EnvFiles lists gitignored env files in the main checkout, like .env or
// apps/api/.env.local. New worktrees don't have them, so agents need copies.
func (r Repo) EnvFiles() ([]string, error) {
	out, err := output(r.Root, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range strings.Split(out, "\x00") {
		// --directory collapses ignored directories (node_modules/), so their contents are skipped.
		if p != "" && !strings.HasSuffix(p, "/") && isEnvFile(p) {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	return files, nil
}

// ListFiles lists a worktree's tracked files plus its untracked-but-not-ignored
// ones, relative to its root, for @ mentions in the composer. It stops at
// limit entries and reports whether more exist.
func ListFiles(worktree string, limit int) (files []string, truncated bool, err error) {
	out, err := output(worktree, nil, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, false, err
	}
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		if len(files) >= limit {
			return files, true, nil
		}
		files = append(files, p)
	}
	return files, false, nil
}

func isEnvFile(path string) bool {
	base := filepath.Base(path)
	if base != ".env" && !strings.HasPrefix(base, ".env.") {
		return false
	}
	for _, suffix := range []string{".example", ".sample", ".template", ".dist", ".bak", ".backup", ".old", ".orig"} {
		if strings.HasSuffix(base, suffix) {
			return false
		}
	}
	return true
}

// Dirty reports whether a worktree has uncommitted changes or untracked files.
func Dirty(worktree string) (bool, error) {
	out, err := run(worktree, "status", "--porcelain")
	return out != "", err
}

// DiffBase is the commit an agent's changes are measured from, as GitHub
// measures a pull request's: where its worktree's HEAD left the branch its
// work goes into, as that branch is now, so that what it took in from there
// by a merge or a rebase is not the agent's.
//
// With onto, the base branch of the agent's pull request, that is the only
// branch. Without, it is baseRef, the branch the agent was made from, and the
// project's base branch (origin's default, else main or master): an agent
// made from "HEAD" was made from whatever the main checkout had out, often
// far behind main, and measured from there it owned every pull request merged
// since. Each branch counts as every copy of it, local and on every remote, so
// a local main behind origin's doesn't hand the agent what origin already
// has; the base is the newest commit of theirs HEAD has. Without onto,
// fallback (the commit the agent started from) is the base instead when it is
// newer than that and HEAD still has it: an agent made from a branch nobody
// pushed hasn't changed what it started from. fallback is also the base when
// no branch shares history with HEAD.
func DiffBase(worktree, baseRef, fallback string, onto ...string) string {
	return DiffBaseAt(worktree, "HEAD", baseRef, fallback, onto...)
}

// DiffBaseAt is DiffBase for rev, a commit of the repository at dir, rather
// than a worktree's HEAD: a pool agent's branch, whose worktree is in its pod.
func DiffBaseAt(dir, rev, baseRef, fallback string, onto ...string) string {
	worktree := dir
	branches := onto
	if len(onto) == 0 {
		if baseRef != "" && baseRef != "HEAD" {
			branches = append(branches, baseRef)
		}
		if def, err := run(worktree, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
			branches = append(branches, strings.TrimPrefix(def, "refs/remotes/origin/"))
		} else {
			branches = append(branches, "main", "master")
		}
	}
	var patterns []string
	for _, b := range branches {
		if b != "" && !strings.HasPrefix(b, "-") {
			patterns = append(patterns, "refs/heads/"+b, "refs/remotes/*/"+b)
		}
	}
	var base string
	if len(patterns) > 0 {
		out, _ := run(worktree, append([]string{"for-each-ref", "--format=%(objectname)"}, patterns...)...)
		if refs := strings.Fields(out); len(refs) > 0 {
			// merge-base of HEAD and several commits is HEAD's best common
			// ancestor with a merge of them all: the newest of theirs it has.
			base, _ = run(worktree, append([]string{"merge-base", rev}, refs...)...)
		}
	}
	if base == "" {
		return fallback
	}
	if wt := (Repo{Root: worktree}); len(onto) == 0 && fallback != "" && fallback != base && wt.IsAncestor(base, fallback) && wt.IsAncestor(fallback, rev) {
		return fallback
	}
	return base
}

// MeasureWorktree is DiffWorktree's --stat against base and Dirty, for a
// measurement in the background (a stopped agent's changes): every git it
// runs is at the lowest CPU and I/O priority. It leaves the worktree's index
// as it was (GIT_OPTIONAL_LOCKS=0): the index is part of what a measurement
// is kept against (WorktreeStamp), and git status refreshing it, every time
// with fsmonitor on, made each measurement the reason for the next.
func MeasureWorktree(worktree, base string) (stat string, dirty bool, err error) {
	tree, err := worktreeTreeWith(worktree, lowOutput)
	if err != nil {
		return "", false, err
	}
	if stat, err = lowOutput(worktree, nil, "diff", "--stat", base, tree); err != nil {
		return "", false, err
	}
	status, err := lowOutput(worktree, []string{"GIT_OPTIONAL_LOCKS=0"}, "status", "--porcelain")
	return stat, strings.TrimSpace(status) != "", err
}

// DiffWorktree diffs base against the worktree's current files, including
// uncommitted and untracked ones, without touching the worktree's index.
func DiffWorktree(worktree, base string, stat bool, paths ...string) (string, error) {
	tree, err := worktreeTree(worktree)
	if err != nil {
		return "", err
	}
	args := []string{"diff"}
	if stat {
		args = append(args, "--stat")
	}
	args = append(args, base, tree)
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	return output(worktree, nil, args...)
}

// DiffRevs is DiffWorktree for rev, a commit of the repository at dir, rather
// than a worktree's files: committed work with no worktree here to read, a
// pool agent's. With stat it is --stat, as DiffWorktree's.
func DiffRevs(dir, base, rev string, stat bool, paths ...string) (string, error) {
	args := []string{"diff"}
	if stat {
		args = append(args, "--stat")
	}
	args = append(args, base, rev)
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	return output(dir, nil, args...)
}

// FileStat is one file's lines added and removed in a diff; Binary for a
// file git can't count lines of.
type FileStat struct {
	Path           string
	Added, Removed int
	Binary         bool
}

// NumstatWorktree is DiffWorktree's files with their counts, in git's order.
func NumstatWorktree(worktree, base string) ([]FileStat, error) {
	tree, err := worktreeTree(worktree)
	if err != nil {
		return nil, err
	}
	out, err := output(worktree, nil, "diff", "--numstat", "-z", "--no-renames", base, tree)
	if err != nil {
		return nil, err
	}
	return parseNumstat(out), nil
}

// DiffCommits diffs base against commit in the repository at dir, as a
// patch or with stat as git's --shortstat line, of just paths when given.
func DiffCommits(dir, base, commit string, stat bool, paths ...string) (string, error) {
	args := []string{"diff"}
	if stat {
		args = append(args, "--shortstat")
	}
	args = append(args, base, commit)
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	return output(dir, nil, args...)
}

// FormatNumstat writes files as lines of "added<TAB>removed<TAB>path", with
// "-" for both counts of a binary file: git's --numstat, as the app reads it.
func FormatNumstat(files []FileStat) string {
	var b strings.Builder
	for _, f := range files {
		if f.Binary {
			b.WriteString("-\t-\t" + f.Path + "\n")
		} else {
			b.WriteString(strconv.Itoa(f.Added) + "\t" + strconv.Itoa(f.Removed) + "\t" + f.Path + "\n")
		}
	}
	return b.String()
}

// CommitsSince counts the commits HEAD has that base doesn't, in the
// repository or worktree at dir.
func CommitsSince(dir, base string) (int, error) {
	out, err := run(dir, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// ChangedPaths lists the paths a worktree changed since base: committed,
// uncommitted and untracked (but not ignored), deleted ones too, sorted and
// each once. Unlike ChangedFiles it is two cheap git calls, git diff
// --name-only and git ls-files --others, with no index or tree written, so it
// can run for every agent of a project.
func ChangedPaths(worktree, base string) ([]string, error) {
	diffed, err := run(worktree, "diff", "--name-only", "--no-renames", base)
	if err != nil {
		return nil, err
	}
	untracked, err := run(worktree, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(diffed+"\n"+untracked, "\n") {
		if line = strings.TrimSpace(line); line != "" && !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	sort.Strings(out)
	return out, nil
}

func run(dir string, args ...string) (string, error) {
	out, err := output(dir, nil, args...)
	return strings.TrimSpace(out), err
}

func output(dir string, env []string, args ...string) (out string, err error) {
	return outputAt(context.Background(), false, dir, env, args...)
}

// lowOutput is output for git run in the background: at the lowest CPU and
// I/O priority, so a sweep over many worktrees waits for the disk behind
// what anyone is waiting on.
func lowOutput(dir string, env []string, args ...string) (string, error) {
	return outputAt(context.Background(), true, dir, env, args...)
}

func outputAt(ctx context.Context, low bool, dir string, env []string, args ...string) (out string, err error) {
	span := trace.Begin(gitSpan(args), "dir", dir)
	defer func() {
		// Exit status 1 with nothing said is git's "no", to "is this an
		// ancestor?" or "does this ref exist?": an answer, not a failure.
		if NotFound(err) {
			span.End(nil)
			return
		}
		span.End(err)
	}()
	if ferr := faultAt(dir); ferr != nil {
		return "", &gitError{args: args, err: ferr}
	}
	cmd := gitsafe.Command(ctx, dir, args...)
	if low {
		name, argv := lowPriority(cmd.Args[0], cmd.Args[1:])
		lc := exec.CommandContext(ctx, name, argv...)
		lc.Env = cmd.Env
		cmd = lc
	}
	// What git started holds the output open after git is killed.
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(cmd.Env, env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", &gitError{args: args, err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	return string(b), nil
}

// gitSpan names a git command's span after its subcommand ("git rev-list"),
// past the options before it.
func gitSpan(args []string) string {
	if sub := gitsafe.Subcommand(args); sub != "" {
		return "git " + sub
	}
	return "git"
}

// BranchCommits is where a branch is, and the commits on it that are its own:
// reachable from it but from none of not, newest first and at most limit of
// them. A name in not that doesn't resolve is left out rather than failing the
// call, so a base branch that has since been deleted still works; not may also
// hold rev-list's --glob=<pattern>, for every ref it matches. The tip is
// returned even when none of the branch's commits are its own. A branch that
// doesn't exist has no tip and no commits; an error is git failing to say.
func BranchCommits(root, branch string, limit int, not ...string) (tip string, own []string, err error) {
	ref := "refs/heads/" + branch
	args := append([]string{"rev-list", "--ignore-missing", fmt.Sprintf("--max-count=%d", limit), ref, "--not"}, not...)
	out, err := run(root, args...)
	if err != nil {
		return "", nil, err
	}
	if own = strings.Fields(out); len(own) > 0 {
		return own[0], own, nil
	}
	tip, err = run(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if NotFound(err) {
		return "", nil, nil
	}
	return tip, nil, err
}

// Refs is where every ref of a repository is, by full name
// ("refs/heads/main").
type Refs map[string]string

// ReadRefs reads them all with one git call, a few milliseconds for thousands.
func ReadRefs(root string) (Refs, error) {
	out, err := run(root, "for-each-ref", "--format=%(objectname) %(refname)")
	if err != nil {
		return nil, err
	}
	refs := Refs{}
	for line := range strings.Lines(out) {
		if hash, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			refs[name] = hash
		}
	}
	return refs, nil
}

// Resolve is what git takes name for, in git's order, or "" for one that refs
// can't tell: HEAD and its like, a commit, or a branch that's gone.
func (r Refs) Resolve(name string) string {
	if strings.HasSuffix(name, "HEAD") {
		return ""
	}
	for _, full := range []string{name, "refs/" + name, "refs/tags/" + name, "refs/heads/" + name, "refs/remotes/" + name, "refs/remotes/" + name + "/HEAD"} {
		if hash := r[full]; hash != "" {
			return hash
		}
	}
	return ""
}

// Current reports whether refs have branch where its own file does. Git leaves
// out the refs of a directory it can't list, or gives where they were when last
// packed, and says nothing of it. A branch with no file is packed, or gone.
func (r Refs) Current(root, branch string) bool {
	b, err := os.ReadFile(filepath.Join(root, ".git", "refs", "heads", filepath.FromSlash(branch)))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && strings.TrimSpace(string(b)) == r["refs/heads/"+branch]
}

// Rewritten reports whether the repository's history isn't what its commits
// say, and can change with no branch moving: it has replacement refs (git
// replace) or grafts, or root is a shallow clone, whose end a fetch can move.
func (r Refs) Rewritten(root string) bool {
	for name := range r {
		if strings.HasPrefix(name, "refs/replace/") {
			return true
		}
	}
	for _, name := range []string{"shallow", "info/grafts"} {
		if _, err := os.Stat(filepath.Join(root, ".git", name)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// OnRemotes is where every remote has branch, sorted and each once.
func (r Refs) OnRemotes(branch string) []string {
	var out []string
	for name, hash := range r {
		if rest, ok := strings.CutPrefix(name, "refs/remotes/"); ok && strings.HasSuffix(rest, "/"+branch) {
			out = append(out, hash)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CommitsNotOn lists the commits reachable from tip but from none of not,
// newest first and at most limit. All are commits by hash, so the answer for
// the same ones doesn't change, unless history is Rewritten. One the
// repository hasn't is an error.
func CommitsNotOn(root, tip string, limit int, not ...string) ([]string, error) {
	args := append([]string{"rev-list", fmt.Sprintf("--max-count=%d", limit), tip, "--not"}, not...)
	out, err := run(root, args...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// NumstatRevs is NumstatWorktree for rev, a commit of the repository at dir,
// rather than a worktree's files: a pool agent's branch.
func NumstatRevs(dir, base, rev string) ([]FileStat, error) {
	out, err := output(dir, nil, "diff", "--numstat", "-z", "--no-renames", base, rev)
	if err != nil {
		return nil, err
	}
	return parseNumstat(out), nil
}

// Commit is a commit by its hash and the first line of its message.
type Commit struct {
	SHA, Subject string
}

// LogSince is the commits rev has that base doesn't, newest first, at most
// limit, in the repository or worktree at dir.
func LogSince(dir, base, rev string, limit int) ([]Commit, error) {
	if strings.HasPrefix(base, "-") || strings.HasPrefix(rev, "-") {
		return nil, fmt.Errorf("bad revision %q..%q", base, rev)
	}
	out, err := run(dir, "log", fmt.Sprintf("--max-count=%d", limit), "--format=%H%x1f%s", base+".."+rev, "--")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		if sha, subject, ok := strings.Cut(line, "\x1f"); ok {
			commits = append(commits, Commit{SHA: sha, Subject: subject})
		}
	}
	return commits, nil
}

// LogEntry is a commit with when it was written and what it changed.
type LogEntry struct {
	Commit
	At    time.Time
	Files []FileStat
}

// LogFiles is the commits rev has that base doesn't, oldest first and at most
// the latest limit, each with its files, in the repository or worktree at dir.
// Only rev's own line: not merges, nor what they brought in. At is when a
// commit was first written, which rebasing keeps.
func LogFiles(dir, base, rev string, limit int) ([]LogEntry, error) {
	if base == "" || strings.HasPrefix(base, "-") || strings.HasPrefix(rev, "-") {
		return nil, fmt.Errorf("bad revision %q..%q", base, rev)
	}
	entries, err := logFiles(dir, fmt.Sprintf("--max-count=%d", limit), "--first-parent", "--no-merges", base+".."+rev)
	slices.Reverse(entries)
	return entries, err
}

// CommitsFiles is what each of commits changed from its parent, in their
// order: one git for them all. One that is gone is an error.
func CommitsFiles(dir string, commits []string) ([]LogEntry, error) {
	if len(commits) == 0 {
		return nil, nil
	}
	for _, c := range commits {
		if !isHex(c) {
			return nil, fmt.Errorf("bad commit %q", c)
		}
	}
	return logFiles(dir, append([]string{"--no-walk=unsorted"}, commits...)...)
}

func logFiles(dir string, args ...string) ([]LogEntry, error) {
	args = append([]string{"log", "-z", "--numstat", "--no-renames", "--no-show-signature", "--format=%x01%H%x1f%at%x1f%s"}, append(args, "--")...)
	out, err := output(dir, nil, args...)
	if err != nil {
		return nil, err
	}
	var entries []LogEntry
	for _, rec := range strings.Split(out, "\x01")[1:] {
		head, stats, _ := strings.Cut(rec, "\x00")
		fields := strings.SplitN(strings.TrimSuffix(head, "\n"), "\x1f", 3)
		if len(fields) != 3 {
			continue
		}
		at, _ := strconv.ParseInt(fields[1], 10, 64)
		entries = append(entries, LogEntry{Commit: Commit{SHA: fields[0], Subject: fields[2]}, At: time.Unix(at, 0), Files: parseNumstat(stats)})
	}
	return entries, nil
}

// parseNumstat reads git's --numstat -z.
func parseNumstat(out string) []FileStat {
	var files []FileStat
	for _, rec := range strings.Split(out, "\x00") {
		fields := strings.SplitN(strings.TrimPrefix(rec, "\n"), "\t", 3)
		if len(fields) != 3 {
			continue
		}
		f := FileStat{Path: fields[2]}
		if fields[0] == "-" {
			f.Binary = true
		} else {
			f.Added, _ = strconv.Atoi(fields[0])
			f.Removed, _ = strconv.Atoi(fields[1])
		}
		files = append(files, f)
	}
	return files
}

// HasCommit says whether the repository at dir has commit.
func HasCommit(dir, commit string) bool {
	if commit == "" || strings.HasPrefix(commit, "-") {
		return false
	}
	_, err := run(dir, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// ChangedFile is a file the worktree adds or changes against a base.
type ChangedFile struct {
	Path  string
	Added bool // false: it existed in base and its content differs
}

// ChangedFiles lists the files the worktree adds or modifies against base,
// uncommitted and untracked ones included. Deleted files aren't listed.
func ChangedFiles(worktree, base string) ([]ChangedFile, error) {
	tree, err := worktreeTree(worktree)
	if err != nil {
		return nil, err
	}
	out, err := output(worktree, nil, "diff", "--name-status", "--no-renames", "-z", "--diff-filter=AM", base, tree)
	if err != nil {
		return nil, err
	}
	// "A\0path\0M\0path\0"
	f := strings.Split(out, "\x00")
	var files []ChangedFile
	for i := 0; i+1 < len(f); i += 2 {
		files = append(files, ChangedFile{Path: f[i+1], Added: f[i] == "A"})
	}
	return files, nil
}
