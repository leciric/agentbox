//go:build linux

package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/hubtest"
	"agentbox/internal/image"
	"agentbox/internal/testutil"
)

// Linux only, like the runner it starts (startReviewRunner).

// End to end against a hub: a server's agent, asked for with no placement,
// is made on its pool, by a real runner.
func TestServerMakesAgentsOnItsPool(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	dir := t.TempDir()
	t.Setenv("TMUX_TMPDIR", filepath.Join(dir, "tmux"))
	t.Setenv("TMUX", "")
	for _, sub := range []string{"tmux", "home"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		sock := filepath.Join(dir, "tmux", "tmux-"+strconv.Itoa(os.Getuid()), "default")
		_ = exec.Command("tmux", "-S", sock, "kill-server").Run()
	})
	// GitHub, as far as the server and the runner know.
	bare := filepath.Join(dir, "origin.git")
	testutil.Git(t, dir, "init", "-q", "--bare", bare)
	rel, err := filepath.Rel("/home", filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	hub := hubtest.New(t)
	fixture := ""
	d := startServer(t, t.TempDir(), hub, func(s *Server) {
		s.poolRemote = func(github.Repo) string { return "file://" + bare }
		s.cfg.User = image.User{Name: rel, UID: 4093518, GID: 4093518}
		s.cloneHook = func(ctx context.Context, repo, dest string) error { return cloneFrom(fixture)(ctx, repo, dest) }
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture = githubFixture(t, d, "hello-stack")
	testutil.Git(t, fixture, "push", "-q", bare, "HEAD:refs/heads/main")
	j, err := d.client.CloneProject(ctx, api.CloneProjectRequest{URL: "https://github.com/acme/hello-stack"})
	if err != nil {
		t.Fatal(err)
	}
	if j = waitJobDone(t, d, j.ID); j.Status != api.JobSucceeded {
		t.Fatalf("clone job = %+v", j)
	}

	runner := startReviewRunner(t, hub, filepath.Join(dir, "r1"))
	j, err = d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-01", AI: "none"})
	if err != nil {
		t.Fatal(err)
	}
	for j.Status == api.JobRunning {
		select {
		case <-ctx.Done():
			t.Fatalf("the agent's job never finished: %+v", j)
		case <-time.After(50 * time.Millisecond):
		}
		if j, err = d.client.Job(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	if j.Status != api.JobSucceeded {
		log, _ := d.client.JobLog(ctx, j.ID)
		t.Fatalf("create job = %+v\n%s", j, log)
	}
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if a.Placement != "pool:team" || a.PoolPlacement == "" {
		t.Fatalf("the agent's placement = %q (%q); want pool:team", a.Placement, a.PoolPlacement)
	}
	if inst, err := d.srv.runtime().Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
		t.Fatalf("its machine = %+v, %v; want it running on the pool", inst, err)
	}
	if b, err := os.ReadFile(filepath.Join(a.Worktree, "README.md")); err != nil || !bytes.Contains(b, []byte("hello")) {
		t.Errorf("its workspace's README = %q, %v", b, err)
	}
	if err := d.srv.manager(nil).Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	waitRunner(t, runner)
	noIncusAsked(t, d)
}
