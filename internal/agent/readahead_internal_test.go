package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLimitReadAhead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bdi := func(name string) string { return filepath.Join(root, "sys/class/bdi", name, "read_ahead_kb") }
	writeCgroupFile(t, bdi("btrfs-1"), "4096\n")
	writeCgroupFile(t, bdi("btrfs-2"), "64\n")
	writeCgroupFile(t, bdi("254:0"), "4096\n") // a disk, not a btrfs
	write := func(path, value string) error { return os.WriteFile(path, []byte(value+"\n"), 0o644) }

	did, err := limitReadAhead(root, write)
	if err != nil || did != "btrfs-1 from 4096 to 128 KiB" {
		t.Fatalf("limitReadAhead = %q, %v", did, err)
	}
	for name, want := range map[string]string{"btrfs-1": "128\n", "btrfs-2": "64\n", "254:0": "4096\n"} {
		if got, _ := os.ReadFile(bdi(name)); string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if did, err := limitReadAhead(root, write); err != nil || did != "" {
		t.Errorf("again: %q, %v; want nothing to do", did, err)
	}
	// A VM without btrfs has nothing to lower.
	if did, err := limitReadAhead(t.TempDir(), write); err != nil || did != "" {
		t.Errorf("no btrfs: %q, %v", did, err)
	}
}
