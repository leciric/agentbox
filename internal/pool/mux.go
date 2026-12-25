package pool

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
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
	"agentbox/internal/runnerapi"
)

// A runner's mux (runnerapi.PathMux) is one WebSocket through the hub that
// carries every connection, command and request the daemon has for that
// runner, each a yamux stream. Through the hub a WebSocket of its own costs
// a TCP connection, a TLS handshake and an upgrade before its first byte, two
// to four round trips across a WAN; a stream costs none. A runner from before
// the mux answers 404, and its placement goes the old way.

// NoMuxEnv, set, has the daemon reach runners the old way, a WebSocket or
// request through the hub for each: for comparing the two (pool bench).
const NoMuxEnv = "AGENTBOX_POOL_NO_MUX"

// muxRetry is how long a mux that couldn't be had isn't tried again, for a
// runner that has none, and one that failed otherwise.
const (
	muxRetryNone   = 10 * time.Minute
	muxRetryFailed = 15 * time.Second
)

// errNoMux is a placement to reach the old way.
var errNoMux = errors.New("no mux")

// mux is one placement's mux, shared by every Client of its pool.
type mux struct {
	mu      sync.Mutex
	conn    net.Conn // what session runs on
	session *yamux.Session
	http    *http.Client
	// Until retryAt a mux isn't tried again, and err is why: errNoMux for a
	// placement to be reached the old way.
	retryAt time.Time
	err     error
}

var (
	muxesMu sync.Mutex
	muxes   = map[string]*mux{}
)

// muxKey is what a placement's mux is known by: with the pool's key, so that
// one opened in the clear is never used once the pool is encrypted.
func (c *Client) muxKey(id string) string {
	return c.Pool.Hub + "\x00" + c.Pool.Token + "\x00" + c.Pool.Key + "\x00" + id
}

func (c *Client) muxOf(id string) *mux {
	key := c.muxKey(id)
	muxesMu.Lock()
	defer muxesMu.Unlock()
	m := muxes[key]
	if m == nil {
		m = &mux{}
		muxes[key] = m
	}
	return m
}

// dropMux closes and forgets the placement's mux, as it ends.
func (c *Client) dropMux(id string) {
	key := c.muxKey(id)
	muxesMu.Lock()
	m := muxes[key]
	delete(muxes, key)
	muxesMu.Unlock()
	if m != nil {
		m.mu.Lock()
		if m.session != nil {
			_ = m.session.Close()
		}
		m.mu.Unlock()
	}
	c.solved(id)
}

// session is the placement's mux, dialled on first use and again once it
// drops; errNoMux when the placement is to be reached the old way, which one
// of an encrypted pool never is: there, any other error is why it can't be
// reached.
func (c *Client) session(ctx context.Context, id string) (*yamux.Session, *http.Client, error) {
	secure := c.Pool.Encrypted()
	if !secure && (c.NoMux || os.Getenv(NoMuxEnv) != "") {
		return nil, nil, errNoMux
	}
	// A mux that is up while its hub isn't is waiting to resume: a stream
	// opened on it now would wait as long, with nothing to say so.
	if err := c.hubReady(ctx); err != nil {
		return nil, nil, fmt.Errorf("the pool %s: %w", c.Pool.Name, err)
	}
	m := c.muxOf(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != nil && !m.session.IsClosed() {
		return m.session, m.http, nil
	}
	if time.Now().Before(m.retryAt) {
		return nil, nil, m.err
	}
	// Resumable: a hub replica going away cuts the connection, not the
	// streams on it, the AI tool's turn among them.
	var conn net.Conn
	var config *yamux.Config
	var err error
	if secure {
		conn, config, err = c.dialSecure(ctx, id, runnerapi.SecureMux)
	} else {
		conn, config, err = c.dialResumable(ctx, id, runnerapi.PathMux, nil)
	}
	fail := func(again time.Duration, err error) (*yamux.Session, *http.Client, error) {
		m.retryAt, m.err = time.Now().Add(again), err
		return nil, nil, err
	}
	if err != nil {
		var st statusError
		switch {
		case ctx.Err() != nil:
			return nil, nil, ctx.Err()
		case errors.Is(err, agentrt.ErrUnreachable):
			// The hub's gate says when to try again, not the mux. It isn't
			// errNoMux either: nothing goes the old way.
			return nil, nil, err
		case secure || errors.Is(err, ErrEncryptedOnly):
			// Never the old way, which is in the clear.
			c.problem(id, err)
			return fail(secureRetry, err)
		case errors.As(err, &st) && (st.code == http.StatusNotFound || st.code == http.StatusMethodNotAllowed):
			return fail(muxRetryNone, errNoMux)
		}
		return fail(muxRetryFailed, errNoMux)
	}
	s, err := yamux.Client(conn, config)
	if err != nil {
		_ = conn.Close()
		if secure {
			return fail(secureRetry, err)
		}
		return fail(muxRetryFailed, errNoMux)
	}
	m.conn, m.session = conn, s
	m.http = &http.Client{Transport: muxTransport{conn: conn, on: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			st, err := s.OpenStream()
			if err != nil {
				return nil, err
			}
			if err := runnerapi.WriteMuxOpen(st, runnerapi.MuxOpen{Op: runnerapi.MuxHTTP}); err != nil {
				_ = st.Close()
				return nil, err
			}
			return st, nil
		},
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     time.Minute,
		// The streams are already in the hub's TLS; the runner's API
		// answers compress themselves where it pays (gzip below).
	}}}
	return s, m.http, nil
}

// muxTransport sends requests on a mux, conn. The pool token stays here, as
// the hub keeps it from the runner on the old way: on the mux it would go
// all the way to the agent's machine.
type muxTransport struct {
	conn net.Conn
	on   *http.Transport
}

func (t muxTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("Authorization")
	resp, err := t.on.RoundTrip(req)
	if err != nil {
		return nil, refusal(t.conn, err)
	}
	return resp, nil
}

// statusError is an HTTP answer that wasn't a success, as dial saw it, and
// whether the runner itself gave it rather than the hub.
type statusError struct {
	code   int
	runner bool
	err    error
}

func (e statusError) Error() string { return e.err.Error() }
func (e statusError) Unwrap() error { return e.err }

// openStream opens a stream on the placement's mux and sends its first line,
// without waiting for anything: errNoMux when there's no mux.
func (c *Client) openStream(ctx context.Context, id string, open runnerapi.MuxOpen) (*muxConn, error) {
	for try := 0; ; try++ {
		s, _, err := c.session(ctx, id)
		if err != nil {
			return nil, err
		}
		conn := c.muxOf(id).connOf(s)
		st, err := s.OpenStream()
		if err == nil {
			if err = runnerapi.WriteMuxOpen(st, open); err == nil {
				return &muxConn{Stream: st, on: conn, r: bufio.NewReader(st)}, nil
			}
			_ = st.Close()
		}
		// The mux dropped since: the old way, this once, or where there is
		// none, once more on a new mux.
		if !c.Pool.Encrypted() {
			return nil, errNoMux
		}
		if try > 0 {
			return nil, refusal(conn, fmt.Errorf("the encrypted connection to the runner dropped: %w", err))
		}
		_ = s.Close()
	}
}

// connOf is what s runs on, nil once the mux has moved on from it.
func (m *mux) connOf(s *yamux.Session) net.Conn {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != s {
		return nil
	}
	return m.conn
}

// muxConn is a dial or command on a stream: its first read waits for the
// runner's answer line.
type muxConn struct {
	*yamux.Stream
	on       net.Conn // what its mux runs on
	r        *bufio.Reader
	answered sync.Once
	err      error
}

func (c *muxConn) answer() error {
	c.answered.Do(func() { c.err = refusal(c.on, runnerapi.ReadMuxAnswer(c.r)) })
	return c.err
}

func (c *muxConn) Read(p []byte) (int, error) {
	if err := c.answer(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// CloseWrite sends the stream's FIN: it stays readable.
func (c *muxConn) CloseWrite() error { return c.Stream.Close() }

// Close ends the stream both ways: yamux's own Close only half-closes it.
func (c *muxConn) Close() error {
	err := c.Stream.Close()
	_ = c.SetReadDeadline(time.Now())
	return err
}

// dialMux is Dial on the placement's mux.
func (c *Client) dialMux(ctx context.Context, id string, port int) (net.Conn, error) {
	return c.openStream(ctx, id, runnerapi.MuxOpen{Op: runnerapi.MuxDial, Port: port})
}

// runMux is Run on the placement's mux: one round trip for a command that
// needs no input, where the old way took three or more.
func (c *Client) runMux(ctx context.Context, id string, req runnerapi.ExecRequest, stdin io.Reader, stdout, stderr io.Writer, resize <-chan runnerapi.Resize) (int, error) {
	conn, err := c.openStream(ctx, id, runnerapi.MuxOpen{Op: runnerapi.MuxExec, Exec: &req})
	if err != nil {
		return -1, err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var wmu sync.Mutex
	send := func(kind byte, p []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		return runnerapi.WriteFrame(conn, kind, p)
	}
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		if stdin == nil {
			_ = send(runnerapi.FrameCloseStdin, nil)
			return
		}
		buf := make([]byte, 32<<10)
		for {
			n, err := stdin.Read(buf)
			if n > 0 && send(runnerapi.FrameStdin, buf[:n]) != nil {
				return
			}
			if err != nil {
				_ = send(runnerapi.FrameCloseStdin, nil)
				return
			}
		}
	}()
	if resize != nil {
		go func() {
			for {
				select {
				case <-ended:
					return
				case rs, ok := <-resize:
					if !ok {
						return
					}
					b, _ := json.Marshal(rs)
					_ = send(runnerapi.FrameResize, b)
				}
			}
		}()
	}
	if err := conn.answer(); err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		return -1, err
	}
	for {
		kind, payload, err := runnerapi.ReadFrame(conn.r)
		if err != nil {
			if ctx.Err() != nil {
				return -1, ctx.Err()
			}
			return -1, fmt.Errorf("the command's connection to the runner ended before it did: %w", err)
		}
		switch kind {
		case runnerapi.FrameStdout:
			if stdout != nil {
				_, _ = stdout.Write(payload)
			}
		case runnerapi.FrameStderr:
			if stderr != nil {
				_, _ = stderr.Write(payload)
			}
		case runnerapi.FrameExit:
			var e runnerapi.Exit
			if err := json.Unmarshal(payload, &e); err != nil {
				return -1, fmt.Errorf("the runner's exit frame: %w", err)
			}
			if e.Error != "" {
				return e.Code, errors.New(e.Error)
			}
			return e.Code, nil
		}
	}
}

// runnerHTTP is how to send the runner's API a request: on the mux, or through
// the hub's proxy where that is the old way (errNoMux).
func (c *Client) runnerHTTP(ctx context.Context, id string) (cl *http.Client, base string, err error) {
	_, h, err := c.session(ctx, id)
	switch {
	case err == nil:
		return h, "http://runner", nil
	case errors.Is(err, errNoMux):
		return c.http(), c.Pool.Hub + hubapi.PoolRunnerAPI(urlPathEscape(id)), nil
	}
	return nil, "", err
}
