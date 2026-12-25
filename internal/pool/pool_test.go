//go:build linux

package pool_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/incus"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
)

// origin is a bare repository standing in for GitHub, with one commit on main.
func origin(t *testing.T) (url, main string) {
	t.Helper()
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git")
	work := filepath.Join(dir, "work")
	git(t, dir, "init", "-q", "--bare", "-b", "main", bare)
	git(t, dir, "init", "-q", "-b", "main", work)
	if err := os.WriteFile(filepath.Join(work, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", "README")
	git(t, work, "commit", "-q", "-m", "first")
	git(t, work, "push", "-q", bare, "main")
	return "file://" + bare, strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

type logWriter struct{ t *testing.T }

func (w logWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// testHub is the hub TestPoolAgentMachine places on: the stand-in
// (internal/hubtest), or a real one when $AGENTBOX_TEST_POOL_HUB has its URL,
// with a pool token in $AGENTBOX_TEST_POOL_TOKEN and a runner secret in
// $AGENTBOX_TEST_POOL_RUNNER_SECRET (agentbox-hub pool token, agentbox-hub
// pool runner-secret) and nothing in its queue. This package can't import
// the hub, which is a program of its own (D44), so a real one runs apart.
type testHub struct {
	URL, Token, Secret string
	Key                string // the pool's runner key; "" in the clear
	run                string // makes idempotency keys this run's, on a hub that remembers the last
}

func newTestHub(t *testing.T) testHub {
	if url := os.Getenv("AGENTBOX_TEST_POOL_HUB"); url != "" {
		h := testHub{URL: url, Token: os.Getenv("AGENTBOX_TEST_POOL_TOKEN"), Secret: os.Getenv("AGENTBOX_TEST_POOL_RUNNER_SECRET")}
		if h.Token == "" || h.Secret == "" {
			t.Fatal("with $AGENTBOX_TEST_POOL_HUB, set $AGENTBOX_TEST_POOL_TOKEN and $AGENTBOX_TEST_POOL_RUNNER_SECRET too")
		}
		h.run = "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		t.Logf("placing on the hub at %s", url)
		return h
	}
	h := hubtest.New(t)
	return testHub{URL: h.URL, Token: h.PoolToken(), Secret: h.RunnerSecret()}
}

// key is an idempotency key of this run.
func (h testHub) key(k string) string { return k + h.run }

// startRunner runs a runner against hub until the test ends, answering what
// Run returned.
func startRunner(t *testing.T, hub testHub, name string) (ws, secrets string, done <-chan error) {
	t.Helper()
	dir := t.TempDir()
	ws, secrets = filepath.Join(dir, "workspace"), filepath.Join(dir, "secrets")
	ctx, cancel := context.WithCancel(context.Background())
	ch, finished := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(finished)
		ch <- runner.Run(ctx, runner.Config{
			Key: hub.Key, Hub: hub.URL, Secret: hub.Secret, Hostname: name, Version: "test",
			Workspace: ws, SecretsDir: secrets, ClaimFor: 20 * time.Second, PushEvery: time.Hour,
			Log: logWriter{t},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
		}
	})
	return ws, secrets, ch
}

func me(t *testing.T) runnerapi.User {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return runnerapi.User{Name: u.Username, UID: uid, GID: gid}
}

// TestPoolAgentMachine places a machine on a hub (testHub), has a real runner
// claim and set it up, works in it through Runtime, saves its work in
// progress, stops it, and starts it again on another runner with that work
// back where it was. It does so in the clear and encrypted end to end.
func TestPoolAgentMachine(t *testing.T) {
	t.Run("clear", func(t *testing.T) { testPoolAgentMachine(t, false) })
	t.Run("encrypted", func(t *testing.T) { testPoolAgentMachine(t, true) })
}

func testPoolAgentMachine(t *testing.T, encrypted bool) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	hub := newTestHub(t)
	var connectKey string
	if encrypted {
		hub.Key, connectKey = poolKeys(t)
	}
	repo, main := origin(t)
	bare := strings.TrimPrefix(repo, "file://")
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.Token, Key: connectKey}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}

	// The daemon pushes the agent's starting commit to a temporary ref.
	tmpRef := runnerapi.TempRefPrefix + "k1"
	git(t, bare, "update-ref", tmpRef, main)
	req := hubapi.PoolPlacementRequest{IdempotencyKey: hub.key("k1"), Label: "agentbox/agent-1", Repo: repo, Branch: "agentbox/agent-1", Ref: tmpRef, Commit: main}
	p, err := c.Place(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := c.Place(ctx, req); err != nil || again.ID != p.ID {
		t.Fatalf("placing again with the same key = %v, %v; want %s", again.ID, err, p.ID)
	}
	if p.Status != hubapi.PoolQueued || p.QueuePosition != 1 {
		t.Fatalf("new placement = %+v, want queued first", p)
	}

	ws, secrets, done := startRunner(t, hub, "runner-1")
	var seen []string
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, func(p hubapi.PoolPlacement) { seen = append(seen, p.Status) }); err != nil {
		t.Fatal(err)
	}
	if seen[len(seen)-1] != hubapi.PoolConnected {
		t.Fatalf("progress = %v, want it to end connected", seen)
	}

	u := me(t)
	home := filepath.Join(t.TempDir(), "home")
	info, err := c.Setup(ctx, p.ID, runnerapi.Setup{
		Repo: repo, Branch: req.Branch, Ref: tmpRef, Commit: main, User: u, GitToken: "ghp_test",
		Files: []runnerapi.File{
			{Path: home + "/.claude/.credentials.json", Content: []byte(`{"token":"x"}`), Mode: 0o600},
			{Path: home + "/.bashrc", Content: []byte("# bash\n"), Mode: 0o644},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.Encrypted != encrypted {
		t.Fatalf("the runner says encrypted = %t, want %t", info.Encrypted, encrypted)
	}
	if !info.Ready || info.Head != main || info.Restored {
		t.Fatalf("set up = %+v, want ready at %s", info, main)
	}
	if _, err := c.Setup(ctx, p.ID, runnerapi.Setup{Repo: repo, Branch: req.Branch, User: u}); err == nil {
		t.Fatal("a second setup was taken")
	}
	// Credentials live in the tmpfs, linked from where they were asked to be.
	if link, err := os.Readlink(home + "/.claude/.credentials.json"); err != nil || !strings.HasPrefix(link, secrets+"/") {
		t.Fatalf("credentials link = %q, %v; want into %s", link, err, secrets)
	}
	if fi, err := os.Lstat(home + "/.bashrc"); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf(".bashrc = %v, %v; want a plain file", fi, err)
	}
	if b, err := os.ReadFile(filepath.Join(secrets, "git-token")); err != nil || string(b) != "ghp_test" {
		t.Fatalf("git token = %q, %v", b, err)
	}

	rt := &pool.Runtime{PoolsFile: pools, Poll: 20 * time.Millisecond}
	const name = "ab-proj-agent-1"
	rt.Add(name, pool.Machine{Pool: "team", Placement: p.ID})
	if inst, err := rt.WaitReady(ctx, name, 10*time.Second); err != nil || inst.Status != "Running" {
		t.Fatalf("WaitReady = %+v, %v", inst, err)
	}

	t.Run("exec", func(t *testing.T) {
		out, err := rt.Exec(ctx, name, "sh", "-c", "echo out; echo oops >&2; exit 3")
		if out != "out\n" {
			t.Errorf("stdout = %q", out)
		}
		if code, ok := incus.ExitCode(err); !ok || code != 3 || err.Error() != "oops" {
			t.Errorf("err = %v (code %d, %v); want exit 3 saying oops", err, code, ok)
		}
		if out, err := rt.ExecInput(ctx, strings.NewReader("abc"), name, "cat"); err != nil || out != "abc" {
			t.Errorf("ExecInput = %q, %v", out, err)
		}
		if out, err := rt.Exec(ctx, name, "git", "-C", ws, "rev-parse", "--abbrev-ref", "HEAD"); err != nil || strings.TrimSpace(out) != req.Branch {
			t.Errorf("branch = %q, %v", out, err)
		}
		var stdout bytes.Buffer
		if err := rt.UserExec(ctx, name, u.Name, "echo $((6*7))", nil, &stdout, io.Discard); err != nil || stdout.String() != "42\n" {
			t.Errorf("UserExec = %q, %v", stdout.String(), err)
		}
		var tty bytes.Buffer
		if _, err := c.Run(ctx, p.ID, runnerapi.ExecRequest{Command: []string{"sh", "-c", "test -t 0 && echo on-a-tty"}, TTY: true}, nil, &tty, nil, nil); err != nil || !strings.Contains(tty.String(), "on-a-tty") {
			t.Errorf("tty = %q, %v", tty.String(), err)
		}
	})

	t.Run("start", func(t *testing.T) {
		proc, err := rt.UserStart(name, u.Name, "cat", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(proc.Stdin, "ping\n"); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(proc.Stdout).ReadString('\n')
		if err != nil || line != "ping\n" {
			t.Fatalf("read %q, %v", line, err)
		}
		_ = proc.Stdin.Close()
		if err := proc.Wait(); err != nil {
			t.Fatalf("Wait = %v", err)
		}
	})

	t.Run("files", func(t *testing.T) {
		if err := rt.WriteFile(ctx, name, ws+"/notes/todo.txt", []byte("draft\n"), u.UID, u.GID, 0o644); err != nil {
			t.Fatal(err)
		}
		local := filepath.Join(t.TempDir(), "todo.txt")
		if err := rt.PullFile(ctx, name, ws+"/notes/todo.txt", local); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(local); string(b) != "draft\n" {
			t.Fatalf("pulled %q", b)
		}
		into := t.TempDir()
		if err := rt.PullDir(ctx, name, ws+"/notes", into); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(filepath.Join(into, "notes", "todo.txt")); string(b) != "draft\n" {
			t.Fatalf("pulled dir has %q", b)
		}
		if err := rt.PullFile(ctx, name, ws+"/nope", local); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pulling a missing file = %v, want ErrNotExist", err)
		}
	})

	t.Run("ports", func(t *testing.T) {
		// A server in the pod: the runner runs here, so its loopback is ours.
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		go func() {
			conn, err := l.Accept()
			if err == nil {
				_, _ = io.Copy(conn, conn)
				_ = conn.Close()
			}
		}()
		conn, err := rt.DialPort(ctx, name, l.Addr().(*net.TCPAddr).Port)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if _, err := conn.Write([]byte("vnc?")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "vnc?" {
			t.Fatalf("echo = %q, %v", buf, err)
		}

		// The agent's socket: a connection in the pod reaches the daemon.
		sock := filepath.Join(t.TempDir(), "agentbox.sock")
		sctx, stop := context.WithCancel(ctx)
		defer stop()
		go func() {
			_ = rt.ServeSocket(sctx, name, sock, func() (net.Conn, error) {
				daemon, agent := net.Pipe()
				go func() { _, _ = io.WriteString(daemon, "daemon here"); _ = daemon.Close() }()
				return agent, nil
			})
		}()
		var local net.Conn
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if local, err = net.Dial("unix", sock); err == nil {
				break
			}
		}
		if err != nil {
			t.Fatalf("the runner never listened on %s: %v", sock, err)
		}
		got, _ := io.ReadAll(local)
		_ = local.Close()
		if string(got) != "daemon here" {
			t.Fatalf("through the agent's socket: %q", got)
		}
	})

	// Work: a commit of the agent's own, never pushed, and a file it hasn't
	// committed.
	if _, err := rt.Exec(ctx, name, "sh", "-c", "cd "+ws+" && echo more >> README && git -c user.name=A -c user.email=a@example.com commit -qam 'more' && echo wip > scratch.txt"); err != nil {
		t.Fatal(err)
	}
	headInPod := strings.TrimSpace(mustExec(t, rt, name, "git", "-C", ws, "rev-parse", "HEAD"))
	pushed, err := c.Push(ctx, p.ID)
	if err != nil || !pushed.Pushed || pushed.Head != headInPod || pushed.Ref != runnerapi.WIPRef(req.Branch) {
		t.Fatalf("push = %+v, %v", pushed, err)
	}
	if again, err := c.Push(ctx, p.ID); err != nil || again.Pushed {
		t.Fatalf("pushing nothing new = %+v, %v; want nothing pushed", again, err)
	}
	if out := git(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads/"); strings.Contains(out, req.Branch) {
		t.Fatalf("the work in progress touched the branch: %s", out)
	}
	if status := mustExec(t, rt, name, "git", "-C", ws, "status", "--porcelain"); !strings.Contains(status, "?? scratch.txt") {
		t.Fatalf("the agent's own index changed: %q", status)
	}

	// Stopping releases the runner, which pushes and exits.
	if err := rt.Stop(ctx, name); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the runner ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the runner didn't exit when released")
	}
	if inst, err := rt.Instance(ctx, name); err != nil || inst.Status != "Stopped" {
		t.Fatalf("stopped machine = %+v, %v", inst, err)
	}
	if ended, err := c.Placement(ctx, p.ID); err != nil || ended.Status != hubapi.PoolReleased {
		t.Fatalf("placement after stop = %+v, %v", ended, err)
	}

	// Starting again is a new placement, on a new runner: the branch isn't
	// on the remote, so it starts from the temporary ref, and its work in
	// progress comes back on top.
	p2, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: hub.key("k2"), Label: req.Label, Repo: repo, Branch: req.Branch, Ref: tmpRef, Commit: main})
	if err != nil {
		t.Fatal(err)
	}
	ws2, _, done2 := startRunner(t, hub, "runner-2")
	if _, err := c.WaitConnected(ctx, p2.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	info, err = c.Setup(ctx, p2.ID, runnerapi.Setup{Repo: repo, Branch: req.Branch, Ref: tmpRef, Commit: main, User: u})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Restored || info.Head != headInPod {
		t.Fatalf("second runner = %+v; want its work restored at %s", info, headInPod)
	}
	if b, err := os.ReadFile(filepath.Join(ws2, "scratch.txt")); err != nil || string(b) != "wip\n" {
		t.Fatalf("scratch.txt = %q, %v", b, err)
	}
	rt.Add(name, pool.Machine{Pool: "team", Placement: p2.ID})
	if status := mustExec(t, rt, name, "git", "-C", ws2, "status", "--porcelain"); strings.TrimSpace(status) != "?? notes/\n?? scratch.txt" {
		t.Fatalf("restored status = %q, want only the untracked files", status)
	}

	// Ending the placement from the hub's side tells the runner too.
	if err := rt.ForceStop(ctx, name); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done2:
		if err != nil {
			t.Fatalf("the second runner ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the second runner didn't exit when its placement ended")
	}
}

func mustExec(t *testing.T, rt *pool.Runtime, name string, command ...string) string {
	t.Helper()
	out, err := rt.Exec(context.Background(), name, command...)
	if err != nil {
		t.Fatalf("%s: %v", strings.Join(command, " "), err)
	}
	return out
}

// TestRunnerExitsIdle checks a runner with nothing to do pushes and exits.
func TestRunnerExitsIdle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hub := hubtest.New(t)
	repo, _ := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "idle", Repo: repo, Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		dir := t.TempDir()
		done <- runner.Run(ctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, IdleAfter: 200 * time.Millisecond, Log: logWriter{t},
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("an idle runner kept running")
	}
}

// TestMachineStopsWhenItsRunnerLeaves checks a machine whose runner went
// away without its placement ending (its pod deleted: SIGTERM) stops rather
// than starting for good — at once, since the runner said it was stopping —
// and that its placement ends on the hub.
func TestMachineStopsWhenItsRunnerLeaves(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hub := hubtest.New(t)
	repo, _ := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "gone", Repo: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	rctx, sigterm := context.WithCancel(ctx)
	defer sigterm()
	done := make(chan error, 1)
	go func() {
		dir := t.TempDir()
		done <- runner.Run(rctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, PushEvery: time.Hour, Log: logWriter{t},
			Hostname: "runner-gone-0", Node: "aks-nodepool1-0",
		})
	}()
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	rt := &pool.Runtime{PoolsFile: pools, RunnerGone: time.Hour}
	rt.Add("m", pool.Machine{Pool: "team", Placement: p.ID})
	// Its runner is connected, but until the agent's manager has set it up
	// it is starting: nothing may run its AI tool in it before its logins.
	setUp := rt.SettingUp("m")
	if inst, err := rt.Instance(ctx, "m"); err != nil || inst.Status != "Starting" {
		t.Fatalf("machine being set up = %+v, %v; want Starting", inst, err)
	}
	setUp()
	setUp()
	if inst, err := rt.Instance(ctx, "m"); err != nil || inst.Status != "Running" {
		t.Fatalf("machine with its runner = %+v, %v", inst, err)
	}
	// The apps show where it runs: the pod from the hub, its node from the
	// runner, asked once it is connected.
	if run, ok := rt.Runner("m"); !ok || run.Pod != "runner-gone-0" || run.Node != "aks-nodepool1-0" {
		t.Fatalf("runner = %+v, %v; want runner-gone-0 on aks-nodepool1-0", run, ok)
	}

	sigterm()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the runner didn't exit on SIGTERM")
	}
	var statuses []string
	deadline := time.Now().Add(10 * time.Second)
	for {
		inst, err := rt.Instance(ctx, "m")
		if err != nil {
			t.Fatal(err)
		}
		if len(statuses) == 0 || statuses[len(statuses)-1] != inst.Status {
			statuses = append(statuses, inst.Status)
		}
		if inst.Status == "Stopped" || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := strings.Join(statuses, " "); got != "Stopped" && got != "Running Stopped" {
		t.Fatalf("statuses after the runner left = %q, want Stopped without waiting RunnerGone", got)
	}
	if ended, err := c.Placement(ctx, p.ID); err != nil || !hubapi.PoolEnded(ended.Status) {
		t.Fatalf("placement after its runner left = %+v, %v; want it ended", ended, err)
	}
	if m, _ := rt.Machine("m"); m.Placement != "" {
		t.Errorf("machine still holds placement %q", m.Placement)
	}
	if run, ok := rt.Runner("m"); ok {
		t.Errorf("stopped machine still has runner %+v", run)
	}
}

// TestRunnerWithNothingToClaim checks a runner KEDA started for a placement
// another runner took exits cleanly.
func TestRunnerWithNothingToClaim(t *testing.T) {
	hub := hubtest.New(t)
	err := runner.Run(context.Background(), runner.Config{Hub: hub.URL, Secret: hub.RunnerSecret(), ClaimFor: 300 * time.Millisecond})
	if !errors.Is(err, runner.ErrNothingToClaim) {
		t.Fatalf("Run = %v, want ErrNothingToClaim", err)
	}
	err = runner.Run(context.Background(), runner.Config{Hub: hub.URL, Secret: hubapi.RunnerSecretPrefix + "wrong", ClaimFor: time.Second})
	if err == nil || errors.Is(err, runner.ErrNothingToClaim) {
		t.Fatalf("Run with a wrong secret = %v, want it refused", err)
	}
}
