package hub

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// Several replicas of the hub on one Postgres database, so that one can be
// replaced (a rolling upgrade, a node drained) while the others serve.
//
// A runner's or environment's tunnel is a WebSocket, so it lives in the one
// process that accepted it. Each replica records in the database which
// tunnels it holds (hub_tunnels), and its own address on an internal port
// (hub_replicas, with a heartbeat). A request for a tunnel another replica
// holds — a daemon reaching its runner, a device its environment, an app its
// MCP server — is passed, whole, to that replica's internal port, which
// serves it as though it had come in itself. The replicas trust one another
// with a secret they share; nothing else is served on the internal port.
//
// Going away (Drain, on SIGTERM), a replica stops being ready, tells every
// tunnel it holds to dial again (hubapi.PathTunnelRedial: the new tunnel
// lands on another replica through the Service, and takes the record over),
// keeps serving what the old tunnels still carry until it ends or the drain
// runs out, and only then closes them. An end that predates the redial gets
// its tunnel closed once nothing is on it, and dials again as after any drop.
//
// What used to be kept in one process for a few minutes (pairings, sign-ins
// with Microsoft, MCP codes) is in the database too (ephemeral.go).

// The kinds of tunnel.
const (
	tunnelRunner      = "runner"      // by placement
	tunnelEnvironment = "environment" // by environment
)

const (
	// heartbeatEvery is how often a replica records that it is alive, and
	// replicaAlive how recently it must have, for its tunnels to count.
	heartbeatEvery = 5 * time.Second
	replicaAlive   = 20 * time.Second
	// replicaForgotten is how long a replica that died without a word is
	// kept, with its tunnels' records, before any other forgets it.
	replicaForgotten = 2 * time.Minute
	// touchTunnelEvery is how often, at most, a tunnel's last use is written.
	touchTunnelEvery = 30 * time.Second
	// singleDrain is how long a hub that is the only one waits for the
	// requests on its tunnels to finish, as it exits.
	singleDrain = 5 * time.Second
	// internalSecretHeader carries the replicas' shared secret, and
	// internalClientHeader the address the request first came from.
	internalSecretHeader = "Agentbox-Hub-Secret"
	internalClientHeader = "Agentbox-Hub-Client"
	// PathInternalClose closes a tunnel this replica holds: POST
	// ?kind=…&id=…, from another replica that ended its placement or deleted
	// its environment.
	PathInternalClose = "/internal/v1/tunnels/close"
)

// Cluster makes a hub one replica of several (cluster.go). A hub without one
// is the only process on its database, as on SQLite.
type Cluster struct {
	// ID is this replica's, unique among them: its pod's name.
	ID string
	// Address is host:port where the other replicas reach its internal
	// listener (InternalHandler): its pod's IP.
	Address string
	// Secret is shared by every replica, and proves a request on the
	// internal port came from one.
	Secret string
	// Client reaches the other replicas; nil: a default one.
	Client *http.Client

	once      sync.Once
	transport http.RoundTripper
}

func (c *Cluster) roundTripper() http.RoundTripper {
	c.once.Do(func() {
		c.transport = http.DefaultTransport
		if c.Client != nil && c.Client.Transport != nil {
			c.transport = c.Client.Transport
		}
	})
	return c.transport
}

// heldTunnel is what a replica's tunnel shares, a runner's or an
// environment's: its session, its record (conn), and the requests on it.
type heldTunnel struct {
	kind, id  string
	session   *yamux.Session
	conn      string // its record in hub_tunnels
	connected time.Time
	inflight  atomic.Int64
	touched   atomic.Int64 // when its use was last written, Unix ms
	// retiring is set once its far end dialled a replacement and the drain
	// waits only for what is already on it: nothing new goes on it.
	retiring atomic.Bool
}

// init makes t a tunnel accepted now, with its identity set before anything
// can see it.
func (t *heldTunnel) init(kind, id string, session *yamux.Session) {
	t.kind, t.id, t.session, t.conn, t.connected = kind, id, session, newID("tun_"), time.Now()
	t.touched.Store(t.connected.UnixMilli())
}

// serveHeld passes a request through the tunnel t, counting it while it
// runs; or, once t is retiring, to the replica holding its replacement.
// Counted before it looks, so that the drain, which marks t retiring and
// then waits for the count to fall to 0, cuts nothing that went on it.
// A resumable stream isn't counted: cut, it dials again, through another
// replica, and carries on (hubapi.DialResumable), so the drain needn't wait
// for it to end, which for a daemon's mux is never.
func (s *Server) serveHeld(t *heldTunnel, p *httputil.ReverseProxy, w http.ResponseWriter, r *http.Request) {
	if !resumable(r) {
		t.inflight.Add(1)
		defer t.inflight.Add(-1)
	}
	if t.retiring.Load() && s.forward(w, r, t.kind, t.id) {
		return
	}
	p.ServeHTTP(w, r)
}

// redial asks the far end for a new tunnel (hubapi.PathTunnelRedial): false
// when it can't be asked, being from before it.
func (t *heldTunnel) redial(ctx context.Context) bool {
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return t.session.Open() },
	}}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://tunnel"+hubapi.PathTunnelRedial, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

// resumable reports whether r is a WebSocket that resumes on another
// connection when its own is cut (hubapi.HeaderResume).
func resumable(r *http.Request) bool { return r.Header.Get(hubapi.HeaderResume) != "" }

// forwardedKey marks a request another replica passed on: it is served here
// or not at all, never passed on again.
type forwardedKey struct{}

func forwarded(r *http.Request) bool {
	v, _ := r.Context().Value(forwardedKey{}).(bool)
	return v
}

// alive is the oldest heartbeat of a replica still taken to be alive.
func alive() time.Time { return time.Now().Add(-replicaAlive) }

// RunCluster records this replica and its heartbeat until ctx ends, and
// forgets the replicas that stopped beating. It returns at once without a
// Cluster.
func (s *Server) RunCluster(ctx context.Context) {
	if s.Cluster == nil {
		return
	}
	started := time.Now()
	beat := func() {
		now := time.Now()
		r := Replica{ID: s.Cluster.ID, Address: s.Cluster.Address, Version: s.Version, StartedAt: started, SeenAt: now, Draining: s.draining.Load()}
		if err := s.Store.SaveReplica(ctx, r); err != nil && ctx.Err() == nil {
			s.logf("recording this replica's heartbeat: %v", err)
		}
		s.restoreTunnels(ctx)
		if n, err := s.Store.PruneReplicas(ctx, now.Add(-replicaForgotten)); err != nil && ctx.Err() == nil {
			s.logf("forgetting replicas that stopped: %v", err)
		} else if n > 0 {
			s.logf("forgot %d hub replicas that stopped without a word, and the tunnels they held", n)
		}
	}
	beat()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(heartbeatEvery):
			beat()
		}
	}
}

// Register records this replica at once, before it serves: a tunnel it
// accepts must be findable by the others.
func (s *Server) Register(ctx context.Context) error {
	if s.Cluster == nil {
		return nil
	}
	now := time.Now()
	return s.Store.SaveReplica(ctx, Replica{ID: s.Cluster.ID, Address: s.Cluster.Address, Version: s.Version, StartedAt: now, SeenAt: now})
}

// Deregister forgets this replica and every tunnel record it still has, as
// it exits.
func (s *Server) Deregister(ctx context.Context) error {
	if s.Cluster == nil {
		return nil
	}
	return s.Store.DeleteReplica(ctx, s.Cluster.ID)
}

// holdTunnel records that this replica holds a tunnel, while current says
// it is still this replica's for its ID: one replaced meanwhile (its far end
// dialled again) must not write over its replacement's record. Should the
// write fail, the heartbeat writes it again (restoreTunnels).
func (s *Server) holdTunnel(ctx context.Context, t *heldTunnel, current func() bool) {
	if s.Cluster == nil {
		return
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	if !current() {
		return
	}
	if err := s.Store.TakeTunnel(ctx, TunnelOwner{Kind: t.kind, ID: t.id, Replica: s.Cluster.ID, Conn: t.conn, ConnectedAt: t.connected, ActiveAt: t.connected}); err != nil {
		s.logf("recording the %s tunnel of %s: %v", t.kind, t.id, err)
	}
}

// heldTunnels is every tunnel this process holds.
func (s *Server) heldTunnels() []*heldTunnel {
	var held []*heldTunnel
	s.poolMu.Lock()
	for _, run := range s.runners {
		held = append(held, &run.heldTunnel)
	}
	s.poolMu.Unlock()
	s.mu.Lock()
	for _, t := range s.tunnels {
		held = append(held, &t.heldTunnel)
	}
	s.mu.Unlock()
	return held
}

// restoreTunnels records again the tunnels this replica holds whose record
// is missing: one whose write failed, or this replica's records forgotten by
// another (PruneReplicas) while its heartbeat couldn't reach the database.
// A record another connection took since is left alone.
func (s *Server) restoreTunnels(ctx context.Context) {
	if s.draining.Load() {
		return
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	for _, t := range s.heldTunnels() {
		if t.retiring.Load() {
			continue
		}
		if err := s.Store.RestoreTunnel(ctx, TunnelOwner{Kind: t.kind, ID: t.id, Replica: s.Cluster.ID, Conn: t.conn, ConnectedAt: t.connected, ActiveAt: time.UnixMilli(t.touched.Load())}); err != nil {
			if ctx.Err() == nil {
				s.logf("recording the %s tunnel of %s again: %v", t.kind, t.id, err)
			}
			return
		}
	}
}

// releaseTunnel forgets t's record, reporting whether it was still t's: false
// when the far end has dialled again since, here or on another replica.
// current says whether t is still this replica's tunnel for its ID.
func (s *Server) releaseTunnel(ctx context.Context, t *heldTunnel, current bool) bool {
	if s.Cluster == nil {
		return current
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	ok, err := s.Store.ReleaseTunnel(ctx, t.kind, t.id, t.conn)
	if err != nil {
		s.logf("forgetting the %s tunnel of %s: %v", t.kind, t.id, err)
		return current
	}
	return ok && current
}

// touchTunnel records now and then that a tunnel was used, for the others'
// "last activity".
func (s *Server) touchTunnel(ctx context.Context, t *heldTunnel) {
	now := time.Now()
	last := t.touched.Load()
	if now.UnixMilli()-last < touchTunnelEvery.Milliseconds() || !t.touched.CompareAndSwap(last, now.UnixMilli()) {
		return
	}
	if s.Cluster != nil {
		if err := s.Store.TouchTunnel(ctx, t.kind, t.id, t.conn, now); err != nil && ctx.Err() == nil {
			s.logf("recording that a tunnel was used: %v", err)
		}
	}
}

// remoteTunnel is the record of a tunnel another live replica holds.
func (s *Server) remoteTunnel(ctx context.Context, kind, id string) (TunnelOwner, bool) {
	if s.Cluster == nil {
		return TunnelOwner{}, false
	}
	o, err := s.Store.TunnelOwner(ctx, kind, id, alive())
	if err != nil || o.Replica == s.Cluster.ID {
		return TunnelOwner{}, false
	}
	return o, true
}

// forward passes r whole to the replica holding the tunnel kind/id, and
// reports whether it did: false when no other live replica holds it, or r
// was passed on already.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, kind, id string) bool {
	if s.Cluster == nil || forwarded(r) {
		return false
	}
	o, ok := s.remoteTunnel(r.Context(), kind, id)
	if !ok {
		return false
	}
	if resumable(r) {
		// Not waited for: the drain cuts it as it ends, and it resumes
		// through another replica.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		s.resumingMu.Lock()
		if s.resuming == nil {
			s.resuming = map[*context.CancelFunc]struct{}{}
		}
		s.resuming[&cancel] = struct{}{}
		s.resumingMu.Unlock()
		defer func() {
			s.resumingMu.Lock()
			delete(s.resuming, &cancel)
			s.resumingMu.Unlock()
		}()
		r = r.WithContext(ctx)
	} else {
		s.forwarding.Add(1)
		defer s.forwarding.Add(-1)
	}
	client := s.clientIP(r)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", o.Address
			// As it came in: the replica there checks its Origin against it.
			pr.Out.Host = pr.In.Host
			for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host"} {
				if v := pr.In.Header.Values(h); len(v) > 0 {
					pr.Out.Header[h] = v
				}
			}
			pr.Out.Header.Set(internalSecretHeader, s.Cluster.Secret)
			pr.Out.Header.Set(internalClientHeader, client)
		},
		Transport:     s.Cluster.roundTripper(),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			_ = writeJSON(w, http.StatusBadGateway, hubapi.Error{Error: fmt.Sprintf("the hub replica holding its connection (%s) didn't answer: %v", o.Replica, err)})
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	proxy.ServeHTTP(w, r)
	return true
}

// closeRemote asks the replica holding the tunnel kind/id to close it.
func (s *Server) closeRemote(ctx context.Context, kind, id string) {
	// Cleanup after what the request did: it outlives the request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	o, ok := s.remoteTunnel(ctx, kind, id)
	if !ok {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+o.Address+PathInternalClose+"?kind="+kind+"&id="+id, nil)
	if err != nil {
		return
	}
	req.Header.Set(internalSecretHeader, s.Cluster.Secret)
	resp, err := (&http.Client{Transport: s.Cluster.roundTripper()}).Do(req)
	if err != nil {
		s.logf("asking replica %s to close the %s tunnel of %s: %v", o.Replica, kind, id, err)
		return
	}
	_ = resp.Body.Close()
}

// InternalHandler serves the internal port: requests the other replicas pass
// on, and their asking it to close a tunnel. Every request carries the
// replicas' secret, or is refused.
func (s *Server) InternalHandler() http.Handler {
	public := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Cluster == nil || s.Cluster.Secret == "" ||
			subtle.ConstantTimeCompare([]byte(r.Header.Get(internalSecretHeader)), []byte(s.Cluster.Secret)) != 1 {
			_ = writeJSON(w, http.StatusForbidden, hubapi.Error{Error: "this port is for the hub's replicas"})
			return
		}
		r.Header.Del(internalSecretHeader)
		if r.URL.Path == PathInternalClose && r.Method == http.MethodPost {
			s.closeLocal(r.URL.Query().Get("kind"), r.URL.Query().Get("id"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if c := r.Header.Get(internalClientHeader); c != "" {
			r.RemoteAddr = net.JoinHostPort(c, "0")
		}
		r.Header.Del(internalClientHeader)
		public.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), forwardedKey{}, true)))
	})
}

// closeLocal closes a tunnel this replica holds, if it holds it.
func (s *Server) closeLocal(kind, id string) {
	var session *yamux.Session
	switch kind {
	case tunnelRunner:
		s.poolMu.Lock()
		if run := s.runners[id]; run != nil {
			session = run.session
			delete(s.runners, id)
		}
		s.poolMu.Unlock()
	case tunnelEnvironment:
		s.mu.Lock()
		if t := s.tunnels[id]; t != nil {
			session = t.session
		}
		s.mu.Unlock()
	}
	if session != nil {
		_ = session.Close()
	}
}

// StopReady makes readyz fail from now on, while the replica serves on as
// before: told to stop, the hub is unready at once, though its own AgentBox
// may still need it (and its runners' tunnels) for a while before Drain.
func (s *Server) StopReady() { s.unready.Store(true) }

// Draining reports whether Drain has begun: the replica is going away.
func (s *Server) Draining() bool { return s.draining.Load() }

// errDraining refuses a new tunnel on a replica going away: its far end
// dials again, and lands on another.
var errDraining = httpError{http.StatusServiceUnavailable, "this hub replica is going away: connect again"}

// Drain readies this process to exit without dropping what it serves. It
// stops being ready (readyz), refuses new tunnels, lets held-open claims go,
// asks every tunnel it holds to dial again (with a Cluster: the new tunnel
// lands on another replica), and closes each once it moved and nothing is
// left on it, or once it is idle when its far end can't be asked, or when ctx
// ends, whichever comes first. Without a Cluster, there is nobody to hand
// tunnels to: each closes once idle, or when ctx ends.
func (s *Server) Drain(ctx context.Context) {
	if !s.draining.CompareAndSwap(false, true) {
		return
	}
	if s.Cluster != nil {
		now := time.Now()
		if err := s.Store.SaveReplica(ctx, Replica{ID: s.Cluster.ID, Address: s.Cluster.Address, Version: s.Version, StartedAt: now, SeenAt: now, Draining: true}); err != nil {
			s.logf("recording that this replica is going away: %v", err)
		}
	}
	if s.DrainDelay > 0 {
		s.logf("going away: unready, waiting %s for the load balancer to notice", s.DrainDelay)
		select {
		case <-ctx.Done():
		case <-time.After(s.DrainDelay):
		}
	}
	// The tunnels it drops didn't vanish: their runners dial again.
	s.poolMu.Lock()
	s.poolClosing = true
	s.poolMu.Unlock()
	s.wakeClaims()
	held := s.heldTunnels()
	if s.Cluster == nil {
		// Nobody to hand them to: the requests on them get a moment to
		// finish, then they close, and their far ends dial the next process.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, singleDrain)
		defer cancel()
	}
	s.logf("going away: handing %d tunnels over", len(held))
	var wg sync.WaitGroup
	var moved, idle, cut atomic.Int64
	for _, t := range held {
		wg.Go(func() {
			switch s.handOver(ctx, t) {
			case handedOver:
				moved.Add(1)
			case closedIdle:
				idle.Add(1)
			default:
				cut.Add(1)
			}
			_ = t.session.Close()
		})
	}
	wg.Wait()
	// And what it passed on to other replicas: a WebSocket among them is
	// a hijacked connection, which http.Server.Shutdown doesn't wait for.
	for s.forwarding.Load() > 0 && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	// The resumable streams it passes on are cut now, rather than when the
	// process exits: their far ends dial again, through another replica.
	s.resumingMu.Lock()
	for cancel := range s.resuming {
		(*cancel)()
	}
	s.resumingMu.Unlock()
	s.logf("went away: %d tunnels moved to another replica, %d closed idle for their far end to dial again, %d cut short", moved.Load(), idle.Load(), cut.Load())
}

type handOverResult int

const (
	handedOver handOverResult = iota
	closedIdle
	cutShort
)

// handOver waits until t can close: it moved to another replica (its record
// is another connection's) with nothing left on it, or, when its far end
// can't be asked to move, nothing is on it.
func (s *Server) handOver(ctx context.Context, t *heldTunnel) handOverResult {
	asked := s.Cluster != nil && t.redial(ctx)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-t.session.CloseChan():
			return closedIdle
		default:
		}
		switch {
		case asked && !t.retiring.Load() && s.movedAway(ctx, t):
			// Nothing new goes on it from here (heldTunnel.serve passes
			// it on); what is on it already finishes.
			t.retiring.Store(true)
		case asked && t.retiring.Load() && t.inflight.Load() == 0:
			return handedOver
		case !asked && t.inflight.Load() == 0:
			return closedIdle
		}
		select {
		case <-ctx.Done():
			return cutShort
		case <-t.session.CloseChan():
			return closedIdle
		case <-tick.C:
		}
	}
}

// movedAway reports whether t's far end dialled again, so its record is
// another connection's (or gone).
func (s *Server) movedAway(ctx context.Context, t *heldTunnel) bool {
	o, err := s.Store.TunnelOwner(ctx, t.kind, t.id, time.Time{})
	if errors.Is(err, ErrNotFound) {
		return true
	}
	return err == nil && o.Conn != t.conn
}

// ready answers the readiness probe: 503 once told to stop (StopReady) or
// draining, or while the database doesn't answer.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) error {
	if s.draining.Load() || s.unready.Load() {
		return writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "going away"})
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if _, err := s.Store.CountUsers(ctx); err != nil {
		return writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "the database doesn't answer"})
	}
	return writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
