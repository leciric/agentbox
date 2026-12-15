package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"agentbox/hubapi"
)

// The daemon of an AgentBox server runs in its hub's process (Serve), which
// gives it a listener: the hub's tunnel to it, which everyone reaching the
// server goes through (the owner's devices, the proxy, other machines of the
// account, phones at the hub's /phone/). The daemon serves that listener
// what an environment connected with `agentbox remote connect` serves its
// hub (hubHandler), not the socket's API: no profiler, no shutdown, no
// moving it to another hub or pool. Its own socket is still there, for the
// CLI and the leads on the same machine.

// embeddedHandler is what the daemon serves its embedding hub's tunnel:
// hubHandler, plus what an environment's hub has no other way to reach on
// the hub's own AgentBox, since the hub is its only way in: the phones'
// page and API (hubapi.EnvironmentPhonePath, which the hub sends /phone/
// to), the owner's pairing and managing of phones, and the phone page the
// app installs. What the VM's supervisor reports about the network
// (/v1/lan/host) is still this machine's only.
func (s *Server) embeddedHandler() http.Handler {
	hub := s.hubHandler()
	routes := s.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another machine's request is servePeer's, whatever its path.
		if r.Header.Get(hubapi.HeaderPeer) == "" && embeddedLANRoute(r.URL.Path) {
			routes.ServeHTTP(w, r)
			return
		}
		hub.ServeHTTP(w, r)
	})
}

// embeddedLANRoute reports whether path is a /v1/lan route the hub's own
// AgentBox serves through the hub, which remoteHandler refuses to other hubs.
func embeddedLANRoute(path string) bool {
	if path == "/v1/lan" {
		return true
	}
	for _, prefix := range []string{lanNetPrefix + "/", "/v1/lan/pairings", "/v1/lan/phones/", "/v1/lan/web/"} {
		if path == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// serverDataMark, in a data directory, says an AgentBox server's daemon owns
// it: one that runs in its hub's process, which the CLI must never start
// another beside (ServerData).
const serverDataMark = "agentbox-server"

// MarkServerData marks data as an AgentBox server's (ServerData).
func MarkServerData(data string) error {
	return os.WriteFile(filepath.Join(data, serverDataMark), []byte("This AgentBox's daemon runs in agentbox-hub: nothing else starts one here.\n"), 0o600)
}

// ServerData reports whether data belongs to an AgentBox server's daemon,
// which runs in its hub's process and is started by nothing else.
func ServerData(data string) bool {
	_, err := os.Stat(filepath.Join(data, serverDataMark))
	return err == nil
}
