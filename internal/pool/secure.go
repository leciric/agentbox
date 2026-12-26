package pool

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// An encrypted pool (Config.Key) is reached only on runnerapi.PathSecure:
// TLS 1.3 from here to the runner, inside a WebSocket the hub passes on. Its
// handshake is one round trip more than a mux in the clear takes to open, once
// for each runner this process reaches; a stream on it still costs none. It
// runs on the resumable stream (hubapi.DialResumable), so a hub that restarts
// pauses it, and no more, as in the clear.
//
// It fails closed: whatever goes wrong with it is why the runner can't be
// reached, never a reason to reach it some other way.

var (
	// ErrRunnerKey is a machine that couldn't show it is the one asked for,
	// of the pool whose key was pinned as it was connected.
	ErrRunnerKey = errors.New("what answered as the agent's machine doesn't have this pool's key, so nothing was sent to it: its hub, or something on the way to it, may be posing as the machine. If whoever runs the pool gave its machines a new runner key, ask them for a new connect key")
	// ErrKeyRefused is a runner refusing this machine's connect key.
	ErrKeyRefused = errors.New("the agent's machine doesn't take this computer's connect key: ask whoever runs the pool for one made from its runner key")
	// ErrNoRunnerKey is a runner with no key, or older than them.
	ErrNoRunnerKey = errors.New("the pool is connected with a key, so it is only ever reached encrypted, and the agent's machine can't be: it started before the pool had a runner key (start the agent again), or the pool's machines have none or are too old for one (ask whoever runs the pool)")
	// ErrEncryptedOnly is a runner that takes only encrypted connections, on
	// a pool connected without a key.
	ErrEncryptedOnly = errors.New("its machines take only encrypted connections: connect it again with its connect key (abx_ck_…), from whoever runs the pool")
)

// secureRetry is how long an encrypted connection that failed is taken to
// fail again: so that many callers at once don't each wait for it.
const secureRetry = time.Second

// dialSecure connects to the placement's runner, encrypted, for one of
// runnerapi's Secure protocols, with the yamux config for a session on it.
func (c *Client) dialSecure(ctx context.Context, id, protocol string) (net.Conn, *yamux.Config, error) {
	key, err := poolkey.ParseConnectKey(c.Pool.Key)
	if err != nil {
		return nil, nil, fmt.Errorf("the pool %s: %w", c.Pool.Name, err)
	}
	outer, config, err := c.dialResumable(ctx, id, runnerapi.PathSecure, nil)
	if err != nil {
		var st statusError
		if errors.As(err, &st) && st.runner && (st.code == http.StatusNotFound || st.code == runnerapi.StatusNoKey) {
			return nil, nil, ErrNoRunnerKey
		}
		return nil, nil, err
	}
	conn := &secureConn{Conn: tls.Client(outer, key.Client(id, protocol)), answered: func(refused error) { c.problem(id, refused) }}
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = outer.Close()
		var cert *tls.CertificateVerificationError
		switch {
		case ctx.Err() != nil:
			return nil, nil, ctx.Err()
		case errors.As(err, &cert):
			return nil, nil, fmt.Errorf("%w (%v)", ErrRunnerKey, err)
		}
		return nil, nil, fmt.Errorf("the encrypted connection to the agent's machine couldn't be made: %w", err)
	}
	return conn, config, nil
}

// dialListen opens the connection Listen serves the unix socket path on.
func (c *Client) dialListen(ctx context.Context, id, path string) (net.Conn, *yamux.Config, error) {
	if !c.Pool.Encrypted() {
		return c.dialResumable(ctx, id, runnerapi.PathListen, url.Values{"path": {path}})
	}
	conn, config, err := c.dialSecure(ctx, id, runnerapi.SecureListen)
	if err != nil {
		return nil, nil, err
	}
	if err := runnerapi.WriteListenOpen(conn, runnerapi.ListenOpen{Path: path}); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, config, nil
}

// secureConn is an encrypted connection to a runner. The runner's first line
// says whether it takes this machine: its first read reads it, so that
// nothing waits a round trip for it.
type secureConn struct {
	*tls.Conn
	// answered is called with the runner's answer: nil when it took this
	// machine.
	answered func(error)
	read     bool // the answer was; only its one reader looks

	mu      sync.Mutex
	refused error // why the runner refused, once it did
}

func (c *secureConn) Read(p []byte) (int, error) {
	if !c.read {
		refused, err := c.readAnswer()
		if refused != nil {
			c.mu.Lock()
			c.refused = refused
			c.mu.Unlock()
			err = refused
		}
		if err != nil {
			if refused != nil {
				c.answered(refused)
			}
			return 0, err
		}
		c.read = true
		c.answered(nil)
	}
	return c.Conn.Read(p)
}

// readAnswer reads the runner's first line, a byte at a time, since what
// follows it is the session's: why it refused this machine, or err when it
// said nothing.
func (c *secureConn) readAnswer() (refused, err error) {
	var line []byte
	b := make([]byte, 1)
	for len(line) < 1024 {
		if _, err := io.ReadFull(c.Conn, b); err != nil {
			// The runner refuses a certificate with an alert, which TLS 1.3
			// delivers after this end's handshake is done.
			var op *net.OpError
			if errors.As(err, &op) && op.Op == "remote error" {
				return fmt.Errorf("%w (%v)", ErrKeyRefused, err), nil
			}
			return nil, err
		}
		if b[0] == '\n' {
			break
		}
		line = append(line, b[0])
	}
	if len(line) > 0 {
		return errors.New(string(line)), nil
	}
	return nil, nil
}

// refusal is why the runner refused conn, where that is why err happened to
// something on it, and err otherwise.
func refusal(conn net.Conn, err error) error {
	c, ok := conn.(*secureConn)
	if !ok || err == nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmp.Or(c.refused, err)
}

// What is wrong with a pool's encryption, as its placements last showed, for
// EncryptionProblem: only what somebody must act on.
var (
	problemsMu sync.Mutex
	problems   = map[string]map[string]error{} // by pool, then placement
)

func (c Config) problemKey() string { return cmp.Or(c.Name, c.Hub) + "\x00" + c.Token + "\x00" + c.Key }

// problem records why the placement can't be reached, or with a nil err that it
// can.
func (c *Client) problem(id string, err error) {
	if err == nil {
		c.solved(id)
		return
	}
	if !errors.Is(err, ErrRunnerKey) && !errors.Is(err, ErrKeyRefused) && !errors.Is(err, ErrNoRunnerKey) && !errors.Is(err, ErrEncryptedOnly) {
		return
	}
	problemsMu.Lock()
	defer problemsMu.Unlock()
	k := c.Pool.problemKey()
	if problems[k] == nil {
		problems[k] = map[string]error{}
	}
	problems[k][id] = err
}

func (c *Client) solved(id string) {
	problemsMu.Lock()
	defer problemsMu.Unlock()
	k := c.Pool.problemKey()
	delete(problems[k], id)
	if len(problems[k]) == 0 {
		delete(problems, k)
	}
}

// EncryptionProblem is why a machine of the pool can't be reached as the pool
// was connected, encrypted or not, since this process last tried; nil when
// each could be, or none was tried.
func EncryptionProblem(c Config) error {
	problemsMu.Lock()
	defer problemsMu.Unlock()
	p := problems[c.problemKey()]
	if len(p) == 0 {
		return nil
	}
	return p[slices.Min(slices.Collect(maps.Keys(p)))]
}
