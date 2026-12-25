package agent

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/hostos"
)

// A cap on what one agent keeps writing to the disk (internal/daemon/
// diskcap.go). A weight (ioweight.go) shares one disk, and the VM's two are
// files on the same one of the user's computer: on 24 Dec 2026 one agent's
// benchmark, three dd writers with fsync, wrote 1.46 TB to the agents' disk,
// 118 MB/s for three and a half hours, and saves of the state database, on
// the other, waited up to 15 s. Many SSDs slow to that once their fast cache
// is full, and then every fsync on them waits, whoever's it is.
//
// So each agent has a budget (DiskBudget): DiskBurst at the disk's full
// speed, filling again at DiskRate, which is what it is held to once the
// budget is spent. Builds and installs fit in the burst.
//
// It is held to it by pausing the processes that write, in turns
// (WriterHold), and not by io.max: on btrfs an fsync writes the log every
// subvolume shares, and the kernel (6.12) queues that behind the capped
// agent's own data, with every other agent's fsync waiting on it. In a lab on
// the VM's kernel, three writers held to 10 MiB/s with 12 MiB waiting, a 4 KiB
// fsync outside the cap took, at 95% and at most:
//
//	no writers           5 ms      8 ms
//	io.max             807 ms  1,826 ms
//	paused in turns     40 ms    362 ms
//
// A ceiling of that kind froze the user's computer in September (legacy.go).
// A process frozen by its cgroup has left the kernel and holds nothing there.
const (
	// DiskBurst is what an agent may write as fast as the disk takes it.
	DiskBurst = int64(24) << 30
	// DiskRate is what it may write a second from then on, and how fast its
	// burst comes back: 13 minutes for all of it.
	DiskRate = int64(32) << 20
	// DiskStalledBurst is its burst while the daemon waits for the disk
	// (OwnDiskStall), for the agent that has written the most.
	DiskStalledBurst = int64(4) << 30
	// diskDebt is the most it can be over by, 10 s of DiskRate: the longest
	// its writers are paused at a time. What the kernel still had to write
	// for them when they were paused counts, and can be more.
	diskDebt = 10 * DiskRate
	// writerLeast is what a process has written, with the children it waited
	// for, to be one of the agent's writers.
	writerLeast = int64(64) << 20
	// writersCgroup names the cgroup writers are paused in that share theirs
	// with what must keep running, beside the machine's own and its runs'.
	writersCgroup = "agentbox.writers"
)

// DiskBudget is what an agent may still write at full speed.
type DiskBudget struct {
	// Left is what is left of it; under 0, its writers wait.
	Left    int64
	written int64
	at      time.Time
}

// Look counts what an agent has written by now, written bytes in all, and
// says how fast it wrote since the last look, in bytes a second. A machine
// that started again counts from 0.
func (b *DiskBudget) Look(written int64, now time.Time) (rate int64) {
	if b.at.IsZero() || written < b.written {
		if b.at.IsZero() {
			b.Left = DiskBurst
		}
		b.written, b.at = written, now
		return 0
	}
	span := now.Sub(b.at).Seconds()
	if span <= 0 {
		return 0
	}
	wrote := written - b.written
	b.Left = max(min(b.Left+int64(span*float64(DiskRate)), DiskBurst)-wrote, -diskDebt)
	b.written, b.at = written, now
	return int64(float64(wrote) / span)
}

// DiskWritten is what each agent's machine in the agents' cgroup has written
// to the disk so far, by instance. From the cgroups alone: neither the
// database nor Incus is asked, which are what a busy disk holds up.
func DiskWritten() map[string]int64 { return diskWritten(AgentsDir, sysRoot) }

func diskWritten(agents, sys string) map[string]int64 {
	const payload = "lxc.payload."
	out := map[string]int64{}
	entries, err := os.ReadDir(agents)
	if err != nil {
		return out
	}
	for _, e := range entries {
		instance, ok := strings.CutPrefix(e.Name(), payload)
		if !ok || !e.IsDir() {
			continue
		}
		if io, ok := cgroupIO(filepath.Join(agents, e.Name()), sys); ok {
			out[instance] = int64(io.write)
		}
	}
	return out
}

// OwnDiskStall is the share of the last 10 seconds, in percent, some task of
// this process's cgroup waited for the disk: the daemon's own, once it has a
// scope (AdoptDaemon). 0 when it can't be read.
func OwnDiskStall() float64 {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			return someAvg10(readString(filepath.Join(cgroupRoot, path, "io.pressure")))
		}
	}
	return 0
}

// someAvg10 reads "some avg10" from a pressure file.
func someAvg10(psi string) float64 {
	for _, line := range strings.Split(psi, "\n") {
		if rest, ok := strings.CutPrefix(line, "some avg10="); ok {
			v, _, _ := strings.Cut(rest, " ")
			f, _ := strconv.ParseFloat(v, 64)
			return f
		}
	}
	return 0
}

// WriterHold is an agent's writers, kept where they can be paused together.
// Its chat isn't among them: the AI tool, its adapter and MCP servers and
// what those run under are never paused (markKept).
type WriterHold struct {
	machine string
	proc    string
	write   func(path, value string) error
	written func(pids []int) map[int]int64
	own     func(dir string)

	paused bool
	// groups are the cgroups paused where they are, as all in them is a
	// writer's.
	groups []string
	// moved is where each process moved into writersCgroup came from.
	moved map[int]string
}

// HoldWriters is an agent's machine's WriterHold, with nothing in it before
// its first Find.
func HoldWriters(instance string) *WriterHold {
	return &WriterHold{
		machine: agentCgroup(cgroupRoot, instance), proc: "/proc",
		write: writeCgroup, written: processesWritten, own: ownFreezer, moved: map[int]string{},
	}
}

// Find adds the machine's writers it doesn't hold yet, each with everything
// it runs under short of the chat and everything started from there, and says
// how many processes it holds. A cgroup with nothing else in it is paused
// where it is; otherwise they are moved into one of their own.
func (h *WriterHold) Find() (int, error) {
	procs, err := machineProcs(h.machine, h.proc, true)
	if err != nil {
		return 0, err
	}
	for _, p := range procs {
		if p.Name == "sudo" {
			// Kept for what it runs, not for itself: a loop of `sudo dd` is
			// held with its shell. One that runs the chat still is kept.
			p.Name = ""
		}
	}
	markKept(procs)
	var pids []int
	for pid, p := range procs {
		if !p.keep && filepath.Base(p.dir) != idleCgroup {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	// top is the first of a process's line that isn't the chat's or the
	// machine's: the shell of a loop rather than the dd it is at now.
	top := func(p *idleProc) *idleProc {
		for range len(procs) {
			parent := procs[p.ppid]
			if parent == nil || parent.keep {
				break
			}
			p = parent
		}
		return p
	}
	tops := map[*idleProc]bool{}
	for pid, n := range h.written(pids) {
		if p := procs[pid]; p != nil && n >= writerLeast {
			tops[top(p)] = true
		}
	}
	mine := filepath.Join(h.machine, writersCgroup)
	held := func(dir string) bool {
		return dir == mine || slices.ContainsFunc(h.groups, func(g string) bool { return dir == g || strings.HasPrefix(dir, g+"/") })
	}
	// others are the cgroups that hold, themselves or below, a process that
	// isn't a writer's: pausing one would pause that too.
	others := map[string]bool{h.machine: true}
	var add []*idleProc
	n := 0
	for pid, p := range procs {
		if slices.Contains(pids, pid) && tops[top(p)] {
			n++
			if !held(p.dir) {
				add = append(add, p)
			}
			continue
		}
		for dir := p.dir; dir != h.machine && strings.HasPrefix(dir, h.machine); dir = filepath.Dir(dir) {
			others[dir] = true
		}
	}
	slices.SortFunc(add, func(a, b *idleProc) int { return a.PID - b.PID })
	var errs []error
	for _, p := range add {
		if held(p.dir) {
			continue // with one before it
		}
		if !others[p.dir] {
			h.own(p.dir)
			if err := h.write(filepath.Join(p.dir, "cgroup.freeze"), flag(h.paused)); err == nil {
				h.groups = append(h.groups, p.dir)
				continue
			}
		}
		if err := makeCgroup(mine); err != nil {
			errs = append(errs, err)
			continue
		}
		if len(h.moved) == 0 {
			if err := h.write(filepath.Join(mine, "cgroup.freeze"), flag(h.paused)); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if h.write(filepath.Join(mine, "cgroup.procs"), strconv.Itoa(p.PID)) == nil {
			h.moved[p.PID] = p.dir
		}
	}
	return n, errors.Join(errs...)
}

func flag(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// Pause pauses the writers held, or has them go on.
func (h *WriterHold) Pause(on bool) error {
	h.paused = on
	// writersCgroup too when nothing was moved into it: a daemon before this
	// one may have left writers there.
	dirs := append(slices.Clone(h.groups), filepath.Join(h.machine, writersCgroup))
	var errs []error
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil {
			continue // its processes ended, or the machine did
		}
		errs = append(errs, h.write(filepath.Join(dir, "cgroup.freeze"), flag(on)))
	}
	return errors.Join(errs...)
}

// Release has every writer go on, and puts back those it moved; what they
// started since goes with them.
func (h *WriterHold) Release() error {
	err := h.Pause(false)
	if len(h.moved) == 0 {
		return err
	}
	mine := filepath.Join(h.machine, writersCgroup)
	home := h.moved[slices.Min(slices.Collect(maps.Keys(h.moved)))]
	for range 3 { // what starts while it is emptied
		pids := strings.Fields(readString(filepath.Join(mine, "cgroup.procs")))
		if len(pids) == 0 {
			break
		}
		for _, f := range pids {
			pid, _ := strconv.Atoi(f)
			dir := h.moved[pid]
			if dir == "" {
				dir = home
			}
			_ = h.write(filepath.Join(dir, "cgroup.procs"), f) // it ended, or its cgroup did
		}
	}
	h.moved = map[int]string{}
	if !cgroupPopulated(mine) {
		_ = removeCgroup(mine)
	}
	return err
}

// ReleaseLeftWriters has everything a daemon before this one left paused in
// an agent's machine go on: its writers, wherever they were paused, and with
// them what idle reclaim froze, which nothing else would wake.
func ReleaseLeftWriters(instance string) error {
	_, err := ThawRuns(instance)
	return errors.Join(err, ThawIdle(instance, nil))
}

// ownFreezer gives a cgroup's freezer to the daemon's user, as makeCgroup
// does, so pausing it needs no sudo, which a busy disk makes slow. Without it
// writeCgroup falls back to sudo.
func ownFreezer(dir string) {
	if hostos.MayWrite(dir) == nil && hostos.InVM() && os.Geteuid() != 0 {
		_ = sudo("chown", "", strconv.Itoa(os.Getuid()), filepath.Join(dir, "cgroup.freeze"))
	}
}

// processesWritten is what each of pids has written so far, with the
// children it has waited for. /proc/<pid>/io is only its user's to read, and
// the machines' users aren't the daemon's.
func processesWritten(pids []int) map[int]int64 {
	if len(pids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"grep", "-sH", "^write_bytes:"}
	for _, pid := range pids {
		args = append(args, "/proc/"+strconv.Itoa(pid)+"/io")
	}
	out, _ := hostos.Sudo(ctx, args...).Output() // fails when any has ended
	return parseWritten(string(out))
}

// parseWritten reads grep's "/proc/<pid>/io:write_bytes: <n>" lines.
func parseWritten(out string) map[int]int64 {
	written := map[int]int64{}
	for _, line := range strings.Split(out, "\n") {
		path, n, ok := strings.Cut(line, ":write_bytes: ")
		pid, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, "/proc/"), "/io"))
		if !ok || err != nil {
			continue
		}
		written[pid], _ = strconv.ParseInt(strings.TrimSpace(n), 10, 64)
	}
	return written
}
