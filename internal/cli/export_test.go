package cli

import "testing"

// SetServerScript has ssh-proxy run script in the agent's machine, rather than
// an sshd, until the test ends.
func SetServerScript(t *testing.T, script string) {
	t.Helper()
	was := serverScript
	serverScript = script
	t.Cleanup(func() { serverScript = was })
}
