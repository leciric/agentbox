package gitrepo_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// cleanupDue leaves the repository at root wanting Git's automatic clean-up:
// two packs where its config allows one, which a clean-up repacks, run in the
// foreground so a test sees it. The tests' own maintenance.auto=false is
// lifted, so git behaves as a user's does.
func cleanupDue(t *testing.T, root string) {
	t.Helper()
	testutil.Git(t, root, "repack", "--quiet")
	write(t, root, "packed.txt", "a second pack")
	testutil.Git(t, root, "add", "packed.txt")
	testutil.Git(t, root, "stash", "push", "--quiet")
	testutil.Git(t, root, "repack", "--quiet")
	testutil.Git(t, root, "config", "gc.autoPackLimit", "1")
	testutil.Git(t, root, "config", "gc.autoDetach", "false")
	testutil.Git(t, root, "config", "maintenance.autoDetach", "false")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	if n := len(packs(t, root)); n < 2 {
		t.Fatalf("%d packs, want at least 2", n)
	}
}

func packs(t *testing.T, root string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(root, ".git", "objects", "pack", "*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// The fetch AgentBox makes every few minutes doesn't start a repack while
// agents build.
func TestFetchStartsNoCleanup(t *testing.T) {
	repo, _ := staleClone(t)
	cleanupDue(t, repo.Root)
	before := packs(t, repo.Root)
	if err := repo.Fetch(context.Background(), "origin", ""); err != nil {
		t.Fatal(err)
	}
	if after := packs(t, repo.Root); !slices.Equal(before, after) {
		t.Errorf("the fetch repacked: %v became %v", before, after)
	}
}

// Neither does the fast-forward of a checked-out base branch.
func TestFastForwardStartsNoCleanup(t *testing.T) {
	repo, _ := staleClone(t)
	_, up, _ := repo.BaseBranch()
	if err := repo.Fetch(context.Background(), up.Remote, ""); err != nil {
		t.Fatal(err)
	}
	cleanupDue(t, repo.Root)
	before := packs(t, repo.Root)
	if moved, err := repo.FastForward("main", up); err != nil || !moved {
		t.Fatalf("FastForward() = %v, %v", moved, err)
	}
	if after := packs(t, repo.Root); !slices.Equal(before, after) {
		t.Errorf("the fast-forward repacked: %v became %v", before, after)
	}
}

// AgentBox's deliberate gc still repacks what is due.
func TestGCAutoStillCleansUp(t *testing.T) {
	repo, err := gitrepo.Open(testutil.FixtureRepo(t, "hello-stack"))
	if err != nil {
		t.Fatal(err)
	}
	cleanupDue(t, repo.Root)
	before := packs(t, repo.Root)
	if err := repo.GCAuto(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := packs(t, repo.Root); slices.Equal(before, after) {
		t.Errorf("gc left %v as they were", after)
	}
}

// gc would run the command a repository names as gc.recentObjectsHook.
func TestGCAutoLeavesARepositoryWithAHook(t *testing.T) {
	repo, err := gitrepo.Open(testutil.FixtureRepo(t, "hello-stack"))
	if err != nil {
		t.Fatal(err)
	}
	cleanupDue(t, repo.Root)
	testutil.Git(t, repo.Root, "config", "gc.recentObjectsHook", "true")
	before := packs(t, repo.Root)
	if err := repo.GCAuto(context.Background()); err == nil {
		t.Error("GCAuto() ran gc over a gc.recentObjectsHook")
	}
	if after := packs(t, repo.Root); !slices.Equal(before, after) {
		t.Errorf("gc repacked %v into %v", before, after)
	}
}
