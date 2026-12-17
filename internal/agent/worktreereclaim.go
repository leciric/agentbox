package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// Reclaiming disk space that nothing gives back on its own (the daemon's
// reclaim.go runs it, and Settings → Storage's Free space):
//
//   - Agentless worktrees: directories under a worktrees directory, one per
//     project and agent, with no agent behind them — left by a create that
//     failed or a destroy that was interrupted. Removed the way a destroy
//     removes a worktree (into the trash), and git's record of that worktree
//     with it, only that one: never `git worktree prune`, whose .git every
//     agent's machine shares. One whose files aren't all in a commit — HEAD,
//     or the restore snapshot its destroy kept — is never removed.
//   - Restore snapshots (keptRef) of agents removed longer ago than the
//     retention (state.SettingRestoreSnapshotDays), then `git gc --auto`.
//   - Build output (node_modules, Cargo's target/ and other installs and
//     caches a build makes again) in the worktrees of agents whose machine
//     is stopped, only from directories git ignores: never a file that is,
//     or could be, committed.

// orphanGrace is how long a directory without an agent is left alone after
// it last changed, or after an agent of its name was removed: a create or a
// destroy may be halfway through it.
const orphanGrace = time.Hour

// OrphanWorktree is a directory under a worktrees directory no agent has.
type OrphanWorktree struct {
	Project, Name, Path string
	Bytes               int64 // when measured
	// Kept says why it is left alone, "" when it can be removed.
	Kept string
}

// OrphanWorktrees finds the agentless worktrees of every project, as of
// now, measuring each when measure is set. Those it would leave alone are
// listed too, with Kept saying why; those in the grace period are not.
func (m *Manager) OrphanWorktrees(ctx context.Context, now time.Time, measure bool) ([]OrphanWorktree, error) {
	projects, err := m.Store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var out []OrphanWorktree
	for _, p := range projects {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		found, err := m.orphansOf(ctx, p, now)
		if err != nil {
			m.logf("Looking for agentless worktrees of %s: %v", p.Name, err)
			continue
		}
		out = append(out, found...)
	}
	if measure {
		for i := range out {
			out[i].Bytes, _ = dirSize(out[i].Path)
		}
	}
	return out, nil
}

func (m *Manager) orphansOf(ctx context.Context, p state.Project, now time.Time) ([]OrphanWorktree, error) {
	repo, err := gitrepo.Open(p.Root)
	if err != nil {
		return nil, err
	}
	// The rows are read after the directories are listed: a create adds its
	// row before it makes its worktree, so a directory listed has its row by
	// then.
	var dirs []string
	for _, base := range m.worktreeDirs() {
		entries, err := os.ReadDir(filepath.Join(base, p.Name))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() { // not a symlink, nor a file
				dirs = append(dirs, filepath.Join(base, p.Name, e.Name()))
			}
		}
	}
	if len(dirs) == 0 {
		return nil, nil
	}
	agents, err := m.Store.Agents(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	queued, err := m.Store.LeftoverQueue(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for _, a := range agents {
		names[a.Name] = true
		if a.Worktree != "" {
			paths[filepath.Clean(a.Worktree)] = true
		}
	}
	for _, q := range queued {
		names[q.Name] = true
	}
	var out []OrphanWorktree
	for _, dir := range dirs {
		name := filepath.Base(dir)
		if state.IsLeadName(name) || names[name] || paths[dir] {
			continue
		}
		if m.shareBusy() && m.onShare(dir) {
			continue
		}
		info, err := os.Lstat(dir)
		if err != nil || now.Sub(info.ModTime()) < orphanGrace {
			continue
		}
		if past, err := m.Store.ArchivedAgentByName(ctx, p.Name, name); err == nil && now.Sub(past.ArchivedAt) < orphanGrace {
			continue // its destroy may still be moving it
		}
		o := OrphanWorktree{Project: p.Name, Name: name, Path: dir}
		o.Kept = orphanKept(repo, dir, name)
		out = append(out, o)
	}
	return out, nil
}

// orphanKept says why the agentless worktree dir can't be removed, "" when
// nothing in it would be lost: it isn't a git worktree at all (a create that
// failed before git made it), or every file of it is in its HEAD commit or in
// the restore snapshot kept of the agent it was.
func orphanKept(repo gitrepo.Repo, dir, name string) string {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	kept := ""
	if _, err := repo.ResolveCommit(keptRef(name)); err == nil {
		kept = keptRef(name)
	}
	saved, err := gitrepo.WorktreeSaved(dir, kept)
	switch {
	case err != nil:
		return "git can't read it, so what it holds can't be told"
	case !saved:
		return "it has changes that are in no commit"
	}
	return ""
}

// worktreeDirs are the worktrees directories: Paths.Worktrees, and in a VM
// the one on the shared home agents made before.
func (m *Manager) worktreeDirs() []string {
	_, dirs := m.Paths.WorktreeTrashes()
	return slices.Compact(dirs)
}

// RemoveOrphanWorktree removes an agentless worktree OrphanWorktrees found
// removable: into the trash, as a destroy does, and git's record of it. It
// looks again first, and leaves it if an agent has it now or it isn't one
// any more.
func (m *Manager) RemoveOrphanWorktree(ctx context.Context, o OrphanWorktree) error {
	if o.Kept != "" {
		return fmt.Errorf("%s is kept: %s", o.Path, o.Kept)
	}
	p, repo, err := m.project(ctx, o.Project)
	if err != nil {
		return err
	}
	again, err := m.orphansOf(ctx, p, time.Now())
	if err != nil {
		return err
	}
	i := slices.IndexFunc(again, func(x OrphanWorktree) bool { return x.Path == o.Path })
	if i < 0 || again[i].Kept != "" {
		return fmt.Errorf("%s isn't an agentless worktree any more", o.Path)
	}
	entries := repo.WorktreeEntries(o.Path)
	if !m.trashPath(o.Path, o.Project+"-"+o.Name) {
		if err := removeTreeUntil(ctx, o.Path); err != nil {
			return err
		}
	} else if m.WorktreeTrashed != nil {
		m.WorktreeTrashed()
	}
	// Only the entries that named it before it went: one made since is a new
	// agent's.
	for _, e := range entries {
		if err := os.RemoveAll(e); err != nil {
			m.logf("Forgetting the worktree %s in git: %v", o.Path, err)
		}
	}
	return nil
}

// KeptSnapshot is a past agent's restore snapshot (keptRef) and when its agent
// was removed: its archived row's time, or the snapshot's own for one with no
// row.
type KeptSnapshot struct {
	Project, Agent, Ref string
	At                  time.Time
}

// OldRestoreSnapshots are the restore snapshots of agents removed more than
// retention before now; none when retention is 0 (kept for good).
func (m *Manager) OldRestoreSnapshots(ctx context.Context, now time.Time, retention time.Duration) ([]KeptSnapshot, error) {
	if retention <= 0 {
		return nil, nil
	}
	projects, err := m.Store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var out []KeptSnapshot
	for _, p := range projects {
		repo, err := gitrepo.Open(p.Root)
		if err != nil {
			continue
		}
		refs, err := repo.DatedRefs(keptRef(""))
		if err != nil {
			m.logf("Listing %s's restore snapshots: %v", p.Name, err)
			continue
		}
		for _, r := range refs {
			name := strings.TrimPrefix(r.Name, keptRef(""))
			if name == "" || strings.Contains(name, "/") {
				continue
			}
			if _, err := m.Store.Agent(ctx, p.Name, name); err == nil {
				continue // an agent has the name: a restore in progress, say
			}
			at := r.At
			if past, err := m.Store.ArchivedAgentByName(ctx, p.Name, name); err == nil {
				at = past.ArchivedAt
			}
			if now.Sub(at) > retention {
				out = append(out, KeptSnapshot{Project: p.Name, Agent: name, Ref: r.Name, At: at})
			}
		}
	}
	return out, nil
}

// PruneRestoreSnapshots deletes snaps, then lets git reclaim their objects
// with `git gc --auto` in each repository it deleted any in. It says how many
// it deleted.
func (m *Manager) PruneRestoreSnapshots(ctx context.Context, snaps []KeptSnapshot) int {
	deleted := 0
	repos := map[string]gitrepo.Repo{}
	for _, s := range snaps {
		_, repo, err := m.project(ctx, s.Project)
		if err != nil {
			continue
		}
		if _, err := m.Store.Agent(ctx, s.Project, s.Agent); err == nil {
			continue
		}
		if err := repo.DeleteRef(s.Ref); err != nil {
			m.logf("Deleting %s/%s's restore snapshot: %v", s.Project, s.Agent, err)
			continue
		}
		deleted++
		repos[repo.Root] = repo
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			break
		}
		if err := repo.GCAuto(); err != nil {
			m.logf("git gc --auto in %s: %v", repo.Root, err)
		}
	}
	return deleted
}

// buildOutputNames are the directories, by name, that are a build's or an
// install's output when git ignores them: made again by the next install or
// build. target is Cargo's only beside a Cargo.toml (buildoutputs.go).
var buildOutputNames = map[string]bool{
	"node_modules":  true,
	"target":        true,
	".next":         true,
	".nuxt":         true,
	".svelte-kit":   true,
	".turbo":        true,
	".parcel-cache": true,
	".gradle":       true,
	".venv":         true,
	"__pycache__":   true,
	".pytest_cache": true,
	".mypy_cache":   true,
	".ruff_cache":   true,
}

// BuildOutputDirs are worktree's build output directories, slash-separated
// and relative to it: those of buildOutputNames that git ignores. Nothing in
// them is committed or ever would be.
func BuildOutputDirs(worktree string) ([]string, error) {
	ignored, err := gitrepo.IgnoredDirs(worktree)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, dir := range ignored {
		base := path.Base(dir)
		if !buildOutputNames[base] {
			continue
		}
		if base == "target" {
			if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(path.Dir(dir)), "Cargo.toml")); err != nil {
				continue
			}
		}
		out = append(out, dir)
	}
	return out, nil
}

// BuildOutput is one build output directory of an agent's worktree.
type BuildOutput struct {
	Project, Agent string
	Dir            string // relative to the worktree, slash-separated
	Path           string
	Bytes          int64
}

// StoppedBuildOutputs are the build output directories in the worktrees of
// agents whose machines are stopped, measured, the empty ones left out (a
// mount point of a machine's node_modules on the VM's disk, say). A running
// machine's may be in use; a pool agent's worktree isn't here, and a
// project's chat's is shared by its sessions.
func (m *Manager) StoppedBuildOutputs(ctx context.Context) ([]BuildOutput, error) {
	statuses, err := m.List(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []BuildOutput
	for _, st := range statuses {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if !buildOutputsFreeable(st) || m.shareBusy() && m.onShare(st.Worktree) {
			continue
		}
		dirs, err := BuildOutputDirs(st.Worktree)
		if err != nil {
			continue
		}
		for _, dir := range dirs {
			p := filepath.Join(st.Worktree, filepath.FromSlash(dir))
			if size, err := dirSize(p); err == nil && size > 0 {
				out = append(out, BuildOutput{Project: st.Project, Agent: st.Name, Dir: dir, Path: p, Bytes: size})
			}
		}
	}
	return out, nil
}

func buildOutputsFreeable(st Status) bool {
	_, onPool := PoolOf(st.Agent)
	return !st.IsLead() && !onPool && st.Status == state.AgentReady && st.State == "stopped" && st.Worktree != ""
}

// RemoveBuildOutput deletes b, after checking again that its agent's machine
// is stopped and that git ignores it: into the trash, where it is deleted in
// the background, or in place when it can't go there.
func (m *Manager) RemoveBuildOutput(ctx context.Context, b BuildOutput) error {
	statuses, err := m.List(ctx, b.Project)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(statuses, func(st Status) bool { return st.Name == b.Agent })
	if i < 0 || !buildOutputsFreeable(statuses[i]) {
		return fmt.Errorf("%s/%s isn't stopped", b.Project, b.Agent)
	}
	st := statuses[i]
	dirs, err := BuildOutputDirs(st.Worktree)
	if err != nil {
		return err
	}
	if !slices.Contains(dirs, b.Dir) || filepath.Join(st.Worktree, filepath.FromSlash(b.Dir)) != b.Path {
		return fmt.Errorf("%s isn't build output any more", b.Path)
	}
	if m.trashPath(b.Path, ".build-"+b.Project+"-"+b.Agent) {
		if m.WorktreeTrashed != nil {
			m.WorktreeTrashed()
		}
		return nil
	}
	return removeTreeUntil(ctx, b.Path)
}
