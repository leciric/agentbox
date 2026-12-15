package agent

import (
	"context"
	"fmt"
	"strings"

	"agentbox/internal/state"
)

// missingScript prints each of its arguments that isn't there to read: a path
// with nothing at it, or a symlink whose target is gone.
//
// A link that dangles is how an agent lost its login: `agentbox runner`, run
// by hand inside an agent's machine as the same user, wrote its credentials
// to a tmpfs (/t/…) and left links to them in the home, where the agent's own
// files had been. Stopping the machine emptied /t, and every one of those
// links then pointed at nothing: the start failed writing secrets.env through
// one ("Directory nonexistent"), and Claude Code, with no ~/.claude.json,
// asked to log in.
const missingScript = `# agentbox: missing home files
for p; do [ -e "$p" ] || printf '%s\n' "$p"; done`

// restoreHomeFiles writes again those of the files its AI tools read
// (toolHomeFiles) that a's home no longer has, before anything inside starts.
// Only those: the rest the tools have made their own since (Claude Code keeps
// its state in ~/.claude.json), and a start must not take it back. What
// Start writes every time (the env file, secrets, .gitconfig, the brief)
// needs nothing here: WriteFile replaces a dangling link with the file.
func (m *Manager) restoreHomeFiles(ctx context.Context, a state.Agent) error {
	files, err := m.toolHomeFiles(ctx, a)
	if err != nil {
		// Computing them can fail on an account the agent no longer has,
		// which never kept an agent from starting before this existed.
		m.logf("couldn't check %s's home for lost files: %v", a.Ref(), err)
		return nil
	}
	args := []string{"sh", "-c", missingScript, "sh"}
	for _, f := range files {
		args = append(args, f.path)
	}
	out, err := m.Runtime.Exec(ctx, a.Instance, args...)
	if err != nil {
		return fmt.Errorf("checking %s's home: %w: %s", a.Ref(), err, strings.TrimSpace(out))
	}
	missing := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			missing[line] = true
		}
	}
	var restored []string
	for _, f := range files {
		if !missing[f.path] {
			continue
		}
		if err := m.Runtime.WriteFile(ctx, a.Instance, f.path, []byte(f.content), m.User.UID, m.User.GID, f.mode); err != nil {
			return err
		}
		restored = append(restored, f.path)
	}
	if len(restored) > 0 {
		m.logf("%s's home had lost %s: written again", a.Ref(), strings.Join(restored, ", "))
	}
	return nil
}
