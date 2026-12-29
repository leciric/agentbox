package chat

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
)

func TestTurnErrorNote(t *testing.T) {
	t.Parallel()
	got := turnErrorNote(errors.New("API Error: 529 overloaded\nstack line"))
	for _, want := range []string{"previous turn ended with an error", "did not stop it", "529 overloaded"} {
		if !strings.Contains(got, want) {
			t.Errorf("note %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "stack line") {
		t.Errorf("note %q carries more than the first line", got)
	}
	long := turnErrorNote(errors.New(strings.Repeat("x", 5000)))
	if len(long) > 600 {
		t.Errorf("a long error made a %d byte note", len(long))
	}
}

func TestTheTurnAfterAnErrorIsToldOfIt(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, text)
		n := len(prompts)
		mu.Unlock()
		if n == 1 {
			time.Sleep(2 * flushDelay)
			f.crash()
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	for i, msg := range []string{"first", "second", "third"} {
		if _, err := m.Send(testAgent, msg); err != nil {
			t.Fatal(err)
		}
		waitThread(t, m, testAgent, "the turn to end", turnsEnded(i+1))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 3 {
		t.Fatalf("%d prompts: %q", len(prompts), prompts)
	}
	if strings.Contains(prompts[0], "ended with an error") {
		t.Errorf("the first prompt was told of an error: %q", prompts[0])
	}
	if !strings.Contains(prompts[1], "previous turn ended with an error") || !strings.HasSuffix(prompts[1], "second") {
		t.Errorf("the prompt after the failure = %q", prompts[1])
	}
	if strings.Contains(prompts[2], "ended with an error") {
		t.Errorf("the note was repeated: %q", prompts[2])
	}
}

func TestTheTurnAfterAStopIsNotToldOfAnError(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var prompts []string
	asked := make(chan struct{})
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, text)
		n := len(prompts)
		mu.Unlock()
		if n == 1 {
			close(asked)
			<-f.cancels
			return acp.PromptResponse{StopReason: "cancelled"}
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	if _, err := m.Send(testAgent, "first"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to run", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	select { // stopped before the tool has it, a prompt is never sent
	case <-asked:
	case <-time.After(time.Minute):
		t.Fatal("the first prompt never reached the tool")
	}
	if _, err := m.Cancel(testAgent); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to stop", turnsEnded(1))
	if _, err := m.Send(testAgent, "second"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the second turn", turnsEnded(2))
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || strings.Contains(prompts[1], "ended with an error") {
		t.Errorf("prompts %q", prompts)
	}
}
