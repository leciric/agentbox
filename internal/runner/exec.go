//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/hashicorp/yamux"

	"agentbox/internal/runnerapi"
)

const rootPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// command is what an ExecRequest runs: as root, its argv; for a user, one
// shell command in their login shell, as runuser -l does on Incus. A runner
// that isn't root (under test) runs it as itself.
func command(req runnerapi.ExecRequest) (*exec.Cmd, error) {
	if len(req.Command) == 0 {
		return nil, errors.New("no command")
	}
	var cmd *exec.Cmd
	switch {
	case os.Geteuid() != 0:
		// Under test: everything runs as the runner does.
		if req.User != "" {
			cmd = exec.Command("bash", "-c", req.Command[0])
		} else {
			cmd = exec.Command(req.Command[0], req.Command[1:]...)
		}
		cmd.Env = os.Environ()
	case req.User == "":
		cmd = exec.Command(req.Command[0], req.Command[1:]...)
		cmd.Env = []string{"PATH=" + rootPath, "HOME=/root", "LANG=C.UTF-8"}
		cmd.Dir = "/root"
	default:
		cmd = exec.Command("runuser", "-l", req.User, "-c", req.Command[0])
		cmd.Env = []string{"PATH=" + rootPath, "LANG=C.UTF-8"}
	}
	if req.TTY {
		cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	}
	return cmd, nil
}

// serveExec runs a command for a WebSocket: its first message the
// ExecRequest, then frames both ways until the command ends with FrameExit.
// The command dies with its WebSocket, unless it is detached (detach.go).
func (r *runner) serveExec(w http.ResponseWriter, req *http.Request) {
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(4 << 20)
	ctx := req.Context()
	typ, first, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		_ = conn.Close(websocket.StatusPolicyViolation, "the first message is the request")
		return
	}
	var er runnerapi.ExecRequest
	if err := json.Unmarshal(first, &er); err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "the request isn't JSON")
		return
	}
	r.runExec(ctx, er, wsFrames{conn})
}

// frames is how runExec reads and writes exec frames: on a WebSocket of its
// own (PathExec), or on a mux stream (PathMux).
type frames interface {
	readFrame(ctx context.Context) (kind byte, payload []byte, err error)
	writeFrame(ctx context.Context, kind byte, payload []byte) error
	// finish ends the connection once the exit frame is written.
	finish()
}

type wsFrames struct{ conn *websocket.Conn }

func (f wsFrames) readFrame(ctx context.Context) (byte, []byte, error) {
	for {
		_, msg, err := f.conn.Read(ctx)
		if err != nil {
			return 0, nil, err
		}
		if kind, payload, err := runnerapi.ParseFrame(msg); err == nil {
			return kind, payload, nil
		}
	}
}

func (f wsFrames) writeFrame(ctx context.Context, kind byte, p []byte) error {
	return f.conn.Write(ctx, websocket.MessageBinary, runnerapi.Frame(kind, p))
}

func (f wsFrames) finish() { _ = f.conn.Close(websocket.StatusNormalClosure, "") }

// runExec runs er, its input and output going as frames on fr, until it ends.
func (r *runner) runExec(ctx context.Context, er runnerapi.ExecRequest, fr frames) {
	if er.Detach {
		r.runDetached(ctx, er, fr)
		return
	}
	send := func(kind byte, p []byte) error {
		r.touch()
		return fr.writeFrame(ctx, kind, p)
	}
	exit := func(code int, err error) {
		e := runnerapi.Exit{Code: code}
		if err != nil {
			e.Error = err.Error()
		}
		b, _ := json.Marshal(e)
		_ = fr.writeFrame(ctx, runnerapi.FrameExit, b)
		fr.finish()
	}
	cmd, err := command(er)
	if err != nil {
		exit(-1, err)
		return
	}
	p, err := start(cmd, er)
	if err != nil {
		exit(-1, err)
		return
	}
	// Input, resizes and kills, until the WebSocket goes. A WebSocket that
	// goes before the command has ended is a cancel, which kills its group;
	// once it has ended, its background children (nohup cmd &) live on, as
	// they do under incus exec.
	go func() {
		defer func() {
			if !p.exited.Load() {
				p.kill()
			}
		}()
		for {
			kind, payload, err := fr.readFrame(ctx)
			if err != nil {
				return
			}
			r.touch()
			switch kind {
			case runnerapi.FrameStdin:
				if _, err := p.stdin.Write(payload); err != nil {
					p.closeStdin()
				}
			case runnerapi.FrameCloseStdin:
				p.closeStdin()
			case runnerapi.FrameResize:
				var rs runnerapi.Resize
				if json.Unmarshal(payload, &rs) == nil && p.tty != nil {
					_ = pty.Setsize(p.tty, &pty.Winsize{Rows: uint16(rs.Rows), Cols: uint16(rs.Cols)})
				}
			case runnerapi.FrameKill:
				p.kill()
			}
		}
	}()
	var copies sync.WaitGroup
	pump := func(kind byte, from io.Reader) {
		defer copies.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := from.Read(buf)
			if n > 0 && send(kind, buf[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}
	copies.Add(len(p.outputs))
	for kind, out := range p.outputs {
		go pump(kind, out)
	}
	err = cmd.Wait()
	p.exited.Store(true)
	// What the command wrote may be in its pipes or terminal still: wait for
	// it, a little, since a background child that kept them open (nohup cmd &
	// without a redirect) keeps them from ever ending.
	done := make(chan struct{})
	go func() { copies.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	p.closeOutputs()
	exit(exitCode(err))
}

// process is a started command: its input, its outputs by frame kind, and
// its terminal when it has one.
type process struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	outputs   map[byte]io.Reader
	tty       *os.File
	stdinOnce sync.Once
	// exited is set once the command has ended by itself.
	exited atomic.Bool
	// closers are the runner's ends of the command's pipes.
	closers []io.Closer
}

func (p *process) closeOutputs() {
	if p.tty != nil {
		_ = p.tty.Close()
	}
	for _, c := range p.closers {
		_ = c.Close()
	}
}

func start(cmd *exec.Cmd, req runnerapi.ExecRequest) (*process, error) {
	p := &process{cmd: cmd, outputs: map[byte]io.Reader{}}
	if req.TTY {
		rows, cols := req.Rows, req.Cols
		if rows <= 0 || cols <= 0 {
			rows, cols = 24, 80
		}
		tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
		if err != nil {
			return nil, err
		}
		p.tty, p.stdin = tty, tty
		p.outputs[runnerapi.FrameStdout] = tty
		return p, nil
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Pipes of our own rather than StdoutPipe, which Wait closes: Wait
	// returns when the command ends, not when the last child holding its
	// output does.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderr, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdout.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	err = cmd.Start()
	_ = stdoutW.Close()
	_ = stderrW.Close()
	if err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	p.closers = []io.Closer{stdout, stderr}
	p.stdin = stdin
	p.outputs[runnerapi.FrameStdout] = stdout
	p.outputs[runnerapi.FrameStderr] = stderr
	return p, nil
}

func (p *process) closeStdin() {
	p.stdinOnce.Do(func() {
		if p.tty != nil {
			_, _ = p.tty.Write([]byte{4}) // ^D: a terminal has no end of input
			return
		}
		_ = p.stdin.Close()
	})
}

// kill kills the command and everything in its process group (pty.Start
// makes it a session leader, so its group is its own): an explicit FrameKill,
// or a cancel (the WebSocket gone while it runs).
func (p *process) kill() {
	if p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	_ = p.cmd.Process.Kill()
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return -1, err
}

// serveDial carries one TCP connection to a port in the pod.
func (r *runner) serveDial(w http.ResponseWriter, req *http.Request) {
	port, err := strconv.Atoi(req.URL.Query().Get("port"))
	if err != nil || port <= 0 || port > 65535 {
		fail(w, http.StatusBadRequest, "port must be a TCP port")
		return
	}
	target, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 10*time.Second)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	defer func() { _ = target.Close() }()
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(-1)
	ws := websocket.NetConn(req.Context(), conn, websocket.MessageBinary)
	defer func() { _ = ws.Close() }()
	r.bridge(ws, target)
}

// bridge copies both ways until either side ends, touching the runner as
// bytes go.
func (r *runner) bridge(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, activity{src, r})
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	// One side is done; give the other a moment to finish its half.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// activity is a reader that touches the runner as it reads.
type activity struct {
	io.Reader
	r *runner
}

func (a activity) Read(p []byte) (int, error) {
	n, err := a.Reader.Read(p)
	if n > 0 {
		a.r.touch()
	}
	return n, err
}

// serveListen listens on a unix socket in the pod for the daemon, carrying
// every connection to it back over the WebSocket as a yamux stream. Only one
// WebSocket serves a path at a time: a new one takes it over, as a daemon
// coming back after a restart does.
func (r *runner) serveListen(w http.ResponseWriter, req *http.Request) {
	path := req.URL.Query().Get("path")
	if !filepath.IsAbs(path) {
		fail(w, http.StatusBadRequest, "path must be absolute")
		return
	}
	conn, config, err := r.acceptResumable(w, req)
	if conn == nil || err != nil {
		return // or a connection taken over by the stream it resumed
	}
	r.serveListenOn(conn, config, path)
}

// serveListenOn listens on the unix socket path, and carries every connection
// to it over conn, until it ends.
func (r *runner) serveListenOn(conn net.Conn, config *yamux.Config, path string) {
	path = filepath.Clean(path)
	session, err := yamux.Client(conn, config)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer func() { _ = session.Close() }()

	r.mu.Lock()
	if stop := r.listens[path]; stop != nil {
		stop()
	}
	r.listens[path] = func() { _ = session.Close() }
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.listens, path)
		r.mu.Unlock()
	}()

	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		r.logf("listening on %s: %v", path, err)
		return
	}
	defer func() { _ = l.Close(); _ = os.Remove(path) }()
	// Every user in the pod reaches AgentBox through it, as on Incus.
	_ = os.Chmod(path, 0o666)
	go func() {
		<-session.CloseChan()
		_ = l.Close()
	}()
	for {
		local, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = local.Close() }()
			stream, err := session.Open()
			if err != nil {
				return
			}
			defer func() { _ = stream.Close() }()
			r.bridge(local, stream)
		}()
	}
}
