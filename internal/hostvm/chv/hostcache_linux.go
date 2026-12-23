package chv

import (
	"os"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// imageCached is how much of the file at path is in the host's page cache:
// what the host keeps of the VM's disks, which it caches for the guest
// (supervisor_procs.go). It looks only at the file's data, not its holes, a GiB at a time.
func imageCached(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return 0
	}
	fd, size := int(f.Fd()), fi.Size()
	page := int64(os.Getpagesize())
	const chunk = 1 << 30
	vec := make([]byte, chunk/page)
	var cached int64
	for off := int64(0); off < size; {
		data, err := unix.Seek(fd, off, unix.SEEK_DATA)
		if err != nil {
			break // ENXIO: no data past off
		}
		hole, err := unix.Seek(fd, data, unix.SEEK_HOLE)
		if err != nil {
			hole = size
		}
		for at := data / page * page; at < hole; at += chunk {
			n := min(chunk, hole-at)
			m, err := unix.Mmap(fd, at, int(n), unix.PROT_READ, unix.MAP_SHARED)
			if err != nil {
				return cached
			}
			v := vec[:(n+page-1)/page]
			if _, _, errno := unix.Syscall(unix.SYS_MINCORE, uintptr(unsafe.Pointer(&m[0])), uintptr(len(m)), uintptr(unsafe.Pointer(&v[0]))); errno == 0 {
				for _, b := range v {
					cached += int64(b&1) * page
				}
			}
			_ = unix.Munmap(m)
		}
		off = hole
	}
	return cached
}

// dropImageCache asks the host to drop what it caches of the file at path.
// Only clean pages go; what the VM wrote and the host hasn't yet stays until
// it's written back.
func dropImageCache(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}

// hostMemSample is the host's own memory: its MemTotal and MemAvailable,
// and the share of the last 10 s some task stalled on memory (PSI "some
// avg10"), in percent.
func hostMemSample() (total, available int64, pressure float64) {
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for line := range strings.Lines(string(b)) {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				total = kb << 10
			case "MemAvailable:":
				available = kb << 10
			}
		}
	}
	if b, err := os.ReadFile("/proc/pressure/memory"); err == nil {
		pressure = psiSome(string(b))
	}
	return total, available, pressure
}

// diskReadBytes is what process pid has read from storage rather than the
// page cache (read_bytes in /proc/<pid>/io), and whether it could be read.
func diskReadBytes(pid int) (uint64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/io")
	if err != nil {
		return 0, false
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "read_bytes:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// footprint is what the processes pids hold of the host's memory together:
// their anonymous memory, and the memfds they have open, each once. The VM's
// memory is a few memfds that Cloud Hypervisor, virtiofsd, passt and crosvm
// all map, so adding up their resident sizes counts it up to four times.
//
// It never reads their smaps_rollup, which has the same numbers: that walks
// the page tables of the VM's whole memory with Cloud Hypervisor's mmap_lock
// held, 230 to 350 ms for 20 GiB, and its disk threads, which map and unmap a
// buffer for a request, wait for that lock. On 2026-12-23 that stopped every
// disk of the VM twice a second.
func footprint(pids []int) int64 {
	type file struct{ dev, ino uint64 }
	seen := map[file]bool{}
	var total int64
	for _, pid := range pids {
		dir := "/proc/" + strconv.Itoa(pid)
		if b, err := os.ReadFile(dir + "/status"); err == nil {
			total += rssAnon(string(b))
		}
		// Not every one lets its files be looked at (passt); Cloud
		// Hypervisor, which has the VM's memory, does.
		fds, _ := os.ReadDir(dir + "/fd")
		for _, fd := range fds {
			path := dir + "/fd/" + fd.Name()
			if to, err := os.Readlink(path); err != nil || !strings.HasPrefix(to, "/memfd:") {
				continue
			}
			var st unix.Stat_t
			if unix.Stat(path, &st) != nil || seen[file{st.Dev, st.Ino}] {
				continue
			}
			seen[file{st.Dev, st.Ino}] = true
			total += st.Blocks * 512
		}
	}
	return total
}

// rssAnon is the anonymous memory a /proc/<pid>/status says is resident.
func rssAnon(status string) int64 {
	for line := range strings.Lines(status) {
		if v, ok := strings.CutPrefix(line, "RssAnon:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return kb << 10
		}
	}
	return 0
}
