package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/hostos"
	"agentbox/internal/paths"
	"agentbox/internal/state"
)

// trashWorktree moves a's worktree into Paths.WorktreeTrash, so a destroy
// doesn't wait for its files to be deleted: on a Mac each one is a round trip
// through the VM's share, half a minute for a fresh worktree and minutes for
// one with a build in it. The trash is the one beside the worktrees directory
// a's worktree is in: on the VM's disk, or for an agent made before worktrees
// moved there, on the share. It reports false when it couldn't, on another
// disk say, and the worktree is deleted where it is.
func (m *Manager) trashWorktree(repo gitrepo.Repo, a state.Agent) bool {
	// git's prune drops a moved worktree's entry, but never a locked one's.
	_ = repo.UnlockWorktree(a.Worktree)
	return m.trashPath(a.Worktree, a.Project+"-"+a.Name)
}

// trashPath moves dir into the trash beside the worktrees directory it is in,
// named prefix and a timestamp, for EmptyWorktreeTrash to delete. A
// worktree's prefix is "<project>-<agent>", which restore looks for
// (trashedWorktree); anything else's starts with a dot, so it never looks
// like one. It reports false when it couldn't, and dir is where it was.
func (m *Manager) trashPath(dir, prefix string) bool {
	trash := trashFor(m.Paths, dir)
	if trash == "" {
		return false
	}
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return false
	}
	dst := filepath.Join(trash, prefix+"-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	return os.Rename(dir, dst) == nil
}

// EmptyWorktreeTrash deletes what trashWorktree moved aside, and what a
// daemon that stopped meanwhile left there, until ctx is done, and says how
// many it deleted. wait holds each one back while the shared home is short
// of files (ShareRoom).
func EmptyWorktreeTrash(ctx context.Context, p paths.Paths, wait func(ctx context.Context, what string), logf func(format string, args ...any)) (deleted int) {
	trashes, _ := p.WorktreeTrashes()
	for _, trash := range trashes {
		worktrees, _ := os.ReadDir(trash)
		for _, w := range worktrees {
			if ctx.Err() != nil {
				return deleted
			}
			wait(ctx, "deleting a destroyed agent's worktree")
			if err := deleteTrashed(ctx, filepath.Join(trash, w.Name()), removeAsRoot); err != nil {
				if ctx.Err() == nil {
					logf("Deleting a destroyed agent's worktree: %v", err)
				}
				continue
			}
			deleted++
		}
	}
	return deleted
}

// deleteTrashed deletes one worktree in the trash. What a machine's root wrote
// in it, or a database's own user in a container there, belongs to ids of that
// machine, which the daemon's user can't delete for them: asRoot does.
func deleteTrashed(ctx context.Context, path string, asRoot func(ctx context.Context, path string) error) error {
	err := removeTreeUntil(ctx, path)
	if err == nil || ctx.Err() != nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return asRoot(ctx, path)
}

// removeAsRoot deletes path as root where the daemon may use sudo, the VM's own
// daemon (hostos.Sudo); outside the VM it is the permission error it was. It crosses into
// no other file system, and follows no link. A daemon that stops leaves it to
// end by itself: it can't signal a process of root's.
func removeAsRoot(ctx context.Context, path string) error {
	if !hostos.InVM() {
		return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
	}
	cmd := hostos.Sudo(context.Background(), "rm", "-rf", "--one-file-system", "--", path)
	done := make(chan error, 1)
	go func() {
		out, err := cmd.CombinedOutput()
		if err != nil {
			err = fmt.Errorf("deleting %s as root: %w: %s", path, err, strings.TrimSpace(string(out)))
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// trashFor is the trash beside the worktrees directory that has worktree, or
// "" when it's in none of them.
func trashFor(p paths.Paths, worktree string) string {
	trashes, dirs := p.WorktreeTrashes()
	for i, dir := range dirs {
		if rel, err := filepath.Rel(dir, filepath.Clean(worktree)); err == nil && filepath.IsLocal(rel) {
			return trashes[i]
		}
	}
	return ""
}

// removeTreeUntil is os.RemoveAll that stops when ctx is done, so a daemon
// stopping doesn't wait for a whole build directory. Like RemoveAll, it
// removes before it reads: an empty directory it can't read, where a
// machine's node_modules were mounted, goes all the same.
func removeTreeUntil(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if info, lerr := os.Lstat(path); lerr != nil || !info.IsDir() {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if err := removeTreeUntil(ctx, filepath.Join(path, e.Name())); err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		return first
	}
	return os.Remove(path)
}
