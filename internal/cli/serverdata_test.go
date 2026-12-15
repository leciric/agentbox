package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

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
