package agent

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// VMMemory is the VM's memory as the agents' shared limit is worked out from
// it (AgentsLimits).
type VMMemory struct {
	// Total is what the VM has now (MemoryNow): the host plugs memory in and
	// takes it back.
	Total int64
	// Others is what everything but the agents holds and can't, or mustn't,
	// give back: the daemon, incusd, the project chats, the VM's services,
	// machines started outside agentbox.agents, and the kernel's own memory
	// that no cgroup is charged for. File cache isn't in it, but for what a
	// memory.min keeps for the services and the chats.
	Others int64
}

// ReadVMMemory reads the VM's memory now. The VM's own numbers are read
// before the agents', so what an agent takes in between makes Others too
// small for a look, never too large, which would kill for nothing. A zero
// Total means it couldn't be read.
func ReadVMMemory() VMMemory {
	total, used, err := hostMemory()
	if err != nil || total <= 0 {
		return VMMemory{}
	}
	return vmMemory(total, used, AgentsDir, []string{filepath.Join(cgroupRoot, "system.slice"), LeadsDir})
}

// vmMemory is the VMMemory of a VM with total bytes, used of them in use
// (without what the kernel could give back), whose agents are in the cgroup
// agents and where guaranteed are the cgroups given a memory.min.
func vmMemory(total, used int64, agents string, guaranteed []string) VMMemory {
	m := VMMemory{Total: total, Others: used}
	if held, _, ok := cgroupHeld(agents); ok {
		m.Others -= held
	}
	m.Others = max(m.Others, 0)
	for _, dir := range guaranteed {
		held, current, ok := cgroupHeld(dir)
		if !ok {
			continue
		}
		least, _ := strconv.ParseInt(strings.TrimSpace(readString(filepath.Join(dir, "memory.min"))), 10, 64)
		m.Others += max(min(least, current)-held, 0)
	}
	return m
}

// cgroupHeld is what the cgroup dir holds that can't be reclaimed without
// swap (ThrashSample.Held), and all it holds; ok is false when it isn't
// there.
func cgroupHeld(dir string) (held, current int64, ok bool) {
	stat, err := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err != nil {
		return 0, 0, false
	}
	current, err = strconv.ParseInt(strings.TrimSpace(readString(filepath.Join(dir, "memory.current"))), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return max(current-reclaimable(string(stat)), 0), current, true
}

// reclaimable is what a cgroup with this memory.stat could give back: its
// file cache, without the files of tmpfs, and the kernel's caches for it.
func reclaimable(stat string) int64 {
	return statValue(stat, "active_file") + statValue(stat, "inactive_file") + statValue(stat, "slab_reclaimable")
}
