//go:build linux

package runner

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"agentbox/internal/runnerapi"
)

// A runner with its pool's key serves its daemon inside TLS 1.3, on
// runnerapi.PathSecure, and nothing outside it: what reaches it on its tunnel
// comes from the hub, which may be anybody. The hub also chooses which
// placements it queues, so the runner doesn't take its word for who asks:
//
//   - the daemon proves it has a connect key of this pool, which the hub
//     never sees;
//   - it asks for the placement this runner claimed, inside what it signs;
//   - the first daemon the runner takes is the only one it ever serves, so
//     somebody else with a connect key of the pool, helped by the hub, can't
//     reach another person's agent. Coming first gets them an empty machine,
//     and the agent's own daemon is told that it is taken.

// secureHandshake is how long a daemon has for its half of a handshake.
const secureHandshake = time.Minute

// tunnelHandler is what the runner serves on its tunnel: its API, or with a
// key only the way into it.
func (r *runner) tunnelHandler() http.Handler {
	if r.identity == nil {
		api := r.handler()
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == runnerapi.PathSecure {
				w.Header().Set(runnerapi.HeaderRunner, r.cfg.Version)
				fail(w, runnerapi.StatusNoKey, "this machine has no pool key: it can't be reached encrypted")
				return
			}
			api.ServeHTTP(w, req)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set(runnerapi.HeaderRunner, r.cfg.Version)
		if req.Method != http.MethodGet || req.URL.Path != runnerapi.PathSecure {
			fail(w, runnerapi.StatusSecureOnly, "this pool's machines take only encrypted connections: update AgentBox, and connect the pool again with its connect key")
			return
		}
		r.serveSecure(w, req)
	})
}

// serveSecure takes one daemon's connection (runnerapi.PathSecure) and serves
// what its handshake chose.
func (r *runner) serveSecure(w http.ResponseWriter, req *http.Request) {
	outer, config, err := r.acceptResumable(w, req)
	if outer == nil || err != nil {
		return // or a connection taken over by the stream it resumed
	}
	conn := tls.Server(outer, r.identity.Server(r.claim.Placement.ID, runnerapi.SecureMux, runnerapi.SecureListen))
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), secureHandshake)
	err = conn.HandshakeContext(ctx)
	cancel()
	if err != nil {
		r.logf("refused a connection that isn't its daemon's: %v", err)
		return
	}
	cs := conn.ConnectionState()
	if err := r.takeOwner(cs); err != nil {
		r.logf("refused a connection: %v", err)
		_, _ = io.WriteString(conn, err.Error()+"\n")
		return
	}
	if _, err := io.WriteString(conn, "\n"); err != nil {
		return
	}
	r.touch()
	switch cs.NegotiatedProtocol {
	case runnerapi.SecureMux:
		r.serveMuxOn(req.Context(), conn, config)
	case runnerapi.SecureListen:
		br := bufio.NewReader(conn)
		open, err := runnerapi.ReadListenOpen(br)
		if err != nil || !filepath.IsAbs(open.Path) {
			r.logf("a socket to listen on without its path: %v", err)
			return
		}
		r.serveListenOn(&bufferedConn{Conn: conn, r: br}, config, open.Path)
	}
}

var errOtherOwner = errors.New("this machine already serves another computer, or this one's earlier connect key: start the agent again to get a new machine")

// takeOwner makes the daemon of a finished handshake the one this runner
// serves, or refuses it when another is. After the handshake, never during
// it: only then has the daemon proved it holds its certificate's key.
func (r *runner) takeOwner(cs tls.ConnectionState) error {
	key, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return errOtherOwner
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owner == nil {
		r.owner = key
	}
	if subtle.ConstantTimeCompare(r.owner, key) != 1 {
		return errOtherOwner
	}
	return nil
}
