//go:build pressurelab

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestAgentsLimitLab lowers a cgroup's memory.max under what its process
// holds, as AgentsLimits does to the agents' when the rest of the VM grows or
// the VM shrinks: the process must be killed for that limit (memory.events'
// oom, which tells its agent why), and file cache alone must only be given
// back. It holds 400 MiB. As root, in an agent's machine, never AgentBox's VM:
//
//	sudo env PATH=$PATH go test -tags pressurelab -run TestAgentsLimitLab -v ./internal/agent
func TestAgentsLimitLab(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root, to make cgroups")
	}
	labCalm(t)
	const cg, mib = "/sys/fs/cgroup/agentbox-memory-lab", int64(1) << 20
	labErr(t, os.MkdirAll(cg, 0o755))
	defer func() {
		_ = os.WriteFile(filepath.Join(cg, "cgroup.kill"), []byte("1"), 0o644)
		time.Sleep(200 * time.Millisecond)
		_ = os.Remove(cg)
	}()
	limit := func(n int64) time.Duration {
		at := time.Now()
		labErr(t, setCgroupLimit(cg, "memory.max", n, writeKernfs))
		return time.Since(at).Round(time.Millisecond)
	}
	limit(600 * mib)
	file := filepath.Join(t.TempDir(), "cache")
	hog := exec.Command("sh", "-c", "echo $$ > "+cg+"/cgroup.procs; head -c 150M /dev/zero > "+file+"; sync "+file+"; exec python3 -c 'b=bytearray(250<<20); b[::4096]=b\"x\"*len(b[::4096])\nimport time; time.sleep(60)'")
	labErr(t, hog.Start())
	ended := make(chan error, 1)
	go func() { ended <- hog.Wait() }()
	var held, current int64
	for range 100 {
		if held, current, _ = cgroupHeld(cg); held > 250*mib {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("holds %s, %s of it file cache", HumanBytes(current), HumanBytes(current-held))
	took := limit(held + 30*mib)
	held, current, _ = cgroupHeld(cg)
	c, _ := memoryEvents(cg)
	t.Logf("limit lowered into its cache in %s: holds %s, %d killed", took, HumanBytes(current), c.Kills)
	if c.Kills != 0 {
		t.Error("killed for memory it could give back")
	}
	took = limit(held - 100*mib)
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Error("nothing was killed")
	}
	c, _ = memoryEvents(cg)
	t.Logf("limit lowered 100 MiB under what it can't give back in %s: %d killed, %d for its own limit (%s)", took, c.Kills, c.OwnLimit, strconv.FormatInt(c.Limit/mib, 10)+" MiB")
	if c.Kills != 1 || c.OwnLimit == 0 {
		t.Errorf("events: %+v", c)
	}
}
