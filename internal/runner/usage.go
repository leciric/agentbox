//go:build linux

package runner

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agentbox/internal/runnerapi"
)

// What the pod uses: the runner samples its own cgroup every usageEvery and
// keeps the latest, which PathUsage answers. Sampling here rather than on the
// daemon's request keeps a reading to one small round trip over the hub,
// however slow the link: the daemon gets cumulative counters it measures
// rates between, and summaries (peak memory, disk, the busiest processes) it
// couldn't afford to ask for piece by piece.

const (
	usageEvery = 2 * time.Second
	// diskEvery is how often the workspace and Docker's directory are
	// measured: walking them costs far more than the cgroup's files.
	diskEvery = time.Minute
	// topProcesses is how many of the busiest processes a Usage carries.
	topProcesses = 8
)

// usageSampler is the pod's latest Usage.
type usageSampler struct {
	cgroup    string // the pod's cgroup v2 directory: /sys/fs/cgroup
	proc      string // /proc
	workspace string
	docker    string // /var/lib/docker
	limits    runnerapi.Limits
	guard     *oomGuard // the OOM kills it saw; nil reads none
	now       func() time.Time
	ticks     int64 // clock ticks a second, for /proc/<pid>/stat

	mu       sync.Mutex
	latest   runnerapi.Usage
	cpuAt    time.Time
	procCPU  map[int]uint64 // each process's utime+stime at the last sample
	diskAt   time.Time
	diskBusy bool
}

func newUsageSampler(workspace string) *usageSampler {
	return &usageSampler{
		cgroup:    "/sys/fs/cgroup",
		proc:      "/proc",
		workspace: workspace,
		docker:    "/var/lib/docker",
		limits:    limitsFromEnv(os.Getenv),
		now:       time.Now,
		ticks:     100,
		procCPU:   map[int]uint64{},
	}
}

// run samples until ctx ends.
func (u *usageSampler) run(ctx context.Context) {
	u.sample()
	t := time.NewTicker(usageEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			u.sample()
		}
	}
}

// usage is the latest sample.
func (u *usageSampler) usage() runnerapi.Usage {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.latest
	out.Top = slices.Clone(out.Top)
	if out.OOMVictim != nil {
		v := *out.OOMVictim
		out.OOMVictim = &v
	}
	return out
}

// sample takes one reading of the cgroup and the processes, and starts a
// measurement of the disk when one is due.
func (u *usageSampler) sample() {
	now := u.now()
	next := runnerapi.Usage{At: now.UTC(), EverySeconds: int(usageEvery / time.Second), Limits: u.limits}
	stat := keyed(readFile(filepath.Join(u.cgroup, "cpu.stat")))
	next.CPUUsec = stat["usage_usec"]
	next.MemoryCurrent = readInt(filepath.Join(u.cgroup, "memory.current"))
	next.MemoryPeak = readInt(filepath.Join(u.cgroup, "memory.peak"))
	next.Memory = next.MemoryCurrent
	mem := keyed(readFile(filepath.Join(u.cgroup, "memory.stat")))
	for _, k := range []string{"active_file", "inactive_file", "slab_reclaimable"} {
		next.Memory -= mem[k]
	}
	next.Memory = max(next.Memory, 0)
	next.Processes = readInt(filepath.Join(u.cgroup, "pids.current"))
	next.OOMKills, next.OOMVictim = u.guard.report()
	next.DiskRead, next.DiskWrite = ioStat(readFile(filepath.Join(u.cgroup, "io.stat")))
	next.Limits.CPULimited = cgroupLimited(readFile(filepath.Join(u.cgroup, "cpu.max")))
	next.Limits.MemoryLimited = cgroupLimited(readFile(filepath.Join(u.cgroup, "memory.max")))
	next.Limits.NodeCores = runtime.NumCPU()
	next.Limits.NodeMemory = memTotal(readFile(filepath.Join(u.proc, "meminfo")))

	u.mu.Lock()
	prev, prevAt := u.latest, u.cpuAt
	elapsed := now.Sub(prevAt)
	if !prevAt.IsZero() && elapsed > 0 && next.CPUUsec >= prev.CPUUsec {
		next.CPU = float64(next.CPUUsec-prev.CPUUsec) / float64(elapsed.Microseconds()) * 100
	}
	next.Workspace, next.Docker = prev.Workspace, prev.Docker
	procCPU := u.procCPU
	u.mu.Unlock()

	top, seen := u.topProcesses(procCPU, elapsed, !prevAt.IsZero())
	next.Top = top

	u.mu.Lock()
	u.latest, u.cpuAt, u.procCPU = next, now, seen
	due := !u.diskBusy && (u.diskAt.IsZero() || now.Sub(u.diskAt) >= diskEvery)
	if due {
		u.diskBusy, u.diskAt = true, now
	}
	u.mu.Unlock()
	if due {
		go u.measureDisk()
	}
}

func (u *usageSampler) measureDisk() {
	ws, dk := dirBytes(u.workspace), dirBytes(u.docker)
	u.mu.Lock()
	u.latest.Workspace, u.latest.Docker, u.diskBusy = ws, dk, false
	u.mu.Unlock()
}

// topProcesses reads every process in the pod, and gives the busiest: by CPU
// over the interval, then memory. seen is each one's CPU time now, for the
// next interval.
func (u *usageSampler) topProcesses(before map[int]uint64, elapsed time.Duration, rated bool) ([]runnerapi.Process, map[int]uint64) {
	entries, err := os.ReadDir(u.proc)
	seen := map[int]uint64{}
	if err != nil {
		return nil, seen
	}
	pageSize := int64(os.Getpagesize())
	var all []runnerapi.Process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(u.proc, e.Name())
		name, cpu, rssPages, ok := parseProcStat(readFile(filepath.Join(dir, "stat")))
		if !ok {
			continue
		}
		seen[pid] = cpu
		p := runnerapi.Process{PID: pid, Name: name, Memory: rssPages * pageSize}
		if prev, ok := before[pid]; ok && rated && elapsed > 0 && cpu >= prev {
			p.CPU = float64(cpu-prev) / float64(u.ticks) / elapsed.Seconds() * 100
		}
		all = append(all, p)
	}
	slices.SortFunc(all, func(a, b runnerapi.Process) int {
		// Half a core outweighs 512 MiB: what is busy now first, then what is big.
		sa, sb := a.CPU*float64(1<<30)/100+float64(a.Memory), b.CPU*float64(1<<30)/100+float64(b.Memory)
		switch {
		case sa > sb:
			return -1
		case sa < sb:
			return 1
		}
		return a.PID - b.PID
	})
	all = all[:min(len(all), topProcesses)]
	for i := range all {
		cmd := strings.TrimSpace(strings.ReplaceAll(readFile(filepath.Join(u.proc, strconv.Itoa(all[i].PID), "cmdline")), "\x00", " "))
		if len(cmd) > 200 {
			cmd = cmd[:200] + "…"
		}
		all[i].Command = cmd
	}
	return all, seen
}

// parseProcStat reads /proc/<pid>/stat: the command's name, utime+stime in
// clock ticks, and the resident set in pages.
func parseProcStat(s string) (name string, cpu uint64, rss int64, ok bool) {
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return "", 0, 0, false
	}
	name = s[open+1 : end]
	f := strings.Fields(s[end+1:])
	// After the name: state(0) ppid(1) … utime(11) stime(12) … rss(21).
	if len(f) < 22 {
		return "", 0, 0, false
	}
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	rss, _ = strconv.ParseInt(f[21], 10, 64)
	return name, ut + st, rss, true
}

// dirBytes is the disk the files under dir take, each file once however
// many links it has; 0 when dir isn't there.
func dirBytes(dir string) int64 {
	var total int64
	inodes := map[uint64]bool{}
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if ino, links, ok := inode(info); ok && links > 1 {
			if inodes[ino] {
				return nil
			}
			inodes[ino] = true
		}
		total += diskSize(info)
		return nil
	})
	return total
}

// limitsFromEnv is what the chart gives the runner through the Downward API.
func limitsFromEnv(env func(string) string) runnerapi.Limits {
	n := func(key string) int64 {
		v, _ := strconv.ParseInt(strings.TrimSpace(env(key)), 10, 64)
		return v
	}
	return runnerapi.Limits{
		Pod:           env("AGENTBOX_POD_NAME"),
		Node:          env("AGENTBOX_NODE_NAME"),
		CPURequest:    n("AGENTBOX_POD_CPU_REQUEST"),
		CPULimit:      n("AGENTBOX_POD_CPU_LIMIT"),
		MemoryRequest: n("AGENTBOX_POD_MEMORY_REQUEST"),
		MemoryLimit:   n("AGENTBOX_POD_MEMORY_LIMIT"),
	}
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readInt(path string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(readFile(path)), 10, 64)
	return n
}

// keyed reads "key value" lines.
func keyed(s string) map[string]int64 {
	out := map[string]int64{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil {
			out[k] = n
		}
	}
	return out
}

// ioStat sums io.stat's rbytes and wbytes over its devices.
func ioStat(s string) (read, write int64) {
	for _, line := range strings.Split(s, "\n") {
		for _, f := range strings.Fields(line) {
			k, v, ok := strings.Cut(f, "=")
			if !ok {
				continue
			}
			n, _ := strconv.ParseInt(v, 10, 64)
			switch k {
			case "rbytes":
				read += n
			case "wbytes":
				write += n
			}
		}
	}
	return read, write
}

// cgroupLimited says whether a cpu.max or memory.max holds a limit: "max"
// (or "max 100000") is none, and so is a file that isn't there.
func cgroupLimited(s string) bool {
	f := strings.Fields(s)
	return len(f) > 0 && f[0] != "max"
}

func memTotal(meminfo string) int64 {
	for _, line := range strings.Split(meminfo, "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				n, _ := strconv.ParseInt(f[0], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

func inode(info fs.FileInfo) (ino, links uint64, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return st.Ino, uint64(st.Nlink), true
}

// diskSize is the blocks a file takes, which a sparse file's size overstates.
func diskSize(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return info.Size()
}
