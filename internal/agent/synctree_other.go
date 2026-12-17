//go:build !linux

package agent

import (
	"io/fs"
	"os"
	"path/filepath"
)

// syncTree writes everything under dir to disk, file by file. The daemon runs
// on Linux (synctree_linux.go); this keeps the package building elsewhere.
func syncTree(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_ = f.Sync()
		return f.Close()
	})
}
