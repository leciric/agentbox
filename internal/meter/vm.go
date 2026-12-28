package meter

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/pressure"
	"agentbox/internal/state"
	"agentbox/internal/testguard"
)

// VMReading is the VM's own cumulative totals: its stalls, and the CPU time
// the host took from it (steal, summed over its CPUs; nil when unknown).
type VMReading struct {
	CPU, IO, Memory *agent.Stall
	Steal           *time.Duration
}

// ReadVM reads /proc/pressure and /proc/stat.
func ReadVM() (VMReading, bool) { return readVM(testguard.Path("/proc")) }

// userHZ is the unit of /proc/stat's times, 100 a second on every
// architecture Linux shows them to programs on.
const userHZ = 100

func readVM(proc string) (VMReading, bool) {
	read := func(name string) *agent.Stall {
		psi, err := pressure.Read(filepath.Join(proc, "pressure", name))
		if err != nil {
			return nil
		}
		return &agent.Stall{Some: time.Duration(psi.Some.Total) * time.Microsecond, Full: time.Duration(psi.Full.Total) * time.Microsecond}
	}
	out := VMReading{CPU: read("cpu"), IO: read("io"), Memory: read("memory")}
	if b, err := os.ReadFile(filepath.Join(proc, "stat")); err == nil {
		// cpu user nice system idle iowait irq softirq steal …
		line, _, _ := strings.Cut(string(b), "\n")
		if f := strings.Fields(line); len(f) > 8 && f[0] == "cpu" {
			if ticks, err := strconv.ParseInt(f[8], 10, 64); err == nil {
				steal := time.Duration(ticks) * (time.Second / userHZ)
				out.Steal = &steal
			}
		}
	}
	return out, out.CPU != nil || out.IO != nil || out.Memory != nil || out.Steal != nil
}

type vmCursor struct {
	at   time.Time
	read VMReading
}

// sampleVM is the VM's row for the minute since the last tick. Its rows have
// no agent. A total that went backwards (the VM rebooted) is left out.
func (m *Meter) sampleVM(now time.Time) (state.ResourceTime, bool) {
	read, ok := m.VM()
	if !ok {
		m.vm = nil
		return state.ResourceTime{}, false
	}
	prev := m.vm
	m.vm = &vmCursor{now, read}
	if prev == nil {
		return state.ResourceTime{}, false
	}
	long := now.Sub(prev.at)
	if long <= 0 || long > maxGap {
		return state.ResourceTime{}, false
	}
	r := state.ResourceTime{Hour: prev.at.Truncate(time.Hour)}
	add := func(to *state.ResourceStall, before, after *agent.Stall) {
		if forward(before, after) {
			addStall(to, before, after, long)
		}
	}
	add(&r.CPU, prev.read.CPU, read.CPU)
	add(&r.IO, prev.read.IO, read.IO)
	add(&r.Memory, prev.read.Memory, read.Memory)
	if p, s := prev.read.Steal, read.Steal; p != nil && s != nil && *s >= *p {
		r.Steal, r.StealMeasured = *s-*p, long
	}
	return r, true
}
