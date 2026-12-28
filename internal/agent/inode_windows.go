package agent

import "io/fs"

// inode is 0 on Windows, where no agent's cgroup is ever read.
func inode(fs.FileInfo) uint64 { return 0 }
