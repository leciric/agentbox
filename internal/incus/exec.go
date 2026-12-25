package incus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	incusclient "github.com/lxc/incus/v7/client"
	"github.com/lxc/incus/v7/shared/api"

	"agentbox/internal/trace"
)

// ExitError is a command run in an instance through the API that exited with
// a status other than 0. It reads like the *exec.ExitError the incus command
// gave, "exit status 2", and has the same ExitCode.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return "exit status " + strconv.Itoa(e.Code) }
func (e *ExitError) ExitCode() int { return e.Code }

// ExitCode returns the status a command in an instance exited with, whether
// it ran through the API (ExitError) or the incus command (*exec.ExitError);
// ok is false when err is not a command's exit.
func ExitCode(err error) (code int, ok bool) {
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		return exit.ExitCode(), true
	}
	return 0, false
}

// Exec runs a command in an instance as root and returns its stdout:
// `incus exec name -- command...`. It fails with the command's stderr.
func (c Client) Exec(ctx context.Context, name string, command ...string) (string, error) {
	return c.ExecInput(ctx, nil, name, command...)
}

// ExecInput is Exec with stdin, `incus exec name -T -- command...` when there
// is some: the command reads it, with no terminal in the way.
func (c Client) ExecInput(ctx context.Context, stdin io.Reader, name string, command ...string) (string, error) {
	args := []string{"exec", name}
	if stdin != nil {
		args = append(args, "-T")
	}
	args = append(append(args, "--"), command...)
	if c.cli() {
		return c.runInput(ctx, stdin, args...)
	}
	var stdout, stderr bytes.Buffer
	code, err := c.exec(ctx, name, command, stdin, &stdout, &stderr)
	switch {
	case err != nil:
		return stdout.String(), c.fail(args, err)
	case code == 0:
		return stdout.String(), nil
	}
	if msg := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error: "); msg != "" {
		return stdout.String(), fmt.Errorf("incus %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), c.fail(args, &ExitError{Code: code})
}

// UserCommand prepares, without running it, a login shell of user running a
// bash command inside the instance, through the incus command: for a caller
// that hands it its own terminal, which the command gives a pty.
func (c Client) UserCommand(ctx context.Context, name, user, command string) *exec.Cmd {
	return c.Command(ctx, "exec", name, "--", "runuser", "-l", user, "-c", command)
}

// UserExec runs a bash command in a login shell of user inside the instance.
// A command that fails returns its exit status as an error, which ExitCode
// reads; when Incus itself fails, what it says goes to stderr, as the incus
// command wrote it there, and the status is 1.
func (c Client) UserExec(ctx context.Context, name, user, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	if c.cli() {
		cmd := c.UserCommand(ctx, name, user, command)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		return cmd.Run()
	}
	code, err := c.exec(ctx, name, []string{"runuser", "-l", user, "-c", command}, stdin, stdout, stderr)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		if stderr != nil {
			_, _ = fmt.Fprintf(stderr, "Error: %s\n", err)
		}
		code = max(code, 1)
	}
	if code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}

// exec runs a command in an instance through the API, the way `incus exec`
// does without a terminal: TERM passed on, the output copied until the command
// has closed it. It returns the command's exit status, and an error when Incus
// couldn't run it — with the status too, when it has one. If ctx ends first,
// it returns ctx's error without waiting for the command, which is sent
// SIGKILL: left running, as it was when the incus command was killed, a
// command given up on (a timed-out git, a check retried every pass) went on
// holding the machine's CPU and memory, another of it stacking up with each
// retry. Nothing is written to stdout or stderr after it returns.
func (c Client) exec(ctx context.Context, name string, command []string, stdin io.Reader, stdout, stderr io.Writer) (code int, err error) {
	if trace.Within(ctx) {
		// Part of something being measured. What it ran isn't said: it may
		// carry a secret.
		_, span := startSpan(ctx, []string{"exec", name})
		defer func() { span.End(err) }()
	}
	s, err := c.server(ctx)
	if err != nil {
		return -1, err
	}
	if stdin == nil {
		stdin = bytes.NewReader(nil) // what /dev/null gave the command
	}
	env := map[string]string{}
	if term, ok := os.LookupEnv("TERM"); ok {
		env["TERM"] = term
	}
	out := &outputs{}
	defer out.close()
	control := make(chan *websocket.Conn, 1)
	args := &incusclient.InstanceExecArgs{
		Stdin:    stdin,
		Stdout:   out.to(stdout),
		Stderr:   out.to(stderr),
		DataDone: make(chan bool),
		Control:  func(conn *websocket.Conn) { control <- conn },
	}
	op, err := s.ExecInstance(name, api.InstanceExecPost{Command: command, WaitForWS: true, Environment: env}, args)
	if err == nil {
		err = wait(ctx, op, nil)
	}
	// Past ctx, what Incus's client answers names the deadline only in its
	// text, and can come before ctx itself reports it: the error is ctx's
	// own, so callers can tell it from a failure.
	if err := ended(ctx); err != nil {
		killExec(control)
		return -1, err
	}
	if op == nil {
		return -1, err
	}
	code = -1
	if status, ok := op.Get().Metadata["return"].(float64); ok {
		code = int(status)
	}
	if err != nil {
		return code, err
	}
	select {
	case <-args.DataDone: // the output has all been copied
	case <-ctx.Done():
		killExec(control)
		return -1, ctx.Err()
	}
	return code, nil
}

// ended is ctx's error once it is done or past its deadline, which a
// connection's own deadline reaches a moment before ctx's timer fires.
func ended(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

// killExec sends SIGKILL to a command given up on, over its exec's control
// socket, when Incus gave it one.
func killExec(control <-chan *websocket.Conn) {
	select {
	case conn := <-control:
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = conn.WriteJSON(api.InstanceExecControl{Command: "signal", Signal: 9}) // SIGKILL, in the machine
		_ = conn.Close()
	default:
	}
}

// outputs guards a command's stdout and stderr: one write at a time, since
// callers pass the same buffer for both, as exec.Cmd allows, and none once
// exec has returned, since the buffer is its caller's again by then.
type outputs struct {
	mu     sync.Mutex
	closed bool
}

func (o *outputs) to(w io.Writer) io.Writer {
	if w == nil {
		return nil
	}
	return writerFunc(func(p []byte) (int, error) {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.closed {
			return len(p), nil
		}
		return w.Write(p)
	})
}

func (o *outputs) close() {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// WriteFile writes content to path inside the instance, creating parent
// directories. The content goes through stdin, never the command line. It is
// read with cat: reopening /dev/stdin fails in unprivileged containers, because
// the pipe belongs to host root.
//
// A symlink at path is replaced by the file, never written through. A link
// whose target is gone fails the write with "Directory nonexistent" (an
// agent's home once held links into a /t that a restart had emptied, and the
// machine couldn't start), and one the agent's user made would have root,
// who runs this, write wherever it points.
//
// Incus occasionally fails a fresh exec with "Failed to retrieve PID of
// executing child process" (see RetryPIDFailure). WriteFile's steps are
// idempotent, so it retries that.
func (c Client) WriteFile(ctx context.Context, name, path string, content []byte, uid, gid int, mode os.FileMode) error {
	// The parent directories this creates belong to uid:gid too, not to root
	// (who runs this): the file's owner must be able to add to its directory.
	const script = `set -e; d="$(dirname "$1")"; top=; while [ ! -e "$d" ] && [ "$d" != / ] && [ "$d" != . ]; do top="$d"; d="$(dirname "$d")"; done; ` +
		`mkdir -p "$(dirname "$1")"; if [ -n "$top" ]; then find "$top" -type d -exec chown "$2" {} +; fi; ` +
		`if [ -L "$1" ]; then rm -f "$1"; fi; (umask 077 && cat >"$1"); chown "$2" "$1"; chmod "$3" "$1"`
	args := []string{"sh", "-c", script, "sh", path, fmt.Sprintf("%d:%d", uid, gid), strconv.FormatUint(uint64(mode.Perm()), 8)}
	return RetryPIDFailure(ctx, func() error {
		_, err := c.ExecInput(ctx, bytes.NewReader(content), name, args...)
		return err
	})
}

// RetryPIDFailure runs start, and again after a growing pause when it fails
// with Incus' "Failed to retrieve PID of executing child process": a race in
// its own exec bridge, seen intermittently in production, gone on the next
// try. It gives up after pidRetries tries in all and returns the last error;
// any other error returns at once. start must be safe to run again: a
// command that failed this way never ran.
func RetryPIDFailure(ctx context.Context, start func() error) error {
	var err error
	for attempt := 0; attempt < pidRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(pidRetryBackoff << (attempt - 1)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err = start()
		if !IsPIDRetrieveFailure(err) {
			return err
		}
	}
	return err
}

// pidRetries is how many times RetryPIDFailure tries in total before giving
// up on repeated "Failed to retrieve PID" failures.
const pidRetries = 3

// pidRetryBackoff is the pause before the first retry, doubled for each after.
const pidRetryBackoff = 300 * time.Millisecond

// IsPIDRetrieveFailure reports whether err is Incus' own "Failed to retrieve
// PID of executing child process": a transient hiccup in its exec bridge,
// not a problem with the command or the instance.
func IsPIDRetrieveFailure(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Failed to retrieve PID of executing child process")
}
