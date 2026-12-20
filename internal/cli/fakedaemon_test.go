package cli_test

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"agentbox/internal/api"
)

// fakeDaemon serves a daemon's API on a unix socket the commands find through
// AGENTBOX_SOCKET: its version, and whatever routes add. No real daemon, and
// no waiting: a test that needs a state to change answers differently the
// second time.
func fakeDaemon(t *testing.T, routes func(*http.ServeMux)) string {
	t.Helper()
	isolate(t)
	sock := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, api.VersionInfo{Version: "dev"})
	})
	routes(mux)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Setenv("AGENTBOX_SOCKET", sock)
	t.Setenv("AGENTBOX_IN_AGENT_MARKER", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AGENTBOX_IN_AGENT_SOCKET", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AGENTBOX_IN_AGENT_HOSTNAME", "myhost")
	return sock
}

// fakeAgentDaemon is fakeDaemon seen from inside an agent: the marker is there
// and the in-agent socket is the fake one.
func fakeAgentDaemon(t *testing.T, routes func(*http.ServeMux)) {
	t.Helper()
	sock := fakeDaemon(t, routes)
	marker := filepath.Join(t.TempDir(), "marker")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTBOX_IN_AGENT_MARKER", marker)
	t.Setenv("AGENTBOX_IN_AGENT_SOCKET", sock)
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func replyErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
