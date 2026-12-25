//go:build linux

package agent_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	"agentbox/internal/secrets"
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
	// And one its places allow.
	if _, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team"}); !errors.Is(err, state.ErrPlaceRefused) {
		t.Fatalf("creating on a pool the project's places don't allow = %v", err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}

	// This machine's git has no identity (HOME is the test's own), as an
	// AgentBox server's pod hasn't: the agent commits as its GitHub account.
	if err := f.m.Creds.SaveGitHubToken("work", "ghp_test"); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Creds.SaveGitHubLogin("work", "octo-dev"); err != nil {
		t.Fatal(err)
	}

	// A gitignored .env, which stays here until the project sends them.
	for name, content := range map[string]string{".git/info/exclude": ".env.local\n.env.pool\n", ".env": "SECRET=1\n", ".env.local": "HERE=1\n", ".env.pool": "SECRET=2\n"} {
		if err := os.WriteFile(filepath.Join(f.repo.Root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// With nothing to be sent, what can't be read of them is no matter.
	include := filepath.Join(f.repo.Root, ".worktreeinclude")
	if err := os.WriteFile(include, []byte("*.pem\n"), 0); err != nil {
		t.Fatal(err)
	}
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team", Task: "Say hello", CopyEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	// The runner set that identity in the clone itself.
	for key, want := range map[string]string{"user.name": "octo-dev", "user.email": "octo-dev@users.noreply.github.com"} {
		if got := strings.TrimSpace(testutil.Git(t, ws, "config", "--local", key)); got != want {
			t.Errorf("the clone's %s = %q; want %q", key, got, want)
		}
	}
	if a.Placement != "pool:team" || a.PoolPlacement == "" || a.Worktree != ws || a.Status != state.AgentReady {
		t.Fatalf("created %+v", a)
	}
	stored, err := f.st.Agent(ctx, "hello-stack", a.Name)
	if err != nil || stored.PoolPlacement != a.PoolPlacement || stored.Placement != "pool:team" {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	if err := os.Remove(include); err != nil {
		t.Fatal(err)
	}
	poolGetsSharedSecrets(ctx, t, f, filepath.Join(dir, "home", ".config", "agentbox", "secrets.env"))
	if _, err := os.Lstat(filepath.Join(ws, ".env")); !os.IsNotExist(err) {
		t.Fatalf(".env reached the pool without being turned on: %v", err)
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

	// A file the branch has by the time it starts again is left as it is.
	if err := os.WriteFile(filepath.Join(ws, ".env.local"), []byte("THEIRS=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, ws, "add", "-f", ".env.local")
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
	// Not on a pool the project's places no longer allow.
	if err := f.st.DisallowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Start(ctx, a); !errors.Is(err, state.ErrPlaceRefused) {
		t.Fatalf("starting on a pool the project's places no longer allow = %v", err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetProjectSendFiles(ctx, "hello-stack", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Start(ctx, a); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, ".env")); err != nil || string(b) != "SECRET=1\n" {
		t.Fatalf(".env once the project sends it = %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, ".env.local")); err != nil || string(b) != "THEIRS=1\n" {
		t.Fatalf("the branch's own .env.local = %q, %v", b, err)
	}
	if given, known, err := f.st.AgentGivenFiles(ctx, "hello-stack", a.Name); err != nil || !known || !slices.Equal(given, []string{".env", ".env.pool"}) {
		t.Fatalf("recorded as given %q, %v, %v", given, known, err)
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
	// .env.pool is ignored by this computer's info/exclude alone, which the clone
	// hasn't: what it pushes of its work in progress must still leave it out.
	wip, _, err := f.m.PoolWorkInProgress(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if files := testutil.Git(t, bare, "ls-tree", "-r", "--name-only", wip); !strings.Contains(files, "later.txt") || slices.Contains(strings.Fields(files), ".env.pool") {
		t.Fatalf("its work in progress on GitHub holds:\n%s", files)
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
	done, _ := startRunnerSIGTERM(t, hub, ws, secrets)
	return done
}

// startRunnerSIGTERM is startRunner, with what sends its pod SIGTERM.
func startRunnerSIGTERM(t *testing.T, hub *hubtest.Hub, ws, secrets string) (<-chan error, context.CancelFunc) {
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
	return done, cancel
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

// TestPoolAgentReplaced takes a pool agent's runner away from it — told to
// stop (SIGTERM, as a spot preemption or a drain does), then vanished — and
// checks the agent comes back on a new runner each time with its work, with
// nobody touching it; that a stopped agent, or a runner that left idle,
// isn't placed again; and that it gives up after ReplaceAttempts.
func TestPoolAgentReplaced(t *testing.T) {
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
	lost := make(chan pool.Lost, 4)
	f.m.Pools = &pool.Runtime{PoolsFile: pools, Poll: 20 * time.Millisecond, RunnerGone: 300 * time.Millisecond, StatusFor: -1,
		OnLost: func(_ string, l pool.Lost) { lost <- l }}
	f.m.Runtime = agentrt.Placed{Local: f.m.Runtime, Remote: f.m.Pools}
	// Its socket is kept, as the daemon keeps every pool agent's: that is
	// what notices its runner going with nobody looking.
	f.m.AgentSocket = func(string) string { return filepath.Join(dir, "daemon.sock") }
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	f.m.User = image.User{Name: rel, UID: 4093518, GID: 4093518}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	waitLost := func() pool.Lost {
		t.Helper()
		select {
		case l := <-lost:
			return l
		case <-time.After(30 * time.Second):
			t.Fatal("the runner's going was never noticed")
		}
		return pool.Lost{}
	}
	current := func(a state.Agent) state.Agent {
		t.Helper()
		got, err := f.st.Agent(ctx, a.Project, a.Name)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	ws1 := filepath.Join(dir, "ws1")
	_, sigterm := startRunnerSIGTERM(t, hub, ws1, filepath.Join(dir, "secrets1"))
	a, err := f.m.Create(ctx, "hello-stack", agent.CreateOptions{AI: "none", Placement: "pool:team", Task: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws1, "hello.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// SIGTERM: the runner pushes, says so, and the agent comes back on the
	// next runner with its work.
	ws2 := filepath.Join(dir, "ws2")
	startRunner(t, hub, ws2, filepath.Join(dir, "secrets2"))
	sigterm()
	l := waitLost()
	if l.Why != hubapi.PoolLeftDraining || !l.Pushed || l.Placement != a.PoolPlacement {
		t.Fatalf("lost = %+v; want draining, pushed, of %s", l, a.PoolPlacement)
	}
	// It was running there, so it stays there, though its project's places
	// no longer allow the pool.
	if err := f.st.DisallowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.m.ReplaceLost(ctx, current(a), l); err != nil || !ok {
		t.Fatalf("replacing after SIGTERM = %v, %v", ok, err)
	}
	if err := f.st.AllowPoolProject(ctx, "team", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, "hello.txt")); err != nil || string(b) != "hello\n" {
		t.Fatalf("hello.txt on the new runner = %q, %v", b, err)
	}
	a = current(a)
	if a.PoolPlacement == "" || a.PoolPlacement == l.Placement {
		t.Fatalf("replaced agent holds %q", a.PoolPlacement)
	}
	if inst, err := f.m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
		t.Fatalf("replaced = %+v, %v", inst, err)
	}
	// The same loss heard twice places it only once.
	if ok, err := f.m.ReplaceLost(ctx, current(a), l); err != nil || ok {
		t.Fatalf("replacing for an old placement = %v, %v", ok, err)
	}

	// Vanished: waited for RunnerGone, then placed again.
	ws3 := filepath.Join(dir, "ws3")
	startRunner(t, hub, ws3, filepath.Join(dir, "secrets3"))
	hub.Vanish(a.PoolPlacement)
	l = waitLost()
	if l.Why != hubapi.PoolLeftVanished || l.Placement != a.PoolPlacement {
		t.Fatalf("lost = %+v; want vanished, of %s", l, a.PoolPlacement)
	}
	if ok, err := f.m.ReplaceLost(ctx, current(a), l); err != nil || !ok {
		t.Fatalf("replacing a vanished runner = %v, %v", ok, err)
	}
	a = current(a)

	// A runner that left idle isn't replaced.
	if ok, err := f.m.ReplaceLost(ctx, a, pool.Lost{Placement: a.PoolPlacement, Why: hubapi.PoolLeftIdle}); err != nil || ok {
		t.Fatalf("replacing an idle runner = %v, %v", ok, err)
	}

	// Attempts exhausted: the third replacement in ReplaceWithin is the last.
	if !f.m.Pools.TryReplace(a.Instance, time.Now(), agent.ReplaceAttempts, agent.ReplaceWithin) {
		t.Fatal("the third attempt was refused")
	}
	hub.Vanish(a.PoolPlacement)
	l = waitLost()
	ok, err := f.m.ReplaceLost(ctx, current(a), l)
	if ok || !errors.Is(err, agent.ErrReplaceExhausted) || !strings.Contains(err.Error(), "stays stopped") {
		t.Fatalf("replacing a fourth time = %v, %v; want it refused", ok, err)
	}
	if a = current(a); a.PoolPlacement != "" {
		t.Fatalf("an agent given up on holds %q", a.PoolPlacement)
	}
	if inst, err := f.m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Stopped" {
		t.Fatalf("given up on = %+v, %v", inst, err)
	}

	// Started by hand again, then stopped: not lost, and not replaced.
	ws4 := filepath.Join(dir, "ws4")
	done4 := startRunner(t, hub, ws4, filepath.Join(dir, "secrets4"))
	if _, err := f.m.Start(ctx, a); err != nil {
		t.Fatal(err)
	}
	a = current(a)
	held := a.PoolPlacement
	if err := f.m.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done4)
	select {
	case l := <-lost:
		t.Fatalf("a stopped agent was lost: %+v", l)
	case <-time.After(time.Second):
	}
	if ok, err := f.m.ReplaceLost(ctx, current(a), pool.Lost{Placement: held, Why: hubapi.PoolLeftDraining}); err != nil || ok {
		t.Fatalf("replacing a stopped agent = %v, %v", ok, err)
	}
}

// poolGetsSharedSecrets: a pool agent has the secrets shared with its project
// in its secrets file, as they change, and loses one that isn't anymore.
func poolGetsSharedSecrets(ctx context.Context, t *testing.T, f fixture, file string) {
	t.Helper()
	if err := f.st.AddProject(ctx, state.Project{Name: "web", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	holds := func(want string) {
		t.Helper()
		if err := f.m.RewriteSecrets(ctx, "hello-stack"); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(content); (want == "" && strings.Contains(got, "MAPS_KEY")) || !strings.Contains(got, want) {
			t.Errorf("the pool agent's secrets are %q; want %q", got, want)
		}
	}
	for _, value := range []string{"one", "two"} {
		if _, err := f.m.Secrets.Set(ctx, "web", "", "MAPS_KEY", value); err != nil {
			t.Fatal(err)
		}
		if _, err := f.m.Secrets.SetDelivery(ctx, "web", "", "MAPS_KEY", secrets.Delivery{Env: true}); err != nil {
			t.Fatal(err)
		}
		if err := f.st.ShareSecret(ctx, "web", "MAPS_KEY", "hello-stack", time.Now()); err != nil {
			t.Fatal(err)
		}
		holds("MAPS_KEY='" + value + "'")
	}
	if err := f.st.UnshareSecret(ctx, "web", "MAPS_KEY", "hello-stack"); err != nil {
		t.Fatal(err)
	}
	holds("")
}
