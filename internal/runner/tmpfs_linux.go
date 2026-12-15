//go:build linux

package runner

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// onTmpfs reports whether dir is on a tmpfs, as the pod's memory-backed
// emptyDir is. A dir that isn't there yet is checked where it would be made.
func onTmpfs(dir string) bool {
	var st unix.Statfs_t
	for d := dir; ; {
		if err := unix.Statfs(d, &st); err == nil {
			return st.Type == unix.TMPFS_MAGIC
		}
		parent := parentDir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}

func parentDir(d string) string { return filepath.Dir(d) }
