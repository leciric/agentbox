package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/testutil"
)

// AgentBox's own git commands start no clean-up, so the periodic pass is what
// keeps a project's repository from growing for ever.
func TestSweepCleansUpProjectRepositories(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	// Two packs where its config allows one: a clean-up is due.
	testutil.Git(t, repo, "repack", "--quiet")
	if err := os.WriteFile(filepath.Join(repo, "packed.txt"), []byte("a second pack"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, repo, "add", "packed.txt")
	testutil.Git(t, repo, "commit", "--quiet", "-m", "Second")
	testutil.Git(t, repo, "repack", "--quiet")
	testutil.Git(t, repo, "config", "gc.autoPackLimit", "1")
	packs := func() []string {
		found, _ := filepath.Glob(filepath.Join(repo, ".git", "objects", "pack", "*.pack"))
		return found
	}
	before := packs()
	if len(before) < 2 {
		t.Fatalf("%d packs, want at least 2", len(before))
	}

	d.srv.reclaimStale(ctx, time.Now())

	if after := packs(); slices.Equal(before, after) {
		t.Errorf("the sweep left %v as they were", after)
	}
}
