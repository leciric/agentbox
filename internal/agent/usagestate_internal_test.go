package agent

import (
	"testing"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// An instance whose state Incus couldn't tell still has the use that is read
// without it, and no CPU made up from a counter it doesn't have.
func TestUsageWithoutIncusState(t *testing.T) {
	m := &Manager{Runtime: agentrt.Incus{Client: incus.Client{Absent: "none here"}}}
	at := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	const name = "ab-p-agent-01"
	sample := func(at time.Time, read uint64, st *incus.InstanceState) *UsageSample {
		return &UsageSample{
			at: at, agents: []state.Agent{{Project: "p", Name: "agent-01", Instance: name}},
			io:        map[string]ioBytes{name: {read: read}},
			Instances: []incus.Instance{{Name: name, Status: "Running", State: st}},
		}
	}
	known := &incus.InstanceState{Processes: 7}
	known.CPU.Usage = int64(time.Hour)
	for _, c := range []struct{ before, after *incus.InstanceState }{{known, nil}, {nil, known}, {nil, nil}} {
		_, usage, err := m.usageBetween(t.Context(), sample(at, 1000, c.before), sample(at.Add(2*time.Second), 5000, c.after))
		if err != nil {
			t.Fatal(err)
		}
		if len(usage) != 1 || usage[0].DiskRead != 2000 || usage[0].CPU != 0 {
			t.Errorf("use = %+v, want 2000 bytes read a second and no CPU", usage)
		}
	}
	// A pod that isn't running has no state, and its report isn't half told.
	pod := sample(at.Add(2*time.Second), 5000, nil)
	pod.pods = map[string]runnerapi.Usage{name: {}}
	_, usage, err := m.usageBetween(t.Context(), sample(at, 1000, nil), pod)
	if err != nil || len(usage) != 1 || usage[0].Pod != nil || usage[0].DiskRead != 0 {
		t.Errorf("a starting pod's use = %+v, %v, want none", usage, err)
	}
}
