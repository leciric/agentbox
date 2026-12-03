//go:build linux

package runner

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/runnerapi"
)

// serveMux serves a daemon's mux (runnerapi.PathMux): every stream it opens
// is a dial, a command or HTTP requests, for as long as its WebSocket lasts.
func (r *runner) serveMux(w http.ResponseWriter, req *http.Request) {
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(-1)
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	session, err := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		_ = conn.CloseNow()
		return
	}
	defer func() { _ = session.Close() }()
	// HTTP streams are served as the tunnel's are, by one server; each
	// stream is one connection to it.
	conns := &streamListener{ch: make(chan net.Conn), done: make(chan struct{}), addr: session.Addr()}
	srv := &http.Server{Handler: r.handler(), ReadHeaderTimeout: time.Minute}
	go func() { _ = srv.Serve(conns) }()
	defer func() { _ = srv.Close() }()
	defer func() { _ = conns.Close() }()
	for {
		stream, err := session.Accept()
		if err != nil {
			return
		}
		go r.serveStream(ctx, stream, conns)
	}
}

func (r *runner) serveStream(ctx context.Context, stream net.Conn, conns *streamListener) {
	br := bufio.NewReader(stream)
	_ = stream.SetReadDeadline(time.Now().Add(time.Minute))
	open, err := runnerapi.ReadMuxOpen(br)
	_ = stream.SetReadDeadline(time.Time{})
	if err != nil {
		_ = stream.Close()
		return
	}
	r.touch()
	conn := &bufferedConn{Conn: stream, r: br}
	answer := func(err error) bool {
		msg := "\n"
		if err != nil {
			msg = err.Error() + "\n"
		}
		_, werr := io.WriteString(stream, msg)
		return err == nil && werr == nil
	}
	switch open.Op {
	case runnerapi.MuxHTTP:
		if !conns.put(conn) {
			_ = stream.Close()
		}
	case runnerapi.MuxDial:
		defer func() { _ = stream.Close() }()
		if open.Port <= 0 || open.Port > 65535 {
			answer(errBadPort)
			return
		}
		target, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(open.Port)), 10*time.Second)
		if !answer(err) {
			return
		}
		defer func() { _ = target.Close() }()
		r.bridge(conn, target)
	case runnerapi.MuxExec:
		defer func() { _ = stream.Close() }()
		if open.Exec == nil {
			answer(errNoCommand)
			return
		}
		if !answer(nil) {
			return
		}
		sctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// The stream closing is the WebSocket closing: a cancel.
		r.runExec(sctx, *open.Exec, &streamFrames{conn: conn, cancel: cancel})
	default:
		answer(errUnknownOp)
		_ = stream.Close()
	}
}

type muxError string

func (e muxError) Error() string { return string(e) }

const (
	errBadPort   muxError = "port must be a TCP port"
	errNoCommand muxError = "an exec stream needs its command"
	errUnknownOp muxError = "the runner doesn't know this kind of stream"
)

// streamFrames are exec frames on a mux stream.
type streamFrames struct {
	conn   net.Conn
	cancel context.CancelFunc
	wmu    sync.Mutex
}

func (f *streamFrames) readFrame(context.Context) (byte, []byte, error) {
	kind, payload, err := runnerapi.ReadFrame(f.conn)
	if err != nil {
		f.cancel()
	}
	return kind, payload, err
}

func (f *streamFrames) writeFrame(_ context.Context, kind byte, p []byte) error {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	return runnerapi.WriteFrame(f.conn, kind, p)
}

func (f *streamFrames) finish() { _ = f.conn.Close() }

// bufferedConn is a stream whose first bytes were read into r.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// CloseWrite half-closes the stream: closing a yamux stream sends its FIN and
// leaves it readable until the other side's.
func (c *bufferedConn) CloseWrite() error { return c.Close() }

// streamListener hands mux streams to an http.Server.
type streamListener struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
	addr net.Addr
}

func (l *streamListener) put(c net.Conn) bool {
	select {
	case l.ch <- c:
		return true
	case <-l.done:
		return false
	}
}

func (l *streamListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *streamListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *streamListener) Addr() net.Addr { return l.addr }
