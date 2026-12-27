package hostcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
)

// Host is the user's computer's end: it keeps what the user approved, and
// runs it when the daemon asks.
type Host struct {
	// Approvals is the file the approvals are in.
	Approvals string
	// Home is the user's home, where commands run.
	Home string
	// Windows is set in AgentBox's WSL distro, where the user's programs are
	// Windows' as well as the distro's (windows.go).
	Windows *Windows
	Logf    func(format string, args ...any)
	// StopGrace is how long a command has to end once its stdin is closed;
	// then it gets SIGTERM, and TermGrace later SIGKILL. QuitGrace is
	// StopGrace when this process is itself stopping.
	StopGrace, TermGrace, QuitGrace time.Duration

	mu       sync.Mutex
	link     *json.Encoder
	linkConn net.Conn
	asked    map[string][]chan told
	store    *approvals
	running  int
	runs     sync.WaitGroup
}

// maxRunning bounds the commands at once: each connector has one process.
const maxRunning = 16

func (h *Host) logf(format string, args ...any) {
	if h.Logf != nil {
		h.Logf(format, args...)
	}
}

func (h *Host) approvals() *approvals {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.store == nil {
		h.store = &approvals{file: h.Approvals}
	}
	return h.store
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// retryEvery is how often a host without a daemon to attach to tries again.
const retryEvery = 2 * time.Second

// Serve attaches to the daemon dial reaches and runs what it asks for, until
// ctx ends, attaching again when the daemon or the VM goes and comes back.
// Every command it started has ended when it returns.
func (h *Host) Serve(ctx context.Context, dial func(context.Context) (net.Conn, error)) {
	defer h.runs.Wait()
	said := ""
	for ctx.Err() == nil {
		err := h.attached(ctx, dial)
		// What ran for the daemon that went ends before the next is heard:
		// never two copies of one command.
		h.runs.Wait()
		wait := retryEvery
		var refused refusedError
		if errors.As(err, &refused) {
			wait = 15 * retryEvery // a daemon from before this, most likely
			if said != err.Error() {
				said = err.Error()
				h.logf("connectors' commands: %v", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

type refusedError string

func (e refusedError) Error() string { return "the daemon refused: " + string(e) }

// attach opens path on the daemon and takes the connection over.
func attach(ctx context.Context, dial func(context.Context) (net.Conn, error), path string) (net.Conn, *bufio.Reader, error) {
	conn, err := dial(ctx)
	if err != nil {
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(attachTimeout))
	req, _ := http.NewRequest(http.MethodGet, "http://agentbox"+path, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", upgradeTo)
	r := bufio.NewReader(conn)
	resp, err := (*http.Response)(nil), req.Write(conn)
	if err == nil {
		resp, err = http.ReadResponse(r, req)
	}
	if err == nil && resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		err = refusedError(resp.Status + " " + strings.TrimSpace(string(b)))
	}
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, r, nil
}

func (h *Host) attached(ctx context.Context, dial func(context.Context) (net.Conn, error)) error {
	conn, r, err := attach(ctx, dial, LinkPath)
	if err != nil {
		return err
	}
	// runCtx ends with this attachment, and stops what it started.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = conn.Close() }()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	h.mu.Lock()
	h.link, h.linkConn = json.NewEncoder(conn), conn
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.link, h.linkConn = nil, nil
		for id, waiting := range h.asked {
			for _, ch := range waiting {
				ch <- told{ID: id, Error: "AgentBox stopped before it answered"}
			}
		}
		h.asked = nil
		h.mu.Unlock()
	}()
	if err := h.hello(); err != nil {
		return err
	}
	messages := json.NewDecoder(r)
	for {
		var m message
		if err := messages.Decode(&m); err != nil {
			return err
		}
		switch {
		case m.Told != nil:
			h.mu.Lock()
			waiting := h.asked[m.Told.ID]
			delete(h.asked, m.Told.ID)
			h.mu.Unlock()
			for _, ch := range waiting {
				ch <- *m.Told
			}
		case m.Start != nil:
			s := *m.Start
			h.runs.Go(func() { h.serveRun(runCtx, ctx, dial, s) })
		case m.Forget != "":
			if err := h.revoke(m.Forget); err != nil {
				h.logf("forgetting a connector's approval: %v", err)
			}
		}
	}
}

func (h *Host) send(m message) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.link == nil {
		return errors.New("AgentBox's daemon isn't connected: is it running?")
	}
	_ = h.linkConn.SetWriteDeadline(time.Now().Add(attachTimeout))
	return h.link.Encode(m)
}

// hello tells the daemon what is approved.
func (h *Host) hello() error {
	all, err := h.approvals().all()
	if err != nil {
		h.logf("connectors' approvals: %v", err)
	}
	approved := make(map[string]string, len(all)+1)
	for id, a := range all {
		approved[id] = a.Fingerprint()
	}
	if len(approved) == 0 {
		approved[""] = "" // omitempty would leave out that there are none
	}
	return h.send(message{Hello: approved})
}

// serveRun brings the daemon the command it asked for: life ends with the
// attachment, quit with this process.
func (h *Host) serveRun(life, quit context.Context, dial func(context.Context) (net.Conn, error), s start) {
	conn, r, err := attach(life, dial, LinkPath+"/"+s.Run)
	if err != nil {
		return // the daemon gave up on it
	}
	defer func() { _ = conn.Close() }()
	// Left without its daemon, nothing written to it may wait.
	defer context.AfterFunc(life, func() { _ = conn.Close() })()
	out := &frames{w: conn}
	exit := h.run(life, quit, s, r, out)
	b, _ := json.Marshal(exit)
	_ = out.send(frameExit, b)
}

// run runs one command until it ends, or has to.
func (h *Host) run(life, quit context.Context, s start, in io.Reader, out *frames) Exit {
	all, err := h.approvals().all()
	if err != nil {
		return Exit{Failed: err.Error()}
	}
	a, ok := all[s.ID]
	if !ok || a.Fingerprint() != s.Fingerprint || !sameNames(a.Env, s.Values) || !sameDigest(a.Values, s.Values) {
		return Exit{Unapproved: true, Failed: ErrNotApproved.Error()}
	}
	h.mu.Lock()
	if h.running >= maxRunning {
		h.mu.Unlock()
		return Exit{Failed: fmt.Sprintf("%d connectors' commands run on your computer already", maxRunning)}
	}
	h.running++
	h.mu.Unlock()
	defer func() { h.mu.Lock(); h.running--; h.mu.Unlock() }()

	env := environ(os.Environ(), h.Home, filepath.Dir(a.Path))
	for k, v := range s.Values {
		env = append(env, k+"="+v)
	}
	// Approved by the user, but written by a chat or an agent and doing what
	// their calls say: it isn't the user to AgentBox (internal/daemon/peer.go).
	env = append(env, api.ForChatEnv+"=connector "+a.Name)
	gone := func() (Exit, bool) {
		if _, err := os.Stat(a.Path); !errors.Is(err, os.ErrNotExist) {
			return Exit{}, false
		}
		// Its approval was of that program: the user looks again.
		if err := errors.Join(h.revoke(s.ID), h.hello()); err != nil {
			h.logf("connector %s: forgetting its approval: %v", a.Name, err)
		}
		return Exit{Unapproved: true, Failed: fmt.Sprintf("%s isn't on your computer any more: approve the connector again to look for it", a.Path)}, true
	}
	cmd := exec.Command(a.Path, a.Args...)
	cmd.Dir, cmd.Env = h.Home, env
	var windowsSpec []byte // set for a Windows program
	if w := h.Windows; w != nil {
		if !isWindowsProgram(a.Path) {
			cmd.Env = append(env, w.crossing(os.Environ(), nil)...)
		} else {
			if exit, gone := gone(); gone {
				return exit
			}
			env = append(env, w.crossing(os.Environ(), a.Env)...)
			if cmd, windowsSpec, err = w.command(a.Path, a.Args, env, s.Values); err != nil {
				return Exit{Failed: err.Error()}
			}
		}
	}
	cmd.SysProcAttr = commandAttr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Exit{Failed: err.Error()}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Exit{Failed: err.Error()}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return Exit{Failed: err.Error()}
	}
	if err := cmd.Start(); err != nil {
		// Not a script's interpreter, which reads the same.
		if exit, gone := gone(); gone {
			return exit
		}
		if windowsSpec != nil {
			err = h.Windows.startError(err)
		}
		return Exit{Failed: err.Error()}
	}
	h.logf("connector %s: started %s (pid %d)", a.Name, a.Path, cmd.Process.Pid)
	var pipes sync.WaitGroup
	copyOut := func(kind byte, from io.Reader) {
		buf := make([]byte, 64<<10)
		for {
			n, err := from.Read(buf)
			// Past a daemon that went, the command's output still has to be
			// read for it to end.
			if n > 0 {
				_ = out.send(kind, buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	pipes.Go(func() { copyOut(frameStdout, stdout) })
	pipes.Go(func() { copyOut(frameStderr, stderr) })

	// The daemon's frames go to stdin until it closes it or goes; from there
	// the command has to end. They are read apart from being written, so a
	// command that doesn't read its input can still be told to stop.
	end := make(chan struct{})
	input := newQueue()
	go func() {
		defer close(end)
		defer input.close()
		for {
			kind, b, err := readFrame(in)
			if err != nil || kind == frameClose || kind == frameStdin && !input.put(b) {
				return
			}
		}
	}()
	terminate := func() { signalGroup(cmd.Process.Pid, false) }
	if windowsSpec == nil {
		go feed(input, stdin.Write, func() { _ = stdin.Close() })
	} else {
		// agentbox.exe's stdin stays open past the command's, to end it.
		defer func() { _ = stdin.Close() }()
		to := &frames{w: stdin}
		terminate = func() { go func() { _ = to.send(frameKill, nil) }() }
		go func() {
			if to.send(frameSpec, windowsSpec) == nil {
				feed(input, func(b []byte) (int, error) { return len(b), to.send(frameStdin, b) }, func() { _ = to.send(frameClose, nil) })
			}
		}()
	}
	exited := make(chan struct{})
	go h.stop(cmd, terminate, end, life.Done(), quit.Done(), exited)

	// The process first: what it started may hold its output open for good.
	state, err := cmd.Process.Wait()
	close(exited)
	killGroup(cmd.Process.Pid, time.Second)
	drained := make(chan struct{})
	go func() { pipes.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(2 * time.Second):
	}
	_, _ = stdout.Close(), stderr.Close()
	pipes.Wait()
	if err != nil {
		return Exit{Failed: err.Error()}
	}
	exit := exitOf(state)
	h.logf("connector %s: %s ended (%s)", a.Name, a.Path, exit)
	return exit
}

// stop ends a command once the daemon says so (end), the daemon went (life)
// or this process is stopping (quit). Its stdin is closed by then, once what
// was sent to it is written; terminate, a SIGTERM, follows, and SIGKILL.
func (h *Host) stop(cmd *exec.Cmd, terminate func(), end, life, quit <-chan struct{}, exited <-chan struct{}) {
	select {
	case <-exited:
		return
	case <-end:
	case <-life:
	}
	pid := cmd.Process.Pid
	grace := time.NewTimer(orDefault(h.StopGrace, 10*time.Second))
	defer grace.Stop()
	select {
	case <-exited:
		return
	case <-grace.C:
	case <-quit:
		select {
		case <-exited:
			return
		case <-time.After(orDefault(h.QuitGrace, 3*time.Second)):
		}
	}
	terminate()
	select {
	case <-exited:
		return
	case <-time.After(orDefault(h.TermGrace, 2*time.Second)):
	}
	signalGroup(pid, true)
}

// feed writes a command's input to it until its end, and closes it.
func feed(input *queue, write func([]byte) (int, error), done func()) {
	defer done()
	for b := input.next(); b != nil; b = input.next() {
		if _, err := write(b); err != nil {
			return // it closed its stdin, or ended: its exit says which
		}
	}
}

// queue is a command's input on its way to its stdin.
type queue struct {
	mu     sync.Mutex
	more   *sync.Cond
	items  [][]byte
	size   int
	closed bool
}

// maxQueue bounds what waits for a command that doesn't read: past it, the
// command is taken for hung.
const maxQueue = 64 << 20

func newQueue() *queue {
	q := &queue{}
	q.more = sync.NewCond(&q.mu)
	return q
}

func (q *queue) put(b []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.size += len(b); q.size > maxQueue {
		return false
	}
	q.items = append(q.items, b)
	q.more.Signal()
	return true
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.more.Signal()
}

// next is the next of it, or nil at its end.
func (q *queue) next() []byte {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && !q.closed {
		q.more.Wait()
	}
	if len(q.items) == 0 {
		return nil
	}
	b := q.items[0]
	q.items, q.size = q.items[1:], q.size-len(b)
	return b
}

// passed are the variables of the user's session a command gets: enough to
// find its programs, the display, D-Bus and the session's runtime folder. Not
// the rest of this process's: the app may have started it, with its own
// library paths and whatever keys the user's shell exports.
var passed = []string{"USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TZ", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY",
	"DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
	"http_proxy", "https_proxy", "no_proxy", "all_proxy"}

func environ(have []string, home, dir string) []string {
	out := []string{"HOME=" + home, "PATH=" + searchPath(have, home, dir)}
	set := map[string]bool{}
	for _, kv := range have {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(passed, k) || strings.HasPrefix(k, "LC_") || strings.HasPrefix(k, "XDG_") {
			out, set[k] = append(out, kv), true
		}
	}
	// A supervisor started outside the session has none of these.
	if run := "/run/user/" + strconv.Itoa(os.Getuid()); !set["XDG_RUNTIME_DIR"] && isDir(run) {
		out = append(out, "XDG_RUNTIME_DIR="+run)
		if _, err := os.Stat(run + "/bus"); err == nil && !set["DBUS_SESSION_BUS_ADDRESS"] {
			out = append(out, "DBUS_SESSION_BUS_ADDRESS=unix:path="+run+"/bus")
		}
	}
	return out
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// searchPath is the PATH a command is looked for on and gets: dir first (the
// command's own, where npx's node is), this process's, and where a user's and
// a distribution's programs are, which a process started from the desktop may
// lack.
func searchPath(have []string, home, dir string) string {
	var out []string
	add := func(dirs ...string) {
		for _, d := range dirs {
			if filepath.IsAbs(d) && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	add(dir)
	for _, kv := range have {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			add(filepath.SplitList(p)...)
		}
	}
	add(filepath.Join(home, ".local/bin"), filepath.Join(home, "bin"), filepath.Join(home, ".local/share/mise/shims"),
		"/usr/local/bin", "/usr/bin", "/bin")
	return strings.Join(out, ":")
}

func (h *Host) resolve(command string) (string, error) {
	if h.Windows != nil {
		return h.Windows.resolve(command, h.Home)
	}
	return resolve(command, h.Home)
}

// resolve finds the program command names on this computer.
func resolve(command, home string) (string, error) {
	try := []string{command}
	switch rest, inHome := strings.CutPrefix(command, "~/"); {
	case inHome:
		try = []string{filepath.Join(home, rest)}
	case !strings.Contains(command, "/"):
		try = nil
		for _, dir := range filepath.SplitList(searchPath(os.Environ(), home, "")) {
			try = append(try, filepath.Join(dir, command))
		}
	}
	for _, p := range try {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	if len(try) == 1 {
		return "", fmt.Errorf("%s isn't a program on your computer", try[0])
	}
	return "", fmt.Errorf("%s isn't on your computer's PATH: change the connector to its full path", command)
}
