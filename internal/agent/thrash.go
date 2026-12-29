package agent

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agentbox/internal/hostos"
)

// An agent thrashing at its own memory limit is seen from here, because the
// kernel won't act soon enough. Its OOM killer runs only when reclaim fails
// outright, and an agent at its limit always has something to reclaim: its
// programs' own code, read back from the disk as soon as it runs. In the
// load lab (scripts/pressurelab.sh) a process holding its machine's
// memory.max plus a GiB thrashed for 60 seconds with no swap at all, reading
// 22 GiB from the VM's disk, before the kernel killed it; the daemon's
// requests took up to 9 seconds meanwhile, waiting on the same disk.
//
// The VM has no swap (19 Nov 2026), so what a machine can't give back is
// what it holds that isn't file cache: its processes' anonymous memory, the
// files in its tmpfs (/t, /dev/shm: shmem) and the kernel's own. A machine is
// spent when that, not memory.current, is at its limit: file cache alone
// fills a machine to memory.max and is given back the moment anything asks,
// and until 2 Dec 2026 "at its limit with its swap full" was true of every
// machine that had read enough files, since memory.swap.max is 0.
//
// So, as systemd-oomd does with memory pressure: an agent that is spent and
// stays so look after look, its tasks stalled on memory for at least
// ThrashShare of that time (memory.pressure's full), gets the process
// holding the most memory in it killed (internal/daemon/pressure.go) —
// when one holds enough for that to end it (ThrashMinVictim), and never what
// its chat needs (markKept, as idle reclaim never freezes it). Otherwise
// nothing is killed, and the agent is told what holds its memory. The
// stall is measured between looks from the cumulative total, not avg10,
// which lags by seconds; and it is a share of the whole span, because a
// single-threaded process thrashing runs between its faults: in the load lab
// its stall swung from 20% to 100% from one two-second look to the next,
// while the disk was saturated throughout.

// ThrashShare is the least share of the time an agent that has spent its
// memory spends with every task stalled on memory to be thrashing. A build
// that fits just stalls now and then.
const ThrashShare = 0.2

// ThrashSample is one look at whether an agent's machine is thrashing at its
// own limit.
type ThrashSample struct {
	At      time.Time     // when it was read
	Stalled time.Duration // memory.pressure's full total: all its tasks stalled on memory, ever
	// Spent is a machine whose memory that can't be given back (Held) is
	// within spentSlack of its limit.
	Spent bool
	// Limit is where the machine is throttled: its memory.high, or its
	// memory.max when it has no memory.high; 0 for none.
	Limit int64
	// Held is what it holds that can't be reclaimed without swap: all of
	// memory.current but its file cache and reclaimable slab. Anon and Shmem
	// are the parts of it in processes' own memory and in tmpfs files;
	// Cache is what was left out.
	Held, Anon, Shmem, Cache int64
}

// spentSlack is how far under its limit a machine's unreclaimable memory
// still counts as all of it: a machine thrashing keeps a little file cache,
// the code it is reading back. A twentieth, at least 64 MiB.
func spentSlack(limit int64) int64 { return max(limit/20, 64<<20) }

// StalledShare is the share of the time since an earlier sample a machine
// spent with every task stalled on memory; 0 when no time passed.
func (s ThrashSample) StalledShare(since ThrashSample) float64 {
	span := s.At.Sub(since.At)
	if span <= 0 {
		return 0
	}
	return float64(s.Stalled-since.Stalled) / float64(span)
}

// Thrash reads an agent's machine's ThrashSample; ok is false when its cgroup
// isn't there or has no PSI.
func Thrash(instance string) (ThrashSample, bool) {
	return thrash(agentCgroup(cgroupRoot, instance), time.Now())
}

// ThrashAgents is Thrash of every agent's machine together, at the limit they
// share.
func ThrashAgents() (ThrashSample, bool) { return thrash(AgentsDir, time.Now()) }

func thrash(dir string, now time.Time) (ThrashSample, bool) {
	out := ThrashSample{At: now}
	b, err := os.ReadFile(filepath.Join(dir, "memory.pressure"))
	if err != nil {
		return out, false
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		rest, ok := strings.CutPrefix(line, "full ")
		if !ok {
			continue
		}
		for _, f := range strings.Fields(rest) {
			if v, ok := strings.CutPrefix(f, "total="); ok {
				us, err := strconv.ParseInt(v, 10, 64)
				out.Stalled, found = time.Duration(us)*time.Microsecond, err == nil
			}
		}
	}
	if !found {
		return out, false
	}
	read := func(f string) string { return strings.TrimSpace(readString(filepath.Join(dir, f))) }
	limit, err1 := strconv.ParseInt(read("memory.max"), 10, 64)
	if high, err := strconv.ParseInt(read("memory.high"), 10, 64); err == nil && high > 0 && (err1 != nil || high < limit) {
		limit, err1 = high, nil
	}
	current, err2 := strconv.ParseInt(read("memory.current"), 10, 64)
	stat, err3 := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err1 != nil || err2 != nil || err3 != nil {
		return out, true // no limit, or nothing to tell cache from the rest by: never spent
	}
	st := string(stat)
	out.Limit = limit
	out.Anon, out.Shmem = statValue(st, "anon"), statValue(st, "shmem")
	out.Cache = reclaimable(st)
	out.Held = max(current-out.Cache, 0)
	out.Spent = out.Held >= limit-spentSlack(limit)
	return out, true
}

// ThrashHolder is one process holding memory in a thrashing machine.
type ThrashHolder struct {
	PID  int
	Name string
	// Anon is its anonymous memory (RssAnon): what killing it gives back.
	// Not its file-backed or shared pages, which the kernel can drop or
	// which outlive it.
	Anon int64
	// Kept is a process the machine or its chat needs (the AI tool, its
	// adapter, its MCP servers, what those run under): never killed.
	Kept bool
}

// ThrashKill is what KillLargest did in a thrashing machine.
type ThrashKill struct {
	// Killed is the process killed, nil when none held enough to be worth it.
	Killed *OOMVictim
	// Largest are the processes holding the most, the biggest first, at most
	// thrashHolders of them, what is never killed included: what the agent is
	// told when nothing was killed.
	Largest []ThrashHolder
}

// thrashHolders is how many of a machine's biggest processes ThrashKill names.
const thrashHolders = 5

// ThrashMinVictim is the least a process must hold for killing it to end a
// machine's thrashing, for a machine limited to limit (its memory.max): the
// distance from its memory.high to its memory.max (MemoryHighMargin), so the
// kill takes the machine back under where it is throttled. Killing less
// frees nothing that lasts: in a week of logs `claude` (225 MiB),
// `kube-apiserver` (316 MiB) and an `ffmpeg` were killed in machines holding
// 8 GiB, which were at their limit again the next look.
func ThrashMinVictim(limit int64) int64 { return MemoryHighMargin(limit) }

// KillLargest kills the process in an agent's machine that holds the most
// anonymous memory, when it holds at least least, and says what holds the
// most either way. Never one whose oom_score_adj is -1000, and never what
// the machine or its chat needs (markKept): the AI tool, its ACP adapter,
// its MCP servers and what those run under, whose loss ends the agent's
// turn and frees a few hundred MiB. Not the highest oom_score, as the
// kernel's OOM killer picks: in the load lab that was a dbus-daemon holding
// 12 KiB, its oom_score raised by an oom_score_adj its machine's systemd
// gave it. It kills through sudo when the daemon may not itself (in
// AgentBox's VM, the machine's processes are other users').
func KillLargest(instance string, least int64) (ThrashKill, error) {
	return killLargest(agentCgroup(cgroupRoot, instance), "/proc", least, killProcess)
}

func killLargest(dir, proc string, least int64, kill func(pid int) error) (ThrashKill, error) {
	procs, err := machineProcs(dir, proc, true)
	if err != nil {
		return ThrashKill{}, err
	}
	markKept(procs)
	var out ThrashKill
	var best *idleProc
	for _, p := range procs {
		if p.anon <= 0 {
			continue
		}
		kept := p.keep
		if adj, err := readInt(filepath.Join(proc, strconv.Itoa(p.PID), "oom_score_adj")); err == nil && adj == -1000 {
			kept = true
		}
		out.Largest = append(out.Largest, ThrashHolder{PID: p.PID, Name: p.Name, Anon: p.anon, Kept: kept})
		if !kept && (best == nil || p.anon > best.anon || p.anon == best.anon && p.PID < best.PID) {
			best = p
		}
	}
	slices.SortFunc(out.Largest, func(a, b ThrashHolder) int {
		return cmp.Or(cmp.Compare(b.Anon, a.Anon), cmp.Compare(a.PID, b.PID))
	})
	out.Largest = out.Largest[:min(len(out.Largest), thrashHolders)]
	if best == nil || best.anon < least {
		return out, nil
	}
	v := OOMVictim{PID: best.PID, Name: best.Name, RSS: best.anon}
	if err := kill(best.PID); err != nil {
		return out, fmt.Errorf("killing %s (pid %d): %w", best.Name, best.PID, err)
	}
	out.Killed = &v
	return out, nil
}

func killProcess(pid int) error {
	err := syscall.Kill(pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err == nil || !errors.Is(err, syscall.EPERM) || !hostos.InVM() {
		return err
	}
	return sudo("kill", "", "-KILL", strconv.Itoa(pid))
}
