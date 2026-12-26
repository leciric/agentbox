package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PoolReadAheadKB is the read-ahead of the VM's btrfs pool, where the agents'
// machines are: the kernel's default for every other filesystem.
//
// btrfs raises its own to 4 MiB whatever its disk's is, and a page fault on a
// file reads that much around the page it wants. With memory short the kernel
// drops programs' code first, being clean, so an agent's next fault on its
// AI tool, compiler or browser read up to 4 MiB for 4 KiB, which pushed out
// more code, which faulted in turn. On a VM with twelve agents working
// (22 Dec 2026) about 90% of what it read was files it had just dropped, and
// a program's major fault read 1.1 to 3.9 MiB; with 128 KiB, about 0.1.
// Reading a big file from end to end gets slower for it, by about half.
const PoolReadAheadKB = 128

// LimitReadAhead lowers the read-ahead of the VM's btrfs filesystems to
// PoolReadAheadKB, and leaves a lower one alone. A file keeps the read-ahead
// it was opened with, so programs already running aren't helped until they
// start again. It reports what it changed, "" when nothing needed to.
func LimitReadAhead() (string, error) {
	return limitReadAhead("/", writeCgroup)
}

func limitReadAhead(root string, write func(path, value string) error) (string, error) {
	files, err := filepath.Glob(filepath.Join(root, "sys/class/bdi/btrfs-*/read_ahead_kb"))
	if err != nil {
		return "", err
	}
	var did []string
	var errs []error
	for _, file := range files {
		have, err := os.ReadFile(file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		kb, err := strconv.Atoi(strings.TrimSpace(string(have)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", file, err))
			continue
		}
		if kb <= PoolReadAheadKB {
			continue
		}
		name := filepath.Base(filepath.Dir(file))
		if err := write(file, strconv.Itoa(PoolReadAheadKB)); err != nil {
			errs = append(errs, fmt.Errorf("lowering %s's read-ahead: %w", name, err))
			continue
		}
		did = append(did, fmt.Sprintf("%s from %d to %d KiB", name, kb, PoolReadAheadKB))
	}
	return strings.Join(did, ", "), errors.Join(errs...)
}
