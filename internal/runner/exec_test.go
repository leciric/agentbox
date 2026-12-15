//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agentbox/internal/runnerapi"
)

// execOnce runs one shell command through serveExec, sending kill after
// `killAfter` when it's positive, and returns its output and exit.
func execOnce(t *testing.T, shell string, killAfter time.Duration) (string, runnerapi.Exit) {
	t.Helper()
	r := &runner{listens: map[string]func(){}}
	srv := httptest.NewServer(http.HandlerFunc(r.serveExec))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	req, _ := json.Marshal(runnerapi.ExecRequest{Command: []string{shell}, User: "agent"})
	if err := conn.Write(ctx, websocket.MessageText, req); err != nil {
		t.Fatal(err)
	}
	if killAfter > 0 {
		time.AfterFunc(killAfter, func() {
			_ = conn.Write(ctx, websocket.MessageBinary, runnerapi.Frame(runnerapi.FrameKill, nil))
		})
	}
	var out strings.Builder
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("no exit frame: %v (output %q)", err, out.String())
		}
		kind, payload, err := runnerapi.ParseFrame(msg)
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case runnerapi.FrameStdout, runnerapi.FrameStderr:
			out.Write(payload)
		case runnerapi.FrameExit:
			var e runnerapi.Exit
			_ = json.Unmarshal(payload, &e)
			return out.String(), e
		}
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func waitPid(t *testing.T, file string) int {
	t.Helper()
	for range 100 {
		if b, err := os.ReadFile(file); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err == nil {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the background child never wrote its pid")
	return 0
}

// A background child of a command that ends normally lives on, as under
// incus exec, even when it kept the command's output open.
func TestExecLeavesBackgroundChildrenRunning(t *testing.T) {
	for name, redirect := range map[string]string{
		"redirected": ">/dev/null 2>&1",
		"inherited":  "", // holds the exec's pipes open
	} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			start := time.Now()
			out, e := execOnce(t, "nohup sh -c 'echo $$ >"+pidFile+"; exec sleep 30' "+redirect+" & echo started", 0)
			if e.Code != 0 || !strings.Contains(out, "started") {
				t.Fatalf("exit %+v, output %q", e, out)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("the exec took %s: it waited for the background child", d)
			}
			pid := waitPid(t, pidFile)
			defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
			time.Sleep(300 * time.Millisecond) // the runner's cleanup after the WebSocket closes
			if !alive(pid) {
				t.Fatal("the background child died with the exec")
			}
		})
	}
}

// An explicit kill still kills the whole group, background children too.
func TestExecKillKillsTheGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	_, e := execOnce(t, "sh -c 'echo $$ >"+pidFile+"; exec sleep 30' >/dev/null 2>&1 & sleep 30", 500*time.Millisecond)
	if e.Code != 128+int(syscall.SIGKILL) {
		t.Fatalf("exit %+v, want killed", e)
	}
	pid := waitPid(t, pidFile)
	for range 40 {
		if !alive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the background child outlived the kill")
}

func TestWriteSudoers(t *testing.T) {
	dir := t.TempDir()
	if err := writeSudoers(dir, "agent"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "90-agentbox"))
	if err != nil || string(b) != "agent ALL=(ALL) NOPASSWD:ALL\n" {
		t.Fatalf("%q, %v", b, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "90-agentbox")); fi.Mode().Perm() != 0o440 {
		t.Fatalf("mode %v, sudo wants 0440", fi.Mode().Perm())
	}
}
