//go:build pressurelab

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestNoSwapLab runs, against the kernel's own cgroups, what the unit tests
// run against files: a machine's cgroup set up as the daemon sets it up
// (SetMemoryLimit), with no swap, filled first with file cache, then with a
// process's own memory, then with files in a tmpfs. It checks that
//
//   - the kernel takes the memory.high SetMemoryLimit writes below memory.max;
//   - a machine full of file cache isn't spent (thrash), though by the rule
//     before 2 Dec 2026 (memory.current within 1% of memory.max) it was;
//   - idle reclaim gives its cold file cache back without a write timing out;
//   - a machine holding all it may of a process's own memory is spent and
//     stalling, and KillLargest kills that process, never the stand-in for
//     the chat;
//   - a machine holding it in tmpfs is spent too, and nothing is killed.
//
// As root, in an agent's machine, never AgentBox's VM (testguard; LAB_DIR is where it puts
// a GiB of file, on a real disk; /var/tmp unless given):
//
//	sudo env PATH=$PATH go test -tags pressurelab -run TestNoSwapLab -v ./internal/agent
func TestNoSwapLab(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root, to make cgroups")
	}
	const limit = int64(1) << 30
	instance := "noswaplab-" + strconv.Itoa(os.Getpid())
	dir := filepath.Join(cgroupRoot, "lxc.payload."+instance)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeLab(dir) })
	read := func(f string) string { return strings.TrimSpace(readString(filepath.Join(dir, f))) }
	mustWrite(t, filepath.Join(dir, "memory.swap.max"), "0")

	// The stand-in for the chat: small, and never to be killed.
	chat := inCgroup(dir, "bash", "-c", "exec -a claude sleep 600")
	if err := chat.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chat.Process.Kill(); _, _ = chat.Process.Wait() })
	alive := func() bool { return chat.Process.Signal(syscall.Signal(0)) == nil }

	// A file nearly the size of the limit, written past the page cache so its pages
	// are charged to whoever reads it.
	work := os.Getenv("LAB_DIR")
	if work == "" {
		work = "/var/tmp"
	}
	big := filepath.Join(work, instance+".bin")
	t.Cleanup(func() { _ = os.Remove(big) })
	if out, err := exec.Command("dd", "if=/dev/zero", "of="+big, "bs=1M", "count=960", "oflag=direct").CombinedOutput(); err != nil {
		t.Fatalf("dd: %v: %s", err, out)
	}
	fill := func() {
		t.Helper()
		// To /dev/null: never into this process, which is not in the lab.
		if out, err := inCgroup(dir, "dd", "if="+big, "of=/dev/null", "bs=1M").CombinedOutput(); err != nil {
			t.Fatalf("reading the file in the cgroup: %v: %s", err, out)
		}
	}

	// 1. Only memory.max, as before: full of file cache.
	mustWrite(t, filepath.Join(dir, "memory.max"), strconv.FormatInt(limit, 10))
	fill()
	s, ok := thrash(dir, time.Now())
	current, _ := cgroupCurrent(dir)
	oldSpent := current >= limit-max(limit/100, 16<<20)
	t.Logf("memory.max alone, after reading 960 MiB: memory.current %s of %s; held %s, cache %s; spent by the old rule %v, by the new %v",
		HumanBytes(current), HumanBytes(limit), HumanBytes(s.Held), HumanBytes(s.Cache), oldSpent, s.Spent)
	if !ok || s.Spent {
		t.Errorf("a machine full of file cache is spent: %+v", s)
	}
	if !oldSpent {
		t.Logf("note: the kernel kept memory.current more than 1%% under memory.max here, so the old rule didn't fire this time")
	}

	// 2. As the daemon sets it now.
	if err := SetMemoryLimit(instance, limit); err != nil {
		t.Fatal(err)
	}
	if got, want := read("memory.high"), strconv.FormatInt(MemoryHigh(limit), 10); got != want || read("memory.max") != strconv.FormatInt(limit, 10) {
		t.Fatalf("memory.high = %s, memory.max = %s; want %s under %d", got, read("memory.max"), want, limit)
	}
	fill()
	current, _ = cgroupCurrent(dir)
	t.Logf("with memory.high %s: memory.current %s after reading the file again (memory.events: %s)",
		HumanBytes(MemoryHigh(limit)), HumanBytes(current), strings.ReplaceAll(read("memory.events"), "\n", ", "))
	if current > MemoryHigh(limit)+32<<20 {
		t.Errorf("file cache took the machine to %s, past its memory.high", HumanBytes(current))
	}
	if s, _ := thrash(dir, time.Now()); s.Spent {
		t.Errorf("full of cache at its memory.high, and spent: %+v", s)
	}

	// 3. Idle reclaim: the cold cache, bounded, no timeout.
	cold := coldCache(dir)
	started := time.Now()
	before, after, err := reclaimCgroup(t.Context(), dir, writeReclaim)
	t.Logf("idle reclaim: %s → %s in %s, of %s cold cache: %v", HumanBytes(before), HumanBytes(after), time.Since(started).Round(time.Millisecond), HumanBytes(cold), err)
	if err != nil || before-after < min(cold, reclaimMax)/2 || time.Since(started) > reclaimWriteTimeout {
		t.Errorf("idle reclaim gave back %s of %s cold in %s: %v", HumanBytes(before-after), HumanBytes(cold), time.Since(started), err)
	}
	if !alive() {
		t.Fatal("the chat's stand-in died")
	}

	// 4. A process's own memory, up to the limit: spent, stalling, killed.
	hog := inCgroup(dir, "python3", "-c", `import time
held = []
for i in range(60):
    held.append(bytearray(16 << 20))
    for j in range(0, 16 << 20, 4096):
        held[-1][j] = 1
time.sleep(600)`)
	if err := hog.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hog.Process.Kill(); _, _ = hog.Process.Wait() })
	var first, last ThrashSample
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		last, _ = thrash(dir, time.Now())
		if !last.Spent {
			first = ThrashSample{}
			continue
		}
		if first.At.IsZero() {
			first = last
		}
		if last.At.Sub(first.At) >= 6*time.Second {
			break
		}
	}
	t.Logf("the hog: held %s (anon %s, shmem %s), cache %s, limit %s; spent %v, stalled %.0f%% of the last %s; oom_kill %d",
		HumanBytes(last.Held), HumanBytes(last.Anon), HumanBytes(last.Shmem), HumanBytes(last.Cache), HumanBytes(last.Limit),
		last.Spent, 100*last.StalledShare(first), last.At.Sub(first.At).Round(time.Second), eventCount([]byte(read("memory.events")), "oom_kill"))
	if !last.Spent || first.At.IsZero() {
		t.Fatalf("a machine holding its limit in a process's own memory isn't spent: %+v", last)
	}
	if share := last.StalledShare(first); share < ThrashShare {
		t.Errorf("stalled %.0f%% of the time at its memory.high, under the %.0f%% that counts as thrashing", 100*share, 100*ThrashShare)
	}
	k, err := killLargest(dir, "/proc", ThrashMinVictim(limit), killProcess)
	t.Logf("KillLargest (at least %s): killed %+v, largest %+v, %v", HumanBytes(ThrashMinVictim(limit)), k.Killed, k.Largest, err)
	if err != nil || k.Killed == nil || k.Killed.PID != hog.Process.Pid {
		t.Errorf("killed %+v, want the hog (pid %d): %v", k.Killed, hog.Process.Pid, err)
	}
	_, _ = hog.Process.Wait()
	if !alive() {
		t.Error("the chat's stand-in was killed")
	}

	// 5. Files in a tmpfs: memory nothing can give back, and no process to
	// kill for it.
	shm := filepath.Join("/dev/shm", instance)
	t.Cleanup(func() { _ = os.Remove(shm) })
	if out, err := inCgroup(dir, "dd", "if=/dev/zero", "of="+shm, "bs=1M", "count=720").CombinedOutput(); err != nil {
		t.Logf("dd into /dev/shm: %v: %s", err, out)
	}
	s, _ = thrash(dir, time.Now())
	k, err = killLargest(dir, "/proc", ThrashMinVictim(limit), killProcess)
	t.Logf("tmpfs: held %s (anon %s, shmem %s), spent %v; KillLargest killed %+v, largest %+v, %v",
		HumanBytes(s.Held), HumanBytes(s.Anon), HumanBytes(s.Shmem), s.Spent, k.Killed, k.Largest, err)
	if !s.Spent || s.Shmem < 600<<20 {
		t.Errorf("a machine full of tmpfs files isn't spent, or they aren't counted: %+v", s)
	}
	if err != nil || k.Killed != nil || !alive() {
		t.Errorf("killed %+v for memory held in tmpfs (chat alive: %v): %v", k.Killed, alive(), err)
	}
}
