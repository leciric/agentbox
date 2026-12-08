//go:build linux

package daemon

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
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/image"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// A pool agent's worktree is in its runner's pod, gone with the pod once its
// placement ends: what it did reaches this machine only as the branch it
// pushed to GitHub. Finished and stopped, it is offered for review from that
// branch as a local agent is from its worktree, its diff included; asking it
// for changes starts it on the pool again, and merging it merges the branch
// as GitHub has it.
func TestFinishedPoolAgentIsReviewedFromItsBranch(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	dir := t.TempDir()
	t.Setenv("TMUX_TMPDIR", filepath.Join(dir, "tmux"))
	t.Setenv("TMUX", "")
	for _, d := range []string{"tmux", "home"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		sock := filepath.Join(dir, "tmux", "tmux-"+strconv.Itoa(os.Getuid()), "default")
		_ = exec.Command("tmux", "-S", sock, "kill-server").Run()
	})
	// GitHub, as far as the project, the daemon and the runner know.
	bare := filepath.Join(dir, "origin.git")
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	// The agent's user, whose home resolves into the test's directory, with
	// a uid nobody has (as in agent.TestPoolAgent).
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
		s.cfg.User = image.User{Name: rel, UID: 4093518, GID: 4093518}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	hub := hubtest.New(t)
	if err := pool.Save(d.srv.pools.PoolsFile, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	root := d.fixtureRepo(t, "hello-stack")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "push", "-q", bare, "HEAD:refs/heads/main")
	testutil.Git(t, root, "remote", "add", "origin", "https://github.com/acme/hello-stack.git")
	if err := d.srv.store.AllowPoolProject(ctx, "team", p.Name); err != nil {
		t.Fatal(err)
	}

	runner1 := startReviewRunner(t, hub, filepath.Join(dir, "r1"))
	m := d.srv.manager(nil)
	a, err := m.Create(ctx, p.Name, agent.CreateOptions{AI: "none", Placement: "pool:team", Task: "Say hello"})
	if err != nil {
		t.Fatal(err)
	}
	ws := a.Worktree
	// The agent's work, pushed from its pod to its branch on GitHub.
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, ws, "add", "hello.txt")
	testutil.Git(t, ws, "-c", "user.name=Agent", "-c", "user.email=agent@example.com", "commit", "-q", "-m", "Say hello")
	testutil.Git(t, ws, "push", "-q", "origin", "HEAD:refs/heads/"+a.Branch)
	pushed := strings.TrimSpace(testutil.Git(t, ws, "rev-parse", "HEAD"))

	// Its worktree's path is the pod's: here, where the runner runs on this
	// machine, it would be readable, as it never is from a real daemon.
	inPod := a
	inPod.Worktree = filepath.Join(dir, "in-the-pod")
	d.srv.agentFinished(inPod, chat.TurnEnd{ChatTurnResult: api.ChatTurnResult{State: "completed", StopReason: "end_turn"}, LastMessage: "Done: hello.txt says hello, pushed."})
	// Its placement ends, and the pod with it, its worktree too.
	if err := m.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitRunner(t, runner1)
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}

	items, err := d.client.ReadyToReview(ctx, p.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Agent != a.Name {
		t.Fatalf("ready to review = %+v; want %s", items, a.Name)
	}
	if c := items[0].Changes; c == nil || c.Files != 1 || c.Insertions != 1 {
		t.Fatalf("its changes = %+v; want hello.txt's one line", c)
	}
	if got := strings.TrimSpace(testutil.Git(t, root, "rev-parse", "refs/heads/"+a.Branch)); got != pushed {
		t.Fatalf("its branch here is at %s; want what it pushed, %s", got, pushed)
	}
	diff, err := d.client.Diff(ctx, a.Ref(), false)
	if err != nil || !strings.Contains(diff, "+++ b/hello.txt") || !strings.Contains(diff, "+hello") {
		t.Fatalf("its diff = %q, %v", diff, err)
	}

	// Request changes starts it on the pool again, on a new runner, and its
	// chat (a stand-in tool's) takes them.
	if err := d.srv.store.SetAgentAI(ctx, p.Name, a.Name, "claude"); err != nil {
		t.Fatal(err)
	}
	tool := &promptTool{}
	d.srv.chat.Launch = tool.launch
	d.srv.chat.Prepare = func(context.Context, state.Agent, string, int64) error { return nil }
	runner2 := startReviewRunner(t, hub, filepath.Join(dir, "r2"))
	if _, err := d.client.RequestChanges(ctx, a.Ref(), api.RequestChangesRequest{Text: "Say goodbye too", Fingerprint: items[0].Fingerprint}); err != nil {
		t.Fatal(err)
	}
	for {
		got, err := d.srv.store.Agent(ctx, p.Name, a.Name)
		if err != nil {
			t.Fatal(err)
		}
		if inst, err := d.srv.runtime().Instance(ctx, a.Instance); got.PoolPlacement != "" && got.PoolPlacement != a.PoolPlacement && err == nil && inst.Status == "Running" {
			a = got
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("asked for changes, %s isn't running on the pool again: %+v", a.Ref(), got)
		case <-time.After(50 * time.Millisecond):
		}
	}
	for !tool.got("Say goodbye too") {
		select {
		case <-ctx.Done():
			t.Fatal("its chat never got the changes asked for")
		case <-time.After(50 * time.Millisecond):
		}
	}
	if b, err := os.ReadFile(filepath.Join(a.Worktree, "hello.txt")); err != nil || string(b) != "hello\n" {
		t.Fatalf("its work on the new runner = %q, %v", b, err)
	}
	if err := m.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitRunner(t, runner2)

	// Merging it merges its branch as GitHub has it, though nothing here
	// fetched since: pushed to by somebody after it finished, say.
	other := filepath.Join(dir, "other")
	testutil.Git(t, dir, "clone", "-q", "--branch", a.Branch, bare, other)
	if err := os.WriteFile(filepath.Join(other, "bye.txt"), []byte("bye\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, other, "add", "bye.txt")
	testutil.Git(t, other, "-c", "user.name=Somebody", "-c", "user.email=s@example.com", "commit", "-q", "-m", "Say bye")
	testutil.Git(t, other, "push", "-q", "origin", a.Branch)
	if _, err := d.client.MergeAgent(ctx, a.Ref(), api.MergeAgentRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "bye.txt")); err != nil {
		t.Fatalf("after merging, bye.txt: %v", err)
	}
}

// startReviewRunner runs a real runner against hub, in dir, until it exits
// or the test ends.
func startReviewRunner(t *testing.T, hub *hubtest.Hub, dir string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Hostname: "runner", Version: "test",
			Workspace: filepath.Join(dir, "workspace"), SecretsDir: filepath.Join(dir, "secrets"),
			AgentSocket: filepath.Join(dir, "agentbox.sock"),
			ClaimFor:    time.Minute, PushEvery: time.Hour, Log: poolRunnerLog{t},
		})
	}()
	t.Cleanup(cancel)
	return done
}

func waitRunner(t *testing.T, done <-chan error) {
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
