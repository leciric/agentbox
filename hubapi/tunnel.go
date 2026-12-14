package hubapi

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

// The tunnel is one WebSocket from the environment to the hub, carrying yamux
// streams. The hub opens a stream for every request it proxies, and speaks
// plain HTTP/1.1 on it, so the environment serves the tunnel with the same
// handler as its unix socket: requests, the event stream, WebSockets, media.
//
// The environment dials PathConnect with its environment token and is the yamux
// server on the connection; the hub accepts and is the yamux client. Both sides
// configure the session with TunnelConfig, so their windows and keepalives
// agree.

// TunnelConfig is how both ends set up the yamux session over the WebSocket.
func TunnelConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.EnableKeepAlive = true
	c.KeepAliveInterval = 15 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	c.StreamOpenTimeout = 30 * time.Second
	c.MaxStreamWindowSize = 8 << 20 // browser and Android views are bulky
	c.LogOutput = io.Discard
	return c
}

// WebSocketURL turns a hub's http(s):// address into the ws(s):// one its
// tunnel is dialled on.
func WebSocketURL(base string) string {
	base = strings.TrimRight(base, "/")
	if rest, ok := strings.CutPrefix(base, "https://"); ok {
		return "wss://" + rest
	}
	if rest, ok := strings.CutPrefix(base, "http://"); ok {
		return "ws://" + rest
	}
	return base
}

// PathTunnelRedial is what a hub asks over a tunnel, POST with no body, when
// it is going away (a rolling upgrade, a scale-in): the far end dials a new
// tunnel at once, which lands on another of the hub's replicas, and keeps
// serving this one until the hub closes it, so the requests and streams
// still on it finish. It answers 204. One that predates it answers 404, and
// the hub closes the tunnel once it is idle instead, or when it can wait no
// more: that end dials again as it would after any drop.
const PathTunnelRedial = "/v1/tunnel/redial"

var (
	// ErrTunnelRedial is ServeTunnel's answer when the hub asked for a new
	// tunnel (PathTunnelRedial): dial one now, with no backoff.
	ErrTunnelRedial = errors.New("the hub asked for a new tunnel")
	// ErrTunnelClosed is ServeTunnel's answer when the tunnel closed.
	ErrTunnelClosed = errors.New("the tunnel closed")
)

// ServeTunnel serves h to the hub over session until the session closes
// (ErrTunnelClosed), or until the hub asks for a new tunnel
// (ErrTunnelRedial): then it returns at once and goes on serving session in
// the background until the hub, or the caller, closes it.
func ServeTunnel(session *yamux.Session, h http.Handler) error {
	redial := make(chan struct{})
	var once sync.Once
	srv := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == PathTunnelRedial {
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			once.Do(func() { close(redial) })
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(session)
	}()
	select {
	case <-done:
		return ErrTunnelClosed
	case <-redial:
		return ErrTunnelRedial
	}
}
