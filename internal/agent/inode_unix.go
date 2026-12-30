//go:build !windows

package agent

import (
	"io/fs"
	"syscall"
)

// inode is a file's inode, 0 when the system doesn't say.
func inode(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
