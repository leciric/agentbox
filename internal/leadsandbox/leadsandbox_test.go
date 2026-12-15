package leadsandbox

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary is `agentbox` too: with this set, it is
// `agentbox lead-sandbox …`.
const mainEnv = "LEADSANDBOX_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(mainEnv) == "1" {
		os.Exit(Main(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// serve starts a sandbox, as the leads' container's would be, and returns
// its socket.
func serve(t *testing.T) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "s.sock")
	go func() { _ = Serve(socket, &bytes.Buffer{}) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			return socket
		}
		if time.Now().After(deadline) {
			t.Fatal("the sandbox didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// wrapped is cmd wrapped for the sandbox at socket, through the test binary.
func wrapped(t *testing.T, socket string, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = env
	Wrap(cmd, os.Args[0], socket)
	// The wrapper's own environment is cmd.Env: the switch that makes the
	// test binary `agentbox` is added to it, and passed on, harmlessly.
	cmd.Env = append(cmd.Env, mainEnv+"=1")
	return cmd
}

func TestExecRunsTheCommandWithItsStdioAndExitCode(t *testing.T) {
	socket := serve(t)
	dir := t.TempDir()
	cmd := wrapped(t, socket, MinimalEnv(""), "sh", "-c", `read x; echo "in:$x"; pwd; echo err >&2; exit 3`)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("hello\n")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("exit: %v, want status 3", err)
	}
	if got, want := out.String(), "in:hello\n"+dir+"\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
	if errb.String() != "err\n" {
		t.Errorf("stderr %q", errb.String())
	}
}

// What the caller's process has in its environment (in a hub: the
// database's password) never reaches the command: only what cmd.Env says,
// and with none, MinimalEnv.
func TestTheCallersEnvironmentIsNotPassedOn(t *testing.T) {
	t.Setenv("AGENTBOX_HUB_DB", "postgres://u:hunter2@db/hub")
	socket := serve(t)
	cmd := exec.Command("env")
	Wrap(cmd, os.Args[0], socket)
	cmd.Env = append(cmd.Env, mainEnv+"=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "hunter2") {
		t.Fatalf("the caller's environment reached the command:\n%s", out)
	}
	if !strings.Contains(string(out), "LANG=C.UTF-8") {
		t.Errorf("no minimal environment:\n%s", out)
	}
}

// The daemon kills a chat's process with SIGKILL (exec.CommandContext): the
// command in the sandbox goes with it.
func TestKillingExecKillsTheCommand(t *testing.T) {
	socket := serve(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := wrapped(t, socket, MinimalEnv(""), "sh", "-c", `echo $$ > `+pidFile+`; exec sleep 60`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitPID(t, pidFile)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	waitGone(t, pid)
}

// A signal the daemon sends exec (SIGTERM, to stop a chat gently) reaches
// the command, whose exit is exec's.
func TestSignalsArePassedOn(t *testing.T) {
	socket := serve(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := wrapped(t, socket, MinimalEnv(""), "sh", "-c", `trap 'exit 7' TERM; echo $$ > `+pidFile+`; while :; do sleep 0.05; done`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitPID(t, pidFile)
	_ = cmd.Process.Signal(syscall.SIGTERM)
	err := cmd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Fatalf("exit: %v, want status 7", err)
	}
}

func TestACommandNotFoundIsReported(t *testing.T) {
	socket := serve(t)
	cmd := wrapped(t, socket, []string{"PATH=" + t.TempDir()}, "no-such-command")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 127 {
		t.Fatalf("exit: %v, want status 127", err)
	}
	if !strings.Contains(errb.String(), "not found") {
		t.Errorf("stderr %q", errb.String())
	}
}

func waitPID(t *testing.T, file string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(file); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the command didn't start")
	return 0
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * killWait)
	for time.Now().Before(deadline) {
		// The sandbox reaps it (it is the sandbox's child): then it's gone.
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d outlived exec", pid)
}

// A relative PATH entry is the caller's, taken from the directory it ran in,
// not from the sandbox's own.
func TestARelativePATHIsTheCallersDirectorys(t *testing.T) {
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(work, "bin", "tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := lookPath("tool", []string{"PATH=./bin:/nowhere"}, work); err != nil || got != tool {
		t.Errorf("lookPath = %q, %v; want %q", got, err, tool)
	}
	if _, err := lookPath("tool", []string{"PATH=./bin"}, t.TempDir()); err == nil {
		t.Error("found tool from another directory")
	}
}
