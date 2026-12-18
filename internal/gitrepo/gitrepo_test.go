package gitrepo_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenResolvesMainCheckout(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(t.TempDir(), "wt")
	testutil.Git(t, root, "worktree", "add", "-q", "-b", "feature", worktree)

	for _, path := range []string{root, sub, worktree} {
		repo, err := gitrepo.Open(path)
		if err != nil {
			t.Fatalf("Open(%s): %v", path, err)
		}
		if repo.Root != root || repo.GitDir != filepath.Join(root, ".git") {
			t.Errorf("Open(%s) = %+v, want root %s", path, repo, root)
		}
	}
}

func TestCloneCopiesCommitsAndKeepsOrigin(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	testutil.Git(t, root, "remote", "add", "origin", "git@github.com:ana/hello-stack.git")
	write(t, root, "uncommitted.txt", "not copied")
	src, _ := gitrepo.Open(root)

	dest := filepath.Join(t.TempDir(), "src", "hello-stack")
	repo, err := gitrepo.Clone(src, dest)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Root != dest {
		t.Errorf("Clone root = %s, want %s", repo.Root, dest)
	}
	if got, want := testutil.Git(t, dest, "rev-parse", "HEAD"), testutil.Git(t, root, "rev-parse", "HEAD"); got != want {
		t.Errorf("the copy is at %s, the source at %s", got, want)
	}
	if got := testutil.Git(t, dest, "remote", "get-url", "origin"); got != "git@github.com:ana/hello-stack.git" {
		t.Errorf("origin = %q, want the source's", got)
	}
	if got := testutil.Git(t, dest, "remote", "get-url", "windows"); got != root {
		t.Errorf("windows = %q, want %s", got, root)
	}
	if _, err := os.Stat(filepath.Join(dest, "uncommitted.txt")); err == nil {
		t.Error("an uncommitted file was copied")
	}

	if _, err := gitrepo.Clone(src, dest); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("Clone onto an existing folder = %v, want it refused", err)
	}
}

func TestCloneWithoutOrigin(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	src, _ := gitrepo.Open(root)
	dest := filepath.Join(t.TempDir(), "copy")
	if _, err := gitrepo.Clone(src, dest); err != nil {
		t.Fatal(err)
	}
	if got := testutil.Git(t, dest, "remote"); got != "windows" {
		t.Errorf("remotes = %q, want only windows", got)
	}
}

func TestOpenRejectsNonRepo(t *testing.T) {
	testutil.GitEnv(t)
	if _, err := gitrepo.Open(t.TempDir()); err == nil {
		t.Error("Open(non-repo) succeeded")
	}
}

func TestHasCommitsAndCurrentBranch(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	if !repo.HasCommits() {
		t.Error("HasCommits() = false for fixture repo")
	}
	if got := repo.CurrentBranch(); got != "main" {
		t.Errorf("CurrentBranch() = %q, want main", got)
	}

	empty := t.TempDir()
	testutil.Git(t, empty, "init", "-q")
	repo, _ = gitrepo.Open(empty)
	if repo.HasCommits() {
		t.Error("HasCommits() = true for empty repo")
	}
}

func TestEnvFiles(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	write(t, root, ".env", "SECRET=1\n")                // ignored by the fixture's .gitignore
	write(t, root, "apps/web/.env", "X=1\n")            // same pattern, nested
	write(t, root, "apps/api/.gitignore", ".env*\n")    //
	write(t, root, "apps/api/.env.local", "SECRET=2\n") // ignored: copied
	write(t, root, "apps/api/.env.bak", "OLD=1\n")      // ignored backup: skipped
	write(t, root, "apps/api/.env.example", "X=\n")     // ignored example: skipped
	write(t, root, "node_modules/pkg/.env", "X=1\n")    // inside an ignored directory
	write(t, root, "notes/.env.production", "X=1\n")    // untracked but not ignored

	repo, _ := gitrepo.Open(root)
	got, err := repo.EnvFiles()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".env", "apps/api/.env.local", "apps/web/.env"}
	if !slices.Equal(got, want) {
		t.Errorf("EnvFiles() = %q, want %q", got, want)
	}
}

func TestListFiles(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	write(t, root, "notes/todo.md", "stuff\n")      // untracked but not ignored
	write(t, root, ".env", "SECRET=1\n")            // ignored by the fixture's .gitignore
	write(t, root, "node_modules/pkg/index.js", "") // inside an ignored directory

	got, truncated, err := gitrepo.ListFiles(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Error("ListFiles(1000) truncated on a handful of files")
	}
	for _, want := range []string{"notes/todo.md"} {
		if !slices.Contains(got, want) {
			t.Errorf("ListFiles() = %q, missing untracked file %q", got, want)
		}
	}
	for _, unwanted := range []string{".env", "node_modules/pkg/index.js"} {
		if slices.Contains(got, unwanted) {
			t.Errorf("ListFiles() = %q, should not contain ignored file %q", got, unwanted)
		}
	}

	if _, truncated, err := gitrepo.ListFiles(root, 1); err != nil {
		t.Fatal(err)
	} else if !truncated {
		t.Error("ListFiles(1) should report truncated with more than one file")
	}
}

func TestWorktreeLifecycle(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	base, err := repo.ResolveCommit("main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ResolveCommit("no-such-branch"); err == nil {
		t.Error("ResolveCommit(no-such-branch) succeeded")
	}

	wt := filepath.Join(t.TempDir(), "worktrees", "agent-01")
	if err := repo.AddWorktree(wt, "agentbox/agent-01", base, "test"); err != nil {
		t.Fatal(err)
	}
	if !repo.BranchExists("agentbox/agent-01") {
		t.Error("branch agentbox/agent-01 missing after AddWorktree")
	}
	if branches, _ := repo.Branches("agentbox"); !slices.Equal(branches, []string{"agentbox/agent-01"}) {
		t.Errorf("Branches(agentbox) = %q", branches)
	}
	if dirty, err := gitrepo.Dirty(wt); err != nil || dirty {
		t.Errorf("fresh worktree: Dirty() = %v, %v", dirty, err)
	}

	write(t, wt, "message.txt", "hello\ncommitted\n")
	testutil.Git(t, wt, "commit", "-qam", "committed change")
	write(t, wt, "message.txt", "hello\ncommitted\nuncommitted\n")
	write(t, wt, "new.txt", "untracked\n")
	if dirty, _ := gitrepo.Dirty(wt); !dirty {
		t.Error("Dirty() = false with uncommitted changes")
	}

	stat, err := gitrepo.DiffWorktree(wt, base, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"message.txt", "new.txt", "2 files changed"} {
		if !strings.Contains(stat, want) {
			t.Errorf("DiffWorktree --stat missing %q:\n%s", want, stat)
		}
	}
	if staged := testutil.Git(t, wt, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("DiffWorktree staged files in the worktree's index: %q", staged)
	}

	if err := repo.RemoveWorktree(wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree directory still exists: %v", err)
	}
	if !repo.BranchExists("agentbox/agent-01") {
		t.Error("RemoveWorktree deleted the branch")
	}
	if err := repo.DeleteBranch("agentbox/agent-01"); err != nil {
		t.Fatal(err)
	}
	if repo.BranchExists("agentbox/agent-01") {
		t.Error("branch still exists after DeleteBranch")
	}
}

// A `git worktree prune` run where a worktree's path doesn't exist, like inside
// an agent's machine, unregisters it but leaves its files and .git pointer.
// Removing it must still remove the directory, so the path can be reused.
func TestRemoveWorktreeGitForgot(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	base, err := repo.ResolveCommit("main")
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "worktrees", "lead")
	if err := repo.AddWorktreeDetached(wt, base, "test"); err != nil {
		t.Fatal(err)
	}
	if !repo.HasWorktree(wt) {
		t.Fatal("HasWorktree() = false for a fresh worktree")
	}
	// AddWorktreeDetached locks it (see TestLockedWorktreeSurvivesPrune):
	// unlock it here to reach the "git forgot it" case this test is about.
	if err := repo.UnlockWorktree(wt); err != nil {
		t.Fatal(err)
	}

	elsewhere := wt + ".elsewhere"
	if err := os.Rename(wt, elsewhere); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "worktree", "prune")
	if err := os.Rename(elsewhere, wt); err != nil {
		t.Fatal(err)
	}
	if repo.HasWorktree(wt) {
		t.Error("HasWorktree() = true for a worktree git forgot")
	}

	if err := repo.RemoveWorktree(wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree directory still exists: %v", err)
	}
	if err := repo.AddWorktreeDetached(wt, base, "test"); err != nil {
		t.Errorf("AddWorktreeDetached() at the same path: %v", err)
	}
}

// A locked worktree whose files are already gone (emptied from inside its
// agent's machine, or deleted by hand) is forgotten for good: prune alone
// skips a locked entry, which then kept the branch "checked out" and refused
// a new worktree at the same path ("a missing but locked worktree").
func TestRemoveWorktreeWhoseFilesAreGone(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	wt := filepath.Join(t.TempDir(), "worktrees", "agent-01")
	if err := repo.AddWorktree(wt, "agentbox/agent-01", "main", "agentbox: proj/agent-01"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(wt)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(wt, e.Name())); err != nil {
			t.Fatal(err)
		}
	}

	if err := repo.RemoveWorktree(wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree directory still exists: %v", err)
	}
	if err := repo.DeleteBranch("agentbox/agent-01"); err != nil {
		t.Errorf("DeleteBranch() after the worktree went: %v", err)
	}
	if err := repo.AddWorktree(wt, "agentbox/agent-01", "main", "agentbox: proj/agent-01"); err != nil {
		t.Errorf("AddWorktree() at the same path: %v", err)
	}
}

// TestLockedWorktreeSurvivesPrune is the bug this locking exists to fix: one
// agent running `git worktree prune` inside its own machine, where every
// other agent's worktree path doesn't exist, must not unregister them.
func TestLockedWorktreeSurvivesPrune(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	base, err := repo.ResolveCommit("main")
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "worktrees", "agent-01")
	if err := repo.AddWorktreeDetached(wt, base, "agentbox: proj/agent-01"); err != nil {
		t.Fatal(err)
	}

	elsewhere := wt + ".elsewhere"
	if err := os.Rename(wt, elsewhere); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "worktree", "prune")
	if err := os.Rename(elsewhere, wt); err != nil {
		t.Fatal(err)
	}
	if !repo.HasWorktree(wt) {
		t.Error("HasWorktree() = false: prune removed a locked worktree's entry")
	}

	if err := repo.LockWorktree(wt, "agentbox: proj/agent-01"); err != nil {
		t.Errorf("locking an already-locked worktree: %v", err)
	}

	if err := repo.RemoveWorktree(wt); err != nil {
		t.Errorf("RemoveWorktree() on a locked worktree: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree directory still exists: %v", err)
	}
}

func TestBranchesStartingWithCountsRemotes(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	testutil.Git(t, root, "branch", "agentbox/agent-01")
	testutil.Git(t, root, "branch", "agentbox/deeper/agent-05")
	testutil.Git(t, root, "branch", "other/agent-06")
	testutil.Git(t, root, "branch", "agent-07")
	testutil.Git(t, root, "remote", "add", "origin", "https://example.invalid/repo.git")
	// A colleague's agents, fetched but never checked out here.
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/agentbox/agent-01", "main")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/agentbox/agent-02", "main")
	testutil.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/main", "main")

	got, err := repo.BranchesStartingWith("agentbox/")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"agentbox/agent-01", "agentbox/agent-02"}; !slices.Equal(got, want) {
		t.Errorf("BranchesStartingWith(agentbox/) = %q, want %q", got, want)
	}
	got, _ = repo.BranchesStartingWith("")
	slices.Sort(got)
	if want := []string{"agent-07", "main"}; !slices.Equal(got, want) {
		t.Errorf("BranchesStartingWith(\"\") = %q, want %q", got, want)
	}
	if got, _ := repo.BranchesStartingWith("nobody/"); got != nil {
		t.Errorf("BranchesStartingWith(nobody/) = %q", got)
	}

	if got := repo.BranchInTheWay("agent-07/x/"); got != "agent-07" {
		t.Errorf("BranchInTheWay(agent-07/x/) = %q", got)
	}
	if got := repo.BranchInTheWay("agentbox/"); got != "" {
		t.Errorf("BranchInTheWay(agentbox/) = %q", got)
	}
}

// CheckBranchPrefix is git check-ref-format's rules written out, so it is
// checked against git itself.
func TestCheckBranchPrefixAgreesWithGit(t *testing.T) {
	for _, prefix := range []string{
		"", "agentbox/", "thiago/agentbox/", "thiago-", "a.b/", "a./", "UPPER/",
		"/", "/a/", "a//", "-a/", "a..b/", ".a/", "a/.b/", "a.lock/", "a b/", "a~/", "a^/",
		"a:/", "a?/", "a*/", "a[/", "a\\/", "a@{/", "a\t/", "@/", "é/",
	} {
		err := gitrepo.CheckBranchPrefix(prefix)
		gitErr := exec.Command("git", "check-ref-format", "--branch", prefix+"agent-01").Run()
		if (err == nil) != (gitErr == nil) {
			t.Errorf("CheckBranchPrefix(%q) = %v, but git check-ref-format says %v", prefix, err, gitErr)
		}
	}
}

// What decides whether an agent's branch may go when the agent does: merged
// into the project's branch (here or on the remote), or on the remote at the
// same commit. A branch the remote has an older copy of, or none, keeps.
func TestMergedIntoOnRemoteAndPushed(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	commit := func(branch, file string) string {
		testutil.Git(t, root, "checkout", "--quiet", branch)
		write(t, root, file, file)
		testutil.Git(t, root, "add", file)
		testutil.Git(t, root, "commit", "--quiet", "-m", file)
		testutil.Git(t, root, "checkout", "--quiet", "main")
		sha, _ := repo.ResolveCommit(branch)
		return sha
	}
	testutil.Git(t, root, "remote", "add", "origin", "https://example.invalid/repo.git")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/main", "main")

	testutil.Git(t, root, "branch", "agentbox/empty") // nothing past main
	testutil.Git(t, root, "branch", "agentbox/local")
	commit("agentbox/local", "local.txt")
	testutil.Git(t, root, "branch", "agentbox/pushed")
	pushed := commit("agentbox/pushed", "pushed.txt")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/agentbox/pushed", pushed)
	testutil.Git(t, root, "branch", "agentbox/ahead")
	behind := commit("agentbox/ahead", "a.txt")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/agentbox/ahead", behind)
	ahead := commit("agentbox/ahead", "b.txt")
	testutil.Git(t, root, "branch", "agentbox/merged-remotely")
	merged := commit("agentbox/merged-remotely", "m.txt")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/main", merged)

	for _, tc := range []struct {
		branch           string
		merged, onRemote bool
	}{
		{"agentbox/empty", true, false},
		{"agentbox/local", false, false},
		{"agentbox/pushed", false, true},
		{"agentbox/ahead", false, false},
		{"agentbox/merged-remotely", true, false},
	} {
		if got := repo.MergedInto(tc.branch, "main"); got != tc.merged {
			t.Errorf("MergedInto(%s, main) = %v, want %v", tc.branch, got, tc.merged)
		}
		if got := repo.OnRemote(tc.branch); got != tc.onRemote {
			t.Errorf("OnRemote(%s) = %v, want %v", tc.branch, got, tc.onRemote)
		}
	}
	if repo.MergedInto("agentbox/local", "", "HEAD", "no-such-branch") {
		t.Error("MergedInto() with nothing to merge into = true")
	}
	if !repo.Pushed(behind) || repo.Pushed(ahead) || !repo.Pushed(pushed) {
		t.Errorf("Pushed(behind, ahead, pushed) = %v, %v, %v; want true, false, true", repo.Pushed(behind), repo.Pushed(ahead), repo.Pushed(pushed))
	}
}

// A commit made on a detached HEAD is on no branch until one takes it in.
func TestOnABranchAndHead(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	testutil.Git(t, root, "checkout", "--quiet", "--detach")
	write(t, root, "detached.txt", "x")
	testutil.Git(t, root, "add", "detached.txt")
	testutil.Git(t, root, "commit", "--quiet", "-m", "detached")
	head, err := gitrepo.Head(root)
	if err != nil {
		t.Fatal(err)
	}
	main, _ := repo.ResolveCommit("main")
	if !repo.OnABranch(main) || repo.OnABranch(head) {
		t.Errorf("OnABranch(main, detached) = %v, %v; want true, false", repo.OnABranch(main), repo.OnABranch(head))
	}
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/kept", head)
	if !repo.OnABranch(head) {
		t.Error("OnABranch(detached) = false once a remote branch has it")
	}
}

// TestAddWorktreeConcurrently adds worktrees to one repository from several
// goroutines at once, as a lead creating agents together does. git reads the
// other worktrees' entries as it adds one, and fails on an entry another add
// has made but not yet written, unless AgentBox's adds take turns.
func TestAddWorktreeConcurrently(t *testing.T) {
	testutil.GitEnv(t)
	root := t.TempDir()
	testutil.Git(t, root, "init", "-q", "-b", "main")
	testutil.Git(t, root, "commit", "-q", "--allow-empty", "-m", "first")
	r, err := gitrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(testutil.Git(t, root, "rev-parse", "HEAD"))
	wts := filepath.Join(t.TempDir(), "wt")
	errs := make(chan error, 160)
	for round := range 20 {
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				name := fmt.Sprintf("agent-%d-%d", round, i)
				errs <- r.AddWorktree(filepath.Join(wts, name), "agentbox/"+name, commit, "agentbox: "+name)
			}()
		}
		wg.Wait()
	}
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// An agent that opens a second pull request from a branch of its own leaves
// that branch in its worktree's reflog; a base branch it only looked at,
// created before it was, isn't its.
func TestCheckedOutSince(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	old := exec.Command("git", "-C", root, "branch", "develop")
	old.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z")
	if out, err := old.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	since := time.Now()
	repo, _ := gitrepo.Open(root)
	base, _ := repo.ResolveCommit("main")
	wt := filepath.Join(t.TempDir(), "agent-01")
	if err := repo.AddWorktree(wt, "agentbox/agent-01", base, "test"); err != nil {
		t.Fatal(err)
	}
	if got, _ := gitrepo.CheckedOutSince(wt, since); !slices.Equal(got, []string{"agentbox/agent-01"}) {
		t.Errorf("a fresh worktree has checked out %q, want only its own branch", got)
	}
	testutil.Git(t, wt, "switch", "--quiet", "-c", "feat/two")
	testutil.Git(t, wt, "switch", "--quiet", "develop")
	testutil.Git(t, wt, "checkout", "--quiet", "-b", "three")
	testutil.Git(t, wt, "switch", "--quiet", "--detach")
	want := []string{"three", "feat/two", "agentbox/agent-01"}
	if got, _ := gitrepo.CheckedOutSince(wt, since); !slices.Equal(got, want) {
		t.Errorf("CheckedOutSince = %q, want %q", got, want)
	}
	if got, err := gitrepo.CheckedOutSince(filepath.Join(t.TempDir(), "gone"), since); got != nil || err != nil {
		t.Errorf("a missing worktree has checked out %q (%v)", got, err)
	}
	// The ENFILE of 21 Oct 2026: .git/worktrees/*/commondir couldn't be
	// opened. That is no answer, not "no other branches".
	for _, fault := range readFaults {
		undo := gitrepo.FailUnder(filepath.Join(root, ".git", "worktrees"), fault)
		got, err := gitrepo.CheckedOutSince(wt, since)
		undo()
		if err == nil {
			t.Errorf("with %v, CheckedOutSince = %q and no error", fault, got)
		}
	}
}

// readFaults are the failures a read is put through: the system's file table
// full, this process's, and git failing for a reason of its own.
var readFaults = []error{syscall.ENFILE, syscall.EMFILE, errors.New("fatal: unable to read index")}

// TestReadFailuresAreNotAnswers checks that what callers decide from — a
// branch's tip and commits, a worktree's dirt and diff — fails when git does,
// and that a branch that doesn't exist is still an answer.
func TestReadFailuresAreNotAnswers(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	if tip, err := repo.BranchTip("no-such-branch"); tip != "" || err != nil {
		t.Errorf("a missing branch: BranchTip = %q, %v; want none, no error", tip, err)
	}
	if tip, own, err := gitrepo.BranchCommits(root, "no-such-branch", 10); tip != "" || own != nil || err != nil {
		t.Errorf("a missing branch: BranchCommits = %q, %q, %v; want none, no error", tip, own, err)
	}
	if tip, err := repo.BranchTip("main"); tip == "" || err != nil {
		t.Fatalf("BranchTip(main) = %q, %v", tip, err)
	}
	for _, fault := range readFaults {
		undo := gitrepo.FailUnder(root, fault)
		if _, err := repo.BranchTip("main"); err == nil || gitrepo.NotFound(err) {
			t.Errorf("with %v, BranchTip(main) = %v, want a failure that isn't \"not found\"", fault, err)
		}
		if _, _, err := gitrepo.BranchCommits(root, "main", 10); err == nil {
			t.Errorf("with %v, BranchCommits succeeded", fault)
		}
		if _, err := gitrepo.Dirty(root); err == nil {
			t.Errorf("with %v, Dirty succeeded", fault)
		}
		if _, err := gitrepo.DiffWorktree(root, "HEAD", true); err == nil {
			t.Errorf("with %v, DiffWorktree succeeded", fault)
		}
		undo()
	}
}

// TestDiffBaseAfterMainMoves is the agent made from "HEAD" while the main
// checkout had a side branch out, one commit off an old main, whose main then
// moved on origin (the local main left behind) and which took it in: measured
// from where it started, it owned everything merged to main since (#587's
// 940 files, where GitHub showed 57).
func TestDiffBaseAfterMainMoves(t *testing.T) {
	testutil.GitEnv(t)
	root := testutil.FixtureRepo(t, "hello-stack")
	old := testutil.Git(t, root, "rev-parse", "main")
	testutil.Git(t, root, "checkout", "-q", "-b", "side")
	write(t, root, "side.txt", "side\n")
	testutil.Git(t, root, "add", "side.txt")
	testutil.Git(t, root, "commit", "-qm", "side")
	start := testutil.Git(t, root, "rev-parse", "HEAD")
	wt := filepath.Join(t.TempDir(), "wt")
	testutil.Git(t, root, "worktree", "add", "-q", "-b", "agentbox/w", wt, start)
	write(t, wt, "mine.txt", "mine\n")
	testutil.Git(t, wt, "add", "mine.txt")
	testutil.Git(t, wt, "commit", "-qm", "mine")

	if got := gitrepo.DiffBase(wt, "HEAD", start); got != start {
		t.Errorf("before main moves, DiffBase = %.7s, want where it started, %.7s", got, start)
	}

	// main moves on origin only; the local main stays where it was.
	testutil.Git(t, root, "checkout", "-q", "main")
	for _, f := range []string{"m1.txt", "m2.txt", "m3.txt"} {
		write(t, root, f, f+"\n")
		testutil.Git(t, root, "add", f)
		testutil.Git(t, root, "commit", "-qm", f)
	}
	moved := testutil.Git(t, root, "rev-parse", "main")
	testutil.Git(t, root, "update-ref", "refs/remotes/origin/main", moved)
	testutil.Git(t, root, "update-ref", "refs/heads/main", old)
	testutil.Git(t, root, "checkout", "-q", "side")

	if got := gitrepo.DiffBase(wt, "HEAD", start); got != start {
		t.Errorf("main moved but not taken in: DiffBase = %.7s, want %.7s", got, start)
	}
	testutil.Git(t, wt, "merge", "-q", "-m", "take in main", "origin/main")
	write(t, wt, "dirty.txt", "dirty\n")

	got := gitrepo.DiffBase(wt, "HEAD", start)
	if got != moved {
		t.Fatalf("after taking in origin's main, DiffBase = %.7s, want origin/main %.7s", got, moved)
	}
	// What GitHub shows for a pull request into main: its own commit, the
	// side commit main never had, and the uncommitted file.
	stat, err := gitrepo.DiffWorktree(wt, got, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stat, "3 files changed") || strings.Contains(stat, "m1.txt") {
		t.Errorf("diff from DiffBase:\n%s", stat)
	}
	if got := gitrepo.DiffBase(wt, "main", start); got != moved {
		t.Errorf("made from main: DiffBase = %.7s, want origin's copy %.7s", got, moved)
	}
	// A pull request into side is measured onto side alone.
	if got := gitrepo.DiffBase(wt, "HEAD", start, "side"); got != start {
		t.Errorf("onto side: DiffBase = %.7s, want %.7s", got, start)
	}
	if got := gitrepo.DiffBase(wt, "HEAD", start, "gone"); got != start {
		t.Errorf("onto a branch nobody has: DiffBase = %.7s, want the fallback %.7s", got, start)
	}
}

func TestFormatNumstat(t *testing.T) {
	got := gitrepo.FormatNumstat([]gitrepo.FileStat{{Path: "a.go", Added: 3, Removed: 1}, {Path: "i.png", Binary: true}})
	if want := "3\t1\ta.go\n-\t-\ti.png\n"; got != want {
		t.Fatalf("FormatNumstat = %q, want %q", got, want)
	}
}

func TestChangedFiles(t *testing.T) {
	dir := t.TempDir()
	g := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("init", "-q")
	must := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must("a.txt", "1")
	must("gone.txt", "1")
	g("add", "-A")
	g("commit", "-qm", "base")
	base := g("rev-parse", "HEAD")
	must("a.txt", "2")
	must(".mcp.json", "{}") // untracked still counts
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := gitrepo.ChangedFiles(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	want := []gitrepo.ChangedFile{{Path: ".mcp.json", Added: true}, {Path: "a.txt"}}
	if !slices.Equal(got, want) {
		t.Fatalf("ChangedFiles = %+v, want %+v", got, want)
	}
}

func TestChangedPaths(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	base := strings.TrimSpace(testutil.Git(t, root, "rev-parse", "HEAD"))
	wt := filepath.Join(t.TempDir(), "wt")
	testutil.Git(t, root, "worktree", "add", "-q", "-b", "feature", wt)
	if files, err := gitrepo.ChangedPaths(wt, base); err != nil || len(files) != 0 {
		t.Fatalf("fresh worktree: %q, %v", files, err)
	}
	write(t, wt, "committed.txt", "a\n")
	testutil.Git(t, wt, "add", "committed.txt")
	testutil.Git(t, wt, "commit", "-qm", "c")
	write(t, wt, "committed.txt", "a\nb\n")
	write(t, wt, "dir/untracked.txt", "u\n")
	files, err := gitrepo.ChangedPaths(wt, base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"committed.txt", "dir/untracked.txt"}) {
		t.Errorf("ChangedFiles = %q", files)
	}
}
