package chat

import (
	"slices"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// A subagent that ends with a call still open ends the call for the meter too:
// the rest of the turn is the model's.
func TestASubagentsUnfinishedCallEndsWithIt(t *testing.T) {
	t.Parallel()
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"subagent_spawned","subagentSessionId":"sub-1","name":"Explore","task":"look"}`)
		f.update("sub-1", `{"sessionUpdate":"tool_call","toolCallId":"s1","title":"go test","kind":"execute","status":"in_progress"}`)
		f.update(s, `{"sessionUpdate":"subagent_state_update","subagentSessionId":"sub-1","state":"stopped"}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	var metered struct {
		sync.Mutex
		kinds []meter.Kind
	}
	m.Activity = func(_ state.Agent, e meter.Event) {
		metered.Lock()
		defer metered.Unlock()
		metered.kinds = append(metered.kinds, e.Kind)
	}
	if _, err := m.Send(testAgent, "look"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn's end", turnsEnded(1))
	metered.Lock()
	defer metered.Unlock()
	want := []meter.Kind{meter.TurnBegin, meter.ToolBegin, meter.ToolEnd, meter.TurnEnd}
	if !slices.Equal(metered.kinds, want) {
		t.Errorf("the meter was told %v, want %v", metered.kinds, want)
	}
}

// A call's input streams in many updates: the meter is told at most once a
// second, and the model's time still runs to the last of them.
func TestWritingIsToldOnceASecond(t *testing.T) {
	t.Parallel()
	var model, compute time.Duration
	rec := meter.New(func(rows []state.ResourceTime, _ []state.ResourceCall) {
		for _, r := range rows {
			model, compute = model+r.Model, compute+r.Compute
		}
	})
	rec.VM = func() (meter.VMReading, bool) { return meter.VMReading{}, false }
	rec.Read = func(string) (agent.AgentStalls, bool) {
		return agent.AgentStalls{Cgroup: 1, CPU: &agent.Stall{}, IO: &agent.Stall{}, Memory: &agent.Stall{}}, true
	}
	k := newClocked()
	var boot time.Duration
	rec.Boot = func() time.Duration { return boot }
	writes := 0
	k.c.m.Activity = func(_ state.Agent, e meter.Event) {
		if e.Kind == meter.ToolWrite {
			writes++
		}
		boot = e.At.Sub(k.start)
		rec.Event(meter.Target{ID: "id"}, e)
	}
	at := func(ms int) time.Time { return k.start.Add(time.Duration(ms) * time.Millisecond) }
	clocks, tool := map[string]*toolClock{}, &api.ChatTool{CallID: "w", Name: "Write"}
	update := func(ms int, status string) {
		u := acp.SessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "w", Status: status, RawInput: []byte(`{}`)}
		k.c.clockTool(clocks, tool, true, u, "", "t1", at(ms))
	}
	k.c.measure(meter.Event{Kind: meter.TurnBegin, ID: "t1", At: at(0)})
	for _, ms := range []int{10_000, 10_400, 11_200, 11_800} {
		update(ms, "")
	}
	update(21_800, "completed") // it never said it ran
	k.c.measure(meter.Event{Kind: meter.TurnEnd, ID: "t1", At: at(22_800)})
	rec.Flush()
	if writes != 2 {
		t.Errorf("the meter was told of %d writes, want 2", writes)
	}
	if model != 12_800*time.Millisecond || compute != 10*time.Second {
		t.Errorf("model %v, compute %v; want 12.8s and 10s", model, compute)
	}
}
