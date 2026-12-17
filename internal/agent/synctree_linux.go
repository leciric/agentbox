package agent

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncTree writes everything under dir to disk: syncfs, the whole filesystem
// it is on, which costs one call however many files npm wrote.
func syncTree(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return unix.Syncfs(int(f.Fd()))
}
