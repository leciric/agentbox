package runnerdisk

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The mounts the container came with move along, but not what is the disk's
// own, nor what comes with another.
func TestTopMounts(t *testing.T) {
	t.Parallel()
	got := topMounts([]string{
		"/", "/proc", "/proc/sys", "/dev", "/dev/shm", "/dev/pts", "/etc/hosts", "/run/agentbox/secrets", "/run/agentbox/secrets",
		"/agentbox/disk", "/agentbox/disk/files", "/workspace", "/var/lib/docker", "/tmp/x", "/homes",
	}, "/agentbox/disk")
	want := []string{"/proc", "/dev", "/etc/hosts", "/run/agentbox/secrets", "/homes"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMountPoints(t *testing.T) {
	t.Parallel()
	f := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(f, []byte("36 35 98:0 / / rw - ext4 /dev/sda rw\n37 36 98:1 /a /my\\040disk rw,noatime master:1 - ext4 /dev/sdb rw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readMounts(f); err != nil || !slices.Equal(got, []mount{{"/", "/"}, {"/a", "/my disk"}}) {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := mountPoints(f); err != nil || !slices.Equal(got, []string{"/", "/my disk"}) {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSwapOnDisk(t *testing.T) {
	t.Parallel()
	const head = "Filename\tType\tSize\tUsed\tPriority\n"
	for swaps, want := range map[string]bool{
		"": false, head: false, head + "/dev/zram0 partition 1 0 100\n": false,
		head + "/dev/zram0 partition 1 0 100\n/swapfile file 1 0 -2\n": true, head + "/dev/sda2 partition 1 0 -2\n": true,
	} {
		if got := swapOnDisk(swaps); got != want {
			t.Errorf("swapOnDisk(%q) = %v", swaps, got)
		}
	}
}
