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

// The two ways of measuring say the same of a disk image in many pieces, as a
// VM's is.
func TestImageCachedByMincoreAgrees(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.raw")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	const pieces, piece, apart = 500, 64 << 10, 1 << 20
	if err := f.Truncate(pieces * apart); err != nil {
		t.Fatal(err)
	}
	for i := range int64(pieces) {
		if _, err := f.WriteAt(make([]byte, piece), i*apart); err != nil {
			t.Fatal(err)
		}
	}
	if got := imageCachedByMincore(f); got != pieces*piece {
		t.Errorf("imageCachedByMincore = %d, want %d", got, pieces*piece)
	}
	if got := imageCached(path); got != pieces*piece {
		t.Errorf("imageCached = %d, want %d", got, pieces*piece)
	}
}

// The VM's memory is a memfd that several processes map: it counts once, by
// what is allocated of it, touched by this process or not.
func TestFootprint(t *testing.T) {
	status := "Name:\tx\nRssAnon:\t    1904 kB\nRssFile:\t 1128 kB\nRssShmem:\t       8 kB\n"
	if anon, shared := statusBytes(status, "RssAnon:"), statusBytes(status, "RssShmem:"); anon != 1904<<10 || shared != 8<<10 {
		t.Errorf("statusBytes = %d and %d", anon, shared)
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
	defer func() { _ = unix.Close(fd) }()
	const size = 256 << 20
	if err := unix.Ftruncate(fd, 2*size); err != nil {
		t.Fatal(err)
	}
	mem, err := unix.Mmap(fd, 0, 2*size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Munmap(mem) }()
	for i := 0; i < size; i += 4096 {
		mem[i] = 1
	}
	// The rest is the test's own memory moving, counted for both pids.
	if grew := footprint(me) - before; grew < size-(32<<20) || grew > size+(64<<20) {
		t.Errorf("a memfd with 256 MiB in memory, mapped by both, added %d MiB", grew>>20)
	}
	// What isn't resident isn't held: swapped out, as here by hand.
	if err := unix.Madvise(mem[:size], unix.MADV_DONTNEED); err != nil {
		t.Fatal(err)
	}
	if left := footprint(me) - before; left > 96<<20 {
		t.Errorf("%d MiB still count once none of it is resident", left>>20)
	}
}
