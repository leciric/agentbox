//go:build linux

package pool_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
)

// cutter is a TCP proxy to the hub, for the daemon, whose connections the
// test cuts, as a hub replica going away does.
type cutter struct {
	l     net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newCutter(t *testing.T, target string) *cutter {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cutter{l: l}
	t.Cleanup(func() { _ = l.Close(); c.cut() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	return c
}

func (c *cutter) cut() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.conns) / 2
	for _, conn := range c.conns {
		_ = conn.Close()
	}
	c.conns = nil
	return n
}

// TestRunSurvivesACut runs a command in a real runner, as the daemon runs
// the AI tool's adapter (UserStart), and cuts the daemon's connection to the
// hub while it streams, twice: the mux resumes on a new connection, and the
// command's output arrives whole, once and in order, its input reaching it
// across the cuts, and it ends with its own exit code.
func TestRunSurvivesACut(t *testing.T) { bothWays(t, testRunSurvivesACut) }

func testRunSurvivesACut(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hub := hubtest.New(t)
	repo, _ := origin(t)
	u, _ := url.Parse(hub.URL)
	cut := newCutter(t, u.Host)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: "http://" + cut.l.Addr().String(), Token: hub.PoolToken(), Key: testKeys.connect}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: t.Name(), Repo: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	t.Cleanup(func() { stop(); <-done })
	go func() {
		dir := t.TempDir()
		done <- runner.Run(rctx, runner.Config{
			Key: testKeys.runner, Hub: hub.URL, Secret: hub.RunnerSecret(), Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, PushEvery: time.Hour, Log: logWriter{t},
		})
	}()
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}

	// A turn: output, then, once it hears from the daemon, more, and an
	// exit code of its own.
	const lines = 3000
	script := fmt.Sprintf(`i=0; while [ $i -lt %[1]d ]; do echo "output $i"; i=$((i+1)); done
read x; echo "heard $x"
while [ $i -lt %[2]d ]; do echo "output $i"; i=$((i+1)); done
exit 7`, lines/2, lines)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	type result struct {
		code int
		err  error
	}
	ran := make(chan result, 1)
	go func() {
		code, err := c.Run(ctx, p.ID, runnerapi.ExecRequest{Command: []string{"sh", "-c", script}}, inR, outW, io.Discard, nil)
		_ = outW.Close()
		ran <- result{code, err}
	}()
	out := bufio.NewScanner(outR)
	next := 0
	expect := func(line string) {
		t.Helper()
		if !out.Scan() {
			t.Fatalf("the output ended after %d lines: %v (%+v)", next, out.Err(), <-ran)
		}
		if out.Text() != line {
			t.Fatalf("after %d lines of output: %q, want %q", next, out.Text(), line)
		}
	}
	for ; next < lines/4; next++ {
		expect(fmt.Sprintf("output %d", next))
	}
	if n := cut.cut(); n == 0 {
		t.Fatal("nothing to cut")
	}
	for ; next < lines/2; next++ {
		expect(fmt.Sprintf("output %d", next))
	}
	cut.cut()
	_, _ = io.WriteString(inW, "the daemon\n")
	expect("heard the daemon")
	for ; next < lines; next++ {
		expect(fmt.Sprintf("output %d", next))
	}
	if out.Scan() {
		t.Fatalf("more output: %q", out.Text())
	}
	if r := <-ran; r.err != nil || r.code != 7 {
		t.Fatalf("the command ended %d, %v", r.code, r.err)
	}
	if !strings.HasPrefix(c.Pool.Hub, "http://127.0.0.1") {
		t.Fatal("the daemon didn't go through the cutter")
	}
}
