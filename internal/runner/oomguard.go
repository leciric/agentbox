//go:build linux

package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"agentbox/internal/runnerapi"
)

// Who the OOM killer takes in a runner's pod. A pool's nodes are shared by
// several runners whose pods are Burstable, with a small memory request and
// no limit: use is dynamic, so memory pressure decides rather than limits,
// and when the node runs out the kernel's OOM killer acts before kubelet's
// eviction does. Every process in such a pod has the same oom_score_adj
// (1000 - 1000·request/node memory, about 938 on a 30 GiB node), so the
// largest process on the node dies, which can be `agentbox runner` itself
// (the pod fails and the agent is placed again) or the AI tool (its chat
// drops), where a build or a test is what grew.
//
// So the runner's oomGuard raises what the agent runs, every process
// descended from its AI tool, to oom_score_adj 1000: of two processes the
// kernel weighs, one at 1000 dies first unless the other is larger by
// (1000-938)/1000 of the node's memory, about 1.9 GiB on 30. Lowering the
// runner's and the tool's own would need CAP_SYS_RESOURCE, which an ordinary
// pod lacks, so nothing is lowered. The tool can't simply be raised itself,
// since what it starts inherits its value: a sweep over /proc every
// oomGuardEvery finds the tool's descendants instead, whatever tool it is and
// whatever shell it runs them in. What a raised process starts inherits 1000
// at once; a child started in the moment before its parent was raised is
// raised at the next sweep.
//
// The sweep is also where a kill is seen: the pod's memory.events oom_kill
// (every OOM kill of a process in the cgroup, the node's included), and,
// when it rises, which process was the likeliest victim: the one that went
// since the last sweep the kernel would have weighed heaviest. The daemon
// reads both from Usage and tells the agent (internal/daemon, tellKilled).

const (
	// workOOMScoreAdj is what the agent's processes are raised to: the most.
	workOOMScoreAdj = 1000
	// oomGuardEvery is how often the guard looks: one read of /proc/<pid>/stat
	// for each process, and of cmdline and oom_score_adj only for new ones.
	oomGuardEvery = time.Second
)

// toolNames are the AI tools and their ACP adapters, by a process's name
// (comm, at most 15 characters) or its executable's base name.
var toolNames = map[string]bool{
	"claude":           true,
	"claude-agent-acp": true,
	"claude-agent-ac":  true, // comm cuts claude-agent-acp short
	"codex":            true,
	"codex-acp":        true,
	"opencode":         true,
	"gemini":           true,
	"copilot":          true,
	"cursor-agent":     true,
}

// toolScripts are what a script interpreter (node) runs when it is an AI tool
// or adapter: a piece of the script's path. cursorScript is
// cursor.ScriptName, the daemon's adapter for Cursor.
var toolScripts = []string{
	"/claude-agent-acp/", "/claude-code/", "/claude-agent-sdk",
	"/codex-acp", "/@openai/codex/",
	"/@google/gemini-cli/", "/@github/copilot/", "/opencode-ai/",
	cursorScript,
}

const cursorScript = "agentbox-cursor-acp.mjs"

// interpreters are the names under which a tool runs as a script.
var interpreters = map[string]bool{"node": true, "bun": true, "deno": true, "MainThread": true}

// isTool says whether a process named comm, with argv args, is an AI tool or
// its ACP adapter.
func isTool(comm string, args []string) bool {
	if toolNames[comm] {
		return true
	}
	if len(args) == 0 {
		return false
	}
	if toolNames[filepath.Base(args[0])] || strings.Contains(args[0], "/claude/versions/") {
		return true
	}
	if !interpreters[comm] && !interpreters[filepath.Base(args[0])] {
		return false
	}
	// The script: the first argument that isn't a flag.
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if toolNames[filepath.Base(a)] {
			return true
		}
		for _, s := range toolScripts {
			if strings.Contains(a, s) {
				return true
			}
		}
		return false
	}
	return false
}

// shimName is containerd's shim, as comm cuts it: what descends from it is a
// container the agent started with Docker, which is its work too.
const shimName = "containerd-shim"

// guarded is what the guard knows of one process.
type guarded struct {
	start  uint64 // starttime, which tells a pid reused from the one before
	name   string
	ppid   int
	rss    int64
	tool   bool // an AI tool or adapter
	shim   bool
	raised bool // at workOOMScoreAdj, by the guard or from its parent
	failed bool // its oom_score_adj couldn't be written: not tried again
}

// oomGuard raises the agent's processes' oom_score_adj and watches for OOM
// kills in the pod.
type oomGuard struct {
	proc   string // /proc
	cgroup string // the pod's cgroup v2 directory
	self   int    // the runner's pid, never raised
	// write sets a process's oom_score_adj; a variable for tests.
	write    func(pid, adj int) error
	pageSize int64
	now      func() time.Time

	mu      sync.Mutex
	procs   map[int]guarded
	kills   int64
	counted bool // kills has been read once
	victim  *runnerapi.OOMVictim
	raised  int64 // how many processes the guard has raised, for the log
}

func newOOMGuard() *oomGuard {
	return &oomGuard{
		proc:     "/proc",
		cgroup:   "/sys/fs/cgroup",
		self:     os.Getpid(),
		write:    writeOOMScoreAdj,
		pageSize: int64(os.Getpagesize()),
		now:      time.Now,
		procs:    map[int]guarded{},
	}
}

// run sweeps until ctx ends, on a thread of its own that lacks
// CAP_SYS_RESOURCE (withoutSysResource).
func (g *oomGuard) run(ctx context.Context, logf func(string, ...any)) {
	// Never unlocked: the thread ends with the goroutine, rather than going
	// back to the runtime with a capability less.
	runtime.LockOSThread()
	if err := withoutSysResource(); err != nil {
		// Still counting kills, without the floor's risk.
		logf("warning: the OOM guard can't drop CAP_SYS_RESOURCE (%v): it raises nothing", err)
		g.write = func(int, int) error { return err }
	}
	t := time.NewTicker(oomGuardEvery)
	defer t.Stop()
	var kills, raised int64
	for first := true; ; first = false {
		g.sweep()
		g.mu.Lock()
		k, n, v := g.kills, g.raised, g.victim
		g.mu.Unlock()
		if raised == 0 && n > 0 {
			logf("raised the agent's processes to oom_score_adj %d, so the OOM killer takes them before the runner and the AI tool", workOOMScoreAdj)
		}
		if !first && k > kills {
			what := "no process seen to go"
			if v != nil {
				what = fmt.Sprintf("likeliest %s (pid %d, %d MiB, raised %v)", v.Name, v.PID, v.Memory>>20, v.Raised)
			}
			logf("the OOM killer killed %d of the pod's processes: %s", k-kills, what)
		}
		kills, raised = k, n
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// withoutSysResource drops CAP_SYS_RESOURCE from the calling thread's
// effective set. A write to oom_score_adj by a process holding it also sets
// the target's floor (oom_score_adj_min) to the value written, and a runner
// pod with Docker is privileged and holds it: a floor of 1000 under a
// process would keep anything it starts from going lower, Docker's
// containers among them, which then fail to start (agent/vmprotect.go found
// this in AgentBox's VM). Capabilities are per thread, and the Go runtime
// starts new threads from a template thread rather than a locked one.
func withoutSysResource() error {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&hdr, &data[0]); err != nil {
		return err
	}
	bit := uint32(1) << (unix.CAP_SYS_RESOURCE % 32)
	i := unix.CAP_SYS_RESOURCE / 32
	if data[i].Effective&bit == 0 {
		return nil
	}
	data[i].Effective &^= bit
	return unix.Capset(&hdr, &data[0])
}

func writeOOMScoreAdj(pid, adj int) error {
	return os.WriteFile("/proc/"+strconv.Itoa(pid)+"/oom_score_adj", []byte(strconv.Itoa(adj)), 0)
}

// sweep reads every process, raises the agent's new ones, and reads the
// pod's OOM kills.
func (g *oomGuard) sweep() {
	entries, err := os.ReadDir(g.proc)
	if err != nil {
		return
	}
	g.mu.Lock()
	before := g.procs
	g.mu.Unlock()
	now := make(map[int]guarded, len(entries))
	var fresh []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		name, ppid, start, rss, ok := parseGuardStat(readFile(filepath.Join(g.proc, e.Name(), "stat")))
		if !ok {
			continue
		}
		p := guarded{start: start, name: name, ppid: ppid, rss: rss * g.pageSize}
		if old, seen := before[pid]; seen && old.start == start && old.name == name {
			p.tool, p.shim, p.raised, p.failed = old.tool, old.shim, old.raised, old.failed
		} else {
			// New, or it ran another program since (exec renames it).
			p.shim = name == shimName
			fresh = append(fresh, pid)
		}
		now[pid] = p
	}
	for _, pid := range fresh {
		p := now[pid]
		// A child of a process raised before is work, not a tool: a build's
		// processes cost no cmdline read. Any other new one is looked at once.
		if parent, ok := before[p.ppid]; !ok || !parent.raised || p.shim || now[p.ppid].start != parent.start {
			p.tool = isTool(p.name, cmdline(readFile(filepath.Join(g.proc, strconv.Itoa(pid), "cmdline"))))
		}
		now[pid] = p
	}

	// The agent's work: below a tool (or containerd's shim), and neither a
	// tool nor above one. Ancestors of a tool, the tmux server and the shell
	// in its pane, stay as they are: one killed takes the tool with it.
	keep := map[int]bool{g.self: true}
	for pid, p := range now {
		if p.tool {
			for q, n := pid, 0; q > 0 && !keep[q] && n < 64; q, n = now[q].ppid, n+1 {
				keep[q] = true
			}
		}
	}
	for q, n := now[g.self].ppid, 0; q > 0 && n < 64; q, n = now[q].ppid, n+1 {
		keep[q] = true
	}
	var raised int64
	for pid, p := range now {
		if p.raised || p.failed || keep[pid] || !underWork(now, pid) {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(g.proc, strconv.Itoa(pid), "oom_score_adj")); err == nil && strings.TrimSpace(string(b)) == strconv.Itoa(workOOMScoreAdj) {
			p.raised = true // inherited
		} else if g.write(pid, workOOMScoreAdj) == nil {
			p.raised = true
			raised++
		} else {
			p.failed = true // gone meanwhile, or not ours to write
		}
		now[pid] = p
	}

	kills := keyed(readFile(filepath.Join(g.cgroup, "memory.events")))["oom_kill"]
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.counted && kills > g.kills {
		if v, ok := likeliestVictim(before, now, memTotal(readFile(filepath.Join(g.proc, "meminfo")))); ok {
			v.At = g.now().UTC()
			v.Kills = kills
			g.victim = &v
		}
	}
	g.kills, g.counted = kills, true
	g.procs = now
	g.raised += raised
}

// underWork says whether pid descends from a tool or containerd's shim.
func underWork(procs map[int]guarded, pid int) bool {
	for q, n := procs[pid].ppid, 0; q > 0 && n < 64; q, n = procs[q].ppid, n+1 {
		p, ok := procs[q]
		if !ok {
			return false
		}
		if p.tool || p.shim {
			return true
		}
	}
	return false
}

// likeliestVictim is, of the processes in before that are gone from now, the
// one the OOM killer weighs heaviest: its resident memory, plus its
// oom_score_adj's share of the node's memory (the default for one not raised,
// 0, which ranks it below every raised one of its size).
func likeliestVictim(before, now map[int]guarded, nodeMemory int64) (runnerapi.OOMVictim, bool) {
	var best runnerapi.OOMVictim
	var bestScore int64 = -1
	for pid, p := range before {
		if q, ok := now[pid]; ok && q.start == p.start {
			continue
		}
		score := p.rss
		if p.raised {
			score += nodeMemory
		}
		if score > bestScore || (score == bestScore && pid < best.PID) {
			best = runnerapi.OOMVictim{PID: pid, Name: p.name, Memory: p.rss, Raised: p.raised}
			bestScore = score
		}
	}
	return best, bestScore >= 0
}

// kills is the pod's OOM kills so far, and the last one's likeliest victim.
func (g *oomGuard) report() (int64, *runnerapi.OOMVictim) {
	if g == nil {
		return 0, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.victim == nil {
		return g.kills, nil
	}
	v := *g.victim
	return g.kills, &v
}

// parseGuardStat reads /proc/<pid>/stat: the command's name, its parent, its
// start time, and its resident set in pages.
func parseGuardStat(s string) (name string, ppid int, start uint64, rss int64, ok bool) {
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return "", 0, 0, 0, false
	}
	name = s[open+1 : end]
	f := strings.Fields(s[end+1:])
	// After the name: state(0) ppid(1) ... starttime(19) vsize(20) rss(21).
	if len(f) < 22 {
		return "", 0, 0, 0, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	start, err2 := strconv.ParseUint(f[19], 10, 64)
	rss, err3 := strconv.ParseInt(f[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, 0, 0, false
	}
	return name, ppid, start, rss, true
}

// cmdline splits /proc/<pid>/cmdline into its arguments.
func cmdline(s string) []string {
	s = strings.TrimRight(s, "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}
