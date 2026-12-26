package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/agent"
)

// TestCPUUsageAPI checks that GET /v1/usage/cpu is wired up and answers with
// valid JSON, one row per agent; the figures themselves are
// agent.Manager.CPUUsage's own tests (which are Usage's, reshaped).
func TestCPUUsageAPI(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), `case "$1" in
  list) echo '[{"name": "ab-hello-stack-agent-01", "status": "Running", "state": {"network": {"eth0": {"addresses": [{"family": "inet", "address": "10.1.2.3"}]}}}}]' ;;
  query) echo '{"space":{"used":500,"total":1000}}' ;;
esac`)
	ctx := context.Background()
	a := addTestAgent(t, d)

	usage, err := d.client.CPUUsage(ctx, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if usage.HostCores <= 0 {
		t.Errorf("HostCores = %d, want > 0", usage.HostCores)
	}
	if len(usage.Agents) != 1 || usage.Agents[0].Ref != a.Ref() {
		t.Errorf("Agents = %+v, want one row for %s", usage.Agents, a.Ref())
	}
}

// While an app is connected the daemon measures every agent's use anyway: who
// asks gets that, rather than waiting for another measure of its own.
func TestUsageIsWhatWatchJustMeasured(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := t.Context()
	put := func(at time.Time) {
		d.srv.watched.Store(&watchedUsage{at: at, host: agent.HostUsage{CPU: 12345, Cores: 8}})
	}
	cpu := func(interval time.Duration) float64 {
		t.Helper()
		put(time.Now())
		usage, err := d.client.CPUUsage(ctx, interval)
		if err != nil {
			t.Fatal(err)
		}
		return usage.HostCPU
	}
	started := time.Now()
	if got := cpu(2 * time.Second); got != 12345 {
		t.Errorf("CPU = %v, want what watch measured", got)
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("waited %s for a measure there was", took)
	}
	// Nobody watching, it's old; and what an agent's stop changed isn't in it.
	put(time.Now().Add(-time.Minute))
	if usage, err := d.client.CPUUsage(ctx, time.Millisecond); err != nil || usage.HostCPU == 12345 {
		t.Errorf("an old measure: %v, %v", usage.HostCPU, err)
	}
	put(time.Now())
	d.srv.refreshAgentsBehind()
	if d.srv.watched.Load() != nil {
		t.Error("the measure from before a change was kept")
	}
}
