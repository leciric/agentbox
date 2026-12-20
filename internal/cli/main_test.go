package cli_test

import (
	"os"
	"testing"

	"agentbox/internal/cli"
	"agentbox/internal/inagent"
)

// actAsAgentbox makes this test binary run as the agentbox command it was
// started with: the commands a daemon answers for a pool agent are run with
// os.Executable, which here is the test.
const actAsAgentbox = "AGENTBOX_TEST_ACT_AS_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(actAsAgentbox) != "" {
		os.Exit(cli.Execute())
	}
	// The tests run as on a host, wherever they run: an agent's machine, or a
	// pool's runner pod, has the in-agent socket, and every command reaching
	// a daemon would refuse to run there. A test about being in an agent
	// sets these itself.
	for _, env := range []string{inagent.MarkerEnv, inagent.SocketEnv} {
		if os.Getenv(env) == "" {
			_ = os.Setenv(env, "/nonexistent/agentbox-test-"+env)
		}
	}
	if os.Getenv(inagent.HostnameEnv) == "" {
		_ = os.Setenv(inagent.HostnameEnv, "agentbox-test-host")
	}
	os.Exit(m.Run())
}
