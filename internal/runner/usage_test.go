//go:build linux

package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUsageSampler(t *testing.T) {
	cg, proc, ws := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, cg, "cpu.stat", "usage_usec 1000000\nuser_usec 1\n")
	write(t, cg, "memory.current", "3000\n")
	write(t, cg, "memory.peak", "9000\n")
	write(t, cg, "memory.stat", "anon 1\nactive_file 500\ninactive_file 300\nslab_reclaimable 200\n")
	write(t, cg, "pids.current", "7\n")
	write(t, cg, "io.stat", "8:0 rbytes=100 wbytes=200 rios=1\n8:16 rbytes=1 wbytes=2\n")
	write(t, cg, "cpu.max", "max 100000\n")
	write(t, cg, "memory.max", "4294967296\n")
	write(t, proc, "meminfo", "MemTotal:       16384 kB\n")
	write(t, proc, "42/stat", "42 (node server) S 1 1 1 0 -1 0 0 0 0 0 100 50 0 0 20 0 1 0 0 0 10 0 0")
	write(t, proc, "42/cmdline", "node\x00server.js\x00")
	write(t, proc, "43/stat", "43 (sh) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0 0 1 0 0")
	write(t, ws, "a", "hello")

	now := time.Unix(1000, 0)
	u := &usageSampler{cgroup: cg, proc: proc, workspace: ws, docker: filepath.Join(ws, "none"),
		limits: limitsFromEnv(func(k string) string {
			return map[string]string{"AGENTBOX_POD_CPU_REQUEST": "250", "AGENTBOX_POD_MEMORY_LIMIT": "4294967296"}[k]
		}),
		now: func() time.Time { return now }, ticks: 100, procCPU: map[int]uint64{}}
	u.sample()
	first := u.usage()
	if first.Memory != 2000 || first.MemoryCurrent != 3000 || first.MemoryPeak != 9000 || first.Processes != 7 {
		t.Fatalf("memory and processes = %+v", first)
	}
	if first.DiskRead != 101 || first.DiskWrite != 202 || first.CPU != 0 {
		t.Fatalf("io, first cpu = %+v", first)
	}
	if first.Limits.CPULimited || !first.Limits.MemoryLimited || first.Limits.CPURequest != 250 || first.Limits.NodeMemory != 16384*1024 {
		t.Fatalf("limits = %+v", first.Limits)
	}
	if len(first.Top) != 2 || first.Top[0].PID != 42 || first.Top[0].Name != "node server" || first.Top[0].Command != "node server.js" {
		t.Fatalf("top = %+v", first.Top)
	}

	// Two seconds later, a second of CPU: half a core; the node process used
	// one second of ticks of it.
	now = now.Add(2 * time.Second)
	write(t, cg, "cpu.stat", "usage_usec 2000000\n")
	write(t, proc, "42/stat", "42 (node server) S 1 1 1 0 -1 0 0 0 0 0 150 100 0 0 20 0 1 0 0 0 10 0 0")
	u.sample()
	second := u.usage()
	if second.CPU != 50 || second.Top[0].CPU != 50 {
		t.Fatalf("cpu = %v, top %v; want 50 each", second.CPU, second.Top[0].CPU)
	}
	deadline := time.Now().Add(5 * time.Second)
	for u.usage().Workspace == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the workspace was never measured")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
