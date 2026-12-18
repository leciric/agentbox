// Package leadsandbox runs an AgentBox server's leads somewhere the hub's
// secrets aren't: a container of their own in the hub's pod (the chart's
// "leads" container), with its own PID namespace, no secrets in its
// environment, and only the parts of the data volume a lead uses.
//
// On a person's own machine a lead runs as that person, as their own Claude
// Code would. On an AgentBox server (hub/cmd/agentbox-hub --agentbox) the
// daemon is in the hub's process, so a lead started by it the usual way
// would be the hub's uid in the hub's container: free to read
// /proc/<hub>/environ (the database's password, the replicas' secret), the
// daemon's state and credentials, and the hub's database file. So the daemon
// doesn't start what a lead controls itself there: it starts `agentbox
// lead-sandbox exec`, which hands the command, and its stdin, stdout and
// stderr as file descriptors, to `agentbox lead-sandbox serve` in the leads'
// container, which runs it there and reports how it ended. The exec
// process stands for the command on the daemon's side: it ends as the command
// does, with its exit code, and the command is killed when it goes (a
// SIGKILL from the daemon included), so exec.Cmd's Wait, Kill and context
// work unchanged.
//
// What the leads' container can see is the chart's to decide
// (packaging/helm/agentbox-pool/templates/hub.yaml); scripts/lead-isolation
// checks it.
package leadsandbox

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Command is the agentbox subcommand (cmd/agentbox) that serves and uses a
// sandbox: `agentbox lead-sandbox serve SOCKET` and `agentbox lead-sandbox
// exec SOCKET -- COMMAND [ARGS…]`.
const Command = "lead-sandbox"

// SocketEnv names the sandbox's socket, for the hub to give its daemon
// (daemon.Config.LeadSandbox).
const SocketEnv = "AGENTBOX_LEAD_SANDBOX"

// killWait is how long a command is given, after SIGTERM, before SIGKILL,
// once whoever started it is gone.
const killWait = 5 * time.Second

// request is what exec sends serve, after the descriptors.
type request struct {
	Args []string `json:"args"`
	Env  []string `json:"env"`
	Dir  string   `json:"dir"`
}

// message goes both ways: a signal for the command (exec to serve), and
// that it started or how it ended (serve to exec).
type message struct {
	Signal  int    `json:"signal,omitempty"`
	Started int    `json:"started,omitempty"`
	Exited  bool   `json:"exited,omitempty"`
	Code    int    `json:"code,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Wrap makes cmd run in the sandbox at socket, through binary (`agentbox`):
// its path and arguments become exec's, and its environment, directory,
// stdio and context stay as they are. A cmd with no environment of its own
// gets a minimal one rather than the caller's, which in a hub is the hub's.
func Wrap(cmd *exec.Cmd, binary, socket string) {
	if cmd.Env == nil {
		cmd.Env = MinimalEnv("")
	}
	args := append([]string{binary, Command, "exec", socket, "--", cmd.Path}, cmd.Args[1:]...)
	cmd.Path, cmd.Args, cmd.Err = binary, args, nil
}

// MinimalEnv is the environment of a command the sandbox runs with nothing
// else said: PATH and the language, and HOME when one is given.
func MinimalEnv(home string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	if home != "" {
		env = append(env, "HOME="+home)
	}
	return env
}

// Main runs `agentbox lead-sandbox …`, returning the exit code.
func Main(args []string) int {
	usage := "usage: agentbox " + Command + " serve SOCKET | exec SOCKET -- COMMAND [ARGS...]"
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		if err := Serve(args[1], os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "agentbox lead-sandbox:", err)
			return 1
		}
		return 0
	case "exec":
		rest := args[2:]
		if len(rest) < 2 || rest[0] != "--" {
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
		code, err := Exec(args[1], rest[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, "agentbox lead-sandbox:", err)
		}
		return code
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

// Serve runs commands for whoever connects to socket, until it fails. The
// socket is made 0600: the daemon and the sandbox are one uid, in two
// containers that share the socket's directory and nothing that matters.
func Serve(socket string, log io.Writer) error {
	_ = os.Remove(socket)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(log, "lead sandbox: serving on %s\n", socket)
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			return err
		}
		go func() {
			if err := serveOne(c); err != nil {
				_, _ = fmt.Fprintf(log, "lead sandbox: %v\n", err)
			}
		}()
	}
}

// serveOne runs one connection's command.
func serveOne(c *net.UnixConn) error {
	defer func() { _ = c.Close() }()
	files, err := readFiles(c)
	for _, f := range files {
		defer func() { _ = f.Close() }()
	}
	if err != nil {
		return err
	}
	var req request
	if err := readJSON(c, &req); err != nil {
		return fmt.Errorf("reading the request: %w", err)
	}
	enc := &jsonWriter{w: c}
	cmd, err := command(req, files)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		_ = enc.write(message{Exited: true, Code: 127, Error: err.Error()})
		return nil
	}
	pgid := cmd.Process.Pid
	_ = enc.write(message{Started: pgid})
	// Whoever asked going (its connection closing) takes the command with
	// it, as its own child would have gone with it.
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		for {
			var m message
			if err := readJSON(c, &m); err != nil {
				return
			}
			if m.Signal > 0 {
				_ = syscall.Kill(-pgid, syscall.Signal(m.Signal))
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		select {
		case <-gone:
			stop(pgid, done)
		case <-done:
		}
	}()
	werr := cmd.Wait()
	close(done)
	// What it left in its group goes too, as it would with the lead's own
	// process on a person's machine when the daemon stops its chat.
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	return enc.write(exitMessage(cmd.ProcessState, werr))
}

// stop ends a command's process group: SIGTERM, then SIGKILL if it hasn't
// ended (done) after killWait.
func stop(pgid int, done <-chan struct{}) {
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(killWait):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

// command is the request as a command, with files as its stdin, stdout and
// stderr. The environment is the request's alone: the sandbox's own isn't
// passed on.
func command(req request, files []*os.File) (*exec.Cmd, error) {
	if len(req.Args) == 0 {
		return nil, errors.New("no command")
	}
	if len(files) != 3 {
		return nil, fmt.Errorf("%d descriptors, not 3", len(files))
	}
	path, err := lookPath(req.Args[0], req.Env, req.Dir)
	if err != nil {
		return nil, err
	}
	cmd := &exec.Cmd{Path: path, Args: req.Args, Env: req.Env, Dir: req.Dir}
	if cmd.Env == nil {
		cmd.Env = []string{}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = files[0], files[1], files[2]
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}

// lookPath finds name on the request's PATH, not the sandbox's, with its
// relative entries taken from the request's directory, dir, as they would be
// in the caller's own process.
func lookPath(name string, env []string, dir string) (string, error) {
	if strings.Contains(name, "/") {
		return name, nil
	}
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, entry := range filepath.SplitList(path) {
		if entry == "" {
			continue
		}
		if !filepath.IsAbs(entry) && dir != "" {
			entry = filepath.Join(dir, entry)
		}
		p := filepath.Join(entry, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: not found on the command's PATH", name)
}

func exitMessage(st *os.ProcessState, err error) message {
	m := message{Exited: true}
	if st == nil {
		m.Code = 1
		if err != nil {
			m.Error = err.Error()
		}
		return m
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		m.Code = 128 + int(ws.Signal())
		return m
	}
	m.Code = st.ExitCode()
	return m
}

// Exec runs args in the sandbox at socket, with this process's environment,
// directory, stdin, stdout and stderr, and returns its exit code: 128 plus
// the signal for one a signal ended. Signals this process gets are passed
// on; the command is killed if this process is.
func Exec(socket string, args []string) (int, error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return 126, fmt.Errorf("the leads' sandbox isn't there: %w", err)
	}
	defer func() { _ = c.Close() }()
	dir, _ := os.Getwd()
	// Caught from before the request goes: the command may start, and be
	// waited on by whoever sends the signal, before the request's write
	// returns. Those that come first wait in sigs until it has gone, the
	// first frame.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2)
	defer signal.Stop(sigs)
	if err := sendFiles(c, []int{0, 1, 2}); err != nil {
		return 126, err
	}
	enc := &jsonWriter{w: c}
	if err := enc.write(request{Args: args, Env: os.Environ(), Dir: dir}); err != nil {
		return 126, err
	}
	go func() {
		for s := range sigs {
			_ = enc.write(message{Signal: int(s.(syscall.Signal))})
		}
	}()
	for {
		var m message
		if err := readJSON(c, &m); err != nil {
			return 1, fmt.Errorf("the leads' sandbox went away: %w", err)
		}
		if m.Exited {
			if m.Error != "" {
				return m.Code, errors.New(m.Error)
			}
			return m.Code, nil
		}
	}
}

// sendFiles sends fds with one byte, as SCM_RIGHTS.
func sendFiles(c *net.UnixConn, fds []int) error {
	_, _, err := c.WriteMsgUnix([]byte{0}, syscall.UnixRights(fds...), nil)
	return err
}

// readFiles reads what sendFiles sent.
func readFiles(c *net.UnixConn) ([]*os.File, error) {
	buf, oob := make([]byte, 1), make([]byte, syscall.CmsgSpace(4*8))
	_, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		return nil, err
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, err
	}
	var files []*os.File
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			syscall.CloseOnExec(fd)
			files = append(files, os.NewFile(uintptr(fd), fmt.Sprintf("fd%d", len(files))))
		}
	}
	return files, nil
}

// jsonWriter writes length-prefixed JSON, one writer at a time.
type jsonWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (j *jsonWriter) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	head := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	_, err = j.w.Write(append(head, b...))
	return err
}

// maxMessage bounds a message: an environment is the largest.
const maxMessage = 4 << 20

func readJSON(r io.Reader, v any) error {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > maxMessage {
		return fmt.Errorf("a message of %d bytes", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
