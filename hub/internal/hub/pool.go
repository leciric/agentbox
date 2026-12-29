package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// The agent pool (hubapi/pool.go). A daemon queues a placement with a pool
// token; a runner pod claims it with the pool's runner secret and opens a
// tunnel with the one-time runner token the claim answered; the hub passes
// the daemon's requests through to it. KEDA reads PathPoolPending and starts
// the pods: the hub never calls Kubernetes. The queue is in the database;
// a runner's tunnel is in the process that accepted it, as an environment's
// is, and with several replicas the database says which (cluster.go).

const (
	// maxClaimWait is how long a claim is held open at most.
	maxClaimWait = 30 * time.Second
	// claimRecheck is how often a claim held open looks at the database
	// again, for what this process wasn't told of: placements another
	// process queued, or upkeep queued again.
	claimRecheck = 5 * time.Second
	// claimLease is how long a runner has from its claim to its tunnel. One
	// that hasn't connected by then is taken to be gone (its pod died, or
	// never got the answer), and its placement goes back to its place in the
	// queue, where KEDA sees it again and starts another pod; after
	// maxClaimAttempts runners, it fails instead.
	claimLease       = 5 * time.Minute
	maxClaimAttempts = 3
	// endedShown is how long the admin's queue still shows an ended
	// placement. How long the hub keeps it at all is Server.PoolRetention.
	endedShown = 24 * time.Hour
	// MinPoolRetention is the shortest PoolRetention: a retry with a
	// placement's idempotency key answers it while it is kept, and a
	// daemon retries within minutes.
	MinPoolRetention = 24 * time.Hour
	// poolUpkeepEvery is how often, at most, upkeep runs. It runs when
	// the pool is asked about (KEDA reads the pending count every 30
	// seconds by default), so an idle hub does nothing.
	poolUpkeepEvery = 15 * time.Second
	// touchPoolTokenEvery is how often, at most, a token's use is recorded.
	touchPoolTokenEvery = 5 * time.Minute
)

// poolRunner is a runner whose tunnel is up.
type poolRunner struct {
	heldTunnel
	proxy *httputil.ReverseProxy
	// active is when, in Unix milliseconds, its daemon last reached it, or
	// its tunnel came up: the admin's "last activity".
	active atomic.Int64
}

func (s *Server) poolRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h(http.MethodPost+" "+hubapi.PathPoolPlacements, s.createPlacement)
	h(http.MethodGet+" "+hubapi.PathPoolPlacements+"/{id}", s.getPlacement)
	h(http.MethodDelete+" "+hubapi.PathPoolPlacements+"/{id}", s.deletePlacement)
	h(hubapi.PoolRunnerAPI("{id}")+"/{path...}", s.runnerProxy)
	h(http.MethodPost+" "+hubapi.PathPoolClaim, s.claim)
	h(http.MethodGet+" "+hubapi.PathPoolPending, s.pending)
	h(http.MethodGet+" "+hubapi.PathPoolPools, s.listPools)
	h(http.MethodGet+" "+hubapi.PathPoolRunnerConnect, s.runnerConnect)
	h(http.MethodPost+" "+hubapi.PathPoolRunnerLeaving, s.runnerLeaving)
	h(http.MethodPost+" "+hubapi.PathPoolRunnerLoad, s.runnerLoad)
	h(http.MethodGet+" "+hubapi.PoolRunnerSession("{id}"), s.runnerSession)
	h(http.MethodPut+" "+hubapi.PoolRunnerSession("{id}"), s.runnerSession)

	h(http.MethodGet+" "+hubapi.PathPoolTokens, s.listPoolTokens)
	h(http.MethodPost+" "+hubapi.PathPoolTokens, s.createPoolToken)
	h(http.MethodDelete+" "+hubapi.PathPoolTokens+"/{id}", s.deletePoolToken)
	h(http.MethodGet+" "+hubapi.PathPoolQueue, s.poolQueue)
	h(http.MethodDelete+" "+hubapi.PathPoolQueue+"/{id}", s.adminEndPlacement)
	h(http.MethodGet+" "+hubapi.PathPoolStats, s.poolStats)
	h(http.MethodGet+" "+hubapi.PathPoolHistory, s.poolHistory)
	h(http.MethodGet+" "+hubapi.PathPoolReport, s.poolReport)
}

// poolCredential is the pool token (hubapi.PoolTokenUser) or runner secret
// (hubapi.PoolTokenRunner) the request carries.
func (s *Server) poolCredential(r *http.Request, kind string) (PoolToken, error) {
	prefix, what := hubapi.PoolTokenPrefix, "a pool token"
	if kind == hubapi.PoolTokenRunner {
		prefix, what = hubapi.RunnerSecretPrefix, "the pool's runner secret"
	}
	token := bearer(r)
	if !strings.HasPrefix(token, prefix) {
		return PoolToken{}, httpError{http.StatusUnauthorized, "send " + what}
	}
	t, err := s.Store.PoolTokenByHash(r.Context(), hashToken(token))
	if errors.Is(err, ErrNotFound) || (err == nil && t.Kind != kind) {
		return PoolToken{}, httpError{http.StatusUnauthorized, "this hub doesn't know that token: it was revoked, or is another hub's"}
	} else if err != nil {
		return PoolToken{}, err
	}
	if err := s.accountTokenReady(r.Context(), t); err != nil {
		return PoolToken{}, err
	}
	if now := time.Now(); now.Sub(t.LastUsedAt) > touchPoolTokenEvery {
		if err := s.Store.TouchPoolToken(r.Context(), t.ID, now); err != nil {
			s.logRequestErr(r, "recording that a pool token was used: %v", err)
		}
	}
	return t, nil
}

// NewPoolToken makes a pool token (hubapi.PoolTokenUser) or a runner secret
// (hubapi.PoolTokenRunner), answering it and its secret, which nothing shows
// again. createdBy is the user who made it, or "" from the command line.
func NewPoolToken(ctx context.Context, store Store, kind, label, createdBy string) (PoolToken, string, error) {
	label = strings.TrimSpace(label)
	var secret string
	switch kind {
	case hubapi.PoolTokenUser:
		secret = newToken(hubapi.PoolTokenPrefix)
	case hubapi.PoolTokenRunner:
		secret = newToken(hubapi.RunnerSecretPrefix)
	default:
		return PoolToken{}, "", fmt.Errorf("%q isn't a kind of pool token: use %s or %s", kind, hubapi.PoolTokenUser, hubapi.PoolTokenRunner)
	}
	switch {
	case label == "" && kind == hubapi.PoolTokenUser:
		return PoolToken{}, "", errors.New("say who the pool token is for: its label, like ana-laptop")
	case label == "":
		label = "runners"
	case len(label) > 100:
		return PoolToken{}, "", errors.New("the label is longer than 100 characters")
	}
	t := PoolToken{ID: newID("ptk_"), Kind: kind, Label: label, TokenHash: hashToken(secret), CreatedBy: createdBy, CreatedAt: time.Now()}
	if err := store.CreatePoolToken(ctx, t); err != nil {
		return PoolToken{}, "", err
	}
	return t, secret, nil
}

// RevokePoolToken deletes a pool token or runner secret. Every placement a
// pool token made ends with it, as though its daemon had ended them: they're
// nobody's any more. It answers the placements it ended.
func RevokePoolToken(ctx context.Context, store Store, id string) (PoolToken, []string, error) {
	tokens, err := store.PoolTokens(ctx)
	if err != nil {
		return PoolToken{}, nil, err
	}
	var t PoolToken
	for _, x := range tokens {
		if x.ID == id {
			t = x
		}
	}
	if t.ID == "" {
		return PoolToken{}, nil, ErrNotFound
	}
	if err := store.DeletePoolToken(ctx, id); err != nil {
		return PoolToken{}, nil, err
	}
	ended, err := store.EndTokenPlacements(ctx, id, time.Now())
	return t, ended, err
}

// maxLen caps a field a client sends.
func maxLen(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func checkPlacement(req hubapi.PoolPlacementRequest) error {
	switch {
	case req.IdempotencyKey == "":
		return errors.New("an idempotency key is needed")
	case len(req.IdempotencyKey) > 200:
		return errors.New("the idempotency key is longer than 200 characters")
	case req.Repo == "" || req.Branch == "":
		return errors.New("a placement needs the repository and the branch")
	case len(req.Repo) > 2000, len(req.Branch) > 255, len(req.Ref) > 255, len(req.Commit) > 64, len(req.Label) > 200:
		return errors.New("a field of the placement is too long")
	}
	return nil
}

func (s *Server) createPlacement(w http.ResponseWriter, r *http.Request) error {
	tok, err := s.poolCredential(r, hubapi.PoolTokenUser)
	if err != nil {
		return err
	}
	var req hubapi.PoolPlacementRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	header := r.Header.Get(hubapi.PoolIdempotencyHeader)
	if req.IdempotencyKey != "" && header != "" && req.IdempotencyKey != header {
		return errors.New("the idempotency key and its header differ")
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = header
	}
	if err := checkPlacement(req); err != nil {
		return err
	}
	hp, err := s.hubPool(req.Pool)
	if err != nil {
		return err
	}
	if s.PoolRefuses != nil {
		if why := s.PoolRefuses(hp.Name); why != "" {
			return httpError{http.StatusConflict, "no agent can start here: " + why}
		}
	}
	if hp.Encrypted && !req.Encrypted {
		// Its runner would refuse the daemon, once a machine had started
		// for it: said now, in words an older daemon shows as they are.
		return httpError{http.StatusBadRequest, "this pool is encrypted end to end: update AgentBox, and connect the pool again with its connect key (abx_ck_…), from whoever runs the pool"}
	}
	p, created, err := s.Store.CreatePlacement(r.Context(), Placement{
		ID: newID("plc_"), Pool: hp.Name, TokenID: tok.ID, IdempotencyKey: req.IdempotencyKey, Label: req.Label,
		Repo: req.Repo, Branch: req.Branch, Ref: req.Ref, Commit: req.Commit, CreatedAt: time.Now(),
	})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.logf("%s queued %s for %s in pool %s", tok.Label, p.ID, cmpOr(p.Label, p.Branch), p.Pool)
		s.wakeClaims()
	}
	view, err := s.placementView(r.Context(), p)
	if err != nil {
		return err
	}
	return writeJSON(w, status, view)
}

// placementView is what a placement answers: as stored, with what depends
// on the rest of the queue and on this process's tunnels.
func (s *Server) placementView(ctx context.Context, p Placement) (hubapi.PoolPlacement, error) {
	out := hubapi.PoolPlacement{
		ID: p.ID, Status: p.Status, Label: p.Label, Pool: p.Pool, Runner: p.Runner, Error: p.Error,
		CreatedAt: p.CreatedAt, ClaimedAt: p.ClaimedAt, ConnectedAt: p.ConnectedAt, EndedAt: p.EndedAt,
		Left: p.Left, LeftPushed: p.LeftPushed, LeftAt: p.LeftAt,
	}
	switch p.Status {
	case hubapi.PoolQueued:
		n, err := s.Store.QueuePosition(ctx, p.Pool, p.Seq)
		if err != nil {
			return out, err
		}
		out.QueuePosition = n
		out.Waiting = time.Since(p.CreatedAt) > hubapi.PoolWaitingAfter
	case hubapi.PoolClaimed:
		if s.runnerConnected(ctx, p.ID) {
			if p.ConnectedAt.IsZero() {
				// Read just before its tunnel came up: read it again, as
				// the tunnel recorded it.
				if again, err := s.Store.Placement(ctx, p.ID); err == nil {
					out.ConnectedAt, out.Left, out.LeftAt = again.ConnectedAt, again.Left, again.LeftAt
				}
			}
			out.Status = hubapi.PoolConnected
			if out.Left == hubapi.PoolLeftVanished {
				// It dialled again, as the database is about to say.
				out.Left, out.LeftAt = "", time.Time{}
			}
		}
	}
	return out, nil
}

// ownPlacement is the placement in the path, if the request's pool token
// made it. Another token's is no such placement, so that one user can't tell
// that another's exist.
func (s *Server) ownPlacement(r *http.Request) (PoolToken, Placement, error) {
	tok, err := s.poolCredential(r, hubapi.PoolTokenUser)
	if err != nil {
		return PoolToken{}, Placement{}, err
	}
	p, err := s.Store.Placement(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) || (err == nil && p.TokenID != tok.ID) {
		return PoolToken{}, Placement{}, httpError{http.StatusNotFound, "no such placement"}
	}
	return tok, p, err
}

func (s *Server) getPlacement(w http.ResponseWriter, r *http.Request) error {
	_, p, err := s.ownPlacement(r)
	if err != nil {
		return err
	}
	view, err := s.placementView(r.Context(), p)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, view)
}

func (s *Server) deletePlacement(w http.ResponseWriter, r *http.Request) error {
	tok, p, err := s.ownPlacement(r)
	if err != nil {
		return err
	}
	return s.answerEnd(w, r, p, tok.Label)
}

// answerEnd ends a placement and answers it as it ended.
func (s *Server) answerEnd(w http.ResponseWriter, r *http.Request, p Placement, who string) error {
	ended, err := s.endPlacement(r.Context(), p.ID)
	if err != nil {
		return err
	}
	if ended.Status != p.Status {
		s.logf("%s ended %s: %s", who, p.ID, ended.Status)
	}
	view, err := s.placementView(r.Context(), ended)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, view)
}

// endPlacement cancels a queued placement or releases a claimed one, and
// closes its runner's tunnel, which tells the runner to push its work and
// exit when it dials again. Recording the end and dropping the tunnel happen
// under poolMu, as a runner's connecting does, so that a runner connecting
// just then can't keep a tunnel to an ended placement.
func (s *Server) endPlacement(ctx context.Context, id string) (Placement, error) {
	s.poolMu.Lock()
	p, err := s.Store.EndPlacement(ctx, id, time.Now())
	var run *poolRunner
	if err == nil && hubapi.PoolEnded(p.Status) {
		run = s.runners[id]
		delete(s.runners, id)
	}
	s.poolMu.Unlock()
	if run != nil {
		_ = run.session.Close()
	}
	// And the one another replica holds: during a handover, both.
	if err == nil && hubapi.PoolEnded(p.Status) {
		s.closeRemote(ctx, tunnelRunner, id)
	}
	return p, err
}

// closeRunners drops the tunnels of placements that ended without this
// process ending them: from the hub's command line, say.
func (s *Server) closeRunners(ctx context.Context, ids []string) {
	for _, id := range ids {
		s.poolMu.Lock()
		run := s.runners[id]
		if run != nil {
			if p, err := s.Store.Placement(ctx, id); err == nil && !hubapi.PoolEnded(p.Status) {
				run = nil
			} else {
				delete(s.runners, id)
			}
		}
		s.poolMu.Unlock()
		if run != nil {
			_ = run.session.Close()
		}
	}
}

func (s *Server) poolRunner(id string) *poolRunner {
	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	return s.runners[id]
}

// runnerConnected reports whether the runner of placement id has its tunnel
// up, here or on another replica.
func (s *Server) runnerConnected(ctx context.Context, id string) bool {
	if s.poolRunner(id) != nil {
		return true
	}
	_, ok := s.remoteTunnel(ctx, tunnelRunner, id)
	return ok
}

// queuedSignal is closed when a placement is next queued.
func (s *Server) queuedSignal() <-chan struct{} {
	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	if s.queued == nil {
		s.queued = make(chan struct{})
	}
	return s.queued
}

// wakeClaims tells the claims held open that a placement was queued.
func (s *Server) wakeClaims() {
	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	if s.queued != nil {
		close(s.queued)
		s.queued = nil
	}
}

// poolUpkeep puts back in the queue the placements whose runner never
// connected, drops the tunnels of placements that ended elsewhere, and
// forgets placements that ended long ago. It runs at most every
// poolUpkeepEvery.
func (s *Server) poolUpkeep(ctx context.Context) {
	s.poolMu.Lock()
	if time.Since(s.poolUpkept) < poolUpkeepEvery {
		s.poolMu.Unlock()
		return
	}
	s.poolUpkept = time.Now()
	ids := make([]string, 0, len(s.runners))
	for id := range s.runners {
		ids = append(ids, id)
	}
	s.poolMu.Unlock()

	now := time.Now()
	why := fmt.Sprintf("%d runners claimed it, and none connected within %s of its claim: see the runner pods' logs", maxClaimAttempts, claimLease)
	if n, err := s.Store.RequeueClaims(ctx, now.Add(-claimLease), now, maxClaimAttempts, why); err != nil {
		s.logf("putting unconnected claims back in the queue: %v", err)
	} else if n > 0 {
		s.logf("put %d placements back in the queue: their runners claimed them and never connected", n)
		s.wakeClaims()
	}
	s.closeRunners(ctx, ids)
	s.moveLegacyQueue(ctx)
	if s.PoolRetention > 0 {
		if err := s.Store.PrunePlacements(ctx, now.Add(-max(s.PoolRetention, MinPoolRetention))); err != nil {
			s.logf("forgetting old placements: %v", err)
		}
	}
	// The nodes' load is kept as long as the placements, and no longer than
	// the longest report reaches back when those are kept for ever.
	keepLoad := hubapi.PoolReportMaxDays * 24 * time.Hour
	if s.PoolRetention > 0 {
		keepLoad = min(keepLoad, max(s.PoolRetention, MinPoolRetention))
	}
	if err := s.Store.PruneNodeLoad(ctx, now.Add(-keepLoad)); err != nil {
		s.logf("forgetting old node load: %v", err)
	}
	if err := s.Store.PrunePoolSessions(ctx, now.Add(-keepPoolSessions)); err != nil {
		s.logf("forgetting old sessions: %v", err)
	}
}

func (s *Server) claim(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolCredential(r, hubapi.PoolTokenRunner); err != nil {
		return err
	}
	var req hubapi.PoolClaimRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	hp, err := s.hubPool(req.Pool)
	if err != nil {
		return err
	}
	runner := cmpOr(maxLen(req.Hostname, 253), "runner")
	version, arch, node := maxLen(req.Version, 64), maxLen(req.Arch, 32), maxLen(req.Node, 253)
	ctx := r.Context()
	deadline := time.Now().Add(min(time.Duration(max(req.Wait, 0))*time.Second, maxClaimWait))
	if s.draining.Load() {
		// Going away: the runner asks again, of another replica, in a
		// moment, by when the load balancer sends it there.
		select {
		case <-ctx.Done():
		case <-time.After(min(time.Until(deadline), time.Second)):
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	for {
		s.poolUpkeep(ctx)
		// Taken before looking, so that a placement queued after the look
		// still wakes this claim.
		queued := s.queuedSignal()
		token := newToken(hubapi.RunnerTokenPrefix)
		p, err := s.Store.ClaimPlacement(ctx, RunnerClaim{Pool: hp.Name, Runner: runner, Version: version, Arch: arch, Node: node,
			RunnerTokenHash: hashToken(token), Now: time.Now()})
		if err == nil {
			s.logf("runner %s (AgentBox %s, %s) of pool %s claimed %s", runner, cmpOr(version, "?"), cmpOr(arch, "?"), hp.Name, p.ID)
			view, err := s.placementView(ctx, p)
			if err != nil {
				return err
			}
			// A runner that stopped while its claim was in flight never gets
			// the token, so nothing could hand the placement back: do it here
			// rather than leave it to the lease.
			err = ctx.Err()
			if err == nil {
				err = writeJSON(w, http.StatusOK, hubapi.PoolClaim{Placement: view, Request: p.Request(), RunnerToken: token})
			}
			if err != nil {
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				if ok, rerr := s.Store.ReleaseClaim(rctx, p.ID); rerr != nil {
					s.logf("putting %s back after its claim never reached runner %s: %v", p.ID, runner, rerr)
				} else if ok {
					s.logf("runner %s went before its claim of %s reached it: queued again", runner, p.ID)
				}
				return nil
			}
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 || s.draining.Load() {
			// Going away: the runner asks again, of another replica.
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		timer := time.NewTimer(min(left, claimRecheck))
		select {
		case <-queued:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil
		}
		timer.Stop()
	}
}

func (s *Server) pending(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolCredential(r, hubapi.PoolTokenRunner); err != nil {
		return err
	}
	n, err := s.PoolPending(r.Context(), r.URL.Query().Get("pool"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, hubapi.PoolPending{Pending: n})
}

// PoolPending counts the agents queued in the pool named ("" is the default
// one), which no runner has claimed: what to start runners by.
func (s *Server) PoolPending(ctx context.Context, pool string) (int, error) {
	hp, err := s.hubPool(pool)
	if err != nil {
		return 0, err
	}
	s.poolUpkeep(ctx)
	return s.Store.CountQueued(ctx, hp.Name)
}

// FailQueued ends the agents queued in the pool named ("" is the default one)
// with the reason, which their daemons show: no runner will ever come.
func (s *Server) FailQueued(ctx context.Context, pool, why string) error {
	hp, err := s.hubPool(pool)
	if err != nil {
		return err
	}
	n, err := s.Store.FailQueued(ctx, hp.Name, why, time.Now())
	if n > 0 {
		s.logf("ended %d queued placements of pool %s: %s", n, hp.Name, why)
	}
	return err
}

// runnerConnect accepts a runner's tunnel as connect accepts an
// environment's: the hub is the yamux client, and opens a stream for every
// request it passes through. A runner whose tunnel dropped dials again with
// the same token, for as long as its placement hasn't ended.
func (s *Server) runnerConnect(w http.ResponseWriter, r *http.Request) error {
	token := bearer(r)
	if !strings.HasPrefix(token, hubapi.RunnerTokenPrefix) {
		return httpError{http.StatusUnauthorized, "connect with the runner token your claim answered"}
	}
	p, err := s.Store.PlacementByRunner(r.Context(), hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusUnauthorized, "unknown runner token"}
	} else if err != nil {
		return err
	}
	if hubapi.PoolEnded(p.Status) {
		return httpError{http.StatusGone, "the placement has ended: push the work and exit"}
	}
	if s.draining.Load() {
		return errDraining
	}
	// Runners aren't browsers, and authenticate with their token.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	conn.SetReadLimit(-1)
	session, err := yamux.Client(websocket.NetConn(r.Context(), conn, websocket.MessageBinary), hubapi.TunnelConfig())
	if err != nil {
		_ = conn.CloseNow()
		return nil
	}
	run := &poolRunner{}
	run.init(tunnelRunner, p.ID, session)
	run.active.Store(run.connected.UnixMilli())
	run.proxy = &httputil.ReverseProxy{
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
			DialContext:         func(context.Context, string, string) (net.Conn, error) { return session.Open() },
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
		},
		// Exec streams its output and upgrades to a WebSocket: nothing
		// waits to fill a buffer.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			_ = writeJSON(w, http.StatusBadGateway, hubapi.Error{Error: fmt.Sprintf("the runner %s didn't answer: %v", p.Runner, err)})
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}

	s.poolMu.Lock()
	// Going away since it was let in: Drain has, or is about to, take the
	// list of tunnels to hand over, and this one would miss it. It dials
	// again, to another replica.
	if s.draining.Load() {
		s.poolMu.Unlock()
		_ = session.Close()
		return nil
	}
	// Ended or put back in the queue while the WebSocket was accepted:
	// nothing to serve.
	if err := s.Store.PlacementConnected(r.Context(), p.ID, time.Now()); err != nil {
		s.poolMu.Unlock()
		_ = session.Close()
		return nil
	}
	if s.runners == nil {
		s.runners = map[string]*poolRunner{}
	}
	old := s.runners[p.ID]
	s.runners[p.ID] = run
	s.poolMu.Unlock()
	if old != nil {
		_ = old.session.Close()
	}
	s.holdTunnel(r.Context(), &run.heldTunnel, func() bool {
		s.poolMu.Lock()
		defer s.poolMu.Unlock()
		return s.runners[p.ID] == run
	})
	s.logf("runner %s connected for %s (from %s)", p.Runner, p.ID, s.clientIP(r))

	<-session.CloseChan()
	s.poolMu.Lock()
	current := s.runners[p.ID] == run
	if current {
		delete(s.runners, p.ID)
	}
	closing := s.poolClosing
	s.poolMu.Unlock()
	s.logf("runner %s disconnected from %s", p.Runner, p.ID)
	// Not when it dialled again since, here or on another replica.
	if s.releaseTunnel(r.Context(), &run.heldTunnel, current) && !closing {
		// Gone without a word, unless it said why (runnerLeaving), or its
		// placement ended: the database keeps what it said over this.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		if err := s.Store.PlacementLeft(ctx, p.ID, hubapi.PoolLeftVanished, false, time.Now()); err != nil {
			s.logf("recording that the runner of %s left: %v", p.ID, err)
		}
	}
	return nil
}

// runnerLeaving records a runner saying it is going away on its own
// (hubapi.PathPoolRunnerLeaving): its daemon then replaces it as soon as its
// tunnel is down, instead of waiting to see whether it dials again.
func (s *Server) runnerLeaving(w http.ResponseWriter, r *http.Request) error {
	token := bearer(r)
	if !strings.HasPrefix(token, hubapi.RunnerTokenPrefix) {
		return httpError{http.StatusUnauthorized, "send the runner token your claim answered"}
	}
	p, err := s.Store.PlacementByRunner(r.Context(), hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusUnauthorized, "unknown runner token"}
	} else if err != nil {
		return err
	}
	var req hubapi.PoolRunnerLeaving
	if err := readJSON(r, &req); err != nil {
		return err
	}
	switch req.Reason {
	case hubapi.PoolLeftDraining, hubapi.PoolLeftIdle, hubapi.PoolLeftReleased:
	default:
		return httpError{http.StatusBadRequest, "a runner leaves draining, idle or released"}
	}
	// Stopping before its tunnel was ever up, it has nothing to push and
	// its daemon is waiting on no tunnel: the placement goes back in the
	// queue now, not after the claim lease.
	if req.Reason == hubapi.PoolLeftDraining && p.Status == hubapi.PoolClaimed && p.ConnectedAt.IsZero() {
		if ok, err := s.Store.ReleaseClaim(r.Context(), p.ID); err != nil {
			return err
		} else if ok {
			s.logf("runner %s stopped before connecting for %s: queued again", p.Runner, p.ID)
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
	}
	if err := s.Store.PlacementLeft(r.Context(), p.ID, req.Reason, req.Pushed, time.Now()); err != nil {
		return err
	}
	s.logf("runner %s is leaving %s: %s (pushed: %t)", p.Runner, p.ID, req.Reason, req.Pushed)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// runnerProxy passes a daemon's request to the runner of its placement.
func (s *Server) runnerProxy(w http.ResponseWriter, r *http.Request) error {
	_, p, err := s.ownPlacement(r)
	if err != nil {
		return err
	}
	run := s.poolRunner(p.ID)
	if (run == nil || s.draining.Load()) && s.forward(w, r, tunnelRunner, p.ID) {
		return nil
	}
	if run == nil {
		why := "its runner isn't connected"
		switch {
		case p.Status == hubapi.PoolQueued:
			why = "it is still queued"
		case hubapi.PoolEnded(p.Status):
			why = "it was " + p.Status
		}
		return httpError{http.StatusServiceUnavailable, "the placement has no runner to reach: " + why}
	}
	run.active.Store(time.Now().UnixMilli())
	s.touchTunnel(r.Context(), &run.heldTunnel)
	s.serveHeld(&run.heldTunnel, run.proxy, w, r)
	return nil
}

// closePool drops every runner's tunnel. The placements stay claimed, and
// their runners dial again, to this process or the next.
func (s *Server) closePool() {
	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	s.poolClosing = true
	for id, run := range s.runners {
		_ = run.session.Close()
		delete(s.runners, id)
	}
}

// poolAdmin is the signed-in user, when they are one of the hub's admins
// (admin): only they manage its pool.
func (s *Server) poolAdmin(r *http.Request) (User, error) {
	u, _, err := s.admin(r, "manages its agent pool")
	return u, err
}

func toAPIPoolToken(t PoolToken) hubapi.PoolToken {
	return hubapi.PoolToken{ID: t.ID, Kind: t.Kind, Label: t.Label, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
}

func (s *Server) listPoolTokens(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	tokens, err := s.Store.PoolTokens(r.Context())
	if err != nil {
		return err
	}
	out := make([]hubapi.PoolToken, len(tokens))
	for i, t := range tokens {
		out[i] = toAPIPoolToken(t)
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) createPoolToken(w http.ResponseWriter, r *http.Request) error {
	u, err := s.poolAdmin(r)
	if err != nil {
		return err
	}
	var req hubapi.PoolTokenRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	t, secret, err := NewPoolToken(r.Context(), s.Store, req.Kind, req.Label, u.ID)
	if err != nil {
		return err
	}
	s.logf("%s made the %s token %s (%s)", cmpOr(u.Email, u.Name), t.Kind, t.ID, t.Label)
	return writeJSON(w, http.StatusCreated, hubapi.PoolTokenCreated{PoolToken: toAPIPoolToken(t), Secret: secret})
}

func (s *Server) deletePoolToken(w http.ResponseWriter, r *http.Request) error {
	u, err := s.poolAdmin(r)
	if err != nil {
		return err
	}
	t, ended, err := s.revokePoolToken(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	s.logf("%s revoked the %s token %s (%s), ending %d placements", cmpOr(u.Email, u.Name), t.Kind, t.ID, t.Label, len(ended))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// revokePoolToken is RevokePoolToken on a hub that is serving: the tunnels of
// the placements it ended are dropped, here and on the other replicas.
func (s *Server) revokePoolToken(ctx context.Context, id string) (PoolToken, []string, error) {
	t, ended, err := RevokePoolToken(ctx, s.Store, id)
	s.closeRunners(ctx, ended)
	for _, id := range ended {
		s.closeRemote(ctx, tunnelRunner, id)
	}
	return t, ended, err
}

// QueueEntry is a placement as the hub's admin sees it.
func (s *Server) queueEntry(ctx context.Context, q QueuedPlacement) (hubapi.PoolQueueEntry, error) {
	view, err := s.placementView(ctx, q.Placement)
	return hubapi.PoolQueueEntry{
		PoolPlacement: view, TokenID: q.TokenID, Token: q.TokenLabel, Repo: q.Repo, Branch: q.Branch,
		RunnerVersion: q.RunnerVersion, RunnerArch: q.RunnerArch, LastActiveAt: s.lastActive(ctx, q.ID),
	}, err
}

// lastActive is when the runner of placement id was last reached, or its
// tunnel came up; zero when it isn't connected. Another replica's runner was
// reached at most touchTunnelEvery before it says.
func (s *Server) lastActive(ctx context.Context, id string) time.Time {
	if run := s.poolRunner(id); run != nil {
		return time.UnixMilli(run.active.Load())
	}
	if o, ok := s.remoteTunnel(ctx, tunnelRunner, id); ok {
		return o.ActiveAt
	}
	return time.Time{}
}

func (s *Server) poolStats(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	stats, err := s.poolNow(r.Context())
	if err != nil {
		return err
	}
	s.priceStats(&stats)
	return writeJSON(w, http.StatusOK, stats)
}

// priceStats estimates each pool's cost, and the whole pool's: the fixed
// part once, and every priced pool's nodes. Nothing priced, no cost.
func (s *Server) priceStats(stats *hubapi.PoolStats) {
	var priced []*hubapi.PoolCostEstimate
	for i, hp := range s.pools() {
		if hp.Cost == nil || i >= len(stats.Pools) {
			continue
		}
		ps := &stats.Pools[i]
		// A starting pod holds its node's room as a running one does.
		ps.Cost = hp.Cost.estimate(0, ps.Running+ps.Starting, hp.MaxRunners)
		hp.Cost.UseReportedNodes(ps.Cost, ps.Nodes)
		priced = append(priced, ps.Cost)
	}
	if len(priced) == 0 && s.PoolCost == nil {
		return
	}
	var budget float64
	if s.PoolCost != nil {
		budget = s.PoolCost.BudgetPerMonth
	}
	stats.Cost = sumEstimates(s.PoolCost.FixedPerHour(), budget, priced)
}

func (s *Server) poolHistory(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	q := r.URL.Query()
	f := PoolHistoryFilter{Status: q.Get("status"), Query: maxLen(q.Get("q"), 200)}
	if f.Status != "" && (!hubapi.PoolEnded(f.Status)) {
		return httpError{http.StatusBadRequest, "status is released, cancelled or failed"}
	}
	for name, dst := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return httpError{http.StatusBadRequest, name + " is a number, 0 or more"}
			}
			*dst = n
		}
	}
	f.Limit = min(f.Limit, hubapi.PoolHistoryMaxLimit)
	all, total, err := s.Store.PoolHistory(r.Context(), f)
	if err != nil {
		return err
	}
	out := hubapi.PoolHistory{Placements: make([]hubapi.PoolQueueEntry, len(all)), Total: total, KeptDays: s.keptDays()}
	for i, p := range all {
		if out.Placements[i], err = s.queueEntry(r.Context(), p); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) poolQueue(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	s.poolUpkeep(r.Context())
	all, err := s.Store.PoolQueue(r.Context(), time.Now().Add(-endedShown))
	if err != nil {
		return err
	}
	out := make([]hubapi.PoolQueueEntry, len(all))
	for i, q := range all {
		if out[i], err = s.queueEntry(r.Context(), q); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) adminEndPlacement(w http.ResponseWriter, r *http.Request) error {
	u, err := s.poolAdmin(r)
	if err != nil {
		return err
	}
	p, err := s.Store.Placement(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusNotFound, "no such placement"}
	} else if err != nil {
		return err
	}
	return s.answerEnd(w, r, p, cmpOr(u.Email, u.Name))
}

// keptDays is PoolRetention in whole days (rounded up), 0 for ever.
func (s *Server) keptDays() int {
	if s.PoolRetention <= 0 {
		return 0
	}
	d := max(s.PoolRetention, MinPoolRetention)
	return int((d + 24*time.Hour - 1) / (24 * time.Hour))
}

// poolNow is the pool at a glance, without its cost: the whole of it, and
// each pool's share in Pools.
func (s *Server) poolNow(ctx context.Context) (hubapi.PoolStats, error) {
	s.poolUpkeep(ctx)
	now := time.Now()
	waitingBefore, endedSince := now.Add(-hubapi.PoolWaitingAfter), now.Add(-endedShown)
	c, err := s.Store.PoolCounts(ctx, "", waitingBefore, endedSince)
	if err != nil {
		return hubapi.PoolStats{}, err
	}
	// Connected is a claimed placement whose tunnel is up, in this process
	// or another replica.
	ids := map[string]bool{}
	s.poolMu.Lock()
	for id := range s.runners {
		ids[id] = true
	}
	s.poolMu.Unlock()
	if s.Cluster != nil {
		owners, err := s.Store.TunnelOwners(ctx, tunnelRunner, alive())
		if err != nil {
			return hubapi.PoolStats{}, err
		}
		for id := range owners {
			ids[id] = true
		}
	}
	claimed, err := s.Store.ClaimedRunners(ctx)
	if err != nil {
		return hubapi.PoolStats{}, err
	}
	// The connected runners, and the nodes they are on, by pool ("" for
	// the whole of it).
	running := map[string]int{}
	perNode := map[string]map[string]int{"": {}}
	for id := range ids {
		cr, ok := claimed[id]
		if !ok {
			continue // ended, or queued again, since its tunnel came up
		}
		running[""]++
		running[cr.Pool]++
		if cr.Node != "" {
			if perNode[cr.Pool] == nil {
				perNode[cr.Pool] = map[string]int{}
			}
			perNode[""][cr.Node]++
			perNode[cr.Pool][cr.Node]++
		}
	}
	pools := s.pools()
	stats := hubapi.PoolStats{
		Queued: c.Queued, Waiting: c.Waiting, Starting: c.Claimed - min(running[""], c.Claimed), Running: min(running[""], c.Claimed),
		Released: c.Released, Cancelled: c.Cancelled, Failed: c.Failed,
	}
	stats.Nodes, stats.NodeRunners = nodeRunners(perNode[""])
	for _, hp := range pools {
		pc, err := s.Store.PoolCounts(ctx, hp.Name, waitingBefore, endedSince)
		if err != nil {
			return hubapi.PoolStats{}, err
		}
		run := min(running[hp.Name], pc.Claimed)
		ps := hubapi.PoolStatsPool{Name: hp.Name, PoolDescriptor: hp.PoolDescriptor,
			Queued: pc.Queued, Waiting: pc.Waiting, Starting: pc.Claimed - run, Running: run}
		ps.Nodes, ps.NodeRunners = nodeRunners(perNode[hp.Name])
		stats.Pools = append(stats.Pools, ps)
	}
	stats.Max = s.poolMax()
	return stats, nil
}

// nodeRunners is how many nodes have runners, and the nodes with their
// runner counts, the most first.
func nodeRunners(perNode map[string]int) (int, []hubapi.PoolNodeRunners) {
	var out []hubapi.PoolNodeRunners
	for node, n := range perNode {
		out = append(out, hubapi.PoolNodeRunners{Node: node, Runners: n})
	}
	slices.SortFunc(out, func(a, b hubapi.PoolNodeRunners) int {
		return cmp.Or(cmp.Compare(b.Runners, a.Runners), strings.Compare(a.Node, b.Node))
	})
	return len(perNode), out
}
