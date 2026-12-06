//go:build linux

package agent_test

import (
	"context"
	"errors"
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

// TestMoveAgent moves an agent from this machine to a pool, with a real
// runner serving it, and checks that its branch, commits, uncommitted changes
// and untracked files are there and its old machine and worktree here are
// gone; then moves it back with making its machine here failing, and checks
// that it is left on the pool, stopped, with its work still on GitHub to
// start again from.
func TestMoveAgent(t *testing.T) {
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
	log := filepath.Join(dir, "incus.log")
	t.Setenv("INCUS_LOG", log)
	// This machine's Incus: the agent's instance, stopped, until deleted;
	// a base image that is ready, and copying it fails.
	f := setup(t, fakeIncus(t, `echo "$*" >> "$INCUS_LOG"
case "$1" in
  list) [ -e "$INCUS_LOG.deleted" ] && echo '[]' || echo '[{"name":"ab-hello-stack-agent-01","status":"Stopped"}]' ;;
  delete) touch "$INCUS_LOG.deleted" ;;
  query) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
  copy) echo "Error: simulated copy failure" >&2; exit 1 ;;
esac
exit 0`))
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
	f.m.User = image.User{Name: rel, UID: 4093517, GID: 4093517}

	// An agent on this machine with a commit of its own, a change it hasn't
	// committed, a file it hasn't added and one it deleted.
	base, err := f.repo.ResolveCommit("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	a := state.Agent{Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/agent-01", BaseRef: "main", BaseCommit: base, Worktree: filepath.Join(dir, "local", "agent-01"),
		Status: state.AgentReady, CreatedAt: time.Now()}
	if err := f.repo.AddWorktree(a.Worktree, a.Branch, base, "agentbox: "+a.Ref()); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	write := func(root, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(a.Worktree, "committed.txt", "committed\n")
	testutil.Git(t, a.Worktree, "add", "committed.txt")
	testutil.Git(t, a.Worktree, "-c", "user.name=Agent", "-c", "user.email=agent@example.com", "commit", "-q", "-m", "Committed")
	head := strings.TrimSpace(testutil.Git(t, a.Worktree, "rev-parse", "HEAD"))
	write(a.Worktree, "committed.txt", "changed, not committed\n")
	write(a.Worktree, "untracked.txt", "untracked\n")
	tracked := strings.Fields(testutil.Git(t, a.Worktree, "ls-files"))
	gone := ""
	for _, file := range tracked {
		if file != "committed.txt" && !strings.Contains(file, "/") {
			gone = file
			break
		}
	}
	if gone == "" {
		t.Fatalf("no file to delete among %v", tracked)
	}
	if err := os.Remove(filepath.Join(a.Worktree, gone)); err != nil {
		t.Fatal(err)
	}

	// Not to where it is, nor to a pool that doesn't serve its project.
	if _, err := f.m.Move(ctx, a, "local"); !errors.Is(err, agent.ErrSamePlace) {
		t.Fatalf("moving to where it is = %v", err)
	}
	if _, err := f.m.Move(ctx, a, "pool:team"); err == nil || !strings.Contains(err.Error(), "doesn't serve project") {
		t.Fatalf("moving to a pool that doesn't serve the project = %v", err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}

	ws := filepath.Join(dir, "ws1")
	runnerDone := startRunner(t, hub, ws, filepath.Join(dir, "secrets1"))
	res, err := f.m.Move(ctx, a, "pool:team")
	if err != nil {
		t.Fatal(err)
	}
	if res.From != pool.Local || res.To != "pool:team" || res.Head != head || res.SessionCarried {
		t.Fatalf("moved %+v; want from local to pool:team on %s", res, head)
	}
	moved, err := f.st.Agent(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Placement != "pool:team" || moved.Worktree != ws || moved.PoolPlacement == "" || moved.Status != state.AgentReady {
		t.Fatalf("after moving, the agent is %+v", moved)
	}
	// Its work is in the pod, as it was here.
	if got := strings.TrimSpace(testutil.Git(t, ws, "rev-parse", "HEAD")); got != head {
		t.Fatalf("HEAD in the pod = %s, want %s", got, head)
	}
	for name, want := range map[string]string{"committed.txt": "changed, not committed\n", "untracked.txt": "untracked\n"} {
		if b, err := os.ReadFile(filepath.Join(ws, name)); err != nil || string(b) != want {
			t.Fatalf("%s in the pod = %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, gone)); !os.IsNotExist(err) {
		t.Fatalf("%s, which it deleted, is back in the pod: %v", gone, err)
	}
	status := "\n" + testutil.Git(t, ws, "status", "--porcelain")
	for _, want := range []string{"M committed.txt", "?? untracked.txt", "D " + gone} {
		if !strings.Contains(status, "\n"+want) && !strings.Contains(status, "\n "+want) {
			t.Fatalf("status in the pod lacks %q:\n%s", want, status)
		}
	}
	// Its old machine and worktree here are gone; its branch stays.
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "delete --force ab-hello-stack-agent-01") {
		t.Fatalf("its old machine wasn't deleted:\n%s", calls)
	}
	if _, err := os.Stat(a.Worktree); !os.IsNotExist(err) {
		t.Fatalf("its old worktree is still here: %v", err)
	}
	if !f.repo.BranchExists(a.Branch) {
		t.Fatal("its branch went with its worktree")
	}
	if _, err := f.repo.ResolveRef("refs/agentbox/move/agent-01"); err == nil {
		t.Fatal("the move's ref was left behind")
	}

	// More work there, then back here, where making its machine fails.
	write(ws, "on-pool.txt", "made on the pool\n")
	if _, err := f.m.Move(ctx, moved, "pool:team"); !errors.Is(err, agent.ErrSamePlace) {
		t.Fatalf("moving to the pool it is on = %v", err)
	}
	_, err = f.m.Move(ctx, moved, "local")
	if err == nil || !strings.Contains(err.Error(), "simulated copy failure") {
		t.Fatalf("moving back with the copy failing = %v", err)
	}
	waitDone(t, runnerDone)
	back, err := f.st.Agent(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if back.Placement != "pool:team" || back.Worktree != runnerapi.Workspace || back.PoolPlacement != "" {
		t.Fatalf("after a failed move here, the agent is %+v; want it on the pool, stopped", back)
	}
	if !f.m.Pools.Has(back.Instance) {
		t.Fatal("the pool runtime forgot the agent it is on")
	}
	if _, err := os.Stat(f.m.WorktreeFor(state.Project{Name: "hello-stack"}, a.Name)); !os.IsNotExist(err) {
		t.Fatalf("the failed move left a worktree here: %v", err)
	}
	// Its work, the pool's last included, is on GitHub to start again from.
	wip := strings.TrimSpace(testutil.Git(t, bare, "rev-parse", runnerapi.WIPRef(a.Branch)))
	if files := testutil.Git(t, bare, "ls-tree", "--name-only", wip); !strings.Contains(files, "on-pool.txt") || !strings.Contains(files, "untracked.txt") {
		t.Fatalf("the work in progress on GitHub has:\n%s", files)
	}

	// Starting it again carries on on a new runner with all of it.
	ws2 := filepath.Join(dir, "ws2")
	startRunner(t, hub, ws2, filepath.Join(dir, "secrets2"))
	if _, err := f.m.Start(ctx, back); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, "on-pool.txt")); err != nil || string(b) != "made on the pool\n" {
		t.Fatalf("on-pool.txt after starting again = %q, %v", b, err)
	}
}
