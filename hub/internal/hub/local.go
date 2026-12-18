package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"

	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// The hub's own AgentBox (agentbox-hub --agentbox): an AgentBox daemon in the
// hub's process, which the hub serves as one more environment of its owner.
// It has no token anyone holds and dials nothing: ServeLocal makes its tunnel
// in memory, a yamux session over a pipe whose far end is the listener the
// daemon serves on, so everything the hub does with an environment's tunnel
// (the proxy, online, its owner's auth) is the same for it. The daemon owns
// its data on one volume, so a hub serving one is the only replica.
//
// Phones reach it through the hub too, at PathPhone: the daemon's own phone
// page and pairing, which need no account on the hub (phone).

// PathPhone is where phones reach the hub's own AgentBox: its phone page,
// pairing and the phones' part of its API, which the daemon serves at
// hubapi.EnvironmentPhonePath.
const PathPhone = "/phone/"

// ErrNoOwner is ServeLocal's answer on a hub nobody has claimed yet: the
// environment is its owner's, so it waits for one.
var ErrNoOwner = errors.New("the hub has no owner yet: open its setup link")

// LocalEnvironment says which environment ServeLocal serves.
type LocalEnvironment struct {
	// ID is the environment an earlier start served, kept by the caller so
	// it stays the same across restarts; "" (or one that's gone, or
	// another user's) adds a new one, named Name.
	ID   string
	Name string
	// Version and Hostname are what the hub lists it with, as an
	// environment that dialled in says them.
	Version, Hostname string
}

// ServeLocal registers the owner's environment the hub serves in its own
// process, and returns the listener its API is to be served on: each request
// to the environment, through the hub's proxy or PathPhone, is a connection
// on it. The environment is online until ctx ends or the listener is closed.
func (s *Server) ServeLocal(ctx context.Context, opts LocalEnvironment) (net.Listener, Environment, error) {
	if s.Cluster != nil {
		return nil, Environment{}, errors.New("a hub with replicas can't serve an AgentBox of its own: its daemon owns its data, so the hub runs as one")
	}
	owner, err := s.Store.Owner(ctx)
	if errors.Is(err, ErrNotFound) {
		return nil, Environment{}, ErrNoOwner
	} else if err != nil {
		return nil, Environment{}, err
	}
	s.localMu.Lock()
	defer s.localMu.Unlock()
	var e Environment
	if opts.ID != "" {
		if e, err = s.Store.Environment(ctx, opts.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return nil, Environment{}, err
		}
	}
	if e.ID == "" || e.OwnerID != owner.ID {
		// Its token is thrown away: nothing dials in as it.
		if e, _, err = s.addEnvironment(ctx, owner, opts.Name, true); err != nil {
			return nil, Environment{}, err
		}
	}

	hubEnd, daemonEnd := net.Pipe()
	session, err := yamux.Client(hubEnd, hubapi.TunnelConfig())
	if err != nil {
		return nil, Environment{}, err
	}
	ln, err := yamux.Server(daemonEnd, hubapi.TunnelConfig())
	if err != nil {
		_ = session.Close()
		return nil, Environment{}, err
	}
	s.mu.Lock()
	s.local = e.ID
	s.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-session.CloseChan():
		case <-ln.CloseChan():
		}
		_ = session.Close()
		_ = ln.Close()
	}()
	held := context.WithoutCancel(ctx)
	t := s.attachEnvironment(held, e, session, s.phoneProxy(e, session), opts.Version, opts.Hostname, "this hub's process")
	if t == nil {
		return nil, Environment{}, errDraining
	}
	go s.holdEnvironment(held, e, t, opts.Version, opts.Hostname)
	return localListener{ln}, e, nil
}

// localListener is the daemon's end of the local tunnel. Once the hub closed
// it, Accept says net.ErrClosed, as any listener closed under its server
// does, rather than yamux's ErrSessionShutdown: the daemon takes that for a
// stop, not a failure.
type localListener struct{ *yamux.Session }

func (l localListener) Accept() (net.Conn, error) {
	c, err := l.Session.Accept()
	if errors.Is(err, yamux.ErrSessionShutdown) {
		err = fmt.Errorf("the hub closed its AgentBox's tunnel: %w", net.ErrClosed)
	}
	return c, err
}

// localEnvironment is the ID of the environment ServeLocal serves, or "".
func (s *Server) localEnvironment() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.local
}

// phone passes a phone's request to the hub's own AgentBox, which pairs and
// signs phones in itself: the hub asks for no account here. It says who
// asked and where, as a proxy in front of a daemon does
// (hubapi.EnvironmentPhonePath), and keeps its own session cookie.
func (s *Server) phone(w http.ResponseWriter, r *http.Request) {
	id := s.localEnvironment()
	if id == "" {
		writeHTML(w, http.StatusNotFound, "This hub doesn't run an AgentBox of its own.")
		return
	}
	t := s.heldEnvironment(id)
	if t == nil || t.phone == nil {
		writeHTML(w, http.StatusServiceUnavailable, "This hub's AgentBox isn't running right now. Try again in a minute.")
		return
	}
	for _, seg := range strings.Split(r.URL.Path, "/") {
		if seg == ".." {
			http.NotFound(w, r)
			return
		}
	}
	s.serveHeld(&t.heldTunnel, t.phone, w, r)
}

func writeHTML(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// phoneProxy is phone's proxy for the environment e on session.
func (s *Server) phoneProxy(e Environment, session *yamux.Session) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			in := pr.In
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "environment", "environment"
			pr.Out.URL.Path = hubapi.EnvironmentPhonePath + "/" + strings.TrimPrefix(in.URL.Path, PathPhone)
			pr.Out.URL.RawPath = ""
			// The phone's own cookie and token go on; the hub's session
			// cookie stays here.
			pr.Out.Header.Del("Cookie")
			for _, c := range in.Cookies() {
				if c.Name != cookieName {
					pr.Out.Header.Add("Cookie", c.String())
				}
			}
			pr.Out.Header.Del(hubapi.HeaderPeer)
			pr.Out.Header.Del(hubapi.HeaderPeerName)
			pr.Out.Header.Del(hubapi.HeaderMCPPairing)
			proto := "http"
			if secure(in) {
				proto = "https"
			}
			pr.Out.Header.Set("X-Forwarded-For", s.clientIP(in))
			pr.Out.Header.Set("X-Forwarded-Host", in.Host)
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
		},
		Transport: sessionTransport(session),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeHTML(w, http.StatusBadGateway, fmt.Sprintf("%s didn't answer: %v", e.Name, err))
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
}

// errLocalEnvironment refuses to delete the hub's own AgentBox while the hub
// serves it: it would be back at the next start.
var errLocalEnvironment = httpError{http.StatusConflict, "this is the hub's own AgentBox, which it runs while started with --agentbox: start the hub without it to remove it"}

// UserPoolToken is the pool token whose secret is secret, of the kind a
// user's AgentBox places agents with: ErrNotFound when the hub has none (it
// was revoked, or is another hub's).
func UserPoolToken(ctx context.Context, store Store, secret string) (PoolToken, error) {
	t, err := store.PoolTokenByHash(ctx, hashToken(secret))
	if err == nil && t.Kind != hubapi.PoolTokenUser {
		return PoolToken{}, ErrNotFound
	}
	return t, err
}

// HasRunners says whether the hub has a pool: a runner secret its runner
// pods can claim placements with. Without one, agents placed on it wait for
// ever.
func HasRunners(ctx context.Context, store Store) (bool, error) {
	tokens, err := store.PoolTokens(ctx)
	if err != nil {
		return false, err
	}
	for _, t := range tokens {
		if t.Kind == hubapi.PoolTokenRunner {
			return true, nil
		}
	}
	return false, nil
}
