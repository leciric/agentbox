package cli

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/daemon"
	"agentbox/internal/paths"
)

// On an AgentBox server's data, whose daemon runs in agentbox-hub, a command
// finding no daemon says so, and never starts a second one.
func TestClientNeverStartsADaemonOnAServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("AGENTBOX_SOCKET", "")
	t.Setenv("AGENTBOX_NO_AUTOSTART", "")
	// Not an agent's machine, whatever this one is: client() would refuse
	// for that before it says anything of the server.
	t.Setenv("AGENTBOX_IN_AGENT_MARKER", filepath.Join(dir, "no-marker"))
	t.Setenv("AGENTBOX_IN_AGENT_SOCKET", filepath.Join(dir, "no-socket"))
	a := &app{paths: paths.In(dir)}
	if err := os.MkdirAll(a.paths.Data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := daemon.MarkServerData(a.paths.Data); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	_, err = a.client(cmd)
	if err == nil || !strings.Contains(err.Error(), "agentbox-hub") {
		t.Fatalf("client() = %v; want it to say the hub runs the daemon", err)
	}
	if _, err := os.Stat(a.paths.DaemonLog()); err == nil {
		t.Error("a daemon was started")
	}
}

// A daemon that says it is a server's is never restarted, even reached through
// AGENTBOX_SOCKET from data that isn't marked: a shutdown would stop the hub's.
func TestRestartIfStaleLeavesAServersDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		_ = json.NewEncoder(w).Encode([]any{})
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	no := false
	info := api.VersionInfo{Groups: []int{}, Incus: &no, Server: &api.ServerInfo{}}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	(&app{paths: paths.In(dir)}).restartIfStale(cmd, api.NewClient(sock), info)
	if len(asked) != 0 {
		t.Fatalf("restartIfStale asked a server's daemon for %v", asked)
	}
}
