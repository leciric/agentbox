package pool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
)

// A hub that can't be reached — no internet, a VPN down, the hub itself gone —
// costs whoever asks it a whole DNS or connection timeout, about ten seconds,
// and everything about a pool agent asks it. So each hub has one gate, shared
// by every Client of it in the process: the first request to fail closes it,
// and until a probe gets an answer the rest fail at once. An answer of any
// kind is a hub that can be reached, whatever it says.
const (
	// probeTimeout is how long a probe waits for the hub's answer.
	probeTimeout = 5 * time.Second
	// probeEvery is how long after the first probe of a hub that is down the
	// second comes. It doubles up to probeBackoff times that, no longer: it
	// is also how late AgentBox may notice that the network is back.
	probeEvery   = time.Second
	probeBackoff = 5
	// probeGrace is how long a request waits for a probe under way, rather
	// than fail on what the one before it found.
	probeGrace = 500 * time.Millisecond
)

// UnreachableError is a request not made, or that got no answer, because the
// hub can't be reached. It is agentrt.ErrUnreachable: it says nothing of the
// placement asked about, which is most likely still running.
type UnreachableError struct{ Err error }

func (e *UnreachableError) Error() string { return "its hub can't be reached: " + e.Err.Error() }
func (e *UnreachableError) Unwrap() error { return e.Err }

// Is makes it agentrt.ErrUnreachable.
func (e *UnreachableError) Is(target error) bool { return target == agentrt.ErrUnreachable }

// Timeout and Temporary make it a net.Error, worth trying again (transient).
func (e *UnreachableError) Timeout() bool   { return true }
func (e *UnreachableError) Temporary() bool { return true }

// errNoAnswer is a hub that hasn't answered in time, before a probe says why.
var errNoAnswer = errors.New("it hasn't answered in time")

// hubGate is whether one hub can be reached.
type hubGate struct {
	mu      sync.Mutex
	err     error         // why it can't be; nil while it can
	slow    bool          // something gave up waiting on it, and a probe hasn't said yet
	wait    time.Duration // before the probe after the next
	retryAt time.Time     // when the next probe may start
	probing chan struct{} // closed as the probe under way ends
	back    time.Time     // when it last came back
}

var (
	gatesMu sync.Mutex
	gates   = map[string]*hubGate{}
)

func gateOf(hub string) *hubGate {
	gatesMu.Lock()
	defer gatesMu.Unlock()
	g := gates[hub]
	if g == nil {
		g = &hubGate{}
		gates[hub] = g
	}
	return g
}

func (c *Client) gate() *hubGate { return gateOf(c.Pool.Hub) }

// hubDown is why c's hub can't be reached, as far as is known now, or nil: it
// never waits. While the hub is down it is what keeps the probes going.
func (c *Client) hubDown() error {
	g := c.gate()
	g.mu.Lock()
	defer g.mu.Unlock()
	err := g.down()
	if err != nil {
		g.probe(c)
	}
	return err
}

// hubReady is hubDown for a request about to be made, which gives a probe
// under way probeGrace: a hub that is back, or was only slow once, answers it
// sooner.
func (c *Client) hubReady(ctx context.Context) error {
	g := c.gate()
	g.mu.Lock()
	if g.err == nil && !g.slow {
		g.mu.Unlock()
		return nil
	}
	probing := g.probe(c)
	g.mu.Unlock()
	if probing != nil {
		select {
		case <-probing:
		case <-ctx.Done():
		case <-time.After(probeGrace):
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.down()
}

// down is why the hub can't be reached, or nil. g.mu is held.
func (g *hubGate) down() error {
	switch {
	case g.err != nil:
		return &UnreachableError{g.err}
	case g.slow:
		return &UnreachableError{errNoAnswer}
	}
	return nil
}

// hubSlow records that something gave up waiting for c's hub. A probe says
// whether the hub is down or that one answer was slow.
func (c *Client) hubSlow() {
	g := c.gate()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err == nil {
		g.slow = true
	}
	g.probe(c)
}

// hubBack is when c's hub came back from being unreachable; zero when it
// never was.
func (c *Client) hubBack() time.Time {
	g := c.gate()
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.back
}

// answered records an answer from the hub. g.mu is held.
func (g *hubGate) answered() {
	if g.err != nil {
		g.back = time.Now()
	}
	g.err, g.slow, g.wait, g.retryAt = nil, false, 0, time.Time{}
}

// probe starts a probe of the hub when none runs and one is due, and answers
// the one under way, if any. g.mu is held.
func (g *hubGate) probe(c *Client) <-chan struct{} {
	if g.probing != nil {
		return g.probing
	}
	if time.Now().Before(g.retryAt) {
		return nil
	}
	every := c.ProbeEvery
	if every <= 0 {
		every = probeEvery
	}
	done := make(chan struct{})
	g.probing = done
	go func() {
		err := c.ping()
		g.mu.Lock()
		defer g.mu.Unlock()
		if err == nil {
			g.answered()
		} else {
			g.err, g.slow = err, false
			g.wait = min(max(2*g.wait, every), probeBackoff*every)
			g.retryAt = time.Now().Add(g.wait)
		}
		g.probing = nil
		close(done)
	}()
	return done
}

// ping asks the hub for anything at all, on a connection of its own: one kept
// from before the network went may hang for minutes after it is back.
func (c *Client) ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Pool.Hub+hubapi.PathHealth, nil)
	if err != nil {
		return err
	}
	cl := pingHTTP
	if c.HTTP != nil {
		cl = c.HTTP
	}
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return resp.Body.Close()
}

// pingHTTP is hubHTTP without the connections it keeps.
var pingHTTP = &http.Client{
	Transport: func() *http.Transport {
		t := hubTransport()
		t.DisableKeepAlives = true
		return t
	}(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// gated is a Client's transport to its hub, through the hub's gate.
type gated struct {
	c     *Client
	inner http.RoundTripper
}

func (t gated) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if err := t.c.hubReady(ctx); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	resp, err := t.inner.RoundTrip(req)
	g := t.c.gate()
	switch {
	case err == nil:
		g.mu.Lock()
		g.answered()
		g.mu.Unlock()
		return resp, nil
	case errors.Is(ctx.Err(), context.Canceled):
		return nil, err // the caller's doing
	case ctx.Err() != nil:
		// Its caller's patience, which may be short: a probe says.
		t.c.hubSlow()
		return nil, err
	}
	// A connection kept from before the network went is no use after.
	if idle, ok := t.inner.(interface{ CloseIdleConnections() }); ok {
		idle.CloseIdleConnections()
	}
	g.mu.Lock()
	if g.err == nil {
		// Probed at once: one connection cut, as when a hub's replica goes,
		// isn't a hub that is down.
		g.err, g.slow = err, false
		g.probe(t.c)
	}
	g.mu.Unlock()
	return nil, &UnreachableError{err}
}

// unreachable is err as agentrt.ErrUnreachable when it is one that says
// nothing of the machine asked about: the hub not answering, or answering
// that it can't right now.
func unreachable(err error) error {
	if err == nil || errors.Is(err, agentrt.ErrUnreachable) || !transient(err) {
		return err
	}
	return fmt.Errorf("%w: %w", agentrt.ErrUnreachable, err)
}
