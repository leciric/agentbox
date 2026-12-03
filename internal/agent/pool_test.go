//go:build linux

package agent_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/image"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// TestPoolAgent creates an agent on a pool of a stand-in hub, with a real
// runner serving it from this machine, then stops it, starts it again on a
// new runner, and destroys it.
//
// The runner runs as the test does, so the agent's user is one whose home,
// /home/<name>, resolves into the test's own directory: everything configure
// writes lands there. Its tmux server is the test's own too.
func TestPoolAgent(t *testing.T) {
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
	// Only the test's own tmux server, named by its socket.
	t.Cleanup(func() {
		sock := filepath.Join(dir, "tmux", "tmux-"+strconv.Itoa(os.Getuid()), "default")
		_ = exec.Command("tmux", "-S", sock, "kill-server").Run()
	})

	f := setup(t, fakeIncus(t, `exit 0`))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// GitHub, as far as the agent's project and its runner know.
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
	// A uid and gid nobody has: what the manager runs in the machine as
	// root reaches this machine's processes of that user (pkill -u), and
	// must never reach the test's own. The runner, not being root, owns
	// what it writes whatever they are.
	uid, gid := 4093517, 4093517
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	f.m.User = image.User{Name: rel, UID: uid, GID: gid}
	home := "/home/" + rel

	ws := filepath.Join(dir, "ws1")
	runnerDone := startRunner(t, hub, ws, filepath.Join(dir, "secrets1"))

	// A pool needs a project on GitHub, and a pool that is connected.
	if _, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:nope"}); err == nil || !strings.Contains(err.Error(), "no pool") {
		t.Fatalf("creating on an unknown pool = %v", err)
	}
	// And one that serves the project.
	if _, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team"}); err == nil || !strings.Contains(err.Error(), "doesn't serve project") {
		t.Fatalf("creating on a pool that doesn't serve the project = %v", err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}

	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team", Task: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Placement != "pool:team" || a.PoolPlacement == "" || a.Worktree != ws || a.Status != state.AgentReady {
		t.Fatalf("created %+v", a)
	}
	stored, err := f.st.Agent(ctx, "hello-stack", a.Name)
	if err != nil || stored.PoolPlacement != a.PoolPlacement || stored.Placement != "pool:team" {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	// The starting commit went to the agent's temporary ref.
	if out := testutil.Git(t, bare, "for-each-ref", "--format=%(refname)"); !strings.Contains(out, runnerapi.TempRefPrefix+a.Instance) {
		t.Fatalf("refs on the remote: %s", out)
	}
	// configure wrote its files into the pod, credentials into the tmpfs.
	if _, err := os.Stat(home + "/.config/agentbox/env"); err != nil {
		t.Fatalf("the agent's env file: %v", err)
	}
	if link, err := os.Readlink(home + "/.config/agentbox/env"); err != nil || !strings.HasPrefix(link, filepath.Join(dir, "secrets1")) {
		t.Fatalf("the env file is %q, %v; want a link into the tmpfs", link, err)
	}
	// Commands run in its machine, the clone, on its branch.
	out, err := f.m.Runtime.Exec(ctx, a.Instance, "git", "-C", ws, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || strings.TrimSpace(out) != a.Branch {
		t.Fatalf("branch in the pod = %q, %v; want %s", out, err, a.Branch)
	}
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Nothing pushed yet: no work here, and fetching it is no error.
	if err := f.m.FetchPoolBranch(ctx, a); err != nil {
		t.Fatalf("fetching a branch nobody pushed: %v", err)
	}
	if diff, err := f.m.Diff(a, nil, false); err != nil || diff != "" {
		t.Fatalf("the diff of a branch with nothing on it = %q, %v", diff, err)
	}
	// What it pushes from the pod comes back to this machine's branch, where
	// its diff is read: its worktree here would be the pod's.
	if err := os.WriteFile(filepath.Join(ws, "pushed.txt"), []byte("pushed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, ws, "add", "pushed.txt")
	testutil.Git(t, ws, "-c", "user.name=Agent", "-c", "user.email=agent@example.com", "commit", "-q", "-m", "Push")
	testutil.Git(t, ws, "push", "-q", "origin", "HEAD:refs/heads/"+a.Branch)
	if err := f.m.FetchPoolBranch(ctx, a); err != nil {
		t.Fatal(err)
	}
	if diff, err := f.m.Diff(a, nil, true); err != nil || !strings.Contains(diff, "pushed.txt") || strings.Contains(diff, "hello.txt") {
		t.Fatalf("the diff from its pushed branch = %q, %v", diff, err)
	}
	// Snapshots and pausing are refused, not crashed into.
	if err := f.m.Runtime.Pause(ctx, a.Instance); err == nil {
		t.Fatal("paused a pool machine")
	}

	if err := f.m.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitDone(t, runnerDone)
	if stopped, _ := f.st.Agent(ctx, "hello-stack", a.Name); stopped.PoolPlacement != "" {
		t.Fatalf("a stopped pool agent still holds %s", stopped.PoolPlacement)
	}
	if inst, err := f.m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Stopped" {
		t.Fatalf("stopped = %+v, %v", inst, err)
	}

	// Starting it again is a new placement, on a new runner, with the work
	// it hadn't committed back.
	ws2 := filepath.Join(dir, "ws2")
	runnerDone = startRunner(t, hub, ws2, filepath.Join(dir, "secrets2"))
	a, _ = f.st.Agent(ctx, "hello-stack", a.Name)
	// Not on a pool that stopped serving the project.
	if err := f.st.DisallowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Start(ctx, a); err == nil || !strings.Contains(err.Error(), "doesn't serve project") {
		t.Fatalf("starting on a pool that no longer serves the project = %v", err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Start(ctx, a); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, "hello.txt")); err != nil || string(b) != "hello\n" {
		t.Fatalf("hello.txt after starting again = %q, %v", b, err)
	}
	a, _ = f.st.Agent(ctx, "hello-stack", a.Name)
	if a.PoolPlacement == "" {
		t.Fatal("a started pool agent holds no placement")
	}

	// Work since the last push, which the runner pushes before it goes: if
	// it did so after the refs were deleted, the WIP ref would be back.
	if err := os.WriteFile(filepath.Join(ws2, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Destroy(ctx, a, agent.DestroyOptions{Force: true, DeleteBranch: true}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, runnerDone)
	if out := testutil.Git(t, bare, "for-each-ref", "--format=%(refname)", "refs/agentbox/"); strings.TrimSpace(out) != "" {
		t.Fatalf("destroying left refs on the remote: %s", out)
	}
	for _, p := range hub.Placements() {
		if !hubapi.PoolEnded(p.Status) {
			t.Fatalf("placement %s is %s after destroying", p.ID, p.Status)
		}
	}
}

func startRunner(t *testing.T, hub *hubtest.Hub, ws, secrets string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, finished := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(finished)
		done <- runner.Run(ctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Hostname: "runner", Version: "test",
			Workspace: ws, SecretsDir: secrets, AgentSocket: filepath.Join(filepath.Dir(ws), "agentbox.sock"),
			ClaimFor: time.Minute, PushEvery: time.Hour, Log: io.Discard,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
		}
	})
	return done
}

func waitDone(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the runner ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the runner didn't exit")
	}
}

// TestPoolAgentQueued creates a pool agent no runner takes: while it waits,
// its status says where it is in the pool's queue, and cancelling the create
// removes it and ends its placement.
func TestPoolAgentQueued(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, fakeIncus(t, `case "$1" in list) echo '[]' ;; esac`))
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	created := make(chan error, 1)
	go func() {
		_, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team"})
		created <- err
	}()

	var queued agent.Status
	deadline := time.Now().Add(30 * time.Second)
	for queued.PoolQueue == nil {
		if time.Now().After(deadline) {
			t.Fatal("the agent never said where it is in the queue")
		}
		time.Sleep(20 * time.Millisecond)
		statuses, err := f.m.List(context.Background(), "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range statuses {
			if s.PoolQueue != nil {
				queued = s
			}
		}
	}
	if queued.PoolQueue.Position != 1 || queued.PoolQueue.Waiting {
		t.Fatalf("queued = %+v; want first in line, not yet waiting for a machine", *queued.PoolQueue)
	}

	cancel()
	select {
	case err := <-created:
		if err == nil {
			t.Fatal("a cancelled create succeeded")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("cancelling didn't stop the create")
	}
	if statuses, _ := f.m.List(context.Background(), "hello-stack"); len(statuses) != 0 {
		t.Fatalf("after cancelling, agents = %+v", statuses)
	}
	if _, ok := f.m.Pools.Queued(queued.Instance); ok {
		t.Fatal("a cancelled agent is still queued")
	}
	for _, p := range hub.Placements() {
		if !hubapi.PoolEnded(p.Status) {
			t.Fatalf("placement %s is %s after cancelling", p.ID, p.Status)
		}
	}
	// Nor is its starting point left on the remote.
	if out := testutil.Git(t, bare, "for-each-ref", "--format=%(refname)", "refs/agentbox/"); strings.TrimSpace(out) != "" {
		t.Fatalf("cancelling left refs on the remote: %s", out)
	}
}
