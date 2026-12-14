package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestMemoryLimitIsTheAgentsShareOfTheVM(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		total int64
		share int
		want  int64
	}{
		{18 * gib, 0, 18 * gib / 100 * 50}, // half by default: 9 GiB, not 16
		{16 * gib, 50, 16 * gib / 100 * 50},
		{16 * gib, 75, 16 * gib / 100 * 75},
		{16 * gib, 99, 16 * gib / 100 * 90}, // never more than 90%
		{16 * gib, 1, 16 * gib / 100 * 10},  // nor less than 10%
		{0, 50, 0},                          // unknown: none
	} {
		if got := MemoryLimit(c.total, c.share); got != c.want {
			t.Errorf("MemoryLimit(%d GiB, %d%%) = %d MiB, want %d MiB", c.total/gib, c.share, got>>20, c.want>>20)
		}
	}
}

// writeCgroupFile writes a fake cgroup's file, making its directory.
func writeCgroupFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, text)
}

func TestSetCgroupLimitWritesOnlyWhatChanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeCgroupFile(t, filepath.Join(dir, "memory.max"), "max\n")
	var writes []string
	write := func(path, value string) error {
		writes = append(writes, filepath.Base(path)+"="+value)
		return os.WriteFile(path, []byte(value+"\n"), 0o644)
	}
	if err := setCgroupLimit(dir, "memory.max", 14*gib+5, write); err != nil {
		t.Fatal(err)
	}
	if err := setCgroupLimit(dir, "memory.max", 14*gib, write); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || writes[0] != "memory.max=15032385536" {
		t.Errorf("writes = %v, want one, in whole pages", writes)
	}
	if err := setCgroupLimit(dir, "memory.max", 0, write); err != nil || writes[len(writes)-1] != "memory.max=max" {
		t.Errorf("no limit: %v, %v", writes, err)
	}
	if err := setCgroupLimit(filepath.Join(dir, "gone"), "memory.max", gib, write); err != nil {
		t.Errorf("a machine with no cgroup: %v", err)
	}
}

func TestMemoryEventsReadsKillsAndTheLimit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeCgroupFile(t, filepath.Join(dir, "memory.events"), "low 0\nhigh 0\nmax 12\noom 3\noom_kill 5\noom_group_kill 0\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.events.local"), "low 0\nhigh 0\nmax 12\noom 2\noom_kill 0\noom_group_kill 0\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.max"), "15032385536\n")
	writeCgroupFile(t, filepath.Join(dir, "docker", "abc", "memory.max"), "536870912\n")
	writeCgroupFile(t, filepath.Join(dir, "docker", "abc", "memory.events.local"), "oom 4\noom_kill 4\n")
	writeCgroupFile(t, filepath.Join(dir, "docker", "memory.max"), "max\n")
	got, ok := memoryEvents(dir)
	want := MemoryCounts{Kills: 5, OwnLimit: 2, Limit: 15032385536,
		Nested: map[string]NestedLimit{"docker/abc": {Limit: 512 << 20, Reached: 4}}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("memoryEvents = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := memoryEvents(filepath.Join(dir, "gone")); ok {
		t.Error("a cgroup that isn't there was read")
	}
}

func TestLastOOMVictimFindsTheMachinesLastKill(t *testing.T) {
	t.Parallel()
	log := []byte(`[ 100.1] oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=lxc.payload.ab-p-agent-01,mems_allowed=0,oom_memcg=/lxc.payload.ab-p-agent-01,task_memcg=/lxc.payload.ab-p-agent-01/agentbox.run.bash-1,task=go,pid=4100,uid=1000
[ 100.2] Memory cgroup out of memory: Killed process 4100 (go) total-vm:9000000kB, anon-rss:2000000kB, file-rss:1000kB, shmem-rss:0kB, UID:1000 pgtables:100kB oom_score_adj:0
[ 200.1] oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=x,mems_allowed=0,oom_memcg=/lxc.payload.ab-p-agent-010,task_memcg=/lxc.payload.ab-p-agent-010,task=node,pid=5000,uid=1000
[ 200.2] Memory cgroup out of memory: Killed process 5000 (node) total-vm:1kB, anon-rss:1kB, file-rss:0kB, shmem-rss:0kB, UID:1000 pgtables:1kB oom_score_adj:0
[ 300.1] oom-kill:constraint=CONSTRAINT_NONE,nodemask=(null),cpuset=x,mems_allowed=0,global_oom,task_memcg=/lxc.payload.ab-p-agent-01/user.slice,task=vitest,pid=4200,uid=1000
[ 300.2] Memory cgroup out of memory: Killed process 4200 (vitest) total-vm:9000000kB, anon-rss:3145728kB, file-rss:0kB, shmem-rss:1024kB, UID:1000 pgtables:100kB oom_score_adj:0
`)
	v, ok := lastOOMVictim(log, "ab-p-agent-01")
	if !ok || v.Name != "vitest" || v.PID != 4200 || v.RSS != (3145728+1024)<<10 {
		t.Errorf("victim = %+v, %v; want vitest, the last of agent-01's (the VM's OOM) and not agent-010's", v, ok)
	}
	if _, ok := lastOOMVictim(log, "ab-p-agent-02"); ok {
		t.Error("found a victim for a machine with none")
	}
}

// fakeMachine is an agent's cgroup with a process in it, as the VM sees it:
// its cgroup.procs and the process's /proc status.
func fakeMachine(t *testing.T, instance string) (root, proc string) {
	t.Helper()
	root, proc = t.TempDir(), t.TempDir()
	cg := filepath.Join(root, "lxc.payload."+instance)
	writeCgroupFile(t, filepath.Join(cg, "cgroup.procs"), "")
	writeCgroupFile(t, filepath.Join(cg, "user.slice", "session-1.scope", "cgroup.procs"), "9001\n9002\n")
	writeCgroupFile(t, filepath.Join(proc, "9001", "status"), "Name:\tclaude\nNSpid:\t9001\t310\n")
	writeCgroupFile(t, filepath.Join(proc, "9002", "status"), "Name:\tbash\nNSpid:\t9002\t412\n")
	return root, proc
}

func TestPlaceRunMovesTheMachinesProcessByItsOwnNumber(t *testing.T) {
	t.Parallel()
	root, proc := fakeMachine(t, "m")
	var wrote map[string]string
	write := func(path, value string) error {
		if wrote == nil {
			wrote = map[string]string{}
		}
		wrote[path] = value
		return nil
	}
	if err := placeRun(root, proc, "m", "bash-toolu/01", 412, write); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "lxc.payload.m", "agentbox.run.bash-toolu_01")
	if wrote[filepath.Join(dir, "cgroup.procs")] != "9002" {
		t.Errorf("wrote %v, want the VM's pid 9002 into the run's cgroup", wrote)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("the run's cgroup wasn't made: %v", err)
	}
	if err := placeRun(root, proc, "m", "k", 999, write); err == nil {
		t.Error("placed a process the machine hasn't got")
	}
}

func TestFreezeAndPopulated(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var wrote []string
	write := func(path, value string) error {
		wrote = append(wrote, filepath.Base(path)+"="+value)
		return nil
	}
	// No cgroup yet: nothing to freeze, and nothing in it.
	if err := freezeRun(root, "m", "k", true, write); err != nil || len(wrote) != 0 {
		t.Fatalf("freezing a run with no cgroup: %v, %v", wrote, err)
	}
	if runPopulated(root, "m", "k") {
		t.Fatal("a run with no cgroup has processes")
	}
	dir := runCgroup(root, "m", "k")
	writeCgroupFile(t, filepath.Join(dir, "cgroup.freeze"), "0\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.current"), "3221225472\n")
	writeCgroupFile(t, filepath.Join(dir, "cgroup.events"), "populated 1\nfrozen 0\n")
	if err := freezeRun(root, "m", "k", true, write); err != nil {
		t.Fatal(err)
	}
	if len(wrote) != 1 || wrote[0] != "cgroup.freeze=1" {
		t.Errorf("wrote %v", wrote)
	}
	if !runPopulated(root, "m", "k") {
		t.Error("a run with processes isn't populated")
	}
}

func TestAMachineBeingFrozenReadsAsFrozenBeforeTheKernelIsDone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "lxc.payload.agentbox-p-1")
	// Asked to freeze, a task still stuck in reclaim: not "frozen 1" yet.
	writeCgroupFile(t, filepath.Join(dir, "cgroup.events"), "populated 1\nfrozen 0\n")
	writeCgroupFile(t, filepath.Join(dir, "cgroup.freeze"), "1\n")
	if running, frozen := machineRunning(root, "agentbox-p-1"); !running || !frozen {
		t.Fatalf("running %v, frozen %v: want a machine being frozen to read as frozen", running, frozen)
	}
	writeCgroupFile(t, filepath.Join(dir, "cgroup.freeze"), "0\n")
	if _, frozen := machineRunning(root, "agentbox-p-1"); frozen {
		t.Fatal("a thawed machine reads as frozen")
	}
}

// TestSetMemoryLimitKeepsMemoryHighBelowMemoryMax: an agent's machine gets a
// memory.high MemoryHighMargin below its memory.max, both following the
// limit as the VM's size moves it, and both off with no limit.
func TestSetMemoryLimitKeepsMemoryHighBelowMemoryMax(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	for _, tc := range []struct{ limit, margin int64 }{
		{0, 0},
		{400 * mib, 100 * mib},    // a tenth of a 4 GiB VM: a quarter at most
		{2048 * mib, 256 * mib},   // the least
		{8192 * mib, 512 * mib},   // a sixteenth
		{32768 * mib, 1024 * mib}, // the most
	} {
		if got := MemoryHighMargin(tc.limit); got != tc.margin {
			t.Errorf("MemoryHighMargin(%d MiB) = %d MiB, want %d", tc.limit/mib, got/mib, tc.margin/mib)
		}
		if got := MemoryHigh(tc.limit); got != tc.limit-tc.margin {
			t.Errorf("MemoryHigh(%d MiB) = %d MiB", tc.limit/mib, got/mib)
		}
	}
	dir := t.TempDir()
	writeCgroupFile(t, filepath.Join(dir, "memory.max"), "max\n")
	writeCgroupFile(t, filepath.Join(dir, "memory.high"), "max\n")
	var writes []string
	write := func(path, value string) error {
		writes = append(writes, filepath.Base(path)+"="+value)
		return os.WriteFile(path, []byte(value+"\n"), 0o644)
	}
	for _, step := range []struct {
		limit int64
		want  []string
	}{
		{8 * gib, []string{"memory.max=8589934592", "memory.high=8053063680"}},
		{8 * gib, nil}, // nothing changed: nothing written
		{6 * gib, []string{"memory.max=6442450944", "memory.high=6039797760"}}, // the VM shrank
		{0, []string{"memory.max=max", "memory.high=max"}},
	} {
		writes = nil
		if err := setMemoryLimit(dir, step.limit, write); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(writes, step.want) {
			t.Errorf("limit %d: wrote %v, want %v", step.limit, writes, step.want)
		}
	}
	if err := setMemoryLimit(filepath.Join(dir, "gone"), gib, write); err != nil {
		t.Errorf("a machine with no cgroup: %v", err)
	}
}
