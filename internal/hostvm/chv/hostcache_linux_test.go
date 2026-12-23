package chv

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestImageCached(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.raw")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse GiB with 8 MiB written in the middle, just written and so
	// in the page cache.
	if err := f.Truncate(1 << 30); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(make([]byte, 8<<20), 512<<20); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := imageCached(path); got < 8<<20 || got > 16<<20 {
		t.Errorf("imageCached = %d, want about 8 MiB", got)
	}
	dropImageCache(path) // tmpfs keeps it; only that it doesn't fail
	if got := imageCached(filepath.Join(t.TempDir(), "none")); got != 0 {
		t.Errorf("imageCached of nothing = %d", got)
	}
	if n, ok := diskReadBytes(os.Getpid()); !ok || n > 1<<50 {
		t.Errorf("diskReadBytes of this process = %d, %v", n, ok)
	}
	if _, ok := diskReadBytes(-1); ok {
		t.Error("diskReadBytes of no process")
	}
}

// The VM's memory is a memfd that several processes map: it counts once, by
// what is allocated of it, touched by this process or not.
func TestFootprint(t *testing.T) {
	if got := rssAnon("Name:\tx\nRssAnon:\t    1904 kB\nRssFile:\t 1128 kB\n"); got != 1904<<10 {
		t.Errorf("rssAnon = %d", got)
	}
	me := []int{os.Getpid(), os.Getpid()}
	before := footprint(me)
	if before <= 0 {
		t.Fatalf("footprint of this test = %d", before)
	}
	fd, err := unix.MemfdCreate("ch_ram", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "ch_ram")
	defer func() { _ = f.Close() }()
	const size = 256 << 20
	if err := f.Truncate(2 * size); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fallocate(fd, 0, 0, size); err != nil {
		t.Fatal(err)
	}
	// The rest is the test's own memory moving, counted for both pids.
	if grew := footprint(me) - before; grew < size-(32<<20) || grew > size+(64<<20) {
		t.Errorf("a memfd with 256 MiB allocated added %d MiB", grew>>20)
	}
}
