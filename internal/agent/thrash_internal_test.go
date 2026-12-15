package agent

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestThrashJudgesSpentOnWhatCantBeGivenBack: with no swap, a machine is
// spent when what it holds that isn't file cache is at its limit (its
// memory.high, when it has one), never for memory.current alone, which file
// cache fills.
func TestThrashJudgesSpentOnWhatCantBeGivenBack(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	const limit, high = 8192 * mib, 7680 * mib
	for _, tc := range []struct {
		name                               string
		high                               string
		current, anon, shmem, file, slabRe int64
		spent                              bool
	}{
		{"full of file cache: what every machine that read enough files looks like", "max", 8190, 1200, 100, 6800, 60, false},
		{"full of its processes' memory", "max", 8190, 7900, 100, 150, 10, true},
		{"full of files in tmpfs, which are memory", "max", 8190, 2000, 6000, 150, 10, true},
		{"throttled at its memory.high, nothing left to reclaim", "8053063680", 7700, 7400, 100, 150, 10, true},
		{"at its memory.high with cache still to give", "8053063680", 7700, 5000, 100, 2500, 60, false},
		{"under its limit", "max", 4000, 3000, 100, 800, 60, false},
	} {
		dir := t.TempDir()
		writeCgroupFile(t, filepath.Join(dir, "memory.pressure"),
			"some avg10=91.50 avg60=40.00 avg300=9.00 total=12345678\nfull avg10=78.25 avg60=30.00 avg300=7.00 total=9000000\n")
		writeCgroupFile(t, filepath.Join(dir, "memory.max"), strconv.Itoa(limit)+"\n")
		writeCgroupFile(t, filepath.Join(dir, "memory.high"), tc.high+"\n")
		writeCgroupFile(t, filepath.Join(dir, "memory.current"), strconv.FormatInt(tc.current*mib, 10)+"\n")
		// As the kernel writes it: file counts shmem too, and the LRU lists
		// hold the cache that can go.
		writeCgroupFile(t, filepath.Join(dir, "memory.stat"), fmt.Sprintf(
			"anon %d\nfile %d\nkernel 0\nshmem %d\ninactive_anon %d\nactive_anon %d\ninactive_file %d\nactive_file %d\nslab_reclaimable %d\n",
			tc.anon*mib, (tc.file+tc.shmem)*mib, tc.shmem*mib, tc.shmem*mib, tc.anon*mib, tc.file*mib/2, tc.file*mib/2, tc.slabRe*mib))
		at := time.Unix(1000, 0)
		got, ok := thrash(dir, at)
		wantLimit := int64(limit)
		if tc.high != "max" {
			wantLimit = high
		}
		want := ThrashSample{At: at, Stalled: 9 * time.Second, Spent: tc.spent, Limit: wantLimit,
			Held: (tc.current - tc.file - tc.slabRe) * mib, Anon: tc.anon * mib, Shmem: tc.shmem * mib, Cache: (tc.file + tc.slabRe) * mib}
		if !ok || got != want {
			t.Errorf("%s: thrash = %+v, %v; want %+v", tc.name, got, ok, want)
		}
	}
	if _, ok := thrash(filepath.Join(t.TempDir(), "stopped"), time.Now()); ok {
		t.Error("a cgroup that isn't there was read")
	}
	// No memory.stat to tell cache from the rest: never spent.
	dir := t.TempDir()
	writeCgroupFile(t, filepath.Join(dir, "memory.pressure"), "full avg10=0 avg60=0 avg300=0 total=1\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.max"), "1000\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.current"), "1000\n")
	if got, ok := thrash(dir, time.Now()); !ok || got.Spent {
		t.Errorf("without memory.stat: %+v, %v", got, ok)
	}
}

func TestStalledShareIsOfTheWholeSpan(t *testing.T) {
	t.Parallel()
	start := ThrashSample{At: time.Unix(1000, 0), Stalled: 5 * time.Second}
	now := ThrashSample{At: start.At.Add(6 * time.Second), Stalled: start.Stalled + 1500*time.Millisecond}
	if got := now.StalledShare(start); got != 0.25 {
		t.Errorf("StalledShare = %v, want 0.25", got)
	}
	if got := start.StalledShare(start); got != 0 {
		t.Errorf("no time passed: StalledShare = %v", got)
	}
}

// TestKillLargestSparesTheChatAndWhatFreesNothing: the process holding the
// most anonymous memory anywhere in the machine's cgroup tree, a heavy
// command's included, whatever its oom_score; never one the kernel may not
// kill, never the AI tool, its adapter, its MCP servers or what they run
// under; and none at all when the largest left holds less than asked.
func TestKillLargestSparesTheChatAndWhatFreesNothing(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	root, proc := t.TempDir(), t.TempDir()
	machine := filepath.Join(root, "lxc.payload.ab-x")
	writeCgroupFile(t, filepath.Join(machine, "cgroup.procs"), "")
	writeCgroupFile(t, filepath.Join(machine, "init.scope", "cgroup.procs"), "10\n")
	writeCgroupFile(t, filepath.Join(machine, "user.slice", "cgroup.procs"), "20\n21\n22\n23\n24\n30\n40\n50\n")
	writeCgroupFile(t, filepath.Join(machine, runCgroupPrefix+"gotest", "cgroup.procs"), "35\n")
	type fake struct {
		pid, ppid, adj  int
		name, cmd       string
		anon, file, shm int64 // MiB
	}
	write := func(ps []fake) {
		for _, p := range ps {
			dir := filepath.Join(proc, strconv.Itoa(p.pid))
			writeCgroupFile(t, filepath.Join(dir, "oom_score_adj"), strconv.Itoa(p.adj)+"\n")
			writeCgroupFile(t, filepath.Join(dir, "cmdline"), strings.ReplaceAll(p.cmd, " ", "\x00"))
			writeCgroupFile(t, filepath.Join(dir, "status"), fmt.Sprintf(
				"Name:\t%s\nPPid:\t%d\nVmRSS:\t  %d kB\nRssAnon:\t  %d kB\nRssFile:\t  %d kB\nRssShmem:\t  %d kB\n",
				p.name, p.ppid, (p.anon+p.file+p.shm)<<10, p.anon<<10, p.file<<10, p.shm<<10))
		}
	}
	write([]fake{
		{10, 0, 0, "systemd", "/sbin/init", 12, 4, 0},
		{20, 10, 0, "tmux: server", "tmux new-session -d", 5, 2, 0},
		{21, 20, 0, "bash", "bash -l", 3, 2, 0}, // the chat runs under it
		{22, 21, 0, "node", "node /usr/lib/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js", 300, 60, 0},
		{23, 22, 0, "claude", "claude --output-format stream-json", 2000, 80, 0}, // the biggest of all: the chat
		{24, 23, 0, "node", "node /opt/playwright-mcp/cli.js --mcp", 900, 40, 0}, // an MCP server of the chat's
		{30, 23, 0, "node", "node node_modules/.bin/vitest", 700, 100, 0},        // what the chat started
		{35, 30, 0, "go", "go test ./...", 600, 900, 300},                        // a bigger VmRSS, less its own
		{40, 10, -1000, "sshd", "sshd -D", 5000, 0, 0},                           // the kernel never kills it
		{50, 10, 900, "dbus-daemon", "dbus-daemon --system", 0, 1, 0},            // the highest oom_score_adj, nothing to free
	})
	var killed []int
	kill := func(pid int) error { killed = append(killed, pid); return nil }
	k, err := killLargest(machine, proc, 512*mib, kill)
	if err != nil || k.Killed == nil || *k.Killed != (OOMVictim{Name: "node", PID: 30, RSS: 700 * mib}) || !slices.Equal(killed, []int{30}) {
		t.Fatalf("killLargest = %+v, %v; killed %v; want vitest (30) alone", k.Killed, err, killed)
	}
	want := []ThrashHolder{
		{PID: 40, Name: "sshd", Anon: 5000 * mib, Kept: true},
		{PID: 23, Name: "claude", Anon: 2000 * mib, Kept: true},
		{PID: 24, Name: "node", Anon: 900 * mib, Kept: true},
		{PID: 30, Name: "node", Anon: 700 * mib},
		{PID: 35, Name: "go", Anon: 600 * mib},
	}
	if !slices.Equal(k.Largest, want) {
		t.Errorf("Largest = %+v, want %+v", k.Largest, want)
	}

	// The largest it may kill holds less than asked: nothing is, as in the
	// machines "using 8 GiB" whose `claude` (225 MiB) and `kube-apiserver`
	// (316 MiB) were killed for nothing.
	killed = nil
	k, err = killLargest(machine, proc, 701*mib, kill)
	if err != nil || k.Killed != nil || len(killed) != 0 || len(k.Largest) != 5 {
		t.Errorf("with nothing big enough: %+v, %v; killed %v", k, err, killed)
	}
	// A kill that fails is an error, not a kill.
	if k, err := killLargest(machine, proc, 0, func(int) error { return errors.New("no") }); err == nil || k.Killed != nil {
		t.Errorf("a failed kill: %+v, %v", k, err)
	}
	empty := filepath.Join(root, "lxc.payload.ab-empty")
	writeCgroupFile(t, filepath.Join(empty, "cgroup.procs"), "")
	if k, err := killLargest(empty, proc, 0, func(int) error { t.Error("killed in an empty machine"); return nil }); err != nil || k.Killed != nil || len(k.Largest) != 0 {
		t.Errorf("an empty machine: %+v, %v", k, err)
	}
	if _, err := killLargest(filepath.Join(root, "gone"), proc, 0, kill); err == nil {
		t.Error("a machine with no cgroup: no error")
	}
}
