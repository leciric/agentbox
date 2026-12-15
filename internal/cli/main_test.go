package cli_test

import (
	"os"
	"testing"

	"agentbox/internal/cli"
)

// actAsAgentbox makes this test binary run as the agentbox command it was
// started with: the commands a daemon answers for a pool agent are run with
// os.Executable, which here is the test.
const actAsAgentbox = "AGENTBOX_TEST_ACT_AS_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(actAsAgentbox) != "" {
		os.Exit(cli.Execute())
	}
	os.Exit(m.Run())
}
