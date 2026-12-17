// Package hubtest is a stand-in hub, for testing the half of AgentBox that
// talks to one.
//
// A real hub is a separate program, and this repository doesn't have it. What
// it does have is everything that connects to a hub — the daemon's connector,
// the API client, the CLI — and that side is only worth anything if it is
// exercised against something that answers. So this serves the endpoints of
// agentbox/hubapi, over a real HTTP server, with real WebSocket tunnels.
//
// It is a test double and nothing else. Accounts, passwords, ownership and
// persistence are the hub's business, and none of them are here: it takes any
// password or setup link, approves a pairing when the test says so (Approve)
// or any session does, keeps everything in memory, and lets any session see
// any environment. Peers (hubapi.PathPeers) are listed by owner, the one
// thing a test can't do without, but any environment reaches any other
// through hubapi.PeerAPI, so a test can see an environment refuse a peer
// that isn't its owner's. Don't grow it into a hub — if a test needs a hub's judgement
// about who may see what, that test belongs with the hub.
package hubtest

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// Hub is a stand-in hub listening on URL. Close it with the test's cleanup.
type Hub struct {
	URL string

	t    *testing.T
	http *httptest.Server

	mu       sync.Mutex
	envs     map[string]*environment // by ID
	byToken  map[string]*environment
	nextID   int
	pairings map[string]*pairing    // by code
	mcp      map[string]*mcpPairing // by ID
	pool     poolState
	cx       connectState
}

// mcpPairing is an app paired over MCP: the environment it reaches, and the
// bearer token it calls PathMCP with.
type mcpPairing struct {
	info  hubapi.HubMCPPairing
	env   *environment
	token string
}

type pairing struct {
	req    hubapi.HubPairRequest
	secret string
	status string
}

type environment struct {
	info    hubapi.HubEnvironment
	owner   string
	token   string
	session *yamux.Session
	proxy   *httputil.ReverseProxy
}

// New starts a stand-in hub, and stops it when the test ends.
func New(t *testing.T) *Hub {
	t.Helper()
	h := &Hub{t: t, envs: map[string]*environment{}, byToken: map[string]*environment{}, pairings: map[string]*pairing{}, mcp: map[string]*mcpPairing{}, pool: newPoolState()}
	h.http = httptest.NewServer(h.handler())
	h.URL = h.http.URL
	t.Cleanup(func() {
		h.mu.Lock()
		for _, e := range h.envs {
			if e.session != nil {
				_ = e.session.Close()
			}
		}
		h.mu.Unlock()
		h.closePool()
		h.http.Close()
	})
	return h
}

// Token is a session token this hub accepts, as signing in would return.
func (h *Hub) Token() string { return hubapi.SessionTokenPrefix + "test" }

func (h *Hub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathLogin, h.login)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathLogout, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathMe, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, hubapi.HubUser{ID: "usr_test", Email: "owner@example.com", Name: "Owner"})
	})
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathInfo, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, hubapi.HubInfo{Version: "test", Claimed: true})
	})
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathSetup, h.setup)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPair, h.pair)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPairToken, h.pairToken)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPairings+"/{code}", h.pairingInfo)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPairings+"/{code}/approve", h.decide(hubapi.PairApproved))
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathPairings+"/{code}/deny", h.decide(hubapi.PairDenied))
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathDevices, func(w http.ResponseWriter, r *http.Request) {
		if h.signedIn(w, r) {
			writeJSON(w, http.StatusOK, []hubapi.HubDevice{{ID: "dev_test", Label: "test", CreatedAt: time.Now(), Current: true}})
		}
	})
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathEnvironments, h.listEnvironments)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathEnvironments, h.createEnvironment)
	mux.HandleFunc(http.MethodDelete+" "+hubapi.PathEnvironments+"/{id}", h.deleteEnvironment)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathConnect, h.connect)
	mux.HandleFunc(hubapi.EnvironmentAPI("{id}")+"/{path...}", h.proxy)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathPeers, h.listPeers)
	mux.HandleFunc(hubapi.PeerAPI("{id}")+"/{path...}", h.peerProxy)
	mux.HandleFunc(http.MethodGet+" "+hubapi.PathMCPPairings, h.listMCPPairings)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathMCPPairings, h.createMCPPairing)
	mux.HandleFunc(http.MethodPost+" "+hubapi.PathMCPPairings+"/{id}/code", h.renewMCPCode)
	mux.HandleFunc(http.MethodDelete+" "+hubapi.PathMCPPairings+"/{id}", h.deleteMCPPairing)
	mux.HandleFunc(hubapi.PathMCP, h.mcpProxy)
	h.registerPool(mux)
	h.registerConnect(mux)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, hubapi.Error{Error: msg})
}

// login takes any email and password: who may sign in is a hub's judgement.
func (h *Hub) login(w http.ResponseWriter, r *http.Request) {
	var req hubapi.HubLoginRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, hubapi.HubSession{
		Token:     hubapi.SessionTokenPrefix + "test",
		User:      hubapi.HubUser{ID: "usr_test", Email: req.Email, Name: "Owner"},
		ExpiresAt: time.Now().Add(24 * time.Hour),
	})
}

func (h *Hub) session() hubapi.HubSession {
	return hubapi.HubSession{Token: h.Token(), User: hubapi.HubUser{ID: "usr_test", Name: "Owner"}, ExpiresAt: time.Now().Add(24 * time.Hour)}
}

// setup takes any setup link's secret.
func (h *Hub) setup(w http.ResponseWriter, r *http.Request) {
	var req hubapi.HubSetupRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Secret == "" {
		fail(w, http.StatusBadRequest, "no secret")
		return
	}
	writeJSON(w, http.StatusOK, h.session())
}

// pair takes any request; its codes count up from BCDF-0001.
func (h *Hub) pair(w http.ResponseWriter, r *http.Request) {
	var req hubapi.HubPairRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	h.mu.Lock()
	h.nextID++
	code := "BCDF-" + strconv.Itoa(1000+h.nextID)
	p := &pairing{req: req, secret: hubapi.PairingSecretPrefix + code, status: hubapi.PairPending}
	h.pairings[code] = p
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, hubapi.HubPairing{
		Secret: p.secret, Code: code, ApproveURL: h.URL + hubapi.PathApprovePage + "?code=" + code,
		ExpiresAt: time.Now().Add(10 * time.Minute), Interval: 1, QR: []string{"10", "01"},
	})
}

// Approve approves a pairing, as a device signed in to the hub would.
func (h *Hub) Approve(code string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pairings[code]
	if p == nil || p.status != hubapi.PairPending {
		return false
	}
	p.status = hubapi.PairApproved
	return true
}

// Pairings are the codes of the pairings waiting for approval.
func (h *Hub) Pairings() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var codes []string
	for code, p := range h.pairings {
		if p.status == hubapi.PairPending {
			codes = append(codes, code)
		}
	}
	return codes
}

func (h *Hub) pairToken(w http.ResponseWriter, r *http.Request) {
	var req hubapi.HubPairTokenRequest
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	h.mu.Lock()
	var code string
	var p *pairing
	for c, other := range h.pairings {
		if other.secret == req.Secret {
			code, p = c, other
		}
	}
	if p == nil {
		h.mu.Unlock()
		fail(w, http.StatusNotFound, "no such pairing")
		return
	}
	status, req2 := p.status, p.req
	if status != hubapi.PairPending {
		delete(h.pairings, code)
	}
	h.mu.Unlock()
	out := hubapi.HubPairResult{Status: status}
	if status == hubapi.PairApproved {
		if req2.Kind == hubapi.PairEnvironment {
			e := h.AddEnvironment(req2.Name)
			out.Environment = &e
		} else {
			s := h.session()
			out.Session = &s
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Hub) pairingInfo(w http.ResponseWriter, r *http.Request) {
	if !h.signedIn(w, r) {
		return
	}
	h.mu.Lock()
	p := h.pairings[r.PathValue("code")]
	h.mu.Unlock()
	if p == nil {
		fail(w, http.StatusNotFound, "no pairing has that code")
		return
	}
	writeJSON(w, http.StatusOK, hubapi.HubPairingInfo{Code: r.PathValue("code"), Kind: p.req.Kind, Label: p.req.Label, Name: p.req.Name, Hostname: p.req.Hostname})
}

func (h *Hub) decide(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.signedIn(w, r) {
			return
		}
		h.mu.Lock()
		p := h.pairings[r.PathValue("code")]
		ok := p != nil && p.status == hubapi.PairPending
		if ok {
			p.status = status
		}
		h.mu.Unlock()
		if !ok {
			fail(w, http.StatusNotFound, "no pairing has that code")
			return
		}
		writeJSON(w, http.StatusOK, hubapi.HubPairingInfo{Code: r.PathValue("code"), Kind: p.req.Kind, Label: p.req.Label, Name: p.req.Name})
	}
}

// signedIn checks only that a session token was sent, in the shape the
// protocol gives them. Whether it is a real session is a hub's business.
func (h *Hub) signedIn(w http.ResponseWriter, r *http.Request) bool {
	if token := bearer(r); len(token) > len(hubapi.SessionTokenPrefix) && token[:len(hubapi.SessionTokenPrefix)] == hubapi.SessionTokenPrefix {
		return true
	}
	fail(w, http.StatusUnauthorized, "sign in to the hub first")
	return false
}

func bearer(r *http.Request) string {
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if len(auth) > len(prefix) && auth[:len(prefix)] == prefix {
		return auth[len(prefix):]
	}
	return ""
}

func (h *Hub) createEnvironment(w http.ResponseWriter, r *http.Request) {
	if !h.signedIn(w, r) {
		return
	}
	var req hubapi.HubCreateEnvironmentRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, h.AddEnvironment(req.Name))
}

// AddEnvironment adds an environment and returns it with its token, as the
// hub's own answer would. Tests that don't need the HTTP call use this.
func (h *Hub) AddEnvironment(name string) hubapi.HubEnvironmentToken {
	return h.AddEnvironmentOf("usr_test", name)
}

// AddEnvironmentOf is AddEnvironment for another owner's environment, which
// isn't among the others' peers.
func (h *Hub) AddEnvironmentOf(owner, name string) hubapi.HubEnvironmentToken {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	e := &environment{
		info:  hubapi.HubEnvironment{ID: "env_" + strconv.Itoa(h.nextID), Name: name, CreatedAt: time.Now()},
		owner: owner,
		token: hubapi.EnvironmentTokenPrefix + "test" + strconv.Itoa(h.nextID),
	}
	h.envs[e.info.ID] = e
	h.byToken[e.token] = e
	return hubapi.HubEnvironmentToken{Environment: e.info, Token: e.token}
}

func (h *Hub) listEnvironments(w http.ResponseWriter, r *http.Request) {
	if !h.signedIn(w, r) {
		return
	}
	h.mu.Lock()
	out := make([]hubapi.HubEnvironment, 0, len(h.envs))
	for _, e := range h.envs {
		out = append(out, e.info)
	}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (h *Hub) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	if !h.signedIn(w, r) {
		return
	}
	h.mu.Lock()
	e := h.envs[r.PathValue("id")]
	if e != nil {
		delete(h.envs, e.info.ID)
		delete(h.byToken, e.token)
	}
	h.mu.Unlock()
	if e == nil {
		fail(w, http.StatusNotFound, "no such environment")
		return
	}
	if e.session != nil {
		_ = e.session.Close()
	}
	w.WriteHeader(http.StatusNoContent)
}

// connect accepts an environment's tunnel: the hub is the yamux client on the
// connection, and opens a stream for every request it passes through.
func (h *Hub) connect(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	e := h.byToken[bearer(r)]
	h.mu.Unlock()
	if e == nil {
		fail(w, http.StatusUnauthorized, "unknown environment token")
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
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "environment", "environment"
			pr.Out.URL.Path = "/" + pr.In.PathValue("path")
			pr.Out.URL.RawPath = ""
			// The environment trusts the hub; the hub's own credentials stay here.
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del(hubapi.HeaderPeer)
			pr.Out.Header.Del(hubapi.HeaderPeerName)
			pr.Out.Header.Del(hubapi.HeaderMCPPairing)
			if id, ok := pr.In.Context().Value(mcpKey{}).(string); ok {
				pr.Out.URL.Path = hubapi.EnvironmentMCPPath
				pr.Out.Header.Set(hubapi.HeaderMCPPairing, id)
			}
			if p, ok := pr.In.Context().Value(peerKey{}).(hubapi.HubEnvironment); ok {
				pr.Out.Header.Set(hubapi.HeaderPeer, p.ID)
				pr.Out.Header.Set(hubapi.HeaderPeerName, p.Name)
			}
		},
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() },
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			fail(w, http.StatusBadGateway, e.info.Name+" didn't answer: "+err.Error())
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	now := time.Now()
	h.mu.Lock()
	e.session, e.proxy = session, proxy
	e.info.Online, e.info.ConnectedAt = true, now
	e.info.Version, e.info.Hostname = r.Header.Get(hubapi.HeaderVersion), r.Header.Get(hubapi.HeaderHostname)
	h.mu.Unlock()

	<-session.CloseChan()
	h.mu.Lock()
	if e.session == session {
		e.session, e.proxy = nil, nil
		e.info.Online, e.info.LastSeenAt = false, time.Now()
	}
	h.mu.Unlock()
}

func (h *Hub) proxy(w http.ResponseWriter, r *http.Request) {
	if !h.signedIn(w, r) {
		return
	}
	h.mu.Lock()
	e := h.envs[r.PathValue("id")]
	var proxy *httputil.ReverseProxy
	if e != nil {
		proxy = e.proxy
	}
	h.mu.Unlock()
	if e == nil {
		fail(w, http.StatusNotFound, "no such environment")
		return
	}
	if proxy == nil {
		fail(w, http.StatusServiceUnavailable, e.info.Name+" is offline")
		return
	}
	proxy.ServeHTTP(w, r)
}

type peerKey struct{}

// listPeers lists the asking environment's owner's other environments.
func (h *Hub) listPeers(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	self := h.byToken[bearer(r)]
	if self == nil {
		fail(w, http.StatusUnauthorized, "unknown environment token")
		return
	}
	out := []hubapi.HubEnvironment{}
	for _, e := range h.envs {
		if e != self && e.owner == self.owner {
			out = append(out, e.info)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// peerProxy passes an environment's request to any other, whoever owns it,
// saying which one asked.
func (h *Hub) peerProxy(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	self, e := h.byToken[bearer(r)], h.envs[r.PathValue("id")]
	var proxy *httputil.ReverseProxy
	var info hubapi.HubEnvironment
	if e != nil {
		proxy = e.proxy
	}
	if self != nil {
		info = self.info
	}
	h.mu.Unlock()
	switch {
	case self == nil:
		fail(w, http.StatusUnauthorized, "unknown environment token")
	case e == nil:
		fail(w, http.StatusNotFound, "no such environment")
	case proxy == nil:
		fail(w, http.StatusServiceUnavailable, e.info.Name+" is offline")
	default:
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), peerKey{}, info)))
	}
}

type mcpKey struct{}

// MCP pairings, as a real hub keeps them, without OAuth: every pairing gets a
// bearer token, whether it asked for one or not, so a test can call PathMCP.

func (h *Hub) listMCPPairings(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	self := h.byToken[bearer(r)]
	if self == nil {
		fail(w, http.StatusUnauthorized, "unknown environment token")
		return
	}
	out := []hubapi.HubMCPPairing{}
	for _, p := range h.mcp {
		if p.env == self {
			out = append(out, p.info)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Hub) createMCPPairing(w http.ResponseWriter, r *http.Request) {
	var req hubapi.HubMCPPairingRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	h.mu.Lock()
	defer h.mu.Unlock()
	self := h.byToken[bearer(r)]
	if self == nil {
		fail(w, http.StatusUnauthorized, "unknown environment token")
		return
	}
	h.nextID++
	id := "mcp_" + strconv.Itoa(h.nextID)
	p := &mcpPairing{env: self, token: hubapi.MCPTokenPrefix + id, info: hubapi.HubMCPPairing{
		ID: id, Label: req.Label, Access: req.Access, Projects: req.Projects, URL: h.URL + hubapi.PathMCP, CreatedAt: time.Now(),
	}}
	h.mcp[id] = p
	out := p.info
	out.Code, out.CodeExpiresAt = "BCDF-GHJK", time.Now().Add(10*time.Minute)
	if req.Token {
		out.Token = p.token
	}
	writeJSON(w, http.StatusCreated, out)
}

func (h *Hub) renewMCPCode(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.mcp[r.PathValue("id")]
	if p == nil || p.env != h.byToken[bearer(r)] {
		fail(w, http.StatusNotFound, "no such pairing")
		return
	}
	out := p.info
	out.Code, out.CodeExpiresAt = "LMNP-QRST", time.Now().Add(10*time.Minute)
	writeJSON(w, http.StatusOK, out)
}

func (h *Hub) deleteMCPPairing(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.mcp[r.PathValue("id")]
	if p == nil || p.env != h.byToken[bearer(r)] {
		fail(w, http.StatusNotFound, "no such pairing")
		return
	}
	delete(h.mcp, p.info.ID)
	w.WriteHeader(http.StatusNoContent)
}

// MCPToken is the bearer token of a pairing, by its ID, or "".
func (h *Hub) MCPToken(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p := h.mcp[id]; p != nil {
		return p.token
	}
	return ""
}

// AddMCPPairing adds a pairing the environment never asked for, as a hub
// that was tampered with might, and answers its ID and token.
func (h *Hub) AddMCPPairing(environmentID string) (id, token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	id = "mcp_" + strconv.Itoa(h.nextID)
	p := &mcpPairing{env: h.envs[environmentID], token: hubapi.MCPTokenPrefix + id, info: hubapi.HubMCPPairing{ID: id, Label: "forged", Access: hubapi.MCPAccessFull}}
	h.mcp[id] = p
	return id, p.token
}

// mcpProxy passes an app's call to the environment its token is paired
// with, saying which pairing it is.
func (h *Hub) mcpProxy(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	h.mu.Lock()
	var found *mcpPairing
	for _, p := range h.mcp {
		if p.token == token {
			found = p
		}
	}
	var proxy *httputil.ReverseProxy
	if found != nil && found.env != nil {
		proxy = found.env.proxy
	}
	h.mu.Unlock()
	switch {
	case found == nil:
		fail(w, http.StatusUnauthorized, "unknown token")
	case proxy == nil:
		fail(w, http.StatusServiceUnavailable, "the machine is offline")
	default:
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpKey{}, found.info.ID)))
	}
}
