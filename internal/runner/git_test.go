//go:build linux

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/runnerapi"
)

// gitIn runs git in dir for a test, with an identity of its own, and answers
// its trimmed output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "safe.directory=*"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// origin makes a bare repository with branch main holding file.txt, and
// answers its path and main's commit.
func origin(t *testing.T) (path, main string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, "origin.git")
	gitIn(t, dir, "init", "-q", "--bare", "-b", "main", path)
	seed := filepath.Join(dir, "seed")
	gitIn(t, dir, "clone", "-q", path, seed)
	if err := os.WriteFile(filepath.Join(seed, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, seed, "add", ".")
	gitIn(t, seed, "commit", "-q", "-m", "first")
	gitIn(t, seed, "push", "-q", "origin", "HEAD:refs/heads/main")
	return path, gitIn(t, seed, "rev-parse", "HEAD")
}

// newGitRunner is a runner whose workspace is a fresh directory, set up as s
// says once it has cloned.
func newGitRunner(t *testing.T) *runner {
	t.Helper()
	dir := t.TempDir()
	return &runner{cfg: Config{Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "secrets")}}
}

// cloned clones s and records it as the runner's setup, as serveSetup does.
func (r *runner) cloned(t *testing.T, s runnerapi.Setup) {
	t.Helper()
	head, restored, err := r.clone(context.Background(), s)
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	r.mu.Lock()
	r.setup, r.head, r.restored = &s, head, restored
	r.mu.Unlock()
}

func TestCloneCheckoutOfAnExistingBranch(t *testing.T) {
	t.Parallel()
	repo, main := origin(t)
	r := newGitRunner(t)
	head, restored, err := r.clone(context.Background(), runnerapi.Setup{Repo: repo, Branch: "main", GitName: "Ann", GitEmail: "ann@x"})
	if err != nil || restored || head != main {
		t.Fatalf("clone = %q %v %v, want %q", head, restored, err, main)
	}
	ws := r.cfg.Workspace
	if got := gitIn(t, ws, "config", "user.email"); got != "ann@x" {
		t.Errorf("the repository's identity = %q", got)
	}
	if got := gitIn(t, ws, "rev-parse", "--abbrev-ref", "main@{upstream}"); got != "origin/main" {
		t.Errorf("upstream = %q", got)
	}
	// A second clone into the same workspace is refused, not merged.
	if _, _, err := r.clone(context.Background(), runnerapi.Setup{Repo: repo, Branch: "main"}); err == nil || !strings.Contains(err.Error(), "repository already") {
		t.Errorf("second clone: %v", err)
	}
}

func TestCloneMakesANewBranchFromTheRef(t *testing.T) {
	t.Parallel()
	repo, main := origin(t)
	r := newGitRunner(t)
	head, _, err := r.clone(context.Background(), runnerapi.Setup{Repo: repo, Branch: "agentbox/x", Ref: "main", Commit: main})
	if err != nil || head != main {
		t.Fatalf("clone = %q %v", head, err)
	}
	if got := gitIn(t, r.cfg.Workspace, "rev-parse", "--abbrev-ref", "HEAD"); got != "agentbox/x" {
		t.Errorf("on %q", got)
	}
	// The new branch isn't on the remote, so has no upstream to set.
	c := exec.Command("git", "-c", "safe.directory=*", "rev-parse", "agentbox/x@{upstream}")
	c.Dir = r.cfg.Workspace
	if err := c.Run(); err == nil {
		t.Error("a branch the remote lacks has an upstream")
	}
}

func TestCloneErrorPaths(t *testing.T) {
	t.Parallel()
	repo, main := origin(t)
	bad := strings.Repeat("0", 40)
	for name, tc := range map[string]struct {
		s    runnerapi.Setup
		want string
	}{
		"the ref moved since the placement was asked for": {runnerapi.Setup{Repo: repo, Branch: "b", Ref: "main", Commit: bad}, "moved since"},
		"neither the branch nor the ref":                  {runnerapi.Setup{Repo: repo, Branch: "b", Ref: "nope"}, "neither"},
		"no ref to make the branch from":                  {runnerapi.Setup{Repo: repo, Branch: "b"}, "says nothing"},
		"a repository that isn't there":                   {runnerapi.Setup{Repo: filepath.Join(t.TempDir(), "none.git"), Branch: "main"}, "git fetch"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := newGitRunner(t).clone(context.Background(), tc.s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			_ = main
		})
	}
}

// Work in progress is pushed to the branch's WIP ref only when something
// changed, a runner that is taken away and replaced brings it back, and the
// agent's own branch and index stay as they were.
func TestPushWIPAndRestoreAcrossRunners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo, main := origin(t)
	s := runnerapi.Setup{Repo: repo, Branch: "main"}

	// Before Setup there is nothing to push.
	if p, err := newGitRunner(t).pushWIP(ctx); err != nil || p.Pushed {
		t.Fatalf("pushWIP before setup = %+v %v", p, err)
	}

	a := newGitRunner(t)
	a.cloned(t, s)
	// Nothing changed since the clone: nothing pushed.
	if p, err := a.pushWIP(ctx); err != nil || p.Pushed || p.Head != main {
		t.Fatalf("clean push = %+v %v", p, err)
	}
	ws := a.cfg.Workspace
	if err := os.WriteFile(filepath.Join(ws, "file.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := a.pushWIP(ctx)
	if err != nil || !p.Pushed || p.Ref != runnerapi.WIPRef("main") || p.Head != main {
		t.Fatalf("push = %+v %v", p, err)
	}
	if got := gitIn(t, repo, "log", "-1", "--format=%s", p.Ref); got != runnerapi.WIPMarker {
		t.Errorf("the pushed commit says %q", got)
	}
	if got := gitIn(t, repo, "rev-parse", p.Ref+"^1"); got != main {
		t.Errorf("the WIP commit is on %s, not main", got)
	}
	if got := gitIn(t, ws, "rev-parse", "HEAD"); got != main {
		t.Errorf("the agent's HEAD moved to %s", got)
	}
	if got := gitIn(t, ws, "status", "--porcelain"); !strings.Contains(got, "new.txt") {
		t.Errorf("the agent's worktree was altered: %q", got)
	}
	// The same state pushes nothing again.
	if q, err := a.pushWIP(ctx); err != nil || q.Pushed {
		t.Errorf("repeat push = %+v %v", q, err)
	}

	// A replacement runner gets the work back, uncommitted.
	b := newGitRunner(t)
	head, restored, err := b.clone(ctx, s)
	if err != nil || !restored || head != main {
		t.Fatalf("restoring clone = %q %v %v", head, restored, err)
	}
	got, _ := os.ReadFile(filepath.Join(b.cfg.Workspace, "file.txt"))
	if string(got) != "two\n" {
		t.Errorf("file.txt = %q", got)
	}
	if st := gitIn(t, b.cfg.Workspace, "status", "--porcelain"); !strings.Contains(st, "?? new.txt") || !strings.Contains(st, "M file.txt") {
		t.Errorf("restored status = %q", st)
	}
}

// A branch that moved on since the WIP commit was saved keeps its own state:
// the saved work stays on its ref for someone to look at.
func TestCloneDoesNotRestoreWIPOnAMovedBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo, _ := origin(t)
	s := runnerapi.Setup{Repo: repo, Branch: "main"}
	a := newGitRunner(t)
	a.cloned(t, s)
	if err := os.WriteFile(filepath.Join(a.cfg.Workspace, "wip.txt"), []byte("w"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := a.pushWIP(ctx); err != nil || !p.Pushed {
		t.Fatalf("push = %+v %v", p, err)
	}
	// Someone commits to main from elsewhere, from the old main's sibling.
	other := filepath.Join(t.TempDir(), "o")
	gitIn(t, filepath.Dir(other), "clone", "-q", repo, other)
	gitIn(t, other, "checkout", "-q", "--orphan", "x")
	if err := os.WriteFile(filepath.Join(other, "z.txt"), []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-q", "-m", "unrelated")
	gitIn(t, other, "push", "-q", "-f", "origin", "HEAD:refs/heads/main")

	b := newGitRunner(t)
	head, restored, err := b.clone(ctx, s)
	if err != nil || restored {
		t.Fatalf("clone = %q %v %v", head, restored, err)
	}
	if _, err := os.Stat(filepath.Join(b.cfg.Workspace, "wip.txt")); err == nil {
		t.Error("work saved on another history came back")
	}
	if gitIn(t, repo, "rev-parse", runnerapi.WIPRef("main")) == "" {
		t.Error("the WIP ref is gone")
	}
}

func TestRestoreRefusesWhatItCannotTrust(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := newGitRunner(t).restore(ctx, runnerapi.Restore{Ref: "refs/agentbox/restore/b", Commit: "abc"}); err != errNotSetUp {
		t.Errorf("before setup: %v", err)
	}
	repo, main := origin(t)
	r := newGitRunner(t)
	r.cloned(t, runnerapi.Setup{Repo: repo, Branch: "main"})
	for name, req := range map[string]runnerapi.Restore{
		"a ref outside refs/agentbox": {Ref: "refs/heads/main", Commit: main},
		"no commit":                   {Ref: "refs/agentbox/restore/main"},
		"a ref the remote lacks":      {Ref: "refs/agentbox/restore/main", Commit: main},
	} {
		if _, err := r.restore(ctx, req); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
	// A ref that is somewhere else than the commit asked for.
	gitIn(t, repo, "update-ref", runnerapi.RestoreRef("main"), main)
	if _, err := r.restore(ctx, runnerapi.Restore{Ref: runnerapi.RestoreRef("main"), Commit: strings.Repeat("1", 40)}); err == nil || !strings.Contains(err.Error(), "not") {
		t.Errorf("a ref at another commit: %v", err)
	}
}

func TestRestorePutsTheWorktreeBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo, main := origin(t)
	r := newGitRunner(t)
	r.cloned(t, runnerapi.Setup{Repo: repo, Branch: "main"})
	ws := r.cfg.Workspace
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Save a state, then wander off from it.
	write("file.txt", "saved\n")
	write("kept.txt", "kept\n")
	p, err := r.pushWIP(ctx)
	if err != nil || !p.Pushed {
		t.Fatalf("push = %+v %v", p, err)
	}
	write("file.txt", "later\n")
	write("stray.txt", "stray\n")
	if err := os.Remove(filepath.Join(ws, "kept.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.restore(ctx, runnerapi.Restore{Ref: p.Ref, Commit: p.Commit}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "file.txt")); string(b) != "saved\n" {
		t.Errorf("file.txt = %q", b)
	}
	if _, err := os.Stat(filepath.Join(ws, "kept.txt")); err != nil {
		t.Errorf("kept.txt not back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "stray.txt")); err == nil {
		t.Error("an untracked file the saved state lacks stayed")
	}
	if got := gitIn(t, ws, "rev-parse", "HEAD"); got != main {
		t.Errorf("HEAD = %s", got)
	}
}
