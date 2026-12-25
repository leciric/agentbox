package state_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/state"
)

// Restoring or continuing an agent made with --no-env gives it no files either,
// which its archive has to remember.
func TestArchivingKeepsNoFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.AddProject(ctx, state.Project{Name: "web", Root: "/web", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	a := state.Agent{Project: "web", Name: "agent-01", ID: "agt_1", Instance: "ab-web-agent-01", AI: "none",
		Branch: "agentbox/agent-01", Worktree: "/wt", Status: state.AgentReady, CreatedAt: time.Now(), NoFiles: true}
	if err := st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := st.ArchiveAgent(ctx, a, "", state.ArchivedPR{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	past, err := st.ArchivedAgentByName(ctx, "web", "agent-01")
	if err != nil || !past.NoFiles {
		t.Fatalf("archived %+v, %v", past, err)
	}
}
