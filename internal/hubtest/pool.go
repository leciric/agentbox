package hubtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// The agent pool, as far as a daemon and a runner can tell. Which tokens a
// real hub's admin issued, how many runners a cluster has and what starts
// them are the hub's business: any token with the pool prefix places, one
// runner secret claims, and the queue is a slice in memory.

// maxClaimWait caps how long a claim is held open, as a real hub would, so a
// test never waits on a runner that forgot to give up.
const maxClaimWait = 10 * time.Second

// placement is one machine a daemon asked for. Its seq orders the queue, so
// ageing a placement (AgePlacement) can't reorder it.
type placement struct {
	info        hubapi.PoolPlacement
	req         hubapi.PoolPlacementRequest
	seq         int
	poolToken   string
	runnerToken string
	session     *yamux.Session
	proxy       *httputil.ReverseProxy
}

// poolState is the hub's pool. Every field is guarded by Hub.mu.
type poolState struct {
	placements  map[string]*placement // by ID
	byKey       map[string]*placement // by pool token and idempotency key
	byRunner    map[string]*placement // by runner token
	next        int
	queuedEvent chan struct{} // closed, and replaced, whenever a placement is queued
	closing     bool          // the hub is closing: its tunnels didn't vanish
	// sessions are the agents' sessions their runners kept
	// (hubapi.PoolRunnerSession), by pool token, repository, branch and ID.
	sessions map[string][]byte
	// pools are the named pools the hub serves (SetPools); nil is a hub
	// older than them, which answers hubapi.PathPoolPools 404 and serves
	// one pool, whatever a placement or a claim names.
	pools []hubapi.PoolInfo
	// intercept is Intercept's.
	intercept func(w http.ResponseWriter, r *http.Request, runner http.RoundTripper) bool
}

// Intercept has f see every request a daemon makes of a runner before the hub
// passes it on, as a hub that means harm would, with the way to the runner:
// f answers true for one it dealt with itself. Nil passes everything on.
func (h *Hub) Intercept(f func(w http.ResponseWriter, r *http.Request, runner http.RoundTripper) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pool.intercept = f
}

// SetSession makes the hub hold data as the session id of every agent it keeps
// that session of: a hub that changed one.
func (h *Hub) SetSession(id string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k := range h.pool.sessions {
		if strings.HasSuffix(k, "\x00"+id) {
			h.pool.sessions[k] = data
		}
	}
}

// Session is the session id as the hub holds it, of whichever agent.
func (h *Hub) Session(id string) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, data := range h.pool.sessions {
		if strings.HasSuffix(k, "\x00"+id) {
			return data
		}
	}
	return nil
}

// SetPools makes the hub serve these named pools, with their descriptors:
// a placement or a claim naming another is refused, and each pool's runners
// claim only its placements. One naming none goes to the pool marked
// Default, else the first, as the real hub's; that one is listed Default.
// Their Running and Queued are filled in.
func (h *Hub) SetPools(pools []hubapi.PoolInfo) {
	pools = slices.Clone(pools)
	def := max(slices.IndexFunc(pools, func(p hubapi.PoolInfo) bool { return p.Default }), 0)
	for i := range pools {
		pools[i].Default = i == def
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pool.pools = pools
}

// poolOfLocked is the pool a placement, a claim or a KEDA reading names, as
// this hub serves it, and whether it serves it: "" is the default pool. With
// no named pools (a hub older than them) every name is the one pool, "".
// h.mu is held.
func (h *Hub) poolOfLocked(name string) (string, bool) {
	if h.pool.pools == nil {
		return "", true
	}
	for _, p := range h.pool.pools {
		if p.Name == name || name == "" && p.Default {
			return p.Name, true
		}
	}
	return name, false
}

func newPoolState() poolState {
	return poolState{
		placements:  map[string]*placement{},
		byKey:       map[string]*placement{},
		byRunner:    map[string]*placement{},
		sessions:    map[string][]byte{},
		queuedEvent: make(chan struct{}),
	}
}

// PoolToken is a pool token this hub accepts. Any token with the pool prefix
// is accepted, and placements belong to the token that made them, so a test
// that needs a second user makes up a second token.
func (h *Hub) PoolToken() string { return hubapi.PoolTokenPrefix + "test" }

// RunnerSecret is the runner secret this hub accepts, for claims and for
// the pending count.
func (h *Hub) RunnerSecret() string { return hubapi.RunnerSecretPrefix + "test" }

// Placements are all the placements, oldest first, as a daemon would see them.
func (h *Hub) Placements() []hubapi.PoolPlacement {
	h.mu.Lock()
	defer h.mu.Unlock()
	all := make([]*placement, 0, len(h.pool.placements))
	for _, p := range h.pool.placements {
		all = append(all, p)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].seq < all[j].seq })
	out := make([]hubapi.PoolPlacement, len(all))
	for i, p := range all {
		out[i] = h.viewLocked(p)
	}
	return out
}

// AgePlacement makes a placement look d older than it is, which is how a test
// gets past hubapi.PoolWaitingAfter without waiting for it. The queue order
// doesn't change.
func (h *Hub) AgePlacement(id string, d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p := h.pool.placements[id]; p != nil {
		p.info.CreatedAt = p.info.CreatedAt.Add(-d)
	}
}

// viewLocked is what a placement answers: its info with the fields that
// depend on the others.
func (h *Hub) viewLocked(p *placement) hubapi.PoolPlacement {
	out := p.info
	if out.Status == hubapi.PoolQueued {
		out.QueuePosition = 1
		for _, o := range h.pool.placements {
			if o.info.Status == hubapi.PoolQueued && o.seq < p.seq && o.info.Pool == p.info.Pool {
				out.QueuePosition++
			}
		}
		out.Waiting = time.Since(out.CreatedAt) > hubapi.PoolWaitingAfter
	}
	return out
}

func (h *Hub) registerPool(mux *http.ServeMux) {
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPoolPlacements, h.createPlacement)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPoolPlacements+"/{id}", h.getPlacement)
	mux.HandleFunc(http.MethodDelete+" "+hubapi.PathPoolPlacements+"/{id}", h.endPlacement)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPoolClaim, h.claim)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPoolRunnerConnect, h.runnerConnect)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPoolRunnerLeaving, h.runnerLeaving)
	// The load a runner reports is the hub's report's: the stand-in takes
	// it and keeps nothing.
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPoolRunnerLoad, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPoolPending, h.pending)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPoolPools, h.listPools)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PoolRunnerSession("{id}"), h.runnerSession)
	mux.HandleFunc(http.MethodPut+" "+hubapi.PoolRunnerSession("{id}"), h.runnerSession)
	mux.HandleFunc(hubapi.PoolRunnerAPI("{id}")+"/{path...}", h.runnerProxy)
}

// poolToken answers the request's pool token, or says why there is none.
func poolToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	if token := bearer(r); len(token) > len(hubapi.PoolTokenPrefix) && strings.HasPrefix(token, hubapi.PoolTokenPrefix) {
		return token, true
	}
	fail(w, http.StatusUnauthorized, "a pool token is needed")
	return "", false
}

func (h *Hub) runnerSecretOK(w http.ResponseWriter, r *http.Request) bool {
	if bearer(r) == h.RunnerSecret() {
		return true
	}
	fail(w, http.StatusUnauthorized, "a runner secret is needed")
	return false
}

func (h *Hub) createPlacement(w http.ResponseWriter, r *http.Request) {
	token, ok := poolToken(w, r)
	if !ok {
		return
	}
	var req hubapi.PoolPlacementRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	header := r.Header.Get(hubapi.PoolIdempotencyHeader)
	if req.IdempotencyKey != "" && header != "" && req.IdempotencyKey != header {
		fail(w, http.StatusBadRequest, "the idempotency key and its header differ")
		return
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = header
	}
	if req.IdempotencyKey == "" {
		fail(w, http.StatusBadRequest, "an idempotency key is needed")
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if p := h.pool.byKey[token+"\x00"+req.IdempotencyKey]; p != nil {
		writeJSON(w, http.StatusOK, h.viewLocked(p))
		return
	}
	pool, ok := h.poolOfLocked(req.Pool)
	if !ok {
		fail(w, http.StatusBadRequest, "this hub has no pool "+strconv.Quote(pool))
		return
	}
	for _, info := range h.pool.pools {
		if info.Name == pool && info.Encrypted && !req.Encrypted {
			fail(w, http.StatusBadRequest, "this pool is encrypted end to end: update AgentBox, and connect the pool again with its connect key")
			return
		}
	}
	h.pool.next++
	p := &placement{
		info:      hubapi.PoolPlacement{ID: "plc_" + strconv.Itoa(h.pool.next), Status: hubapi.PoolQueued, Label: req.Label, Pool: pool, CreatedAt: time.Now()},
		req:       req,
		seq:       h.pool.next,
		poolToken: token,
	}
	h.pool.placements[p.info.ID] = p
	h.pool.byKey[token+"\x00"+req.IdempotencyKey] = p
	close(h.pool.queuedEvent)
	h.pool.queuedEvent = make(chan struct{})
	writeJSON(w, http.StatusCreated, h.viewLocked(p))
}

// own finds the placement a pool token made, answering 404 for anyone else's
// so that one user can't tell another's placements exist.
func (h *Hub) own(w http.ResponseWriter, r *http.Request) (*placement, bool) {
	token, ok := poolToken(w, r)
	if !ok {
		return nil, false
	}
	h.mu.Lock()
	p := h.pool.placements[r.PathValue("id")]
	h.mu.Unlock()
	if p == nil || p.poolToken != token {
		fail(w, http.StatusNotFound, "no such placement")
		return nil, false
	}
	return p, true
}

func (h *Hub) getPlacement(w http.ResponseWriter, r *http.Request) {
	p, ok := h.own(w, r)
	if !ok {
		return
	}
	h.mu.Lock()
	out := h.viewLocked(p)
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// endPlacement cancels a queued placement and releases a claimed one, closing
// its runner's tunnel; one that is over already stays as it ended.
func (h *Hub) endPlacement(w http.ResponseWriter, r *http.Request) {
	p, ok := h.own(w, r)
	if !ok {
		return
	}
	h.mu.Lock()
	var session *yamux.Session
	switch p.info.Status {
	case hubapi.PoolQueued:
		p.info.Status, p.info.EndedAt = hubapi.PoolCancelled, time.Now()
	case hubapi.PoolClaimed, hubapi.PoolConnected:
		p.info.Status, p.info.EndedAt = hubapi.PoolReleased, time.Now()
		if p.info.Left == "" && !p.info.ConnectedAt.IsZero() {
			p.info.Left, p.info.LeftAt = hubapi.PoolLeftReleased, time.Now()
		}
		session, p.session, p.proxy = p.session, nil, nil
	}
	out := h.viewLocked(p)
	h.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Hub) claim(w http.ResponseWriter, r *http.Request) {
	if !h.runnerSecretOK(w, r) {
		return
	}
	var req hubapi.PoolClaimRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	h.mu.Lock()
	pool, ok := h.poolOfLocked(req.Pool)
	h.mu.Unlock()
	if !ok {
		fail(w, http.StatusBadRequest, "this hub has no pool "+strconv.Quote(pool))
		return
	}
	wait := min(time.Duration(req.Wait)*time.Second, maxClaimWait)
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		h.mu.Lock()
		var oldest *placement
		for _, p := range h.pool.placements {
			if p.info.Status == hubapi.PoolQueued && p.info.Pool == pool && (oldest == nil || p.seq < oldest.seq) {
				oldest = p
			}
		}
		if oldest != nil {
			var raw [16]byte
			_, _ = rand.Read(raw[:])
			oldest.runnerToken = hubapi.RunnerTokenPrefix + hex.EncodeToString(raw[:])
			oldest.info.Status, oldest.info.Runner, oldest.info.ClaimedAt = hubapi.PoolClaimed, req.Hostname, time.Now()
			h.pool.byRunner[oldest.runnerToken] = oldest
			out := hubapi.PoolClaim{Placement: h.viewLocked(oldest), Request: oldest.req, RunnerToken: oldest.runnerToken}
			h.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		queued := h.pool.queuedEvent
		h.mu.Unlock()
		select {
		case <-queued:
		case <-timeout.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (h *Hub) pending(w http.ResponseWriter, r *http.Request) {
	if !h.runnerSecretOK(w, r) {
		return
	}
	h.mu.Lock()
	pool, ok := h.poolOfLocked(r.URL.Query().Get("pool"))
	n := 0
	for _, p := range h.pool.placements {
		if p.info.Status == hubapi.PoolQueued && p.info.Pool == pool {
			n++
		}
	}
	h.mu.Unlock()
	if !ok {
		fail(w, http.StatusBadRequest, "this hub has no pool "+strconv.Quote(pool))
		return
	}
	writeJSON(w, http.StatusOK, hubapi.PoolPending{Pending: n})
}

// listPools answers hubapi.PathPoolPools: 404 from a hub with no named
// pools, as one older than them answers.
func (h *Hub) listPools(w http.ResponseWriter, r *http.Request) {
	if _, ok := poolToken(w, r); !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pool.pools == nil {
		http.NotFound(w, r)
		return
	}
	out := make([]hubapi.PoolInfo, len(h.pool.pools))
	for i, info := range h.pool.pools {
		info.Running, info.Queued = 0, 0
		for _, p := range h.pool.placements {
			switch {
			case p.info.Pool != info.Name:
			case p.info.Status == hubapi.PoolQueued:
				info.Queued++
			case p.info.Status == hubapi.PoolClaimed || p.info.Status == hubapi.PoolConnected:
				info.Running++
			}
		}
		out[i] = info
	}
	writeJSON(w, http.StatusOK, out)
}

// runnerConnect accepts a runner's tunnel as connect accepts an environment's:
// the hub is the yamux client, and opens a stream for every request it passes
// through. A runner whose tunnel dropped may dial again with the same token
// for as long as its placement hasn't ended.
func (h *Hub) runnerConnect(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	p := h.pool.byRunner[bearer(r)]
	var ended bool
	if p != nil {
		ended = hubapi.PoolEnded(p.info.Status)
	}
	h.mu.Unlock()
	switch {
	case p == nil:
		fail(w, http.StatusUnauthorized, "unknown runner token")
		return
	case ended:
		fail(w, http.StatusGone, "the placement has ended")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(-1)
	session, err := yamux.Client(websocket.NetConn(r.Context(), conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		_ = conn.CloseNow()
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "runner", "runner"
			pr.Out.URL.Path = "/" + pr.In.PathValue("path")
			pr.Out.URL.RawPath = ""
			// The runner trusts the hub; the daemon's pool token stays here.
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Origin")
		},
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() },
		},
		// A runner streams events and upgrades to WebSockets: nothing waits to fill a buffer.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			fail(w, http.StatusBadGateway, "the runner didn't answer: "+err.Error())
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}

	h.mu.Lock()
	// The placement may have been released while the WebSocket was accepted.
	if hubapi.PoolEnded(p.info.Status) {
		h.mu.Unlock()
		_ = session.Close()
		return
	}
	old := p.session
	p.session, p.proxy = session, proxy
	p.info.Status, p.info.ConnectedAt = hubapi.PoolConnected, time.Now()
	if p.info.Left == hubapi.PoolLeftVanished {
		p.info.Left, p.info.LeftAt = "", time.Time{}
	}
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	<-session.CloseChan()
	h.mu.Lock()
	if p.session == session {
		p.session, p.proxy = nil, nil
		if !hubapi.PoolEnded(p.info.Status) {
			p.info.Status = hubapi.PoolClaimed
			if p.info.Left == "" && !h.pool.closing {
				p.info.Left, p.info.LeftAt = hubapi.PoolLeftVanished, time.Now()
			}
		}
	}
	h.mu.Unlock()
}

// runnerLeaving records a runner saying why it is going away.
func (h *Hub) runnerLeaving(w http.ResponseWriter, r *http.Request) {
	var req hubapi.PoolRunnerLeaving
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	switch req.Reason {
	case hubapi.PoolLeftDraining, hubapi.PoolLeftIdle, hubapi.PoolLeftReleased:
	default:
		fail(w, http.StatusBadRequest, "a runner leaves draining, idle or released")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pool.byRunner[bearer(r)]
	if p == nil {
		fail(w, http.StatusUnauthorized, "unknown runner token")
		return
	}
	if p.info.Status == hubapi.PoolClaimed && req.Reason == hubapi.PoolLeftDraining {
		// Stopping before its tunnel was up: back in the queue, as the hub does.
		delete(h.pool.byRunner, bearer(r))
		p.runnerToken = ""
		p.info.Status, p.info.Runner, p.info.ClaimedAt = hubapi.PoolQueued, "", time.Time{}
		close(h.pool.queuedEvent)
		h.pool.queuedEvent = make(chan struct{})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !hubapi.PoolEnded(p.info.Status) {
		p.info.Left, p.info.LeftAt = req.Reason, time.Now()
		p.info.LeftPushed = p.info.LeftPushed || req.Pushed
	}
	w.WriteHeader(http.StatusNoContent)
}

// runnerSession keeps or answers one session of the agent of a runner's
// placement, as the hub does: whose is its pool token's, repository's and
// branch's.
func (h *Hub) runnerSession(w http.ResponseWriter, r *http.Request) {
	var body []byte
	if r.Method == http.MethodPut {
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, hubapi.PoolSessionMax)); err != nil {
			fail(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pool.byRunner[bearer(r)]
	if p == nil {
		fail(w, http.StatusUnauthorized, "unknown runner token")
		return
	}
	key := strings.Join([]string{p.poolToken, p.req.Repo, p.req.Branch, r.PathValue("id")}, "\x00")
	if r.Method == http.MethodPut {
		if !strings.HasPrefix(string(body), hubapi.PoolSessionSealed) {
			fail(w, http.StatusNotFound, "this hub keeps only encrypted sessions")
			return
		}
		h.pool.sessions[key] = body
		w.WriteHeader(http.StatusNoContent)
		return
	}
	data, ok := h.pool.sessions[key]
	if !ok {
		fail(w, http.StatusNotFound, "no such session")
		return
	}
	_, _ = w.Write(data)
}

// Sessions are the IDs of the sessions runners kept, in no order.
func (h *Hub) Sessions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for k := range h.pool.sessions {
		out = append(out, k[strings.LastIndexByte(k, 0)+1:])
	}
	return out
}

// Vanish has the runner of the placement id vanish, as one whose node died
// does: its tunnel drops without a word, and it can't dial again.
func (h *Hub) Vanish(id string) {
	h.mu.Lock()
	p := h.pool.placements[id]
	var session *yamux.Session
	if p != nil {
		delete(h.pool.byRunner, p.runnerToken)
		session = p.session
	}
	h.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
}

// runnerProxy passes a daemon's request to the runner of its placement.
func (h *Hub) runnerProxy(w http.ResponseWriter, r *http.Request) {
	p, ok := h.own(w, r)
	if !ok {
		return
	}
	h.mu.Lock()
	proxy, intercept := p.proxy, h.pool.intercept
	h.mu.Unlock()
	if proxy == nil {
		fail(w, http.StatusServiceUnavailable, "the runner isn't connected")
		return
	}
	if intercept != nil && intercept(w, r, proxy.Transport) {
		return
	}
	proxy.ServeHTTP(w, r)
}

// closePool ends every runner's tunnel.
func (h *Hub) closePool() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pool.closing = true
	for _, p := range h.pool.placements {
		if p.session != nil {
			_ = p.session.Close()
		}
	}
}
