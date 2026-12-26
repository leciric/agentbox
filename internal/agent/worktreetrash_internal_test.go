package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A worktree with files of a machine's root in it stayed in the trash for
// good: the daemon's user couldn't delete them, and tried again at every
// destroy. What it can't delete is deleted as root, and only that.
func TestDeleteTrashedAsRootOnlyWhatItCant(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can delete anything")
	}
	ctx := context.Background()
	trash := t.TempDir()
	mine, roots := filepath.Join(trash, "mine"), filepath.Join(trash, "roots")
	locked := filepath.Join(roots, "data", "pgdata")
	for _, dir := range []string{filepath.Join(mine, "src"), locked} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// As another user's directory is to the daemon: what is in it stays.
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	var asked []string
	asRoot := func(_ context.Context, path string) error {
		asked = append(asked, path)
		if err := os.Chmod(locked, 0o755); err != nil {
			return err
		}
		return os.RemoveAll(path)
	}
	for _, dir := range []string{mine, roots} {
		if err := deleteTrashed(ctx, dir, asRoot); err != nil {
			t.Errorf("deleteTrashed(%s) = %v", filepath.Base(dir), err)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there: %v", filepath.Base(dir), err)
		}
	}
	if len(asked) != 1 || asked[0] != roots {
		t.Errorf("deleted as root: %v, want only %s", asked, roots)
	}
}

// A daemon that is stopping deletes nothing more, as root either.
func TestDeleteTrashedStopsWithTheDaemon(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := deleteTrashed(ctx, dir, func(context.Context, string) error { t.Error("deleted as root while stopping"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("deleteTrashed() = %v, want the context's", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}
