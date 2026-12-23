package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agentbox/internal/hostos"
)

// An agent's memory fails fast: its machine's cgroup gets a hard memory.max,
// so a process that outgrows it is killed (and the agent told,
// internal/daemon/pressure.go), with a memory.high a little below it
// (MemoryHighMargin) where its file cache is reclaimed first. The limit is a share of the VM (AgentMemoryShare, half
// unless the user chose): one runaway build is killed inside its own machine
// while the daemon, Incus and the other agents keep the rest. It was the VM
// less an eighth, which let one agent building Rust take 16 of an 18 GiB VM:
// the VM swapped to its disk, Incus stopped answering and the host froze. How
// many agents' heavy commands run at once is the daemon's, from the VM's
// measured pressure (package pressure), not this.
//
// The cgroups are root's, made by Incus as each machine starts. In AgentBox's
// VM the daemon may use sudo (as incuswatch.go does), so a write goes through
// `sudo -n` when the daemon can't make it itself. Incus's limits.memory would
// set memory.max too, but DropOldLimits takes that key off every machine,
// and it doesn't follow the VM as it grows; this is written live.

// The share of the VM one agent may have, in percent: DefaultAgentMemoryShare
// unless the user chose (Settings.AgentMemoryShare), from MinAgentMemoryShare
// to MaxAgentMemoryShare. Above 90% one agent can again starve the daemon and
// Incus; under 10% a 4 GiB VM's agent couldn't run a compiler.
const (
	DefaultAgentMemoryShare = 50
	MinAgentMemoryShare     = 10
	MaxAgentMemoryShare     = 90
)

// MemoryLimit is memory.max for an agent in a VM of total bytes: share percent
// of it (DefaultAgentMemoryShare for 0, and kept from MinAgentMemoryShare to
// MaxAgentMemoryShare). total is the most the VM may grow to, not what it
// was granted so far (HostMemory), so the limit follows the VM as its cap
// changes without killing a build the VM is still growing for. 0 (none) when
// total isn't known.
func MemoryLimit(total int64, share int) int64 {
	if total <= 0 {
		return 0
	}
	if share == 0 {
		share = DefaultAgentMemoryShare
	}
	share = min(max(share, MinAgentMemoryShare), MaxAgentMemoryShare)
	return total / 100 * int64(share)
}

// MemoryHighMargin is how far below its memory.max an agent's machine's
// memory.high sits, for a machine limited to limit: a sixteenth of it, from
// 256 MiB to 1 GiB, and never more than a quarter of a small one's.
//
// With no memory.high (it was "max" until 2 Dec 2026) a machine ran flat out
// to its memory.max, where the kernel reclaims its file cache only as each
// allocation fails, inside that allocation, and kills when one reclaim
// finds nothing. With one, a machine past it has its cache reclaimed and its
// allocating tasks slowed while it still has the margin to allocate from, so
// a build's burst lands in the margin rather than on the OOM killer, and the
// daemon's thrash watch (thrash.go), which looks every 2 s and acts after 6,
// gets to see a machine that only holds what it can't give back before the
// kernel does. The margin is what that takes and no more, as it is memory a
// machine is slowed for using: 256 MiB is a compiler or a test binary
// starting, several times the kernel's own reclaim batches; a sixteenth
// keeps it in proportion (512 MiB of 8 GiB); past 1 GiB it would only cost.
func MemoryHighMargin(limit int64) int64 {
	if limit <= 0 {
		return 0
	}
	return min(max(limit/16, 256<<20), 1<<30, limit/4)
}

// MemoryHigh is memory.high for an agent's machine whose memory.max is
// limit: limit less MemoryHighMargin, 0 (none) for no limit.
func MemoryHigh(limit int64) int64 {
	if limit <= 0 {
		return 0
	}
	return limit - MemoryHighMargin(limit)
}

// SetMemoryLimit sets an agent's machine's memory.max to limit (0 for none,
// "max") and its memory.high to MemoryHigh below it, so both follow the VM
// as its size changes (the daemon calls this every few seconds). It writes
// only what changes, and does nothing for a machine whose cgroup isn't
// there: stopped, or not on cgroup2.
func SetMemoryLimit(instance string, limit int64) error {
	return setMemoryLimit(agentCgroup(cgroupRoot, instance), limit, writeCgroup)
}

func setMemoryLimit(dir string, limit int64, write func(path, value string) error) error {
	if err := setCgroupLimit(dir, "memory.max", limit, write); err != nil {
		return err
	}
	return setCgroupLimit(dir, "memory.high", MemoryHigh(limit), write)
}

func setCgroupLimit(dir, file string, limit int64, write func(path, value string) error) error {
	path := filepath.Join(dir, file)
	have, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	want := "max"
	if limit > 0 {
		// The kernel keeps memory limits in whole pages.
		want = strconv.FormatInt(limit/4096*4096, 10)
	}
	if strings.TrimSpace(string(have)) == want {
		return nil
	}
	return write(path, want)
}

// MemoryCounts is what an agent's cgroup says about running out of memory.
type MemoryCounts struct {
	// Kills is how many of its processes were killed for memory, whoever
	// ran out: its own memory.max, or the VM (memory.events' oom_kill).
	Kills int64
	// OwnLimit is how many times it reached its own memory.max with nothing
	// left to reclaim (memory.events.local's oom): kills since then that
	// were for its limit, not the VM's.
	OwnLimit int64
	// Limit is its memory.max, 0 for none.
	Limit int64
	// Nested is each cgroup below the machine's (a container's --memory, a
	// systemd slice) that has a memory.max of its own, by path from the
	// machine's cgroup, with how many times it reached that limit. A kill
	// there is for that limit, not the machine's or the VM's.
	Nested map[string]NestedLimit
}

// NestedLimit is a cgroup inside an agent's machine with a memory limit.
type NestedLimit struct {
	// Limit is its memory.max.
	Limit int64
	// Reached is its memory.events.local oom count.
	Reached int64
}

// MemoryEvents reads an agent's machine's MemoryCounts; ok is false when its
// cgroup isn't there.
func MemoryEvents(instance string) (MemoryCounts, bool) {
	return memoryEvents(agentCgroup(cgroupRoot, instance))
}

func memoryEvents(dir string) (MemoryCounts, bool) {
	var out MemoryCounts
	b, err := os.ReadFile(filepath.Join(dir, "memory.events"))
	if err != nil {
		return out, false
	}
	out.Kills = eventCount(b, "oom_kill")
	if b, err := os.ReadFile(filepath.Join(dir, "memory.events.local")); err == nil {
		out.OwnLimit = eventCount(b, "oom")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "memory.max")); err == nil {
		out.Limit, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	out.Nested = nestedLimits(dir)
	return out, true
}

// nestedLimits finds the cgroups below dir that have a memory.max.
func nestedLimits(dir string) map[string]NestedLimit {
	var out map[string]NestedLimit
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == dir {
			return nil
		}
		b, err := os.ReadFile(filepath.Join(path, "memory.max"))
		if err != nil {
			return nil
		}
		limit, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || limit <= 0 { // "max": no limit
			return nil
		}
		var reached int64
		if b, err := os.ReadFile(filepath.Join(path, "memory.events.local")); err == nil {
			reached = eventCount(b, "oom")
		}
		rel, _ := filepath.Rel(dir, path)
		if out == nil {
			out = map[string]NestedLimit{}
		}
		out[rel] = NestedLimit{Limit: limit, Reached: reached}
		return nil
	})
	return out
}

// eventCount is one count of a memory.events file.
func eventCount(file []byte, name string) int64 {
	for _, line := range strings.Split(string(file), "\n") {
		if v, found := strings.CutPrefix(line, name+" "); found {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

// OOMVictim is a process the kernel killed for its cgroup's memory.max.
type OOMVictim struct {
	Name string
	PID  int
	RSS  int64 // bytes: its anonymous, file and shared memory together
}

// LastOOMVictim finds, in the kernel's log, the last process killed for the
// memory.max of the agent's machine; ok is false when the log can't be read
// or says nothing about it.
func LastOOMVictim(instance string) (OOMVictim, bool) {
	log, err := kernelLog()
	if err != nil {
		return OOMVictim{}, false
	}
	return lastOOMVictim(log, instance)
}

// kernelLog is the end of the kernel's log: dmesg, through sudo when it's
// restricted.
func kernelLog() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dmesg").Output()
	if err == nil {
		return out, nil
	}
	if !hostos.InVM() {
		return nil, err
	}
	return hostos.Sudo(ctx, "dmesg").Output()
}

var (
	oomLine    = regexp.MustCompile(`oom-kill:.*task_memcg=([^,\s]+)`)
	killedLine = regexp.MustCompile(`Killed process (\d+) \(([^)]*)\).*?anon-rss:(\d+)kB, file-rss:(\d+)kB, shmem-rss:(\d+)kB`)
)

// lastOOMVictim reads a kernel log for the last kill of a process in the
// cgroup of the instance (its own, or one under it), whatever ran out: the
// "oom-kill:" line names the process's cgroup, and the "Killed process" line
// after it the process.
func lastOOMVictim(log []byte, instance string) (OOMVictim, bool) {
	var out OOMVictim
	found, ours := false, false
	sc := bufio.NewScanner(bytes.NewReader(log))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := oomLine.FindStringSubmatch(line); m != nil {
			cg := m[1]
			ours = strings.Contains(cg, "/lxc.payload."+instance) && (strings.HasSuffix(cg, "/lxc.payload."+instance) || strings.Contains(cg, "/lxc.payload."+instance+"/"))
			continue
		}
		if m := killedLine.FindStringSubmatch(line); m != nil && ours {
			pid, _ := strconv.Atoi(m[1])
			var kb int64
			for _, s := range m[3:] {
				n, _ := strconv.ParseInt(s, 10, 64)
				kb += n
			}
			out, found, ours = OOMVictim{Name: m[2], PID: pid, RSS: kb << 10}, true, false
		}
	}
	return out, found
}

// Runs: an agent's heavy commands, each in a cgroup of its own under its
// machine's, so the daemon can pause one (freeze it) and push its memory out
// to swap without stopping the agent. The command's shell asks to join its
// run as it starts (`agentbox heavy-join`, from the agent's BASH_ENV, or
// `agentbox heavy` for itself), and everything it starts after is in it.

// runCgroupPrefix names a run's cgroup, beside the machine's own: the
// container's systemd keeps to the cgroups of its units.
const runCgroupPrefix = "agentbox.run."

// runKey is a run's key as a cgroup name may have it.
var runKeyChars = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// RunCgroup is the directory of a run's cgroup.
func RunCgroup(instance, key string) string {
	return runCgroup(cgroupRoot, instance, key)
}

func runCgroup(root, instance, key string) string {
	return filepath.Join(agentCgroup(root, instance), RunCgroupName(key))
}

// RunCgroupName is a run's cgroup below its machine's, as
// MachineProcess.Cgroup names it.
func RunCgroupName(key string) string {
	return runCgroupPrefix + runKeyChars.ReplaceAllString(key, "_")
}

// PlaceRun moves the process the agent knows as pid (in its machine's own
// process numbers) into the cgroup of its run, made first if need be.
func PlaceRun(instance, key string, pid int) error {
	return placeRun(cgroupRoot, "/proc", instance, key, pid, writeCgroup)
}

func placeRun(root, proc, instance, key string, pid int, write func(path, value string) error) error {
	host, err := hostPID(proc, agentCgroup(root, instance), pid)
	if err != nil {
		return err
	}
	dir := runCgroup(root, instance, key)
	if err := makeCgroup(dir); err != nil {
		return err
	}
	return write(filepath.Join(dir, "cgroup.procs"), strconv.Itoa(host))
}

// hostPID is the VM's number for the process the machine whose cgroup is dir
// knows as pid: the one in the machine's cgroups whose NSpid ends in it.
func hostPID(proc, dir string, pid int) (int, error) {
	want := strconv.Itoa(pid)
	var found int
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found != 0 || !d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		if err != nil {
			return nil
		}
		for _, field := range strings.Fields(string(b)) {
			status, err := os.ReadFile(filepath.Join(proc, field, "status"))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(status), "\n") {
				ids, ok := strings.CutPrefix(line, "NSpid:")
				if !ok {
					continue
				}
				if f := strings.Fields(ids); len(f) > 0 && f[len(f)-1] == want {
					found, _ = strconv.Atoi(field)
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if found == 0 {
		return 0, fmt.Errorf("no process %d in the machine", pid)
	}
	return found, nil
}

// FreezeRun pauses (on) or resumes a run's processes. A run with no cgroup
// has nothing to freeze.
func FreezeRun(instance, key string, on bool) error {
	return freezeRun(cgroupRoot, instance, key, on, writeCgroup)
}

func freezeRun(root, instance, key string, on bool, write func(path, value string) error) error {
	path := filepath.Join(runCgroup(root, instance, key), "cgroup.freeze")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	value := "0"
	if on {
		value = "1"
	}
	return write(path, value)
}

// writeKernfs writes a cgroup file with plain blocking system calls. Not
// os.WriteFile: cgroup files can be polled, so os makes them non-blocking,
// and a memory.reclaim the kernel falls short on (EAGAIN) then waits for the
// file to become writable, which it never does, rather than failing.
func writeKernfs(path, value string) error {
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = syscall.Close(fd) }()
	if _, err := syscall.Write(fd, []byte(value)); err != nil {
		return &fs.PathError{Op: "write", Path: path, Err: err}
	}
	return nil
}

// errReclaimShort is what writing memory.reclaim fails with when the kernel
// couldn't reclaim all that was asked (EAGAIN).
var errReclaimShort = errors.New("reclaimed less than asked")

// RunPopulated reports whether a run's cgroup still has processes in it, or
// any at all once placed: false when it's gone.
func RunPopulated(instance, key string) bool {
	return runPopulated(cgroupRoot, instance, key)
}

func runPopulated(root, instance, key string) bool {
	b, err := os.ReadFile(filepath.Join(runCgroup(root, instance, key), "cgroup.events"))
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "populated 1")
}

// RemoveRun resumes a run's cgroup and removes it once nothing is left in
// it; a process still running there (a command left in the background) keeps
// it, and it goes with the machine.
func RemoveRun(instance, key string) error {
	if err := FreezeRun(instance, key, false); err != nil {
		return err
	}
	dir := RunCgroup(instance, key)
	if runPopulated(cgroupRoot, instance, key) {
		return nil
	}
	return removeCgroup(dir)
}

// writeCgroup writes a cgroup file, through sudo when it isn't the daemon's
// and the daemon runs in AgentBox's VM. In the VM, only its own daemon may
// (hostos.MayWrite): some of these files are handed to the user, whom any
// other daemon runs as too.
func writeCgroup(path, value string) error {
	if err := hostos.MayWrite(path); err != nil {
		return err
	}
	err := writeKernfs(path, value)
	if errors.Is(err, syscall.EAGAIN) {
		return errReclaimShort
	}
	if err == nil || !errors.Is(err, fs.ErrPermission) || !hostos.InVM() {
		return err
	}
	return sudo("tee", value, path)
}

func makeCgroup(dir string) error {
	sudoed, err := mkdirCgroupSudo(dir)
	if err != nil || !sudoed {
		return err
	}
	// Its freezer and reclaim are the daemon's user's from now on, so
	// pausing a run, resuming it and pushing its memory out need no sudo:
	// starting one can take minutes in a VM out of memory, which is when a
	// run is paused. Without them it falls back to sudo.
	_ = sudo("chown", "", strconv.Itoa(os.Getuid()), filepath.Join(dir, "cgroup.freeze"), filepath.Join(dir, "memory.reclaim"))
	return nil
}

// mkdirCgroup makes a cgroup unless it is there, through sudo when it isn't
// the daemon's to make and the daemon runs in AgentBox's VM.
func mkdirCgroup(dir string) error {
	_, err := mkdirCgroupSudo(dir)
	return err
}

// mkdirCgroupSudo is mkdirCgroup, and says whether it took sudo.
func mkdirCgroupSudo(dir string) (sudoed bool, err error) {
	if err := hostos.MayWrite(dir); err != nil {
		if _, serr := os.Stat(dir); serr == nil {
			return false, nil
		}
		return false, err
	}
	err = os.Mkdir(dir, 0o755)
	switch {
	case err == nil, errors.Is(err, fs.ErrExist):
		return false, nil
	case !errors.Is(err, fs.ErrPermission) || !hostos.InVM():
		return false, err
	}
	return true, sudo("mkdir", "", "-p", dir)
}

func removeCgroup(dir string) error {
	if err := hostos.MayWrite(dir); err != nil {
		if _, serr := os.Stat(dir); errors.Is(serr, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	err := os.Remove(dir)
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	case !errors.Is(err, fs.ErrPermission) || !hostos.InVM():
		return err
	}
	return sudo("rmdir", "", dir)
}

// Sudo runs command as root, without asking for a password, with stdin;
// refused where hostos.Sudo is.
func Sudo(command, stdin string, args ...string) error { return sudo(command, stdin, args...) }

func sudo(command, stdin string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := hostos.Sudo(ctx, append([]string{command}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "Resource temporarily unavailable") {
			return errReclaimShort
		}
		return fmt.Errorf("sudo %s %s: %w: %s", command, strings.Join(args, " "), err, msg)
	}
	return nil
}

// Machines left frozen for memory. The experimental "Pause whole agents for
// memory" (gone, 24 Nov 2026) froze machines' cgroups whole and, swap full,
// their heavy commands' (runs) instead, and a daemon from before it went may
// have stopped with some still frozen. Nothing freezes either for memory now:
// the daemon thaws what was left as it starts (daemon/leftfrozen.go).

// ThawMachine thaws an agent's whole machine's cgroup. One with no cgroup
// (stopped) has nothing to thaw.
func ThawMachine(instance string) error {
	return thawMachine(cgroupRoot, instance, writeCgroup)
}

func thawMachine(root, instance string, write func(path, value string) error) error {
	path := filepath.Join(agentCgroup(root, instance), "cgroup.freeze")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return write(path, "0")
}

// ThawRuns thaws every run of an agent's machine whose cgroup is frozen, and
// reports how many it thawed. A machine with no cgroup has none.
func ThawRuns(instance string) (int, error) {
	return thawRuns(cgroupRoot, instance, writeCgroup)
}

func thawRuns(root, instance string, write func(path, value string) error) (int, error) {
	dir := agentCgroup(root, instance)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), runCgroupPrefix) {
			continue
		}
		path := filepath.Join(dir, e.Name(), "cgroup.freeze")
		if b, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(b)) != "1" {
			continue
		}
		if err := write(path, "0"); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// MachineRunning reports whether an agent's machine has a cgroup with
// processes in it, and whether it is frozen or being frozen: its
// cgroup.freeze, what was asked, not cgroup.events' "frozen 1", what the
// kernel has done. Under memory pressure a task stuck in reclaim takes
// seconds to stop, and on 2026-10-23 the daemon, reading "frozen 0" for a
// machine it had just frozen, froze it again every 2 seconds.
func MachineRunning(instance string) (running, frozen bool) {
	return machineRunning(cgroupRoot, instance)
}

func machineRunning(root, instance string) (running, frozen bool) {
	dir := agentCgroup(root, instance)
	b, err := os.ReadFile(filepath.Join(dir, "cgroup.events"))
	if err != nil {
		return false, false
	}
	running = strings.Contains(string(b), "populated 1")
	if f, err := os.ReadFile(filepath.Join(dir, "cgroup.freeze")); err == nil {
		return running, strings.TrimSpace(string(f)) == "1"
	}
	return running, strings.Contains(string(b), "frozen 1")
}
