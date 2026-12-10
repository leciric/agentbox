package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/memory"
	"agentbox/internal/runnerapi"
)

// TestPoolOOMKillTold: a pool agent whose runner reports a new OOM kill is
// told its node ran out of memory, with the process its runner saw go, in the
// words an agent in this VM gets; none of this VM's limits are set on it, its
// kernel log isn't read, and a new runner's count starts from zero.
func TestPoolOOMKillTold(t *testing.T) {
	t.Parallel()
	log := &syncBuffer{}
	p := newPressureTest(t, func(s *Server) { s.cfg.Log = log })
	ctx := context.Background()
	var mu sync.Mutex
	calls := 0
	u := runnerapi.Usage{OOMKills: 2, Limits: runnerapi.Limits{Pod: "runner-a", Node: "aks-agentboxsp-1", NodeMemory: 30 << 30}}
	p.srv.isPool = func(instance string) bool { return instance == p.instance }
	p.srv.poolUsage = func(context.Context, string) (runnerapi.Usage, bool) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return u, true
	}
	p.srv.setMemoryLimit = func(string, int64) error {
		t.Error("a pool machine was given this VM's memory limit")
		return nil
	}
	p.srv.memoryEvents = func(string) (agent.MemoryCounts, bool) {
		t.Error("a pool machine's cgroup was read in this VM")
		return agent.MemoryCounts{}, false
	}
	p.srv.oomVictim = func(string) (agent.OOMVictim, bool) {
		t.Error("this VM's kernel log was read for a pool machine")
		return agent.OOMVictim{}, false
	}
	oomEvents := func() []memory.Event {
		events, err := p.srv.memory().Events(ctx, "hello-stack", memory.EventFilter{Types: []string{"oom_kill"}})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	look := func() {
		mu.Lock()
		want := calls + 1
		mu.Unlock()
		p.srv.watchMemory(ctx)
		waitFor(t, "the pool look", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return calls >= want && !p.srv.poolWatching.Load()
		})
	}

	look()
	time.Sleep(50 * time.Millisecond)
	if len(oomEvents()) != 0 {
		t.Fatal("kills from before the daemon looked were told")
	}

	mu.Lock()
	u.OOMKills = 3
	u.OOMVictim = &runnerapi.OOMVictim{PID: 4242, Name: "go", Memory: 9 << 30, Raised: true, Kills: 3}
	mu.Unlock()
	look()
	waitFor(t, "the kill to be told", func() bool { return len(oomEvents()) > 0 })
	events := oomEvents()
	for _, want := range []string{`"cause":"node"`, `"node":"aks-agentboxsp-1"`, `"process":"go"`, `"pid":4242`, `"kills":1`} {
		if !strings.Contains(string(events[0].Payload), want) {
			t.Errorf("the event %s lacks %s", events[0].Payload, want)
		}
	}
	for _, want := range []string{
		"`go` (pid 4242, using 9.0 GiB) was killed for memory: the Kubernetes node your machine runs on (aks-agentboxsp-1, 30.0 GiB) ran out of memory",
		"Run fewer packages or workers at once",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, log.String())
		}
	}

	// A new runner: its first kill is news, though its count is lower.
	mu.Lock()
	u.Limits.Pod, u.OOMKills, u.OOMVictim = "runner-b", 1, nil
	mu.Unlock()
	look()
	waitFor(t, "the new runner's kill to be told", func() bool { return len(oomEvents()) > 1 })
	if !strings.Contains(log.String(), "A process in your machine was killed for memory: the Kubernetes node") {
		t.Errorf("the victimless kill isn't in the log:\n%s", log.String())
	}
	// Nothing new: nothing told.
	look()
	time.Sleep(50 * time.Millisecond)
	if n := len(oomEvents()); n != 2 {
		t.Errorf("%d oom_kill events, want 2", n)
	}
}
