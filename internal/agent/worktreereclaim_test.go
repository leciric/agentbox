package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// age sets path's modification time back, past the sweep's grace period.
func age(t *testing.T, path string, by time.Duration) {
	t.Helper()
	old := time.Now().Add(-by)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// The sweep of agentless worktrees, in a worktrees directory that holds a
// live agent's, the project's chat's, a clean orphan, an orphan git never
// made, an orphan with uncommitted work and one made a minute ago: only the
// first two orphans go, into the trash, with git's record of the one git
// knew and nobody else's.
func TestOrphanWorktreesSweep(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  list) echo '[]' ;;
esac`))
	ctx := context.Background()
	live := destroyFixture(t, f) // agent-01, with a row

	lead := f.m.Paths.Worktree("hello-stack", state.LeadName)
	if err := f.repo.AddWorktreeDetached(lead, "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	clean := f.m.Paths.Worktree("hello-stack", "agent-02")
	if err := f.repo.AddWorktree(clean, "agentbox/agent-02", "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	notGit := f.m.Paths.Worktree("hello-stack", "agent-03")
	if err := os.MkdirAll(filepath.Join(notGit, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	dirty := f.m.Paths.Worktree("hello-stack", "agent-04")
	if err := f.repo.AddWorktree(dirty, "agentbox/agent-04", "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirty, "work.txt"), []byte("in no commit"), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh := f.m.Paths.Worktree("hello-stack", "agent-05")
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{live.Worktree, lead, clean, notGit, dirty} {
		age(t, dir, 2*time.Hour)
	}
	liveEntries := f.repo.WorktreeEntries(live.Worktree)
	cleanEntries := f.repo.WorktreeEntries(clean)
	if len(liveEntries) != 1 || len(cleanEntries) != 1 {
		t.Fatalf("git's records: live %v, clean %v; want one each", liveEntries, cleanEntries)
	}

	orphans, err := f.m.OrphanWorktrees(ctx, time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]agent.OrphanWorktree{}
	for _, o := range orphans {
		got[o.Name] = o
	}
	if len(got) != 3 {
		t.Fatalf("OrphanWorktrees() = %+v, want agent-02, agent-03 and agent-04", orphans)
	}
	if got["agent-02"].Kept != "" || got["agent-03"].Kept != "" {
		t.Errorf("clean orphans are kept: %+v", orphans)
	}
	if got["agent-04"].Kept == "" {
		t.Errorf("the orphan with uncommitted work would be removed: %+v", got["agent-04"])
	}

	trashed := 0
	f.m.WorktreeTrashed = func() { trashed++ }
	for _, o := range orphans {
		err := f.m.RemoveOrphanWorktree(ctx, o)
		if (err == nil) != (o.Kept == "") {
			t.Errorf("RemoveOrphanWorktree(%s) = %v (kept %q)", o.Name, err, o.Kept)
		}
	}
	for _, gone := range []string{clean, notGit} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	for _, stays := range []string{live.Worktree, lead, dirty, fresh} {
		if _, err := os.Stat(stays); err != nil {
			t.Errorf("%s went: %v", stays, err)
		}
	}
	if trashed != 2 {
		t.Errorf("trashed %d times, want 2", trashed)
	}
	if entries, _ := os.ReadDir(f.m.Paths.WorktreeTrash()); len(entries) != 2 {
		t.Errorf("trash holds %d entries, want 2", len(entries))
	}
	if _, err := os.Stat(cleanEntries[0]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("git still records the removed worktree: %v", err)
	}
	if !slices.Equal(f.repo.WorktreeEntries(live.Worktree), liveEntries) || !f.repo.HasWorktree(live.Worktree) || !f.repo.HasWorktree(lead) {
		t.Error("git's record of the live agent's or the chat's worktree changed")
	}
	if !f.repo.BranchExists("agentbox/agent-02") {
		t.Error("the removed worktree's branch went with it")
	}
}

// An orphan whose uncommitted work is exactly what its destroy kept for a
// restore can go: nothing in it is only there.
func TestOrphanWorktreeWithItsWorkKept(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  list) echo '[]' ;;
esac`))
	dir := f.m.Paths.Worktree("hello-stack", "agent-07")
	if err := f.repo.AddWorktree(dir, "agentbox/agent-07", "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitrepo.SnapshotWorktree(dir, "refs/agentbox/archived/agent-07", "wip"); err != nil {
		t.Fatal(err)
	}
	age(t, dir, 2*time.Hour)
	orphans, err := f.m.OrphanWorktrees(context.Background(), time.Now(), false)
	if err != nil || len(orphans) != 1 || orphans[0].Kept != "" {
		t.Fatalf("OrphanWorktrees() = %+v, %v; want agent-07, removable", orphans, err)
	}
}

// Restore snapshots of agents removed longer ago than the retention are
// listed, and deleted; a newer one, and a live agent's name, stay.
func TestOldRestoreSnapshots(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  list) echo '[]' ;;
esac`))
	ctx := context.Background()
	now := time.Now()
	for name, removed := range map[string]time.Duration{"agent-old": 40 * 24 * time.Hour, "agent-new": 24 * time.Hour} {
		a := state.Agent{Project: "hello-stack", Name: name, Instance: "ab-" + name, CreatedAt: now.Add(-removed - time.Hour), Status: state.AgentReady}
		if err := f.st.ArchiveAgent(ctx, a, "", state.ArchivedPR{}, now.Add(-removed)); err != nil {
			t.Fatal(err)
		}
		testutil.Git(t, f.repo.Root, "update-ref", "refs/agentbox/archived/"+name, "HEAD")
	}
	live := destroyFixture(t, f)
	testutil.Git(t, f.repo.Root, "update-ref", "refs/agentbox/archived/"+live.Name, "HEAD")

	snaps, err := f.m.OldRestoreSnapshots(ctx, now, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || snaps[0].Agent != "agent-old" {
		t.Fatalf("OldRestoreSnapshots() = %+v, want agent-old's alone", snaps)
	}
	if none, _ := f.m.OldRestoreSnapshots(ctx, now, 0); len(none) != 0 {
		t.Errorf("a retention of 0 keeps them for good, got %+v", none)
	}
	if n := f.m.PruneRestoreSnapshots(ctx, snaps); n != 1 {
		t.Fatalf("PruneRestoreSnapshots() = %d, want 1", n)
	}
	refs, _ := f.repo.Refs("refs/agentbox/archived/")
	if !slices.Equal(refs, []string{"refs/agentbox/archived/agent-01", "refs/agentbox/archived/agent-new"}) {
		t.Errorf("refs left = %v", refs)
	}
}

// Build output is what git ignores among the names known to be one: never a
// tracked file, nor a target/ with no Cargo.toml beside it.
func TestBuildOutputDirs(t *testing.T) {
	f := setup(t, fakeIncus(t, `case "$1" in
  list) echo '[]' ;;
esac`))
	dir := f.m.Paths.Worktree("hello-stack", "agent-08")
	if err := f.repo.AddWorktree(dir, "agentbox/agent-08", "HEAD", "test"); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "node_modules/\ntarget/\n")
	write("web/node_modules/x/index.js", "x")
	write("crate/Cargo.toml", "[package]")
	write("crate/target/debug/out", "bin")
	write("docs/target/notes.md", "ignored, but no Cargo.toml: not build output")
	write("src/node_modules.md", "a source file")
	got, err := agent.BuildOutputDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"crate/target", "web/node_modules"}; !slices.Equal(got, want) {
		t.Errorf("BuildOutputDirs() = %v, want %v", got, want)
	}
}
