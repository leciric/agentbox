//go:build linux

package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/creack/pty"

	"agentbox/internal/runnerapi"
)

// A detached command (runnerapi.ExecRequest.Detach) is a pool agent's chat:
// its ACP adapter, which must go on working while the daemon that started it
// is away — AgentBox closed, its VM stopped, its laptop asleep — and be found
// again when it comes back (runnerapi.MuxAttach). Its stream dropping
// doesn't kill it. Its stdout goes to a spool, which whoever is attached
// reads from as it fills, and which a client attaching later replays from
// the offset it got to. Its stderr goes only to whoever is attached: a
// daemon wants it for the message an exit shows, and a daemon that was away
// won't show that.

// detachedMemory is how much of a detached command's stdout is kept in memory
// before it goes to disk.
const detachedMemory = 1 << 20

// detached is one detached command.
type detached struct {
	id    string
	p     *process
	out   *spool
	watch *rpcWatch

	inMu sync.Mutex // its input, written by one client at a time

	mu     sync.Mutex
	client *attachment // the one attached, if any
	exit   *runnerapi.Exit
	done   chan struct{} // closed once it has ended and its output is all spooled
}

// attachment is one client's stream to a detached command.
type attachment struct {
	fr   frames
	stop chan struct{} // closed when another takes over, or its stream ends
	once sync.Once
}

func (a *attachment) end() { a.once.Do(func() { close(a.stop) }) }

func newExecID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "x" + hex.EncodeToString(b)
}

// runDetached starts er detached, says its id on fr, and serves fr as its
// first client.
func (r *runner) runDetached(ctx context.Context, er runnerapi.ExecRequest, fr frames) {
	exit := func(err error) {
		b, _ := json.Marshal(runnerapi.Exit{Code: -1, Error: err.Error()})
		_ = fr.writeFrame(ctx, runnerapi.FrameExit, b)
		fr.finish()
	}
	if er.TTY {
		exit(errors.New("a detached command has no terminal"))
		return
	}
	cmd, err := command(er)
	if err != nil {
		exit(err)
		return
	}
	p, err := start(cmd, er)
	if err != nil {
		exit(err)
		return
	}
	d := &detached{id: newExecID(), p: p, out: newSpool(detachedMemory, r.detachedKeep()), watch: newRPCWatch(r.turnEnded), done: make(chan struct{})}
	r.mu.Lock()
	if r.detached == nil {
		r.detached = map[string]*detached{}
	}
	r.detached[d.id] = d
	r.mu.Unlock()
	r.logf("started detached command %s", d.id)
	go r.runDetachedProcess(d)
	b, _ := json.Marshal(runnerapi.Started{ID: d.id})
	if err := fr.writeFrame(ctx, runnerapi.FrameStarted, b); err != nil {
		fr.finish()
		return // it runs on, for a client to attach to
	}
	r.serveAttach(ctx, d, fr, 0, false)
}

func (r *runner) detachedKeep() int64 {
	if r.cfg.DetachedKeep > 0 {
		return r.cfg.DetachedKeep
	}
	return runnerapi.DetachedKeep
}

// runDetachedProcess spools d's output until it ends.
func (r *runner) runDetachedProcess(d *detached) {
	var copies sync.WaitGroup
	copies.Add(2)
	go func() {
		defer copies.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := d.p.outputs[runnerapi.FrameStdout].Read(buf)
			if n > 0 {
				r.touch()
				d.watch.output(buf[:n])
				if err := d.out.append(buf[:n]); err != nil {
					r.logf("detached command %s: keeping its output: %v", d.id, err)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer copies.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := d.p.outputs[runnerapi.FrameStderr].Read(buf)
			if n > 0 {
				r.touch()
				d.mu.Lock()
				c := d.client
				d.mu.Unlock()
				if c != nil {
					_ = c.fr.writeFrame(context.Background(), runnerapi.FrameStderr, buf[:n])
				}
			}
			if err != nil {
				return
			}
		}
	}()
	err := d.p.cmd.Wait()
	d.p.exited.Store(true)
	ended := make(chan struct{})
	go func() { copies.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
	}
	d.p.closeOutputs()
	code, err := exitCode(err)
	e := runnerapi.Exit{Code: code}
	if err != nil {
		e.Error = err.Error()
	}
	d.mu.Lock()
	d.exit = &e
	d.mu.Unlock()
	d.out.close()
	close(d.done)
	r.logf("detached command %s exited %d", d.id, code)
}

// attach serves a MuxAttach on fr.
func (r *runner) attach(ctx context.Context, at runnerapi.Attach, fr frames) bool {
	r.mu.Lock()
	d := r.detached[at.ID]
	r.mu.Unlock()
	if d == nil {
		return false
	}
	r.serveAttach(ctx, d, fr, at.Offset, at.Pending)
	return true
}

// serveAttach makes fr d's client: its stdout from off on, then live, and
// FrameExit once it has ended and all of it went. fr's input goes to d. It
// returns when fr ends, or another client takes d over; d runs on.
func (r *runner) serveAttach(ctx context.Context, d *detached, fr frames, off int64, pending bool) {
	me := &attachment{fr: fr, stop: make(chan struct{})}
	d.mu.Lock()
	if old := d.client; old != nil {
		old.end()
		old.fr.finish()
	}
	d.client = me
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.client == me {
			d.client = nil
		}
		d.mu.Unlock()
		me.end()
		fr.finish()
	}()

	if start := d.out.start(); off < start {
		off = start
	}
	if end := d.out.end(); off > end {
		off = end
	}
	b, _ := json.Marshal(runnerapi.Attached{Offset: off})
	if fr.writeFrame(ctx, runnerapi.FrameAttached, b) != nil {
		return
	}
	if pending {
		for _, line := range d.watch.pending(off) {
			if fr.writeFrame(ctx, runnerapi.FramePending, line) != nil {
				return
			}
		}
	}
	go r.detachedInput(ctx, d, me)

	buf := make([]byte, 32<<10)
	for {
		select {
		case <-me.stop:
			return
		default:
		}
		wait := d.out.waiter()
		n, err := d.out.readAt(buf, off)
		if errors.Is(err, errTrimmed) {
			// Trimmed while it read: on from what is kept, which a client
			// sees as a gap only by counting.
			off = d.out.start()
			continue
		}
		if n > 0 {
			if fr.writeFrame(ctx, runnerapi.FrameStdout, buf[:n]) != nil {
				return
			}
			off += int64(n)
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			r.logf("detached command %s: reading its output: %v", d.id, err)
			return
		}
		select {
		case <-d.done:
			if off < d.out.end() {
				continue
			}
			d.mu.Lock()
			e := *d.exit
			d.mu.Unlock()
			b, _ := json.Marshal(e)
			if fr.writeFrame(ctx, runnerapi.FrameExit, b) == nil {
				// Its client has it all: it is over.
				r.forgetDetached(d)
			}
			return
		case <-wait:
		case <-me.stop:
			return
		}
	}
}

// detachedInput passes what a's client sends to d, until its stream ends or
// another client takes over. Unlike a command of its own, d isn't killed
// when it ends.
func (r *runner) detachedInput(ctx context.Context, d *detached, a *attachment) {
	defer a.end()
	for {
		kind, payload, err := a.fr.readFrame(ctx)
		if err != nil {
			return
		}
		select {
		case <-a.stop:
			return // taken over: what it sends now isn't for d
		default:
		}
		r.touch()
		switch kind {
		case runnerapi.FrameStdin:
			d.inMu.Lock()
			d.watch.input(payload)
			if _, err := d.p.stdin.Write(payload); err != nil {
				d.p.closeStdin()
			}
			d.inMu.Unlock()
		case runnerapi.FrameCloseStdin:
			d.p.closeStdin()
		case runnerapi.FrameResize:
			var rs runnerapi.Resize
			if json.Unmarshal(payload, &rs) == nil && d.p.tty != nil {
				_ = pty.Setsize(d.p.tty, &pty.Winsize{Rows: uint16(rs.Rows), Cols: uint16(rs.Cols)})
			}
		case runnerapi.FrameKill:
			d.p.kill()
		}
	}
}

// forgetDetached drops d, which has ended and whose client has read all of it.
func (r *runner) forgetDetached(d *detached) {
	r.mu.Lock()
	if r.detached[d.id] == d {
		delete(r.detached, d.id)
	}
	r.mu.Unlock()
	d.out.release()
}

// turning reports whether a detached command is in the middle of a turn
// that waits on nobody (rpcWatch.turning): the pod is at work, even with
// nobody attached and no byte moving.
func (r *runner) turning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.detached {
		select {
		case <-d.done:
			continue
		default:
		}
		if d.watch.turning() {
			return true
		}
	}
	return false
}

// killDetached kills every detached command: the runner is exiting.
func (r *runner) killDetached() {
	r.mu.Lock()
	all := make([]*detached, 0, len(r.detached))
	for _, d := range r.detached {
		all = append(all, d)
	}
	r.mu.Unlock()
	for _, d := range all {
		d.p.kill()
	}
}
