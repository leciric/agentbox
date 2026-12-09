package gitrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PackedRefsDir is the folder in the .git directory that packed-refs lives in
// once SharePackedRefs has moved it.
const PackedRefsDir = "agentbox-packed"

// SharePackedRefs moves .git/packed-refs into PackedRefsDir and leaves a
// symlink to it in its place, and answers that folder.
//
// An agent's machine has the top of .git read-only, so that it can't add a
// file there that the user's own git would read (commondir, config, hooks…).
// But deleting or renaming any ref rewrites packed-refs, by creating
// packed-refs.lock beside it and renaming that over it: impossible in a
// read-only folder. git follows a symlinked packed-refs, locking and renaming
// next to its target, so with the file in a folder of its own that folder is
// all an agent needs to write to. git (and libgit2) keep the symlink when
// they rewrite the file.
//
// It takes git's own lock while it moves the file, so no git rewrites it
// meanwhile; readers see the old file or the symlink to its copy, never
// neither.
func (r Repo) SharePackedRefs() (string, error) {
	dir := filepath.Join(r.GitDir, PackedRefsDir)
	link := filepath.Join(r.GitDir, "packed-refs")
	target := filepath.Join(PackedRefsDir, "packed-refs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if t, err := os.Readlink(link); err == nil {
		if t != target {
			return "", fmt.Errorf("%s is already a symlink, to %s", link, t)
		}
		return dir, nil
	}
	unlock, err := lockFile(link + ".lock")
	if err != nil {
		return "", err
	}
	defer unlock()
	moved := filepath.Join(dir, "packed-refs")
	switch data, err := os.ReadFile(link); {
	case err == nil:
		tmp := moved + ".agentbox-tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, moved); err != nil {
			return "", err
		}
	case errors.Is(err, fs.ErrNotExist):
		// None yet: the symlink dangles until git packs a ref.
		_ = os.Remove(moved)
	default:
		return "", err
	}
	tmp := link + ".agentbox-tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dir, nil
}

// lockFile takes a git lock file, waiting a little for whoever holds it.
func lockFile(path string) (unlock func(), err error) {
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, fs.ErrExist) || wait > time.Second {
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		time.Sleep(wait)
	}
}

// WorktreeAdminDir is the folder under .git/worktrees that git keeps the
// linked worktree at path in. It is found from git's records there, not
// from the worktree's own .git file, which its agent can rewrite.
func (r Repo) WorktreeAdminDir(path string) (string, error) {
	base := filepath.Join(r.GitDir, "worktrees")
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", err
	}
	want := filepath.Join(filepath.Clean(path), ".git")
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(base, e.Name(), "gitdir"))
		if err == nil && filepath.Clean(strings.TrimSpace(string(b))) == want {
			return filepath.Join(base, e.Name()), nil
		}
	}
	return "", fmt.Errorf("git has no worktree at %s", path)
}
