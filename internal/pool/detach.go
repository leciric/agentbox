package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/runnerapi"
)

// A pool agent's chat runs detached in its runner (runnerapi.ExecRequest.
// Detach): its ACP adapter goes on working while the daemon is away, and a
// daemon reattaches to it by the id it started with and the offset in its
// output it had read to (Reattach), which the daemon keeps in its store.
// While the daemon runs, a stream that drops is reattached at once, where
// it left off, so the chat never sees it.

// ErrDetached is what Wait answers once Detach let the command go.
var ErrDetached = errors.New("detached: it runs on in its runner")

// ErrNoDetached is Reattach to a command the runner doesn't have: it ended
// and its end was read, or its runner is another.
var ErrNoDetached = errors.New(runnerapi.ErrNoDetached)

// reattachFor is how long a Detached whose stream dropped keeps trying to
// reattach before it takes its runner for gone.
var reattachFor = RunnerGoneAfter

// Detached is a detached command in a runner's pod. Its Stdin and Stdout are
// the command's, across streams.
type Detached struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser

	c         *Client
	placement string
	stderr    io.Writer
	inR       *io.PipeReader
	outW      *io.PipeWriter

	mu       sync.Mutex
	execID   string
	recv     int64 // stdout bytes read, from the start of its output
	offset   int64 // recv at the end of the last whole line
	gap      int64 // stdout bytes the runner no longer kept when it was reattached
	conn     *muxConn
	connCh   chan struct{} // closed, and replaced, when conn changes
	detached bool
	killed   bool
	ended    bool

	done chan struct{}
	err  error
	// outputs is closed once the goroutine reading its streams is done.
	outputs chan struct{}
}

// StartDetached runs req detached in the placement's runner.
func (c *Client) StartDetached(ctx context.Context, placement string, req runnerapi.ExecRequest, stderr io.Writer) (*Detached, error) {
	req.Detach = true
	conn, err := c.openStream(ctx, placement, runnerapi.MuxOpen{Op: runnerapi.MuxExec, Exec: &req})
	if err != nil {
		if errors.Is(err, errNoMux) {
			return nil, fmt.Errorf("the runner can't be reached on its mux, which a detached command needs")
		}
		return nil, err
	}
	d := newDetached(c, placement, stderr)
	if err := d.first(ctx, conn, runnerapi.FrameStarted); err != nil {
		_ = conn.Close()
		return nil, err
	}
	d.begin(conn)
	return d, nil
}

// Reattach attaches to the detached command execID in the placement's
// runner, its output from offset on, then live. pending asks for the
// requests it wrote before offset that are still unanswered: what a daemon
// that has forgotten them needs (runnerapi.Attach.Pending). ErrNoDetached
// when the runner doesn't have it.
func (c *Client) Reattach(ctx context.Context, placement, execID string, offset int64, pending bool, stderr io.Writer) (*Detached, error) {
	d := newDetached(c, placement, stderr)
	d.execID, d.recv, d.offset = execID, offset, offset
	conn, err := d.attach(ctx, offset, pending)
	if err != nil {
		return nil, err
	}
	d.begin(conn)
	return d, nil
}

func newDetached(c *Client, placement string, stderr io.Writer) *Detached {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	if stderr == nil {
		stderr = io.Discard
	}
	return &Detached{Stdin: inW, Stdout: outR, c: c, placement: placement, stderr: stderr, inR: inR, outW: outW, connCh: make(chan struct{}), done: make(chan struct{}), outputs: make(chan struct{})}
}

// attach opens a MuxAttach stream from offset and reads its FrameAttached.
func (d *Detached) attach(ctx context.Context, offset int64, pending bool) (*muxConn, error) {
	conn, err := d.c.openStream(ctx, d.placement, runnerapi.MuxOpen{Op: runnerapi.MuxAttach, Attach: &runnerapi.Attach{ID: d.execID, Offset: offset, Pending: pending}})
	if err != nil {
		return nil, err
	}
	if err := conn.answer(); err != nil {
		_ = conn.Close()
		if strings.TrimSpace(err.Error()) == runnerapi.ErrNoDetached {
			return nil, ErrNoDetached
		}
		return nil, err
	}
	if err := d.first(ctx, conn, runnerapi.FrameAttached); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// first reads a stream's first frame, which must be want.
func (d *Detached) first(ctx context.Context, conn *muxConn, want byte) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	kind, payload, err := runnerapi.ReadFrame(conn)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	switch {
	case kind == runnerapi.FrameExit:
		var e runnerapi.Exit
		_ = json.Unmarshal(payload, &e)
		return fmt.Errorf("it didn't start: %s", e.Error)
	case kind != want:
		return fmt.Errorf("the runner answered frame %d, not %d: it is older than detached commands", kind, want)
	case want == runnerapi.FrameStarted:
		var s runnerapi.Started
		if err := json.Unmarshal(payload, &s); err != nil || s.ID == "" {
			return fmt.Errorf("the runner's start frame: %v", err)
		}
		d.execID = s.ID
	case want == runnerapi.FrameAttached:
		var a runnerapi.Attached
		if err := json.Unmarshal(payload, &a); err != nil {
			return fmt.Errorf("the runner's attach frame: %w", err)
		}
		d.mu.Lock()
		if a.Offset > d.recv {
			// It no longer kept everything after where this got to.
			d.gap += a.Offset - d.recv
			d.recv, d.offset = a.Offset, a.Offset
		}
		d.mu.Unlock()
	}
	return nil
}

// begin carries the command on conn and those after it.
func (d *Detached) begin(conn *muxConn) {
	d.setConn(conn)
	go d.input()
	go d.output(conn)
}

func (d *Detached) setConn(conn *muxConn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.conn = conn
	close(d.connCh)
	d.connCh = make(chan struct{})
	if conn != nil && d.killed {
		_ = runnerapi.WriteFrame(conn, runnerapi.FrameKill, nil)
	}
}

// send writes a frame on the stream there is, waiting for one while it is
// being reattached; false once the command is over or let go.
func (d *Detached) send(kind byte, p []byte) bool {
	for {
		d.mu.Lock()
		conn, ch, over := d.conn, d.connCh, d.ended || d.detached
		d.mu.Unlock()
		if over {
			return false
		}
		if conn != nil && runnerapi.WriteFrame(conn, kind, p) == nil {
			return true
		}
		select {
		case <-ch:
		case <-d.done:
			return false
		}
	}
}

// input passes Stdin to the command.
func (d *Detached) input() {
	buf := make([]byte, 32<<10)
	for {
		n, err := d.inR.Read(buf)
		if n > 0 && !d.send(runnerapi.FrameStdin, buf[:n]) {
			return
		}
		if err != nil {
			d.send(runnerapi.FrameCloseStdin, nil)
			return
		}
	}
}

// output reads conn until the command ends, reattaching when it drops.
func (d *Detached) output(conn *muxConn) {
	defer close(d.outputs)
	for {
		code, err, exited := d.read(conn)
		_ = conn.Close()
		d.mu.Lock()
		let := d.detached
		d.mu.Unlock()
		if let {
			d.finish(-1, ErrDetached)
			return
		}
		if exited {
			d.finish(code, err)
			return
		}
		d.mu.Lock()
		d.conn = nil
		d.mu.Unlock()
		next, err := d.reattach()
		if err != nil {
			d.finish(-1, fmt.Errorf("its connection to the runner ended, and it couldn't be attached to again: %w", err))
			return
		}
		d.setConn(next)
		conn = next
	}
}

// reattach attaches again where the output got to, trying for reattachFor.
func (d *Detached) reattach() (*muxConn, error) {
	deadline := time.Now().Add(reattachFor)
	backoff := 200 * time.Millisecond
	for {
		d.mu.Lock()
		at, let := d.recv, d.detached
		d.mu.Unlock()
		if let {
			return nil, ErrDetached
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		conn, err := d.attach(ctx, at, false)
		cancel()
		if err == nil || errors.Is(err, ErrNoDetached) || time.Now().After(deadline) {
			return conn, err
		}
		select {
		case <-time.After(backoff):
		case <-d.done:
			return nil, ErrDetached
		}
		backoff = min(2*backoff, 5*time.Second)
	}
}

// read carries one stream's frames: exited once the command's exit came.
func (d *Detached) read(conn *muxConn) (code int, err error, exited bool) {
	for {
		kind, payload, rerr := runnerapi.ReadFrame(conn)
		if rerr != nil {
			return 0, nil, false
		}
		switch kind {
		case runnerapi.FrameStdout:
			// Counted as far as the reader took it, so that the offset is
			// exactly what was handed over when Detach closes the pipe.
			n, werr := d.outW.Write(payload)
			d.mu.Lock()
			if i := bytes.LastIndexByte(payload[:n], '\n'); i >= 0 {
				d.offset = d.recv + int64(i) + 1
			}
			d.recv += int64(n)
			d.mu.Unlock()
			if werr != nil {
				// Detached, or nobody reads it any more.
				return -1, werr, true
			}
		case runnerapi.FramePending:
			if _, err := d.outW.Write(payload); err != nil {
				return -1, err, true
			}
		case runnerapi.FrameStderr:
			_, _ = d.stderr.Write(payload)
		case runnerapi.FrameExit:
			var e runnerapi.Exit
			if err := json.Unmarshal(payload, &e); err != nil {
				return -1, fmt.Errorf("the runner's exit frame: %w", err), true
			}
			if e.Error != "" {
				return e.Code, errors.New(e.Error), true
			}
			return e.Code, nil, true
		}
	}
}

func (d *Detached) finish(code int, err error) {
	d.mu.Lock()
	if d.ended {
		d.mu.Unlock()
		return
	}
	d.ended = true
	if err == nil && code != 0 {
		err = &ExitError{Code: code}
	}
	d.err = err
	d.mu.Unlock()
	_ = d.outW.CloseWithError(io.EOF)
	_ = d.inR.Close()
	close(d.done)
}

// ID is the command's id in its runner.
func (d *Detached) ID() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.execID
}

// Offset is how far into its output whole lines were handed to Stdout's
// reader: where a daemon that read them reattaches from. A line its reader
// had only part of when the stream ended comes again whole from there; an
// ACP connection drops the part, which isn't JSON.
func (d *Detached) Offset() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.offset
}

// Gap is how many bytes of its output were lost to the runner's cap
// (runnerapi.DetachedKeep) while nobody read them.
func (d *Detached) Gap() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gap
}

// Wait waits for the command to end, or to be let go (ErrDetached).
func (d *Detached) Wait() error {
	<-d.done
	return d.err
}

// Done is closed once Wait would return.
func (d *Detached) Done() <-chan struct{} { return d.done }

// Kill kills the command, and what it started, in its runner.
func (d *Detached) Kill() {
	d.mu.Lock()
	d.killed = true
	conn, over := d.conn, d.ended
	d.mu.Unlock()
	if over {
		return
	}
	if conn != nil {
		_ = runnerapi.WriteFrame(conn, runnerapi.FrameKill, nil)
	}
	// A runner that never answers the kill is a runner gone.
	go func() {
		select {
		case <-d.done:
		case <-time.After(10 * time.Second):
			d.finish(-1, errors.New("killed, and its runner never said it ended"))
		}
	}()
}

// Detach lets the command go: its stream ends and it runs on in its runner,
// for a later Reattach. Stdout ends; Wait answers ErrDetached.
func (d *Detached) Detach() {
	d.mu.Lock()
	if d.ended || d.detached {
		d.mu.Unlock()
		return
	}
	d.detached = true
	conn := d.conn
	d.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	// Stdout ends, and a frame being handed over stops where its reader
	// got to: Offset is then exactly what the reader has.
	_ = d.outW.CloseWithError(io.EOF)
	select {
	case <-d.outputs:
	case <-time.After(5 * time.Second):
	}
	d.finish(-1, ErrDetached)
}

var _ agentrt.Running = (*Detached)(nil)
