package incus

import (
	"os"
	"strings"
	"testing"

	"agentbox/internal/testguard"
)

// No test here, or in a package that uses Incus, finds the machine's own,
// which in AgentBox's VM is the one the user's agents run in.
func TestTestsHaveNoIncus(t *testing.T) {
	if !testguard.On() {
		t.Skip("built to run against the real machine")
	}
	if got := SocketPath(); !strings.HasPrefix(got, testguard.Missing("")) {
		t.Errorf("Incus's socket is %s", got)
	}
	// What the incus command itself reads.
	if got := os.Getenv("INCUS_SOCKET"); got != SocketPath() {
		t.Errorf("INCUS_SOCKET = %q", got)
	}
}
