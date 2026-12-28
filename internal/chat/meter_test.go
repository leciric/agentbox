package chat

import (
	"slices"
	"sync"
	"testing"

	"agentbox/internal/acp"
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
