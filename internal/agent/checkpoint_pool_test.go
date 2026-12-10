//go:build linux

package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/image"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// TestPoolAgentCheckpoints checkpoints a pool agent's turns, rolls it back to
// one and forks a new pool agent from one, against the stand-in hub with real
// runners. The agent's worktree as the daemon knows it is a path that doesn't
// exist here, as /workspace doesn't on the daemon's machine: every step must
// go through its runner, never git on that path.
func TestPoolAgentCheckpoints(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	dir := t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "self"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("TMUX_TMPDIR", filepath.Join(dir, "tmux"))
	t.Setenv("TMUX", "")
	for _, d := range []string{"self", "tmux", "home"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		sock := filepath.Join(dir, "tmux", "tmux-"+strconv.Itoa(os.Getuid()), "default")
		_ = exec.Command("tmux", "-S", sock, "kill-server").Run()
	})

	f := setup(t, fakeIncus(t, `exit 0`))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	bare := filepath.Join(dir, "origin.git")
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	testutil.Git(t, f.repo.Root, "push", "-q", bare, "HEAD:refs/heads/main")
	testutil.Git(t, f.repo.Root, "remote", "add", "origin", "https://github.com/acme/hello-stack.git")
	f.m.PoolRemote = func(github.Repo) string { return "file://" + bare }
	hub := hubtest.New(t)
	pools := pool.File(f.m.Paths.Config)
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	f.m.Pools = &pool.Runtime{PoolsFile: pools, Poll: 20 * time.Millisecond}
	f.m.Runtime = agentrt.Placed{Local: f.m.Runtime, Remote: f.m.Pools}
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	f.m.User = image.User{Name: rel, UID: 4093519, GID: 4093519}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}

	ws := filepath.Join(dir, "ws1")
	startRunner(t, hub, ws, filepath.Join(dir, "secrets1"))
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team"})
	if err != nil {
		t.Fatal(err)
	}
	// The pod's path, which is nothing on this machine.
	a.Worktree = filepath.Join(dir, "in-the-pod")
	if err := f.st.SetAgentWorktree(ctx, a.Project, a.Name, a.Worktree); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		return strings.TrimSpace(testutil.Git(t, f.repo.Root, args...))
	}
	checkpoint := func(n int) state.Checkpoint {
		t.Helper()
		cp, err := f.m.Checkpoint(ctx, a, "turn-"+strconv.Itoa(n), n, "Turn "+strconv.Itoa(n))
		if err != nil {
			t.Fatalf("checkpointing turn %d: %v", n, err)
		}
		if got := git("rev-parse", cp.Ref); got != cp.Commit {
			t.Fatalf("turn %d's ref is at %s, its checkpoint %s", n, got, cp.Commit)
		}
		if got := git("rev-parse", cp.Commit+"^1"); got != cp.Head {
			t.Fatalf("turn %d was made on %s, its checkpoint says %s", n, got, cp.Head)
		}
		return cp
	}
	files := func(commit string) string {
		t.Helper()
		return git("ls-tree", "--name-only", "-r", commit)
	}

	// Nothing changed since the clone: the checkpoint is the starting
	// commit's files, on it.
	cp1 := checkpoint(1)
	if cp1.Head != a.BaseCommit || git("rev-parse", cp1.Commit+"^{tree}") != git("rev-parse", a.BaseCommit+"^{tree}") {
		t.Fatalf("turn 1 = %+v; want the files of %s on it", cp1, a.BaseCommit)
	}

	// A new file, uncommitted.
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2 := checkpoint(2)
	if cp2.Head != a.BaseCommit || !strings.Contains(files(cp2.Commit), "hello.txt") {
		t.Fatalf("turn 2 = %+v with %s", cp2, files(cp2.Commit))
	}
	// Nothing new: the work in progress it pushed last.
	if cp3 := checkpoint(3); cp3.Commit != cp2.Commit {
		t.Fatalf("turn 3, unchanged, = %s; want turn 2's %s", cp3.Commit, cp2.Commit)
	}

	// A commit of its own, never pushed, and a change after it.
	testutil.Git(t, ws, "add", "hello.txt")
	testutil.Git(t, ws, "-c", "user.name=Agent", "-c", "user.email=agent@example.com", "commit", "-q", "-m", "Hello")
	if err := os.WriteFile(filepath.Join(ws, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp4 := checkpoint(4)
	own := strings.TrimSpace(testutil.Git(t, ws, "rev-parse", "HEAD"))
	if cp4.Head != own || !strings.Contains(files(cp4.Commit), "later.txt") {
		t.Fatalf("turn 4 = %+v with %s; want it on %s", cp4, files(cp4.Commit), own)
	}
	// What a finish measures its unpushed work from: the same worktree, on
	// the commit it never pushed.
	nowWIP, wipHead, wipErr := f.m.PoolWorkInProgress(ctx, a)
	if wipErr != nil {
		t.Fatal(wipErr)
	}
	if wipHead != own || nowWIP != cp4.Commit {
		t.Fatalf("work in progress = %s on %s; want turn 4's %s on %s", nowWIP, wipHead, cp4.Commit, own)
	}

	// Rolling back to turn 2: the branch returns to the starting commit,
	// hello.txt is uncommitted again, later.txt is gone, and what it had is
	// saved.
	saved, err := f.m.RollBack(ctx, a, cp2, "the conversation")
	if err != nil {
		t.Fatal(err)
	}
	if head := strings.TrimSpace(testutil.Git(t, ws, "rev-parse", "HEAD")); head != a.BaseCommit {
		t.Fatalf("HEAD in the pod after rolling back = %s; want %s", head, a.BaseCommit)
	}
	if b, err := os.ReadFile(filepath.Join(ws, "hello.txt")); err != nil || string(b) != "hello\n" {
		t.Fatalf("hello.txt after rolling back = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "later.txt")); !os.IsNotExist(err) {
		t.Fatalf("later.txt after rolling back: %v", err)
	}
	if st := testutil.Git(t, ws, "status", "--porcelain"); strings.TrimSpace(st) != "?? hello.txt" {
		t.Fatalf("status after rolling back = %q", st)
	}
	if saved.Kind != state.CheckpointSaved || saved.Head != own || !strings.Contains(files(saved.Commit), "later.txt") {
		t.Fatalf("saved = %+v with %s", saved, files(saved.Commit))
	}
	list, err := f.m.Checkpoints(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, cp := range list {
		ids = append(ids, cp.ID)
	}
	if got := strings.Join(ids, " "); got != "turn-1 turn-2 "+saved.ID {
		t.Fatalf("checkpoints after rolling back = %s", got)
	}
	if out := git("for-each-ref", "--format=%(refname)", cp4.Ref); out != "" {
		t.Fatalf("turn 4's ref outlived its turn: %s", out)
	}
	// What a new runner would bring back is the rolled-back worktree, and
	// the checkpoint went from the remote once used.
	wip := strings.TrimSpace(testutil.Git(t, bare, "rev-parse", runnerapi.WIPRef(a.Branch)+"^{tree}"))
	if wip != git("rev-parse", cp2.Commit+"^{tree}") {
		t.Fatal("the work in progress on the remote isn't the rolled-back worktree")
	}
	if out := testutil.Git(t, bare, "for-each-ref", "--format=%(refname)", "refs/agentbox/restore/"); strings.TrimSpace(out) != "" {
		t.Fatalf("restore refs left on the remote: %s", out)
	}

	// A fork from turn 4 is a new pool agent, its branch at the agent's own
	// commit and later.txt uncommitted in its worktree.
	ws2 := filepath.Join(dir, "ws2")
	startRunner(t, hub, ws2, filepath.Join(dir, "secrets2"))
	// Turn 4 is gone with the rollback: fork from what it had saved, then.
	fork, err := f.m.Fork(ctx, a, agent.ForkOptions{Checkpoint: saved.ID})
	if err != nil {
		t.Fatal(err)
	}
	if fork.Placement != "pool:team" || fork.PoolPlacement == "" || fork.BaseCommit != own {
		t.Fatalf("fork = %+v", fork)
	}
	if head := strings.TrimSpace(testutil.Git(t, ws2, "rev-parse", "HEAD")); head != own {
		t.Fatalf("the fork's HEAD = %s; want %s", head, own)
	}
	if st := testutil.Git(t, ws2, "status", "--porcelain"); strings.TrimSpace(st) != "?? later.txt" {
		t.Fatalf("the fork's status = %q", st)
	}
	if _, err := f.m.Fork(ctx, a, agent.ForkOptions{Snapshot: "x"}); err == nil || !strings.Contains(err.Error(), "no snapshots") {
		t.Fatalf("forking a pool agent from a snapshot = %v", err)
	}
}
