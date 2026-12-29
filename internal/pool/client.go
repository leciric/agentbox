package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
	"agentbox/internal/runnerapi"
)

// ErrNoPlacement is what the hub answers about a placement it doesn't have,
// or that another pool token made.
var ErrNoPlacement = errors.New("the pool has no such placement")

// ErrRunnerTooOld is a runner answering that it has no such endpoint: its
// image predates what was asked of it.
var ErrRunnerTooOld = errors.New("the runner is older than this daemon and can't do that: its pool needs a newer runner image")

// ErrNotConnected is what reaching a runner answers while its placement has no
// runner connected: queued, still starting, or gone.
var ErrNotConnected = errors.New("the placement's runner isn't connected")

// Client speaks to one pool: the hub's placement API, and through it the
// runner of each placement.
type Client struct {
	Pool Config
	// HTTP is the client for the hub; http.DefaultClient when nil.
	HTTP *http.Client
	// NoMux reaches the runner the old way, a WebSocket or request through
	// the hub for each, rather than on its mux (mux.go). An encrypted pool
	// has no old way, and ignores it.
	NoMux bool
	// ProbeEvery is how long after a failed probe of an unreachable hub the
	// next may start (hub.go), growing to five times that; a second when
	// zero.
	ProbeEvery time.Duration
}

// hubHTTP is the hub's client when a Client has none: it keeps more
// connections to the hub open than http.DefaultClient's two, since every new
// one costs a TCP and a TLS handshake across a WAN, and an agent list asks
// about each machine at once.
var hubHTTP = &http.Client{Transport: hubTransport()}

func hubTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 32
	t.IdleConnTimeout = 5 * time.Minute
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	// An HTTP/2 connection the network went from under is found out in
	// seconds, not when TCP gives up on it.
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 10 * time.Second, PingTimeout: 5 * time.Second}
	return t
}

// http is the client for the hub, through its gate (hub.go).
func (c *Client) http() *http.Client {
	cl := *hubHTTP
	if c.HTTP != nil {
		cl = *c.HTTP
	}
	if cl.Transport == nil {
		cl.Transport = http.DefaultTransport
	}
	cl.Transport = gated{c: c, inner: cl.Transport}
	return &cl
}

// do sends a JSON request to the hub with the pool token and decodes the
// answer into out.
func (c *Client) do(ctx context.Context, method, path string, header http.Header, in, out any) error {
	return c.doURL(ctx, c.http(), method, c.Pool.Hub+path, header, in, out)
}

// doURL is do, to any URL with any client.
func (c *Client) doURL(ctx context.Context, cl *http.Client, method, u string, header http.Header, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.Pool.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cl.Do(req)
	if err != nil {
		return fmt.Errorf("the pool %s: %w", c.Pool.Name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return c.answer(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("the pool %s's answer: %w", c.Pool.Name, err)
	}
	return nil
}

// answer is the error an answer that isn't a success means.
func (c *Client) answer(resp *http.Response) error {
	err := c.answerErr(resp)
	return statusError{resp.StatusCode, resp.Header.Get(runnerapi.HeaderRunner) != "", err}
}

// transient is whether err is worth trying again: the hub is unreachable
// (restarting, a connection refused or reset, a timeout) or answered 5xx. A
// refusal (4xx) is not, nor is a cancelled context.
func transient(err error) bool {
	var se statusError
	if errors.As(err, &se) {
		return se.code >= 500
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.As(err, &ne)
}

func (c *Client) answerErr(resp *http.Response) error {
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var e hubapi.Error
	msg := strings.TrimSpace(string(text))
	if json.Unmarshal(text, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("the hub of the pool %s doesn't take its token (%s): ask its admin for a new one, and connect it again", c.Pool.Name, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%w (%s)", ErrNoPlacement, msg)
	case http.StatusServiceUnavailable:
		return fmt.Errorf("%w (%s)", ErrNotConnected, msg)
	case runnerapi.StatusSecureOnly:
		return fmt.Errorf("the pool %s: %w", c.Pool.Name, ErrEncryptedOnly)
	}
	return fmt.Errorf("the pool %s answered %s: %s", c.Pool.Name, resp.Status, msg)
}

// Place asks the pool for a machine, in the hub pool its Config names
// unless req does. Asking again with the same idempotency key answers the
// same placement.
func (c *Client) Place(ctx context.Context, req hubapi.PoolPlacementRequest) (hubapi.PoolPlacement, error) {
	if req.Pool == "" {
		req.Pool = c.Pool.HubPool
	}
	req.Encrypted = c.Pool.Encrypted()
	var out hubapi.PoolPlacement
	h := http.Header{hubapi.PoolIdempotencyHeader: {req.IdempotencyKey}}
	return out, c.do(ctx, http.MethodPost, hubapi.PathPoolPlacements, h, req, &out)
}

// ErrNoNamedPools is a hub older than named pools answering
// hubapi.PathPoolPools: it serves one pool, hubapi.PoolDefault, and says
// nothing of what it is.
var ErrNoNamedPools = errors.New("the hub is older than named pools: it serves one, " + hubapi.PoolDefault)

// Pools are the hub's pools this pool token may place on, with their
// descriptors; ErrNoNamedPools from a hub older than them.
func (c *Client) Pools(ctx context.Context) ([]hubapi.PoolInfo, error) {
	var out []hubapi.PoolInfo
	err := c.do(ctx, http.MethodGet, hubapi.PathPoolPools, nil, nil, &out)
	var se statusError
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return nil, ErrNoNamedPools
	}
	return out, err
}

// Refused reports whether err is the hub not knowing the pool token: it was
// revoked, or its computer isn't let in any more.
func Refused(err error) bool {
	var se statusError
	return errors.As(err, &se) && !se.runner && se.code == http.StatusUnauthorized
}

// ErrNoSuchHubPool is a hub that doesn't serve the pool a Config names.
var ErrNoSuchHubPool = errors.New("no such hub pool")

// HubPool is what the hub says of the pool c's Config places on: the one it
// names, or with none the one the hub marks its default. Nil, with no
// error, from a hub older than named pools when the Config names none or
// hubapi.PoolDefault, its one pool's name; ErrNoSuchHubPool, naming the
// pools there are, when the hub doesn't serve it.
func (c *Client) HubPool(ctx context.Context) (*hubapi.PoolInfo, error) {
	name := c.Pool.HubPool
	pools, err := c.Pools(ctx)
	if errors.Is(err, ErrNoNamedPools) {
		if name != "" && name != hubapi.PoolDefault {
			return nil, fmt.Errorf("%w: %s serves one pool, older than named pools: it has no pool %q", ErrNoSuchHubPool, c.Pool.Hub, name)
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if name == "" {
		// A hub from before the mark marks none: it took
		// "" for the pool called default, else its first.
		i := slices.IndexFunc(pools, func(p hubapi.PoolInfo) bool { return p.Default })
		if i < 0 {
			i = max(slices.IndexFunc(pools, func(p hubapi.PoolInfo) bool { return p.Name == hubapi.PoolDefault }), 0)
		}
		if i < len(pools) {
			return &pools[i], nil
		}
	}
	names := make([]string, len(pools))
	for i, p := range pools {
		if p.Name == name {
			return &p, nil
		}
		names[i] = p.Name
	}
	return nil, fmt.Errorf("%w: %s has no pool %q: it serves %s", ErrNoSuchHubPool, c.Pool.Hub, name, strings.Join(names, ", "))
}

// Placement is the placement id as it stands.
func (c *Client) Placement(ctx context.Context, id string) (hubapi.PoolPlacement, error) {
	var out hubapi.PoolPlacement
	return out, c.do(ctx, http.MethodGet, hubapi.PathPoolPlacements+"/"+url.PathEscape(id), nil, nil, &out)
}

// End cancels the placement id, or releases its runner.
func (c *Client) End(ctx context.Context, id string) (hubapi.PoolPlacement, error) {
	c.dropMux(id)
	var out hubapi.PoolPlacement
	return out, c.do(ctx, http.MethodDelete, hubapi.PathPoolPlacements+"/"+url.PathEscape(id), nil, nil, &out)
}

// WaitConnected polls the placement id until its runner is connected, telling
// progress each time it changes (its status, place in the queue, or whether
// it is waiting for a machine). It fails when the placement ends or the hub
// refuses (4xx). A hub that can't be reached or answers 5xx (restarting, say)
// is tried again, with a growing wait, until ctx ends.
func (c *Client) WaitConnected(ctx context.Context, id string, every time.Duration, progress func(hubapi.PoolPlacement)) (hubapi.PoolPlacement, error) {
	var last hubapi.PoolPlacement
	wait, failed := every, error(nil)
	for first := true; ; first = false {
		if !first {
			select {
			case <-ctx.Done():
				if failed != nil {
					return last, fmt.Errorf("%w (last error: %v)", ctx.Err(), failed)
				}
				return last, ctx.Err()
			case <-time.After(wait):
			}
		}
		p, err := c.Placement(ctx, id)
		if err != nil {
			if ctx.Err() == nil && transient(err) {
				failed = err
				wait = min(max(wait*2, every), 5*time.Second)
				continue
			}
			return last, err
		}
		failed, wait = nil, every
		if progress != nil && (first || p.Status != last.Status || p.QueuePosition != last.QueuePosition || p.Waiting != last.Waiting) {
			progress(p)
		}
		last = p
		switch {
		case p.Status == hubapi.PoolConnected:
			return p, nil
		case hubapi.PoolEnded(p.Status):
			msg := "it was " + p.Status
			if p.Error != "" {
				msg += ": " + p.Error
			}
			return p, fmt.Errorf("the pool %s's placement %s ended before a runner connected: %s", c.Pool.Name, id, msg)
		}
	}
}

// runnerURL is the address of the runner's path for the placement id, through
// the hub.
func (c *Client) runnerURL(id, path string, q url.Values) string {
	return withQuery(c.Pool.Hub+hubapi.PoolRunnerAPI(url.PathEscape(id))+path, q)
}

func withQuery(u string, q url.Values) string {
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func urlPathEscape(s string) string { return url.PathEscape(s) }

// runner sends a JSON request to the placement's runner.
func (c *Client) runner(ctx context.Context, method, id, path string, in, out any) error {
	cl, base, err := c.runnerHTTP(ctx, id)
	if err != nil {
		return err
	}
	return c.doURL(ctx, cl, method, base+path, nil, in, out)
}

// Info is the runner's state.
func (c *Client) Info(ctx context.Context, id string) (runnerapi.Info, error) {
	var out runnerapi.Info
	return out, c.runner(ctx, http.MethodGet, id, runnerapi.PathInfo, nil, &out)
}

// Usage is what the runner's pod uses, as the runner last sampled it.
func (c *Client) Usage(ctx context.Context, id string) (runnerapi.Usage, error) {
	var out runnerapi.Usage
	return out, c.runner(ctx, http.MethodGet, id, runnerapi.PathUsage, nil, &out)
}

// Setup gives the runner its credentials and secrets and has it clone the
// repository, answering once it has.
func (c *Client) Setup(ctx context.Context, id string, s runnerapi.Setup) (runnerapi.Info, error) {
	var out runnerapi.Info
	return out, c.runner(ctx, http.MethodPost, id, runnerapi.PathSetup, s, &out)
}

// Push has the runner push its work in progress now.
func (c *Client) Push(ctx context.Context, id string) (runnerapi.Push, error) {
	var out runnerapi.Push
	return out, c.runner(ctx, http.MethodPost, id, runnerapi.PathPush, nil, &out)
}

// Release has the runner push its work in progress and exit.
func (c *Client) Release(ctx context.Context, id string) (runnerapi.Push, error) {
	var out runnerapi.Push
	return out, c.runner(ctx, http.MethodPost, id, runnerapi.PathRelease, nil, &out)
}

// Restore has the runner put its worktree back to a checkpoint
// (runnerapi.PathRestore). A runner without that endpoint answers
// ErrRunnerTooOld.
func (c *Client) Restore(ctx context.Context, id string, in runnerapi.Restore) (runnerapi.Push, error) {
	var out runnerapi.Push
	b, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	cl, base, err := c.runnerHTTP(ctx, id)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+runnerapi.PathRestore, bytes.NewReader(b))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Pool.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cl.Do(req)
	if err != nil {
		return out, fmt.Errorf("the pool %s: %w", c.Pool.Name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound && resp.Header.Get(runnerapi.HeaderRunner) != "":
		return out, fmt.Errorf("%w (runner %s)", ErrRunnerTooOld, resp.Header.Get(runnerapi.HeaderRunner))
	case resp.StatusCode/100 != 2:
		return out, c.answer(resp)
	}
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// WriteFile writes content to path in the runner's pod.
func (c *Client) WriteFile(ctx context.Context, id, path string, content []byte, uid, gid int, mode uint32) error {
	q := url.Values{"path": {path}, "mode": {strconv.FormatUint(uint64(mode), 8)}, "uid": {strconv.Itoa(uid)}, "gid": {strconv.Itoa(gid)}}
	cl, base, err := c.runnerHTTP(ctx, id)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, withQuery(base+runnerapi.PathFiles, q), bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Pool.Token)
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return c.fileAnswer(resp, path)
	}
	return nil
}

// ReadFile opens path in the runner's pod; dir reads a directory, as a tar
// stream of what is under it.
func (c *Client) ReadFile(ctx context.Context, id, path string, dir bool) (io.ReadCloser, error) {
	q := url.Values{"path": {path}}
	if dir {
		q.Set("dir", "1")
	}
	cl, base, err := c.runnerHTTP(ctx, id)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, withQuery(base+runnerapi.PathFiles, q), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Pool.Token)
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer func() { _ = resp.Body.Close() }()
		return nil, c.fileAnswer(resp, path)
	}
	return resp.Body, nil
}

// fileAnswer is answer, where the runner's own 404 is the file missing
// rather than the placement.
func (c *Client) fileAnswer(resp *http.Response, path string) error {
	if resp.StatusCode == http.StatusNotFound && resp.Header.Get(runnerapi.HeaderRunner) != "" {
		return fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	}
	return c.answer(resp)
}

// dial opens a WebSocket to the runner's path.
func (c *Client) dial(ctx context.Context, id, path string, q url.Values) (*websocket.Conn, error) {
	conn, _, err := c.dialer(id, path, q)(ctx, http.Header{})
	return conn, err
}

// dialer dials WebSockets to the runner's path, with header on the upgrade
// request: what a resumable stream (hubapi.DialResumable) dials again with.
func (c *Client) dialer(id, path string, q url.Values) hubapi.ResumeDialer {
	return func(ctx context.Context, header http.Header) (*websocket.Conn, *http.Response, error) {
		if c.Pool.Encrypted() && path != runnerapi.PathSecure {
			return nil, nil, fmt.Errorf("the pool %s is encrypted, and %s isn't", c.Pool.Name, path) // never sent
		}
		header.Set("Authorization", "Bearer "+c.Pool.Token)
		conn, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(c.runnerURL(id, path, q)), &websocket.DialOptions{
			HTTPClient: c.http(),
			HTTPHeader: header,
		})
		if err != nil {
			if resp != nil && resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusSwitchingProtocols {
				return nil, resp, c.answer(resp)
			}
			return nil, resp, fmt.Errorf("the pool %s: %w", c.Pool.Name, err)
		}
		conn.SetReadLimit(-1)
		return conn, resp, nil
	}
}

// dialResumable opens a stream to the runner's path that, when its
// connection through the hub drops (a hub replica going away), dials again
// and carries on where it stopped (hubapi.DialResumable): a yamux session on
// it, with config, sees no more than a pause. A runner from before that is
// dialled as before, and its session ends with the connection.
func (c *Client) dialResumable(ctx context.Context, id, path string, q url.Values) (net.Conn, *yamux.Config, error) {
	conn, resumable, err := hubapi.DialResumable(ctx, c.dialer(id, path, q))
	if err != nil {
		return nil, nil, err
	}
	if resumable {
		return conn, hubapi.ResumableTunnelConfig(), nil
	}
	return conn, hubapi.TunnelConfig(), nil
}

// Dial is a connection to port on the runner's pod's loopback address: the
// desktop's VNC server, Chromium's DevTools.
func (c *Client) Dial(ctx context.Context, id string, port int) (net.Conn, error) {
	if conn, err := c.dialMux(ctx, id, port); !errors.Is(err, errNoMux) {
		return conn, err
	}
	conn, err := c.dial(ctx, id, runnerapi.PathDial, url.Values{"port": {strconv.Itoa(port)}})
	if err != nil {
		return nil, err
	}
	// The connection outlives ctx, which only bounds the dial.
	return websocket.NetConn(context.WithoutCancel(ctx), conn, websocket.MessageBinary), nil
}

// Listen has the runner listen on the unix socket path in its pod, and
// connects every connection to it to one dial makes here, until ctx ends or
// the runner goes. It is how the agent's socket in the pod reaches the
// daemon.
func (c *Client) Listen(ctx context.Context, id, path string, dial func() (net.Conn, error)) error {
	conn, config, err := c.dialListen(ctx, id, path)
	if err != nil {
		return err
	}
	session, err := yamux.Server(conn, config)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = session.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	for {
		stream, err := session.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("the runner's socket %s closed: %w", path, refusal(conn, err))
		}
		go func() {
			defer func() { _ = stream.Close() }()
			local, err := dial()
			if err != nil {
				return
			}
			defer func() { _ = local.Close() }()
			pipe(stream, local)
		}()
	}
}

// pipe copies both ways until both are done, or one fails.
func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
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
	<-done
}

// Run runs a command in the runner's pod: stdin goes to it (nil is none),
// what it writes goes to stdout and stderr, and resizes, for one on a
// terminal, are passed on. It returns the command's exit code once it ends;
// ctx ending kills it. err is for a command that couldn't run.
func (c *Client) Run(ctx context.Context, id string, req runnerapi.ExecRequest, stdin io.Reader, stdout, stderr io.Writer, resize <-chan runnerapi.Resize) (int, error) {
	if code, err := c.runMux(ctx, id, req, stdin, stdout, stderr, resize); !errors.Is(err, errNoMux) {
		return code, err
	}
	conn, err := c.dial(ctx, id, runnerapi.PathExec, nil)
	if err != nil {
		return -1, err
	}
	defer func() { _ = conn.CloseNow() }()
	first, err := json.Marshal(req)
	if err != nil {
		return -1, err
	}
	if err := conn.Write(ctx, websocket.MessageText, first); err != nil {
		return -1, err
	}
	send := func(kind byte, p []byte) error {
		return conn.Write(ctx, websocket.MessageBinary, runnerapi.Frame(kind, p))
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
					_ = conn.Write(ctx, websocket.MessageBinary, runnerapi.JSONFrame(runnerapi.FrameResize, rs))
				}
			}
		}()
	}
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return -1, ctx.Err()
			}
			return -1, fmt.Errorf("the command's connection to the runner ended before it did: %w", err)
		}
		kind, payload, err := runnerapi.ParseFrame(msg)
		if err != nil {
			continue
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

// ClientFor is the client for the pool named name, saved in poolsFile.
func ClientFor(poolsFile, name string) (*Client, error) {
	cfg, err := Find(poolsFile, name)
	if err != nil {
		return nil, err
	}
	return NewClient(cfg), nil
}
