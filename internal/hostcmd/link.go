package hostcmd

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
)

// LinkPath is where the host attaches to the daemon, and LinkPath/<run> where
// it brings each command the daemon asked for.
const LinkPath = api.HostConnectorsPath + "/link"

const upgradeTo = "agentbox-host-connectors"

// attachTimeout is how long the host has to bring a command's connection.
const attachTimeout = 15 * time.Second

// ErrNoHost is a daemon no host is attached to: the computer's side is from
// before it could run commands, or isn't running.
var ErrNoHost = errors.New("your computer's side of AgentBox isn't connected")

// ErrNotApproved is a command the user hasn't approved, as it is now.
var ErrNotApproved = errors.New("not approved on your computer")

// message is one line on the link, from either end; each has one field set.
type message struct {
	// Hello is the host's: what the user approved, by ID. Sent as it
	// attaches and when that changes.
	Hello map[string]string `json:"hello,omitempty"` // ID → fingerprint
	// Ask is the host asking what a connector would run, to show it to the
	// user and approve it; Told is the daemon's answer.
	Ask  string `json:"ask,omitempty"`
	Told *told  `json:"told,omitempty"`
	// Start is the daemon asking for a command.
	Start *start `json:"start,omitempty"`
	// Forget is the daemon saying a connector is gone, and its approval
	// with it.
	Forget string `json:"forget,omitempty"`
}

type told struct {
	ID     string            `json:"id"`
	Spec   *Spec             `json:"spec,omitempty"`
	Values map[string]string `json:"values,omitempty"`
	Error  string            `json:"error,omitempty"`
}

type start struct {
	Run         string            `json:"run"`
	ID          string            `json:"id"`
	Fingerprint string            `json:"fingerprint"`
	Values      map[string]string `json:"values,omitempty"`
}

// Link is the daemon's end.
type Link struct {
	// Lookup is a connector's spec and its variables' values, by ID, for the
	// host to show and approve.
	Lookup func(ctx context.Context, id string) (Spec, map[string]string, error)
	// OnChange is told when a host attaches or goes, or what is approved
	// changes.
	OnChange func()

	mu       sync.Mutex
	host     *hostConn
	approved map[string]string
	runs     map[string]chan net.Conn
}

type hostConn struct {
	mu   sync.Mutex
	conn net.Conn
}

func (h *hostConn) send(m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.conn.SetWriteDeadline(time.Now().Add(attachTimeout))
	_, err = h.conn.Write(append(b, '\n'))
	return err
}

// Connected reports whether a host is attached.
func (l *Link) Connected() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.host != nil
}

// Check says why s can't be started: ErrNoHost, ErrNotApproved, or nil.
func (l *Link) Check(s Spec) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.host == nil:
		return ErrNoHost
	case l.approved[s.ID] != s.Fingerprint():
		return ErrNotApproved
	}
	return nil
}

// Forget tells the host a connector is gone. One that isn't attached keeps
// the approval, which nothing can use: an ID isn't used again.
func (l *Link) Forget(id string) {
	l.mu.Lock()
	host := l.host
	l.mu.Unlock()
	if host != nil {
		_ = host.send(message{Forget: id})
	}
}

// upgrade takes the connection over from the HTTP server.
func upgrade(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.Reader, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), upgradeTo) {
		return nil, nil, errors.New("only AgentBox on the user's computer attaches here")
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err := fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", upgradeTo); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, rw.Reader, nil
}

// ServeLink is the route the host attaches to, until it goes. A second host is
// refused while the first is there, so nothing can take its place.
func (l *Link) ServeLink(w http.ResponseWriter, r *http.Request) error {
	h := &hostConn{}
	l.mu.Lock()
	if l.host != nil {
		l.mu.Unlock()
		return errors.New("a computer is attached already")
	}
	h.mu.Lock() // nobody writes before the answer is
	l.host, l.approved = h, nil
	l.mu.Unlock()
	gone := func() {
		l.mu.Lock()
		l.host, l.approved = nil, nil
		l.mu.Unlock()
		l.changed()
	}
	conn, reader, err := upgrade(w, r)
	if err != nil {
		h.conn = closedConn{}
		h.mu.Unlock()
		gone()
		return err
	}
	h.conn = conn
	h.mu.Unlock()
	defer gone()
	defer func() { _ = conn.Close() }()
	// The daemon stopping ends it: a hijacked connection is no longer the
	// server's to close.
	defer context.AfterFunc(r.Context(), func() { _ = conn.Close() })()

	messages := json.NewDecoder(reader)
	for {
		var m message
		if messages.Decode(&m) != nil {
			return nil
		}
		switch {
		case m.Hello != nil:
			l.mu.Lock()
			l.approved = m.Hello
			l.mu.Unlock()
			l.changed()
		case m.Ask != "":
			answer := told{ID: m.Ask}
			spec, values, err := l.Lookup(r.Context(), m.Ask)
			if err != nil {
				answer.Error = err.Error()
			} else {
				answer.Spec, answer.Values = &spec, values
			}
			if h.send(message{Told: &answer}) != nil {
				return nil
			}
		}
	}
}

// closedConn stands for a connection that never came.
type closedConn struct{ net.Conn }

func (closedConn) SetWriteDeadline(time.Time) error { return nil }
func (closedConn) Write([]byte) (int, error)        { return 0, net.ErrClosed }

func (l *Link) changed() {
	if l.OnChange != nil {
		l.OnChange()
	}
}

// ServeRun is the route the host brings a command's connection to.
func (l *Link) ServeRun(w http.ResponseWriter, r *http.Request, run string) error {
	l.mu.Lock()
	ch := l.runs[run]
	delete(l.runs, run) // brought once
	l.mu.Unlock()
	if ch == nil {
		return errors.New("nothing waits for this command")
	}
	conn, reader, err := upgrade(w, r)
	if err != nil {
		return err
	}
	ch <- &bufferedConn{Conn: conn, r: reader}
	return nil
}

// bufferedConn is a connection whose first bytes were read already.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// Start asks the host to run s, with its variables' values. The process may
// yet fail to start, which its Exit says.
func (l *Link) Start(ctx context.Context, s Spec, values map[string]string) (*Process, error) {
	if err := l.Check(s); err != nil {
		return nil, err
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	run, ch := hex.EncodeToString(id), make(chan net.Conn, 1)
	l.mu.Lock()
	host := l.host
	if l.runs == nil {
		l.runs = map[string]chan net.Conn{}
	}
	l.runs[run] = ch
	l.mu.Unlock()
	if host == nil {
		return nil, ErrNoHost
	}
	abandon := func() {
		l.mu.Lock()
		_, waiting := l.runs[run]
		delete(l.runs, run)
		l.mu.Unlock()
		if !waiting { // it is being brought right now
			go func() {
				select {
				case conn := <-ch:
					_ = conn.Close()
				case <-time.After(attachTimeout):
				}
			}()
		}
	}
	if err := host.send(message{Start: &start{Run: run, ID: s.ID, Fingerprint: s.Fingerprint(), Values: values}}); err != nil {
		abandon()
		return nil, ErrNoHost
	}
	select {
	case conn := <-ch:
		return newProcess(conn), nil
	case <-ctx.Done():
		abandon()
		return nil, ctx.Err()
	case <-time.After(attachTimeout):
		abandon()
		return nil, fmt.Errorf("%w: it didn't answer within %s", ErrNoHost, attachTimeout)
	}
}

// Process is a command running on the host, as the daemon has it.
type Process struct {
	// Stdout is its output. It has to be read to its end: while it isn't, the
	// command waits.
	Stdout io.Reader

	conn net.Conn
	out  frames
	done chan struct{}
	exit Exit
	mu   sync.Mutex
	tail []byte
}

func newProcess(conn net.Conn) *Process {
	r, w := io.Pipe()
	p := &Process{Stdout: r, conn: conn, out: frames{w: conn}, done: make(chan struct{})}
	go p.read(w)
	return p
}

// tailBytes is how much of the end of a command's stderr is kept.
const tailBytes = 8 << 10

func (p *Process) read(stdout *io.PipeWriter) {
	defer close(p.done)
	defer func() { _ = p.conn.Close() }()
	defer func() { _ = stdout.Close() }()
	p.exit = Exit{Failed: "the connection to your computer was lost"}
	for {
		kind, b, err := readFrame(p.conn)
		if err != nil {
			return
		}
		switch kind {
		case frameStdout:
			_, _ = stdout.Write(b)
		case frameStderr:
			p.mu.Lock()
			if p.tail = append(p.tail, b...); len(p.tail) > 2*tailBytes {
				p.tail = append([]byte(nil), p.tail[len(p.tail)-tailBytes:]...)
			}
			p.mu.Unlock()
		case frameExit:
			var e Exit
			if json.Unmarshal(b, &e) == nil {
				p.exit = e
			}
			return
		}
	}
}

// Write puts b on the command's stdin.
func (p *Process) Write(b []byte) (int, error) { return len(b), p.out.send(frameStdin, b) }

// Stop closes the command's stdin, which is how a stdio MCP server is told to
// end; the host makes one that doesn't (Host.StopGrace).
func (p *Process) Stop() { _ = p.out.send(frameClose, nil) }

// Kill gives the command up: the host, left without the connection, ends it.
func (p *Process) Kill() { _ = p.conn.Close() }

// Done is closed once the command ended and all its output was read.
func (p *Process) Done() <-chan struct{} { return p.done }

// Exit is how it ended, after Done.
func (p *Process) Exit() Exit {
	<-p.done
	return p.exit
}

// Stderr is the end of what it wrote to stderr.
func (p *Process) Stderr() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.tail
	if len(b) > tailBytes {
		b = b[len(b)-tailBytes:]
	}
	return strings.ToValidUTF8(string(b), "")
}
