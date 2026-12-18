package gitrepo_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// packed-refs moves into its own folder behind a symlink, which git keeps
// through deleting and packing refs; with none yet, the symlink dangles until
// git packs one.
func TestSharePackedRefs(t *testing.T) {
	for _, packed := range []bool{true, false} {
		root := testutil.FixtureRepo(t, "hello-stack")
		testutil.Git(t, root, "branch", "keep")
		testutil.Git(t, root, "branch", "drop")
		if packed {
			testutil.Git(t, root, "pack-refs", "--all")
		}
		repo, _ := gitrepo.Open(root)
		for range 2 { // and again, once it is a symlink already
			dir, err := repo.SharePackedRefs()
			if err != nil || dir != filepath.Join(repo.GitDir, gitrepo.PackedRefsDir) {
				t.Fatalf("SharePackedRefs() = %q, %v", dir, err)
			}
		}
		link := filepath.Join(repo.GitDir, "packed-refs")
		want := filepath.Join(gitrepo.PackedRefsDir, "packed-refs")
		if got, _ := os.Readlink(link); got != want {
			t.Fatalf("packed-refs -> %q, want %q", got, want)
		}
		testutil.Git(t, root, "branch", "-D", "drop")
		testutil.Git(t, root, "pack-refs", "--all")
		if got, _ := os.Readlink(link); got != want {
			t.Errorf("after git rewrote it, packed-refs -> %q", got)
		}
		if refs := testutil.Git(t, root, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/keep\nrefs/heads/main" {
			t.Errorf("refs (packed %t) = %q", packed, refs)
		}
		if _, err := os.Stat(link + ".lock"); err == nil {
			t.Error("left git's lock behind")
		}
		if b, _ := os.ReadFile(filepath.Join(repo.GitDir, gitrepo.PackedRefsDir, "packed-refs")); !strings.Contains(string(b), "refs/heads/keep") {
			t.Errorf("the moved packed-refs:\n%s", b)
		}
	}
}

func TestWorktreeAdminDirIgnoresTheWorktreesOwnPointer(t *testing.T) {
	root := testutil.FixtureRepo(t, "hello-stack")
	repo, _ := gitrepo.Open(root)
	wt := filepath.Join(t.TempDir(), "agent-01")
	if err := repo.AddWorktree(wt, "agentbox/agent-01", "main", "test"); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(repo.GitDir, "worktrees", "agent-01")
	write(t, wt, ".git", "gitdir: "+repo.GitDir+"\n") // an agent pointing it elsewhere
	if got, err := repo.WorktreeAdminDir(wt); err != nil || got != want {
		t.Errorf("WorktreeAdminDir = %q, %v; want %q", got, err, want)
	}
	if _, err := repo.WorktreeAdminDir(t.TempDir()); err == nil {
		t.Error("a folder that is no worktree has an admin dir")
	}
}
