package paths

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The front end's variables, set in every shell of AgentBox's VM, name the
// user's worktrees, media and socket: a test started there doesn't see them.
func TestTestsDontSeeTheUsersDirectories(t *testing.T) {
	if os.Getenv("PATHS_GUARD_CHILD") != "" {
		p := Paths{Data: "/data"}
		for _, got := range []string{p.Worktrees(), p.Media(), p.Socket()} {
			if !strings.HasPrefix(got, "/data/") {
				t.Errorf("a path of the user's: %s", got)
			}
		}
		if got := p.SharedWorktrees(); got != "" {
			t.Errorf("the user's shared worktrees: %s", got)
		}
		return
	}
	// This test again, as from a shell in the VM.
	cmd := exec.Command(os.Args[0], "-test.run=^TestTestsDontSeeTheUsersDirectories$")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AGENTBOX_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "PATHS_GUARD_CHILD=1", "AGENTBOX_HOST_OS=linux", "AGENTBOX_WORKTREES=/user/worktrees",
		SharedWorktreesEnv+"=/user/shared", "AGENTBOX_MEDIA=/user/media", "AGENTBOX_SOCKET=/user/agentbox.sock")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
