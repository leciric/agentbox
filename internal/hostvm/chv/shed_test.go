package chv

import (
	"slices"
	"testing"

	"agentbox/internal/api"
)

// The agent stopped for the host is an idle one, the one holding the most of
// them, running or paused; a busy one, the biggest, only when none is idle,
// which is also what a daemon that doesn't say who is idle gets. Stopped
// ones hold nothing.
func TestShedPickStopsIdleAgentsFirst(t *testing.T) {
	agents := []api.MemoryUsageAgent{
		{Ref: "p/working", State: "running", Memory: 9 * GiB},
		{Ref: "p/small-idle", State: "running", Memory: GiB, Idle: true},
		{Ref: "p/stopped", State: "stopped", Memory: 12 * GiB, Idle: true},
		{Ref: "p/paused", State: "paused", Memory: 3 * GiB, Idle: true},
		{Ref: "q/building", State: "running", Memory: 6 * GiB},
		{Ref: "q/idle", State: "running", Memory: 2 * GiB, Idle: true},
	}
	// Each stop takes the next: the idle ones, largest first, then the busy.
	var order []string
	for len(agents) > 0 {
		a, ok := shedPick(agents)
		if !ok {
			break
		}
		order = append(order, a.Ref)
		agents = slices.DeleteFunc(agents, func(b api.MemoryUsageAgent) bool { return b.Ref == a.Ref })
	}
	if want := []string{"p/paused", "q/idle", "p/small-idle", "p/working", "q/building"}; !slices.Equal(order, want) {
		t.Errorf("stopped in the order %v, want %v", order, want)
	}
	// An older daemon: nobody is said to be idle, the biggest goes.
	old := []api.MemoryUsageAgent{{Ref: "p/a", State: "running", Memory: GiB}, {Ref: "p/b", State: "paused", Memory: 3 * GiB}}
	if a, ok := shedPick(old); !ok || a.Ref != "p/b" {
		t.Errorf("with no agent said to be idle: %+v, %v; want p/b", a, ok)
	}
	if _, ok := shedPick([]api.MemoryUsageAgent{{Ref: "p/a", State: "stopped", Memory: GiB, Idle: true}}); ok {
		t.Error("picked a stopped agent")
	}
}

// The daemon hears the ceiling and whether boots wait once the memory loop
// has a sample.
func TestSupervisorHostLoadForMemory(t *testing.T) {
	var s supervisor
	if l := s.withMemory(api.HostLoad{}); l.VMCeiling != 0 || l.HoldBoots {
		t.Errorf("before a sample: %+v", l)
	}
	s.sample = &memSample{}
	s.mem.Ceiling, s.mem.HoldBoots = 12*GiB, true
	if l := s.withMemory(api.HostLoad{}); l.VMCeiling != 12*GiB || !l.HoldBoots {
		t.Errorf("with a sample: %+v", l)
	}
}
