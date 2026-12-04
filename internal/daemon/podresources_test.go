package daemon

import (
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

func TestToAPIPod(t *testing.T) {
	if toAPIPod(nil) != nil {
		t.Fatal("no report should be no pod")
	}
	u := runnerapi.Usage{CPU: 12, Memory: 5, Processes: 3, MemoryPeak: 9, Workspace: 1, Docker: 2,
		Limits: runnerapi.Limits{Pod: "p", CPURequest: 250, MemoryRequest: 1 << 30, MemoryLimited: true, MemoryLimit: 4 << 30, NodeCores: 4, NodeMemory: 32 << 30},
		Top:    []runnerapi.Process{{PID: 1, Name: "node", CPU: 10, Memory: 7}}}
	p := toAPIPod(&u)
	// No CPU limit and the chart said nothing: the node's cores.
	if p.CPURequest != 0.25 || p.CPULimit != 4 || p.CPULimited || p.MemoryLimit != 4<<30 || !p.MemoryLimited {
		t.Fatalf("limits = %+v", p)
	}
	if p.CPU != 12 || p.Memory != 5 || p.Processes != 3 || len(p.Top) != 1 || p.Top[0].Name != "node" {
		t.Fatalf("pod = %+v", p)
	}
	ap := podProcesses(state.Agent{Project: "x", Name: "a"}, p)
	if !ap.Running || ap.Memory != 5 || ap.Processes != 3 || ap.Pod != p || len(ap.Trees) != 0 {
		t.Fatalf("processes = %+v", ap)
	}
}

// A pool agent's live points come from its runner's reports, measured
// between the runner's own sample times, one point per new report.
func TestAgentSamplerReadsPods(t *testing.T) {
	now := time.Unix(1000, 0)
	report := runnerapi.Usage{At: now, EverySeconds: 2, CPUUsec: 1_000_000, Memory: 100}
	a := &agentSampler{every: 2 * time.Second, window: time.Minute, now: func() time.Time { return now },
		read: func(string) (agent.AgentCounters, bool) { t.Fatal("read a pod's cgroup on this host"); return agent.AgentCounters{}, false },
		pod:  func(string) (runnerapi.Usage, bool) { return report, true },
		series: map[string]*agentSeries{}}
	if got := a.sample(map[string]string{"p/a": "i"}); len(got) != 0 {
		t.Fatalf("first reading = %v, want only a base", got)
	}
	now = now.Add(2 * time.Second)
	if got := a.sample(map[string]string{"p/a": "i"}); len(got) != 0 {
		t.Fatalf("the same report again = %v, want nothing", got)
	}
	report = runnerapi.Usage{At: report.At.Add(4 * time.Second), EverySeconds: 2, CPUUsec: 3_000_000, Memory: 200}
	got := a.sample(map[string]string{"p/a": "i"})
	if p := got["p/a"]; p.CPU != 50 || p.Memory != 200 || !p.At.Equal(report.At) {
		t.Fatalf("point = %+v, want half a core at the report's time", p)
	}
	if pod := a.podOf("p/a"); pod == nil || pod.Memory != 200 {
		t.Fatalf("pod = %+v", pod)
	}
}
