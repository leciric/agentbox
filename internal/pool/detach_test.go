//go:build linux

package pool_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
)

// detachedRunner is a placement with a real runner, for detached commands.
func detachedRunner(t *testing.T, idle time.Duration) (*pool.Client, string, <-chan error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	hub := newTestHub(t) // a real hub with $AGENTBOX_TEST_POOL_HUB
	repo, _ := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.Token, Key: testKeys.connect}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: hub.key(t.Name()), Repo: repo, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	t.Cleanup(func() {
		stop()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
		}
	})
	go func() {
		defer close(finished)
		dir := t.TempDir()
		done <- runner.Run(rctx, runner.Config{
			Key: testKeys.runner,
			Hub: hub.URL, Secret: hub.Secret, Workspace: filepath.Join(dir, "ws"), SecretsDir: filepath.Join(dir, "s"),
			ClaimFor: 10 * time.Second, PushEvery: time.Hour, IdleAfter: idle, Log: logWriter{t},
		})
	}()
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	return c, p.ID, done
}

func readLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := r.ReadString('\n')
		ch <- res{s, err}
	}()
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("reading a line: %q, %v", got.s, got.err)
		}
		return got.s[:len(got.s)-1]
	case <-time.After(20 * time.Second):
		t.Fatal("no line")
		return ""
	}
}

// A detached command, the daemon's chat, runs on when its daemon lets it go —
// AgentBox closing — writes while nobody listens, and a daemon reattaching
// from the offset the first read to gets the rest of its output, once and in
// order, then live; its input reaches it, and it ends with its own code.
func TestDetachedCommandOutlivesItsDaemon(t *testing.T) {
	bothWays(t, testDetachedCommandOutlivesItsDaemon)
}

func testDetachedCommandOutlivesItsDaemon(t *testing.T) {
	c, id, _ := detachedRunner(t, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	script := `i=0; while [ $i -lt 100 ]; do echo "before $i"; i=$((i+1)); done
read x; echo "first daemon said $x"
i=0; while [ $i -lt 2000 ]; do echo "away $i"; i=$((i+1)); done
read y; echo "second daemon said $y"; echo >&2 "a word on stderr"
exit 3`
	if info, err := c.Info(ctx, id); err != nil || !info.Detach {
		t.Fatalf("the runner says it runs detached commands: %v, %v", info.Detach, err)
	}
	d, err := c.StartDetached(ctx, id, runnerapi.ExecRequest{Command: []string{"bash", "-c", script}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID() == "" {
		t.Fatal("no id")
	}
	out := bufio.NewReader(d.Stdout)
	for i := range 100 {
		if got, want := readLine(t, out), fmt.Sprintf("before %d", i); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	_, _ = io.WriteString(d.Stdin, "hello\n")
	if got := readLine(t, out); got != "first daemon said hello" {
		t.Fatal(got)
	}
	for i := range 10 {
		if got, want := readLine(t, out), fmt.Sprintf("away %d", i); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	d.Detach()
	if err := d.Wait(); !errors.Is(err, pool.ErrDetached) {
		t.Fatalf("Wait after Detach = %v", err)
	}
	execID, offset := d.ID(), d.Offset()
	// What it was handed before it let go is the daemon's, as an ACP
	// connection reads what it has to the end.
	next := 10
	for {
		line, err := out.ReadString('\n')
		if err != nil {
			// A frame may end mid-line: that part is handed over, and the
			// line comes again whole from the offset, which is at the last
			// line's end. An ACP connection drops it, not being JSON.
			if want := fmt.Sprintf("away %d\n", next); !strings.HasPrefix(want, line) {
				t.Fatalf("handed over %q at the end, not a part of %q", line, want)
			}
			break
		}
		if want := fmt.Sprintf("away %d\n", next); line != want {
			t.Fatalf("%q, want %q", line, want)
		}
		next++
	}
	time.Sleep(300 * time.Millisecond) // it writes the rest with nobody there

	// The next daemon, which knows only the id and the offset.
	nextDaemon := pool.NewClient(c.Pool)
	stderr := &syncBuffer{}
	again, err := nextDaemon.Reattach(ctx, id, execID, offset, true, stderr)
	if err != nil {
		t.Fatal(err)
	}
	out = bufio.NewReader(again.Stdout)
	for i := next; i < 2000; i++ {
		if got, want := readLine(t, out), fmt.Sprintf("away %d", i); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	_, _ = io.WriteString(again.Stdin, "welcome back\n")
	if got := readLine(t, out); got != "second daemon said welcome back" {
		t.Fatal(got)
	}
	var exit *pool.ExitError
	if err := again.Wait(); !errors.As(err, &exit) || exit.Code != 3 {
		t.Fatalf("Wait = %v, want exit 3", err)
	}
	// Its end was read: the runner has let it go.
	if _, err := nextDaemon.Reattach(ctx, id, execID, 0, false, nil); !errors.Is(err, pool.ErrNoDetached) {
		t.Fatalf("attaching to an ended command whose end was read = %v", err)
	}
	if _, err := nextDaemon.Reattach(ctx, id, "xnosuch", 0, false, nil); !errors.Is(err, pool.ErrNoDetached) {
		t.Fatalf("attaching to no command = %v", err)
	}
}

// A question the adapter asked just before its daemon went — read, and so
// past the offset, but never answered — comes again first to the daemon
// that reattaches, whose answer reaches it.
func TestReattachGetsUnansweredRequests(t *testing.T) {
	bothWays(t, testReattachGetsUnansweredRequests)
}

func testReattachGetsUnansweredRequests(t *testing.T) {
	c, id, _ := detachedRunner(t, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ask := `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{}}`
	answered := `{"jsonrpc":"2.0","id":6,"method":"session/request_permission","params":{"answered":true}}`
	script := `echo '` + answered + `'; read a; echo '` + ask + `'; read b; echo "answer: $b"; read c`
	d, err := c.StartDetached(ctx, id, runnerapi.ExecRequest{Command: []string{"bash", "-c", script}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(d.Stdout)
	if got := readLine(t, out); got != answered {
		t.Fatal(got)
	}
	_, _ = io.WriteString(d.Stdin, `{"jsonrpc":"2.0","id":6,"result":{}}`+"\n")
	if got := readLine(t, out); got != ask {
		t.Fatal(got)
	}
	d.Detach()
	execID, offset := d.ID(), d.Offset()

	again, err := pool.NewClient(c.Pool).Reattach(ctx, id, execID, offset, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	out = bufio.NewReader(again.Stdout)
	if got := readLine(t, out); got != ask {
		t.Fatalf("first after reattaching: %q, want the unanswered request", got)
	}
	if again.Offset() != offset {
		t.Fatalf("the request sent again moved the offset: %d, want %d", again.Offset(), offset)
	}
	_, _ = io.WriteString(again.Stdin, `{"jsonrpc":"2.0","id":7,"result":{"outcome":"ok"}}`+"\n")
	if got := readLine(t, out); got != `answer: {"jsonrpc":"2.0","id":7,"result":{"outcome":"ok"}}` {
		t.Fatal(got)
	}
	again.Kill()
	if err := again.Wait(); err == nil {
		t.Fatal("a killed command ended well")
	}
}

// A runner whose detached chat is in the middle of a turn isn't idle, though
// nobody is attached and nothing moves; once the turn has ended it is, and
// it exits.
func TestRunningTurnKeepsTheRunner(t *testing.T) { bothWays(t, testRunningTurnKeepsTheRunner) }

func testRunningTurnKeepsTheRunner(t *testing.T) {
	const idle = 400 * time.Millisecond
	c, id, done := detachedRunner(t, idle)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// A turn the adapter answers once the file appears.
	flag := filepath.Join(t.TempDir(), "go")
	script := `read p; while [ ! -e ` + flag + ` ]; do sleep 0.1; done
echo '{"jsonrpc":"2.0","id":41,"result":{"stopReason":"end_turn"}}'; sleep 600`
	d, err := c.StartDetached(ctx, id, runnerapi.ExecRequest{Command: []string{"bash", "-c", script}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(d.Stdin, `{"jsonrpc":"2.0","id":41,"method":"session/prompt","params":{}}`+"\n")
	time.Sleep(200 * time.Millisecond) // for the prompt to arrive
	d.Detach()
	select {
	case err := <-done:
		t.Fatalf("the runner exited mid-turn: %v", err)
	case <-time.After(6 * idle):
	}
	if err := writeFile(flag); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the runner didn't go idle after the turn ended")
	}
}

func writeFile(path string) error { return os.WriteFile(path, nil, 0o644) }

// syncBuffer is a buffer two goroutines may share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// A stream that dies under a running daemon — its mux gone for good, not
// just resumed — is attached to again where it got to: the chat reading it
// sees neither a gap nor a line twice, and its input still goes through.
func TestDetachedReattachesByItself(t *testing.T) { bothWays(t, testDetachedReattachesByItself) }

func testDetachedReattachesByItself(t *testing.T) {
	c, id, _ := detachedRunner(t, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	script := `i=0; while [ $i -lt 3000 ]; do echo "line $i"; i=$((i+1)); done; read x; echo "heard $x"`
	d, err := c.StartDetached(ctx, id, runnerapi.ExecRequest{Command: []string{"bash", "-c", script}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(d.Stdout)
	for i := range 3000 {
		if i == 500 || i == 2000 {
			pool.DropMux(c, id)
		}
		if got, want := readLine(t, out), fmt.Sprintf("line %d", i); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	pool.DropMux(c, id)
	_, _ = io.WriteString(d.Stdin, "you\n")
	if got := readLine(t, out); got != "heard you" {
		t.Fatal(got)
	}
	if err := d.Wait(); err != nil {
		t.Fatal(err)
	}
}
